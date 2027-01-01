//! Explicit creation and shutdown of local iOS simulators.
use super::{Simulator, blocking, check, run, simctl};
use serde::Serialize;
use std::process::Command;
use tauri::{State, Webview};

#[derive(Serialize)]
pub struct Model {
    id: String,
    name: String,
}

#[derive(Serialize)]
pub struct Runtime {
    id: String,
    name: String,
    models: Vec<Model>,
}

fn parse_catalog(bytes: &[u8]) -> Result<Vec<Runtime>, String> {
    let data: serde_json::Value =
        serde_json::from_slice(bytes).map_err(|_| "Invalid runtime list.")?;
    let mut result = Vec::new();
    for row in data["runtimes"]
        .as_array()
        .ok_or("Missing runtime list.")?
        .iter()
        .rev()
    {
        let (Some(id), Some(name)) = (row["identifier"].as_str(), row["name"].as_str()) else {
            continue;
        };
        if !id.starts_with("com.apple.CoreSimulator.SimRuntime.iOS-") || row["isAvailable"] != true
        {
            continue;
        }
        let models: Vec<_> = row["supportedDeviceTypes"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|item| {
                let id = item["identifier"].as_str()?;
                let name = item["name"].as_str()?;
                id.starts_with("com.apple.CoreSimulator.SimDeviceType.")
                    .then(|| Model {
                        id: id.to_owned(),
                        name: name.to_owned(),
                    })
            })
            .collect();
        if !models.is_empty() {
            let name = match row["buildversion"].as_str() {
                Some(build) => format!("{name} ({build})"),
                None => name.to_owned(),
            };
            result.push(Runtime {
                id: id.to_owned(),
                name,
                models,
            });
        }
    }
    // Put the general-purpose runtime first when a device-specific build also exists.
    result.sort_by_key(|r| std::cmp::Reverse(r.models.len()));
    Ok(result)
}

fn catalog() -> Result<Vec<Runtime>, String> {
    parse_catalog(&simctl(&["list", "runtimes", "--json"])?)
}

#[tauri::command]
pub async fn simulator_catalog(webview: Webview) -> Result<Vec<Runtime>, String> {
    check(&webview)?;
    blocking(catalog).await
}

fn create(name: &str, runtime: &str, model: &str) -> Result<String, String> {
    let name = name.trim();
    if name.is_empty()
        || name.starts_with('-')
        || name.chars().count() > 80
        || name.chars().any(char::is_control)
    {
        return Err("Enter a simulator name of 1–80 characters without a leading dash.".into());
    }
    if !catalog()?
        .iter()
        .any(|r| r.id == runtime && r.models.iter().any(|m| m.id == model))
    {
        return Err(
            "Refresh the simulator list and choose a compatible device and runtime.".into(),
        );
    }
    let mut command = Command::new("/usr/bin/xcrun");
    command.args(["simctl", "create", name, model, runtime]);
    let response = run(
        command,
        "Could not create the simulator. Check Xcode and available disk space.",
    )?;
    let id = String::from_utf8_lossy(&response);
    let id = id.trim();
    if id.len() != 36 || !id.bytes().all(|c| c.is_ascii_hexdigit() || c == b'-') {
        return Err(
            "Could not read the new simulator ID. Refresh the list before trying again.".into(),
        );
    }
    Ok(id.into())
}

#[tauri::command]
pub async fn simulator_create(
    webview: Webview,
    name: String,
    runtime: String,
    model: String,
) -> Result<String, String> {
    check(&webview)?;
    blocking(move || create(&name, &runtime, &model)).await
}

fn shutdown(sim: &Simulator, token: &str) -> Result<(), String> {
    let id = sim
        .with(token, |session| {
            session.recording.is_none().then(|| session.id.clone())
        })?
        .ok_or("Stop recording before shutting down.")?;
    let mut command = Command::new("/usr/bin/xcrun");
    command.args(["simctl", "shutdown", &id]);
    run(
        command,
        "Could not shut down the simulator. Check its status in Xcode.",
    )?;
    sim.detach(token)
}

#[tauri::command]
pub async fn simulator_shutdown(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
) -> Result<(), String> {
    check(&webview)?;
    let sim = state.inner().clone();
    blocking(move || shutdown(&sim, &token)).await
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn catalog_respects_runtime_compatibility() {
        let entries=parse_catalog(br#"{"runtimes":[
            {"name":"iOS","isAvailable":true,"identifier":"com.apple.CoreSimulator.SimRuntime.iOS-27","supportedDeviceTypes":[{"name":"One","identifier":"com.apple.CoreSimulator.SimDeviceType.One"}]},
            {"name":"iOS","isAvailable":false,"identifier":"com.apple.CoreSimulator.SimRuntime.iOS-26","supportedDeviceTypes":[{"name":"Two","identifier":"com.apple.CoreSimulator.SimDeviceType.Two"}]},
            {"name":"tvOS","isAvailable":true,"identifier":"com.apple.CoreSimulator.SimRuntime.tvOS-27","supportedDeviceTypes":[{"name":"TV","identifier":"com.apple.CoreSimulator.SimDeviceType.TV"}]}
        ]}"#).unwrap();
        assert_eq!(entries.len(), 1);
        assert_eq!(entries[0].models.len(), 1);
        assert_eq!(entries[0].models[0].name, "One");
        assert!(create(" -help ", "x", "y").is_err());
        assert!(shutdown(&Simulator::default(), "stale").is_err());
    }

    #[cfg(target_os = "macos")]
    #[test]
    #[ignore = "creates, boots, shuts down and deletes its own disposable simulator"]
    fn disposable_device_lifecycle() {
        use super::super::Session;
        let runtimes = catalog().unwrap();
        let runtime = &runtimes[0];
        let model = &runtime.models[0];
        let name = format!("Conduit-device-{:x}", rand::random::<u64>());
        let id = create(&name, &runtime.id, &model.id).unwrap();
        struct Cleanup(String);
        impl Drop for Cleanup {
            fn drop(&mut self) {
                let _ = simctl(&["shutdown", &self.0]);
                simctl(&["delete", &self.0]).expect("delete disposable simulator");
            }
        }
        let _cleanup = Cleanup(id.clone());
        simctl(&["boot", &id]).expect("boot disposable simulator");
        let sim = Simulator::default();
        *sim.0.lock().unwrap() = Some(Session {
            id: id.clone(),
            token: "test".into(),
            ..Session::default()
        });
        assert!(shutdown(&sim, "stale").is_err());
        shutdown(&sim, "test").unwrap();
        assert!(sim.attached("test").is_err());
        assert!(
            super::super::list()
                .unwrap()
                .iter()
                .any(|d| d.id == id && !d.booted)
        );
    }
}
