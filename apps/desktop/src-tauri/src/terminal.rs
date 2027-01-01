//! User-started local shells. One bounded read per rendered chunk prevents
//! noisy processes from queuing unlimited output across the webview boundary.
use crate::sidecar::{Sidecar, get_server_port};
use portable_pty::{Child, CommandBuilder, MasterPty, PtySize, native_pty_system};
use std::{
    collections::HashMap,
    io::{Read, Write},
    path::{Path, PathBuf},
    sync::{Arc, Mutex},
    time::Duration,
};
use tauri::{State, Webview, ipc::Response};

struct Session {
    child: Box<dyn Child + Send + Sync>,
    master: Box<dyn MasterPty + Send>,
    reader: Arc<Mutex<Box<dyn Read + Send>>>,
    writer: Arc<Mutex<Box<dyn Write + Send>>>,
}

impl Drop for Session {
    fn drop(&mut self) {
        if !matches!(self.child.try_wait(), Ok(Some(_))) {
            let _ = self.child.kill();
            let _ = self.child.wait();
        }
    }
}

#[derive(Default, Clone)]
pub struct Terminals(Arc<Mutex<HashMap<String, Session>>>);

impl Terminals {
    pub fn stop(&self) {
        if let Ok(mut sessions) = self.0.lock() {
            sessions.clear();
        }
    }

    fn with<T>(&self, id: &str, f: impl FnOnce(&Session) -> T) -> Result<T, String> {
        let sessions = self.0.lock().map_err(message)?;
        sessions.get(id).map(f).ok_or_else(|| "Shell closed".into())
    }
}

fn message(e: impl std::fmt::Display) -> String {
    e.to_string()
}

fn main_only(webview: &Webview) -> Result<(), String> {
    if webview.label() != "main" {
        return Err("Only the main app can use a terminal".into());
    }
    Ok(())
}

fn size(cols: u16, rows: u16) -> PtySize {
    PtySize {
        cols: cols.clamp(2, 1000),
        rows: rows.clamp(1, 500),
        ..PtySize::default()
    }
}

fn open(cwd: &Path, mut command: CommandBuilder, dimensions: PtySize) -> Result<Session, String> {
    let pair = native_pty_system().openpty(dimensions).map_err(message)?;
    command.cwd(cwd);
    command.env("TERM", "xterm-256color");
    command.env_remove("CONDUIT_SIDECAR_TOKEN");
    let reader = pair.master.try_clone_reader().map_err(message)?;
    let writer = pair.master.take_writer().map_err(message)?;
    let child = pair.slave.spawn_command(command).map_err(message)?;
    Ok(Session {
        child,
        master: pair.master,
        reader: Arc::new(Mutex::new(reader)),
        writer: Arc::new(Mutex::new(writer)),
    })
}

fn verify_project(port: u16, token: &str, cwd: &str) -> Result<(), String> {
    #[derive(serde::Deserialize)]
    struct Diagnostics {
        trusted: bool,
    }
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .proxy(None)
        .max_redirects(0)
        .timeout_global(Some(Duration::from_secs(8)))
        .build()
        .into();
    let mut response = agent
        .get(format!("http://127.0.0.1:{port}/api/diagnostics"))
        .query("cwd", cwd)
        .header("Authorization", format!("Bearer {token}"))
        .call()
        .map_err(message)?;
    if !response.status().is_success()
        || !response
            .body_mut()
            .read_json::<Diagnostics>()
            .map_err(message)?
            .trusted
    {
        return Err(
            "Trust this project in Settings → Runtime → Status before starting a shell.".into(),
        );
    }
    Ok(())
}

fn project_dir(path: &Path) -> Result<PathBuf, String> {
    if !path.is_absolute() || !path.is_dir() {
        return Err("Choose a local project folder first.".into());
    }
    // Resolve symlinks before the trust check, using the same Windows path
    // form as the Tauri folder picker for both diagnostics and the shell.
    dunce::canonicalize(path).map_err(message)
}

#[tauri::command]
pub async fn terminal_start(
    webview: Webview,
    sidecar: State<'_, Sidecar>,
    terminals: State<'_, Terminals>,
    cwd: String,
    cols: u16,
    rows: u16,
) -> Result<String, String> {
    main_only(&webview)?;
    let server = get_server_port(sidecar).await?;
    let state = terminals.inner().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let dir = project_dir(Path::new(&cwd))?;
        verify_project(
            server.port,
            &server.token,
            dir.to_str().ok_or("Invalid folder path")?,
        )?;
        let mut sessions = state.0.lock().map_err(message)?;
        if sessions.len() >= 4 {
            return Err("Close an existing terminal before starting another.".into());
        }
        let id = format!("{:032x}", rand::random::<u128>());
        sessions.insert(
            id.clone(),
            open(&dir, CommandBuilder::new_default_prog(), size(cols, rows))?,
        );
        Ok(id)
    })
    .await
    .map_err(message)?
}

#[tauri::command]
pub async fn terminal_read(
    webview: Webview,
    terminals: State<'_, Terminals>,
    id: String,
) -> Result<Response, String> {
    main_only(&webview)?;
    let reader = terminals.with(&id, |session| session.reader.clone())?;
    tauri::async_runtime::spawn_blocking(move || {
        let mut buf = vec![0; 16384];
        let n = reader
            .try_lock()
            .map_err(message)?
            .read(&mut buf)
            .map_err(message)?;
        buf.truncate(n);
        Ok(Response::new(buf))
    })
    .await
    .map_err(message)?
}

#[tauri::command]
pub async fn terminal_input(
    webview: Webview,
    terminals: State<'_, Terminals>,
    id: String,
    data: String,
) -> Result<(), String> {
    main_only(&webview)?;
    if data.len() > 1024 * 1024 {
        return Err("Terminal paste too large".into());
    }
    let writer = terminals.with(&id, |session| session.writer.clone())?;
    tauri::async_runtime::spawn_blocking(move || {
        writer
            .try_lock()
            .map_err(message)?
            .write_all(data.as_bytes())
            .map_err(message)
    })
    .await
    .map_err(message)?
}

#[tauri::command]
pub async fn terminal_resize(
    webview: Webview,
    terminals: State<'_, Terminals>,
    id: String,
    cols: u16,
    rows: u16,
) -> Result<(), String> {
    main_only(&webview)?;
    terminals.with(&id, |session| {
        session.master.resize(size(cols, rows)).map_err(message)
    })?
}

#[tauri::command]
pub async fn terminal_stop(
    webview: Webview,
    terminals: State<'_, Terminals>,
    id: String,
) -> Result<(), String> {
    main_only(&webview)?;
    let session = terminals.0.lock().map_err(message)?.remove(&id);
    tauri::async_runtime::spawn_blocking(move || drop(session))
        .await
        .map_err(message)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn project_trust_is_read_from_loopback() {
        for trusted in [true, false] {
            let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
            let port = listener.local_addr().unwrap().port();
            let server = std::thread::spawn(move || {
                use std::io::{BufRead, BufReader};
                let (mut stream, _) = listener.accept().unwrap();
                let headers = BufReader::new(&stream)
                    .lines()
                    .map(Result::unwrap)
                    .take_while(|s| !s.is_empty())
                    .collect::<Vec<_>>()
                    .join("\n")
                    .to_lowercase();
                assert!(headers.contains("get /api/diagnostics?cwd="));
                assert!(headers.contains("authorization: bearer fixture"));
                let body = format!(r#"{{"trusted":{trusted}}}"#);
                write!(
                    stream,
                    "HTTP/1.1 200 OK\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                    body.len(),
                    body
                )
                .unwrap();
            });
            assert_eq!(
                verify_project(port, "fixture", "/project folder").is_ok(),
                trusted
            );
            server.join().unwrap();
        }
    }

    #[test]
    fn terminal_uses_the_resolved_project_directory() {
        let tmp = tempfile::tempdir().unwrap();
        let folder = tmp.path().join("project folder");
        std::fs::create_dir(&folder).unwrap();
        let marker = folder.join("marker.txt");
        std::fs::write(&marker, b"fixture").unwrap();
        assert!(project_dir(Path::new(".")).is_err());
        assert!(project_dir(&marker).is_err());
        let dir = project_dir(&folder).unwrap();
        let resolved = folder.canonicalize().unwrap();
        assert_eq!(dir, dunce::simplified(&resolved));
        #[cfg(windows)]
        {
            // Windows ConPTY must be able to start in the approved folder.
            let mut cmd = CommandBuilder::new("cmd.exe");
            cmd.args(["/D", "/C", "dir", "/B", "marker.txt"]);
            let mut session = open(&dir, cmd, size(80, 24)).unwrap();
            // portable-pty enables PSEUDOCONSOLE_INHERIT_CURSOR. Supply the
            // cursor report normally returned by xterm and drain output while
            // waiting, or ConPTY may wait for its terminal indefinitely.
            let reader = session.reader.clone();
            let writer = session.writer.clone();
            let drain = std::thread::spawn(move || {
                let mut output = Vec::new();
                let mut buf = [0; 4096];
                let mut reader = reader.lock().unwrap();
                while let Ok(n @ 1..) = reader.read(&mut buf) {
                    output.extend_from_slice(&buf[..n]);
                    if output.windows(4).any(|s| s == b"\x1b[6n") {
                        writer.lock().unwrap().write_all(b"\x1b[1;1R").unwrap();
                        output.clear();
                    }
                }
                output
            });
            let status = session.child.wait().unwrap();
            drop(session);
            let output = drain.join().unwrap();
            assert!(status.success(), "{}", String::from_utf8_lossy(&output));
        }
    }

    #[cfg(unix)]
    #[test]
    fn terminal_resizes_and_accepts_input() {
        let session = open(Path::new("/"), CommandBuilder::new("/bin/sh"), size(80, 24)).unwrap();
        session.master.resize(size(100, 37)).unwrap();
        assert_eq!(session.master.get_size().unwrap().rows, 37);
        let mut reader = session.reader.lock().unwrap();
        session
            .writer
            .lock()
            .unwrap()
            .write_all(b"printf 'tty-%s\\n' ready; exit\n")
            .unwrap();
        let mut out = String::new();
        reader.read_to_string(&mut out).unwrap();
        assert!(out.contains("tty-ready"), "{out:?}");
    }
}
