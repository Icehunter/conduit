//! Launch the bundled CLI and keep its stdin open for the life of the window.
use rand::RngCore;
use serde::{Deserialize, Serialize};
use std::{
    path::PathBuf,
    process::{Child, Command, Stdio},
    sync::{Arc, Mutex},
    time::{Duration, Instant},
};

#[derive(Serialize, Deserialize, Clone)]
pub struct ServerInfo {
    pub(crate) port: u16,
    pub(crate) token: String,
}

#[derive(Default, Clone)]
pub struct Sidecar(Arc<Mutex<Option<(Child, ServerInfo)>>>);

fn resolve_binary() -> Result<PathBuf, String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let name = format!("conduit{}", std::env::consts::EXE_SUFFIX);
    let bundled = exe.with_file_name(&name);
    #[cfg(debug_assertions)]
    {
        if let Some(path) = std::env::var_os("CONDUIT_BIN") {
            return Ok(path.into());
        }
    }
    if bundled.is_file() {
        return Ok(bundled);
    }
    Err(format!("Missing bundled sidecar at {}", bundled.display()))
}

fn nonce() -> String {
    let mut bytes = [0u8; 24];
    rand::rngs::OsRng.fill_bytes(&mut bytes);
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}

impl Sidecar {
    fn start(&self) -> Result<ServerInfo, String> {
        let mut guard = self.0.lock().map_err(|e| e.to_string())?;
        if let Some((child, info)) = guard.as_mut()
            && child.try_wait().map_err(|e| e.to_string())?.is_none()
        {
            return Ok(info.clone());
        }
        *guard = None;
        let file = std::env::temp_dir().join(format!("conduit-{}.json", nonce()));
        let token = nonce();
        let mut command = Command::new(resolve_binary()?);
        // Finder's minimal PATH excludes common language servers and MCP tools.
        #[cfg(target_os = "macos")]
        {
            let mut paths: Vec<std::path::PathBuf> = std::env::var_os("PATH")
                .map(|path| std::env::split_paths(&path).collect())
                .unwrap_or_default();
            paths.extend([
                std::path::PathBuf::from("/opt/homebrew/bin"),
                "/usr/local/bin".into(),
                "/usr/local/go/bin".into(),
            ]);
            if let Some(home) = std::env::home_dir() {
                paths.extend([home.join("go/bin"), home.join(".local/bin")]);
            }
            if let Ok(path) = std::env::join_paths(paths) {
                command.env("PATH", path);
            }
        }
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            command.creation_flags(0x08000000);
        }
        // Finder starts apps in /. Use the home directory until the user picks a project.
        if matches!(std::env::current_dir(), Ok(dir) if dir.parent().is_none())
            && let Some(home) = std::env::home_dir()
        {
            command.current_dir(home);
        }
        let mut child = command
            .args(["--serve", "--parent-stdin", "--port-file"])
            .arg(&file)
            .env("CONDUIT_SIDECAR_TOKEN", &token)
            .stdin(Stdio::piped())
            .stdout(Stdio::null())
            .spawn()
            .map_err(|e| format!("Start Conduit: {e}"))?;
        let deadline = Instant::now() + Duration::from_secs(15);
        let result = loop {
            match child.try_wait() {
                Ok(Some(status)) => break Err(format!("Conduit exited during startup ({status})")),
                Err(e) => break Err(e.to_string()),
                Ok(None) => {}
            }
            if let Ok(raw) = std::fs::read(&file) {
                match serde_json::from_slice::<ServerInfo>(&raw) {
                    Ok(info) if info.port != 0 && info.token == token => break Ok(info),
                    _ => break Err("Invalid Conduit startup response".into()),
                }
            }
            if Instant::now() >= deadline {
                break Err("Conduit startup exceeded 15 seconds".into());
            }
            std::thread::sleep(Duration::from_millis(30));
        };
        let _ = std::fs::remove_file(file);
        match result {
            Ok(info) => {
                *guard = Some((child, info.clone()));
                Ok(info)
            }
            Err(e) => {
                let _ = child.kill();
                let _ = child.wait();
                Err(e)
            }
        }
    }
    pub fn stop(&self) {
        if let Ok(mut guard) = self.0.lock()
            && let Some((mut child, _)) = guard.take()
        {
            drop(child.stdin.take());
            std::thread::spawn(move || {
                let _ = child.wait();
            });
        }
    }
}

#[tauri::command]
pub async fn get_server_port(sidecar: tauri::State<'_, Sidecar>) -> Result<ServerInfo, String> {
    let handle = sidecar.inner().clone();
    tauri::async_runtime::spawn_blocking(move || handle.start())
        .await
        .map_err(|e| e.to_string())?
}
