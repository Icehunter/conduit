//! Explicit captures go to the user's media folders. Never accept a path or
//! device identifier from the webview or put captured content into chat.
use super::{Simulator, blocking, check, simctl};
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::mpsc;
use std::time::{Duration, Instant};
use tauri::{Manager, State, Webview};

fn destination(root: &Path, extension: &str) -> Result<PathBuf, String> {
    let folder = root.join("Conduit");
    std::fs::create_dir_all(&folder)
        .map_err(|e| format!("Could not create {}: {e}", folder.display()))?;
    let path = folder.join(format!(
        "Simulator-{:032x}.{extension}",
        rand::random::<u128>()
    ));
    if !path.is_absolute() || path.try_exists().unwrap_or(true) {
        return Err("Cannot reserve a new simulator capture path.".into());
    }
    Ok(path)
}

fn saved(path: &Path) -> Result<String, String> {
    if path.metadata().is_ok_and(|m| m.is_file() && m.len() > 0) {
        Ok(path.display().to_string())
    } else {
        Err(format!("No capture was saved to {}.", path.display()))
    }
}

fn screenshot(id: &str, root: &Path) -> Result<String, String> {
    let path = destination(root, "png")?;
    simctl(&[
        "io",
        id,
        "screenshot",
        "--type=png",
        path.to_str().ok_or("Invalid screenshot path.")?,
    ])?;
    saved(&path)
}

#[tauri::command]
pub async fn simulator_screenshot(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
) -> Result<String, String> {
    check(&webview)?;
    let root = webview
        .path()
        .picture_dir()
        .map_err(|_| "Pictures folder unavailable.")?;
    let simulator = state.inner().clone();
    blocking(move || screenshot(&simulator.attached(&token)?, &root)).await
}

pub(super) struct Recording {
    child: Option<Child>,
    path: PathBuf,
}

fn finalize(mut child: Child, path: &Path) -> Result<String, String> {
    let deadline = Instant::now() + Duration::from_secs(20);
    loop {
        match child.try_wait() {
            Ok(Some(status)) if status.success() => return saved(path),
            Ok(Some(_)) => return Err("Simulator recording did not finish successfully.".into()),
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(25)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return Err("Simulator could not finalize the recording.".into());
            }
        }
    }
}

impl Recording {
    fn start(id: &str, path: PathBuf) -> Result<(Self, mpsc::Receiver<()>), String> {
        let mut child = Command::new("/usr/bin/xcrun")
            .args(["simctl", "io", id, "recordVideo", "--codec=h264"])
            .arg(&path)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::piped())
            .spawn()
            .map_err(|_| "Could not launch simulator recording.")?;
        let stderr = child.stderr.take().expect("recorder stderr is piped");
        let (tx, rx) = mpsc::channel();
        std::thread::spawn(move || {
            // simctl confirms its first frame on stderr. Keep draining the
            // pipe until process exit so finalization cannot stall on output.
            for line in BufReader::new(stderr).lines().map_while(Result::ok) {
                if line.contains("Recording started") {
                    let _ = tx.send(());
                }
            }
        });
        Ok((
            Self {
                child: Some(child),
                path,
            },
            rx,
        ))
    }

    // simctl finalizes the QuickTime container only on SIGINT. The child
    // remains unreaped until after the signal, keeping its PID reserved.
    fn interrupt(&mut self) -> Option<Child> {
        let mut child = self.child.take()?;
        if matches!(child.try_wait(), Ok(None))
            && !Command::new("/bin/kill")
                .arg("-INT")
                .arg(child.id().to_string())
                .status()
                .is_ok_and(|s| s.success())
        {
            let _ = child.kill();
        }
        Some(child)
    }

    fn stop(mut self) -> Result<String, String> {
        let child = self.interrupt().ok_or("Recording already stopped.")?;
        finalize(child, &self.path)
    }
}

impl Drop for Recording {
    fn drop(&mut self) {
        // Detach, switching devices and app shutdown all drop the session.
        // Signal immediately and keep disk flushing outside the session lock.
        if let Some(child) = self.interrupt() {
            let path = self.path.clone();
            std::thread::spawn(move || {
                let _ = finalize(child, &path);
            });
        }
    }
}

fn start(simulator: &Simulator, token: &str, root: &Path) -> Result<String, String> {
    let path = destination(root, "mov")?;
    let ready = simulator.with(token, |session| -> Result<_, String> {
        if session.recording.is_some() {
            return Err("Recording is already active.".into());
        }
        let (recording, ready) = Recording::start(&session.id, path.clone())?;
        session.recording = Some(recording);
        Ok(ready)
    })??;
    let started = ready.recv_timeout(Duration::from_secs(15)).is_ok();
    simulator.with(token, |session| {
        if session.recording.as_ref().is_none_or(|r| r.path != path) {
            return Err("Recording was stopped.".into());
        }
        if !started {
            session.recording = None;
            return Err("Recording did not start. Check the simulator and Movies folder.".into());
        }
        Ok(path.display().to_string())
    })?
}

#[tauri::command]
pub async fn simulator_record_start(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
) -> Result<String, String> {
    check(&webview)?;
    let root = webview
        .path()
        .video_dir()
        .map_err(|_| "Movies folder unavailable.")?;
    let simulator = state.inner().clone();
    blocking(move || start(&simulator, &token, &root)).await
}

#[tauri::command]
pub async fn simulator_record_stop(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
) -> Result<String, String> {
    check(&webview)?;
    let recording = state
        .with(&token, |s| s.recording.take())?
        .ok_or("No active recording.")?;
    blocking(move || recording.stop()).await
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn captures_are_distinct_and_never_report_empty_files_as_saved() {
        let root = tempfile::tempdir().unwrap();
        let a = destination(root.path(), "png").unwrap();
        let b = destination(root.path(), "png").unwrap();
        assert_ne!(a, b);
        assert!(a.starts_with(root.path().join("Conduit")));
        assert!(saved(&a).is_err());
        std::fs::write(&a, []).unwrap();
        assert!(saved(&a).is_err());
    }

    #[test]
    #[cfg(target_os = "macos")]
    #[ignore = "requires a booted disposable simulator"]
    fn live_media() {
        let id = std::env::var("CONDUIT_TEST_SIMULATOR").unwrap();
        let root = tempfile::tempdir().unwrap();
        let sim = Simulator::default();
        *sim.0.lock().unwrap() = Some(super::super::Session {
            token: "live".into(),
            id: id.clone(),
            ..Default::default()
        });
        assert!(start(&sim, "stale", root.path()).is_err());
        let path = start(&sim, "live", root.path()).unwrap();
        assert!(start(&sim, "live", root.path()).is_err());
        let png = screenshot(&id, root.path()).unwrap();
        assert!(std::fs::read(png).unwrap().starts_with(b"\x89PNG"));
        let recording = sim.with("live", |s| s.recording.take()).unwrap().unwrap();
        assert_eq!(recording.stop().unwrap(), path);
        assert!(
            std::fs::read(&path)
                .unwrap()
                .windows(4)
                .any(|b| b == b"moov")
        );
        let path = start(&sim, "live", root.path()).unwrap();
        std::thread::sleep(Duration::from_millis(400));
        sim.detach("live").unwrap();
        let deadline = Instant::now() + Duration::from_secs(15);
        while !std::fs::read(&path).is_ok_and(|data| data.windows(4).any(|b| b == b"moov")) {
            assert!(
                Instant::now() < deadline,
                "auto-finish did not finalize video"
            );
            std::thread::sleep(Duration::from_millis(50));
        }
    }
}
