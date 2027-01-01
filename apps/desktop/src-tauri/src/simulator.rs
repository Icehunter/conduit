//! User-initiated local CoreSimulator streaming and input.
//! Screenshots use a private temporary folder and binary IPC, never the project or chat.
pub mod devices;
pub mod media;
use serde::Serialize;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};
use tauri::{State, Webview, ipc::Response};

#[derive(Default, Clone)]
pub struct Simulator(Arc<Mutex<Option<Session>>>);

#[derive(Default)]
struct Session {
    token: String,
    id: String,
    dimensions: serde_json::Value,
    video: Option<Video>,
    companion: Option<Companion>,
    recording: Option<media::Recording>,
    fallback: bool,
}

const STREAM_START: Duration = Duration::from_secs(15);
const STREAM_IDLE: Duration = Duration::from_secs(1);
const MAX_JPEG: usize = 24 * 1024 * 1024;

// idb emits concatenated JPEGs, with no lengths or multipart headers. Limit
// each frame even if the companion stalls or never emits an end marker.
fn read_frame(reader: &mut impl std::io::BufRead) -> Option<Vec<u8>> {
    use std::io::{BufRead, Read};
    let mut frame = Vec::new();
    while frame.len() < MAX_JPEG {
        let limit = (MAX_JPEG - frame.len()) as u64;
        if reader.take(limit).read_until(0xd9, &mut frame).ok()? == 0 {
            return None;
        }
        if frame.ends_with(&[0xff, 0xd9]) {
            return frame.starts_with(&[0xff, 0xd8]).then_some(frame);
        }
    }
    None
}

struct Video {
    child: std::process::Child,
    latest: Arc<Mutex<(Instant, Vec<u8>)>>,
    requested: Instant,
    delivered: Option<Instant>,
}

impl Drop for Video {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

impl Video {
    fn start(simulator: &Simulator, id: &str, companion: &Companion) -> Option<Self> {
        use std::process::Stdio;
        let child = companion
            .command()
            .args([
                "video-stream",
                "--format",
                "mjpeg",
                "--fps",
                "30",
                "--compression-quality",
                "0.7",
                "--scale-factor",
                "0.5",
                "--udid",
                id,
            ])
            .stdin(Stdio::null())
            .stderr(Stdio::null())
            .stdout(Stdio::piped())
            .spawn()
            .ok()?;
        let latest = Arc::new(Mutex::new((Instant::now(), Vec::new())));
        let mut video = Self {
            child,
            latest: latest.clone(),
            requested: Instant::now(),
            delivered: None,
        };
        let mut reader = std::io::BufReader::new(video.child.stdout.take()?);
        // Never queue old frames behind a slow or backgrounded webview.
        std::thread::spawn(move || {
            while let Some(frame) = read_frame(&mut reader) {
                let Ok(mut slot) = latest.lock() else { break };
                *slot = (Instant::now(), frame);
            }
        });
        // Hidden tabs stop polling. Reap even a stalled stream without needing
        // the JS context to deliver a final message.
        let owner = Arc::downgrade(&simulator.0);
        let pid = video.child.id();
        std::thread::spawn(move || {
            loop {
                std::thread::sleep(Duration::from_millis(250));
                let Some(owner) = owner.upgrade() else { break };
                let Ok(mut guard) = owner.lock() else { break };
                let Some(session) = guard.as_mut() else { break };
                let Some(stream) = &mut session.video else {
                    break;
                };
                if stream.child.id() != pid {
                    break;
                }
                if stream.requested.elapsed() >= STREAM_IDLE {
                    session.video = None;
                    break;
                }
                if !matches!(stream.child.try_wait(), Ok(None))
                    || stream.latest.lock().is_ok_and(|slot| {
                        slot.0.elapsed()
                            > if slot.1.is_empty() {
                                STREAM_START
                            } else {
                                Duration::from_secs(5)
                            }
                    })
                {
                    session.video = None;
                    session.fallback = true;
                    break;
                }
            }
        });
        Some(video)
    }
}

#[derive(Serialize)]
pub struct Device {
    id: String,
    name: String,
    runtime: String,
    booted: bool,
}

fn check(webview: &Webview) -> Result<(), String> {
    if webview.label() != "main" {
        return Err("Simulator controls are only available in Conduit.".into());
    }
    if !cfg!(target_os = "macos") {
        return Err("The iOS simulator requires macOS and Xcode.".into());
    }
    Ok(())
}

fn simctl(args: &[&str]) -> Result<Vec<u8>, String> {
    let mut cmd = std::process::Command::new("/usr/bin/xcrun");
    cmd.arg("simctl").args(args);
    run(
        cmd,
        match args[0] {
            "list" => "Open Xcode and install an iOS simulator runtime.",
            "boot" => "Could not boot the selected simulator. Check its state in Xcode.",
            _ => "Unable to capture the simulator. Check that it is booted.",
        },
    )
}

fn run(mut cmd: std::process::Command, failure: &str) -> Result<Vec<u8>, String> {
    use std::io::Read;
    use std::process::Stdio;
    let mut child = cmd
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|_| failure)?;
    let output = child.stdout.take().ok_or("Missing simulator output.")?;
    let reader = std::thread::spawn(move || {
        let mut bytes = Vec::new();
        output.take(24 * 1024 * 1024).read_to_end(&mut bytes)?;
        Ok::<_, std::io::Error>(bytes)
    });
    let deadline = Instant::now() + Duration::from_secs(15);
    loop {
        match child.try_wait() {
            Ok(Some(status)) if status.success() => break,
            Ok(Some(_)) => return Err(failure.into()),
            Ok(None) if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(25)),
            _ => {
                let _ = child.kill();
                let _ = child.wait();
                return Err("Simulator did not respond within 15 seconds.".into());
            }
        }
    }
    reader
        .join()
        .ok()
        .and_then(Result::ok)
        .ok_or_else(|| "Could not read simulator output.".into())
}

fn devices(bytes: &[u8]) -> Result<Vec<Device>, String> {
    let json: serde_json::Value =
        serde_json::from_slice(bytes).map_err(|_| "Invalid simulator list.")?;
    let mut result = Vec::new();
    for (key, entries) in json["devices"]
        .as_object()
        .ok_or("Missing simulator list.")?
    {
        let Some(version) = key.strip_prefix("com.apple.CoreSimulator.SimRuntime.iOS-") else {
            continue;
        };
        let version = version
            .split('-')
            .take_while(|part| part.parse::<u16>().is_ok())
            .collect::<Vec<_>>()
            .join(".");
        for item in entries.as_array().into_iter().flatten() {
            if item["isAvailable"] != true {
                continue;
            }
            let (Some(id), Some(name), Some(state)) = (
                item["udid"].as_str(),
                item["name"].as_str(),
                item["state"].as_str(),
            ) else {
                continue;
            };
            if !matches!(state, "Booted" | "Shutdown") {
                continue;
            }
            result.push(Device {
                id: id.into(),
                name: name.into(),
                runtime: format!("iOS {version}"),
                booted: state == "Booted",
            });
        }
    }
    result.sort_by_key(|d| !d.booted);
    Ok(result)
}

fn list() -> Result<Vec<Device>, String> {
    devices(&simctl(&["list", "devices", "available", "--json"])?)
}

async fn blocking<T: Send + 'static>(
    work: impl FnOnce() -> Result<T, String> + Send + 'static,
) -> Result<T, String> {
    tauri::async_runtime::spawn_blocking(work)
        .await
        .map_err(|_| "Simulator operation failed.")?
}

#[tauri::command]
pub async fn simulator_list(webview: Webview) -> Result<Vec<Device>, String> {
    check(&webview)?;
    blocking(list).await
}

const ORIENTATIONS: [&str; 4] = [
    "PORTRAIT",
    "LANDSCAPE_LEFT",
    "PORTRAIT_UPSIDE_DOWN",
    "LANDSCAPE_RIGHT",
];

// Older idb releases can preview a device without exposing rotation.
fn current_turn(id: &str, companion: &Companion) -> Option<usize> {
    let mut cmd = companion.command();
    cmd.args(["rotation", "--udid", id, "--json"]);
    let response: serde_json::Value =
        serde_json::from_slice(&run(cmd, "Rotation unavailable").ok()?).ok()?;
    let orientation = response["orientation"].as_str()?;
    ORIENTATIONS.iter().position(|&name| name == orientation)
}

#[tauri::command]
pub async fn simulator_attach(
    webview: Webview,
    state: State<'_, Simulator>,
    id: String,
    boot: bool,
) -> Result<(String, usize), String> {
    check(&webview)?;
    let (id, turn, companion) = blocking(move || {
        let found = list()?
            .into_iter()
            .find(|device| device.id == id)
            .ok_or("Refresh the list and choose an available iOS simulator.")?;
        if !found.booted {
            if !boot {
                return Err("Simulator has shut down. Refresh and choose Boot and attach.".into());
            }
            simctl(&["boot", &found.id])?;
        }
        let companion = Companion::start(&found.id);
        let turn = if found.booted {
            companion
                .as_ref()
                .and_then(|c| current_turn(&found.id, c))
                .unwrap_or_default()
        } else {
            0
        };
        Ok((found.id, turn, companion))
    })
    .await?;
    let token = format!("{:032x}", rand::random::<u128>());
    *state.0.lock().map_err(|_| "Simulator unavailable.")? = Some(Session {
        token: token.clone(),
        companion,
        id,
        ..Session::default()
    });
    Ok((token, turn))
}

impl Simulator {
    pub fn stop(&self) {
        if let Ok(mut state) = self.0.lock() {
            *state = None;
        }
    }

    fn with<T>(&self, token: &str, f: impl FnOnce(&mut Session) -> T) -> Result<T, String> {
        self.0
            .lock()
            .map_err(|_| "Simulator unavailable.")?
            .as_mut()
            .filter(|s| s.token == token)
            .map(f)
            .ok_or_else(|| "Simulator detached.".into())
    }

    fn command(&self, token: &str) -> Result<std::process::Command, String> {
        self.with(token, |s| s.companion.as_ref().map(Companion::command))?
            .ok_or_else(|| "Check the idb installation and reattach the simulator.".into())
    }

    fn attached(&self, token: &str) -> Result<String, String> {
        self.with(token, |s| s.id.clone())
    }

    fn detach(&self, token: &str) -> Result<(), String> {
        let mut state = self.0.lock().map_err(|_| "Simulator unavailable.")?;
        if state.as_ref().is_some_and(|s| s.token == token) {
            *state = None;
        }
        Ok(())
    }

    fn frame(&self, token: &str) -> Result<Vec<u8>, String> {
        let (id, frame) = self.with(token, |session| {
            if session.video.is_none() && !session.fallback {
                session.video = session
                    .companion
                    .as_ref()
                    .and_then(|c| Video::start(self, &session.id, c));
                session.fallback = session.video.is_none();
            }
            let frame = session.video.as_mut().and_then(|video| {
                video.requested = Instant::now();
                let slot = video.latest.lock().ok()?;
                // While idb connects, keep polling without blocking on simctl.
                // Empty responses retain the current image and avoid decoding duplicates.
                if slot.1.is_empty() || video.delivered == Some(slot.0) {
                    return Some(Vec::new());
                }
                video.delivered = Some(slot.0);
                Some(slot.1.clone())
            });
            (session.id.clone(), frame)
        })?;
        // One-shot capture if streaming is unsupported or failed.
        frame.map(Ok).unwrap_or_else(|| capture(&id, simctl))
    }
}

// Some Xcode releases treat "-" as a literal filename even though help
// documents stdout. Use an absolute path and remove the frame on every exit.
fn capture(
    id: &str,
    run: impl FnOnce(&[&str]) -> Result<Vec<u8>, String>,
) -> Result<Vec<u8>, String> {
    use std::io::Read;
    let mut builder = tempfile::Builder::new();
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        builder.permissions(std::fs::Permissions::from_mode(0o700));
    }
    let dir = builder
        .prefix("conduit-sim-")
        .tempdir()
        .map_err(|_| "Could not create simulator preview folder.")?;
    let path = dir.path().join("frame.jpg");
    run(&[
        "io",
        id,
        "screenshot",
        "--type=jpeg",
        path.to_str().ok_or("Invalid preview path.")?,
    ])?;
    let mut bytes = Vec::new();
    std::fs::File::open(path)
        .and_then(|f| f.take(24 * 1024 * 1024).read_to_end(&mut bytes))
        .map_err(|_| "Could not read simulator preview.")?;
    if !bytes.starts_with(&[0xff, 0xd8]) || !bytes.ends_with(&[0xff, 0xd9]) {
        return Err("Simulator display is not ready.".into());
    }
    Ok(bytes)
}

#[tauri::command]
pub async fn simulator_frame(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
) -> Result<Response, String> {
    check(&webview)?;
    let simulator = state.inner().clone();
    let key = token.clone();
    let frame = blocking(move || simulator.frame(&key)).await?;
    state.attached(&token)?;
    Ok(Response::new(frame))
}

#[tauri::command]
pub fn simulator_detach(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
) -> Result<(), String> {
    check(&webview)?;
    state.detach(&token)
}

// The global idb companion can survive a reboot with an invalid HID connection.
// Keep video, metadata and gestures on one private connection for this attachment.
struct Companion {
    dir: &'static str,
    socket_dir: tempfile::TempDir,
    child: std::process::Child,
}

impl Companion {
    fn start(id: &str) -> Option<Self> {
        use std::process::{Command, Stdio};
        let dir = idb_dir()?;
        // Keep paths under macOS's 104-byte Unix socket limit.
        let socket_dir = tempfile::Builder::new()
            .prefix("conduit-")
            .tempdir_in("/tmp")
            .ok()?;
        let socket = socket_dir.path().join("idb.sock");
        let child = Command::new(format!("{dir}/idb_companion"))
            .args([
                "--udid",
                id,
                "--only",
                "simulator",
                "--terminate-offline",
                "1",
                "--grpc-domain-sock",
            ])
            .arg(&socket)
            .current_dir("/")
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .ok()?;
        let mut companion = Self {
            dir,
            socket_dir,
            child,
        };
        let deadline = Instant::now() + Duration::from_secs(5);
        while !socket.exists() {
            if companion.child.try_wait().ok()?.is_some() || Instant::now() >= deadline {
                return None;
            }
            std::thread::sleep(Duration::from_millis(25));
        }
        Some(companion)
    }

    fn command(&self) -> std::process::Command {
        let mut cmd = std::process::Command::new(format!("{}/idb", self.dir));
        cmd.arg("--companion")
            .arg(self.socket_dir.path().join("idb.sock"))
            .current_dir("/")
            .env("PYTHONNOUSERSITE", "1")
            .env_remove("PYTHONPATH");
        cmd
    }
}

impl Drop for Companion {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

fn idb_dir() -> Option<&'static str> {
    ["/opt/homebrew/bin", "/usr/local/bin"]
        .into_iter()
        .find(|dir| {
            ["idb", "idb_companion"]
                .iter()
                .all(|file| std::path::Path::new(dir).join(file).is_file())
        })
}

#[tauri::command]
pub fn simulator_input_available(
    webview: Webview,
    state: State<Simulator>,
    token: String,
) -> Result<bool, String> {
    check(&webview)?;
    state.with(&token, |s| s.companion.is_some())
}

#[derive(serde::Deserialize)]
#[serde(
    tag = "kind",
    rename_all = "lowercase",
    rename_all_fields = "camelCase"
)]
pub enum Input {
    Tap {
        x: f64,
        y: f64,
        aspect: f64,
    },
    Swipe {
        x: f64,
        y: f64,
        end_x: f64,
        end_y: f64,
        aspect: f64,
    },
    Text {
        text: String,
    },
    Home,
}

fn point(
    x: f64,
    y: f64,
    aspect: f64,
    dimensions: &serde_json::Value,
) -> Result<[String; 2], String> {
    let size = |key: &str| {
        dimensions[key]
            .as_u64()
            .filter(|n| (1..=16384).contains(n))
            .ok_or("Missing simulator screen dimensions.")
    };
    let (mut w, mut h) = (size("width_points")?, size("height_points")?);
    if (aspect > 1.) != (w > h) {
        std::mem::swap(&mut w, &mut h);
    }
    if !aspect.is_finite()
        || (w as f64 / h as f64 - aspect).abs() > 0.02
        || !(0.0..=1.0).contains(&x)
        || !(0.0..=1.0).contains(&y)
    {
        return Err("Tap inside the current simulator display.".into());
    }
    let coord = |fraction: f64, extent: u64| {
        ((fraction * extent as f64).floor() as u64)
            .min(extent - 1)
            .to_string()
    };
    Ok([coord(x, w), coord(y, h)])
}

fn input_args(input: Input, dimensions: &serde_json::Value) -> Result<Vec<String>, String> {
    Ok(match input {
        Input::Home => vec!["button".into(), "HOME".into()],
        Input::Text { text } => {
            if !(1..=128).contains(&text.len()) || !text.bytes().all(|b| (32..=126).contains(&b)) {
                return Err("Enter 1–128 printable ASCII characters.".into());
            }
            vec!["text".into(), "--".into(), text]
        }
        Input::Tap { x, y, aspect } => {
            let [x, y] = point(x, y, aspect, dimensions)?;
            vec!["tap".into(), x, y]
        }
        Input::Swipe {
            x,
            y,
            end_x,
            end_y,
            aspect,
        } => {
            let [x, y] = point(x, y, aspect, dimensions)?;
            let [ex, ey] = point(end_x, end_y, aspect, dimensions)?;
            vec![
                "swipe".into(),
                x,
                y,
                ex,
                ey,
                "--duration".into(),
                "0.32".into(),
            ]
        }
    })
}

#[tauri::command]
pub async fn simulator_input(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
    input: Input,
) -> Result<(), String> {
    check(&webview)?;
    let id = state.attached(&token)?;
    let mut dimensions = state.with(&token, |s| s.dimensions.clone())?;
    if dimensions.is_null() && matches!(input, Input::Tap { .. } | Input::Swipe { .. }) {
        let mut describe = state.command(&token)?;
        describe.args(["describe", "--json", "--udid", &id]);
        let bytes =
            blocking(move || run(describe, "Could not read the attached simulator size.")).await?;
        let mut data: serde_json::Value =
            serde_json::from_slice(&bytes).map_err(|_| "Invalid idb response.")?;
        dimensions = data["screen_dimensions"].take();
        state.with(&token, |s| s.dimensions = dimensions.clone())?;
    }
    let args = input_args(input, &dimensions)?;
    let mut send = state.command(&token)?;
    send.args(["ui", &args[0], "--udid", &id]).args(&args[1..]);
    state.attached(&token)?;
    blocking(move || {
        run(
            send,
            "Simulator input failed. Check idb and the attached device.",
        )
    })
    .await?;
    Ok(())
}

#[tauri::command]
pub async fn simulator_rotate(
    webview: Webview,
    state: State<'_, Simulator>,
    token: String,
    turn: u8,
) -> Result<(), String> {
    check(&webview)?;
    let orientation = *ORIENTATIONS
        .get(turn as usize)
        .ok_or("Invalid simulator orientation.")?;
    let sim = state.inner().clone();
    blocking(move || {
        let mut cmd = sim.command(&token)?;
        let id = sim.attached(&token)?;
        cmd.args(["rotation", "--udid", &id, orientation]);
        run(
            cmd,
            "Could not rotate the simulator. Check that idb supports rotation.",
        )?;
        sim.with(&token, |s| s.dimensions = serde_json::Value::Null)
    })
    .await
}
#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn frames_are_separate_and_truncation_is_rejected() {
        let jpeg = [0xff, 0xd8, 0xd9, 0x02, 0xff, 0xd9];
        let bytes = [jpeg.as_slice(), &jpeg, &jpeg[..4]].concat();
        let mut input = std::io::BufReader::with_capacity(1, bytes.as_slice());
        assert_eq!(read_frame(&mut input).unwrap(), jpeg);
        assert_eq!(read_frame(&mut input).unwrap(), jpeg);
        assert!(read_frame(&mut input).is_none());
        assert!(read_frame(&mut &[0xff, 0xd9][..]).is_none());
    }

    #[test]
    #[cfg(target_os = "macos")]
    #[ignore = "requires an explicitly selected booted disposable simulator and idb"]
    fn live_stream_stops_and_restarts() {
        let id = std::env::var("CONDUIT_TEST_SIMULATOR").unwrap();
        assert!(
            list()
                .unwrap()
                .iter()
                .any(|device| device.id == id && device.booted)
        );
        let sim = Simulator::default();
        *sim.0.lock().unwrap() = Some(Session {
            token: "live".into(),
            companion: Companion::start(&id),
            id: id.clone(),
            ..Session::default()
        });
        for _ in 0..2 {
            let warmup = Instant::now();
            while sim.frame("live").unwrap().is_empty() {
                assert!(warmup.elapsed() < STREAM_START, "no initial frame");
                std::thread::sleep(Duration::from_millis(30));
            }
            println!("First frame after {:?}", warmup.elapsed());
            let mut describe = sim.command("live").unwrap();
            describe.args(["describe", "--json", "--udid", &id]);
            let response: serde_json::Value =
                serde_json::from_slice(&run(describe, "describe failed").unwrap()).unwrap();
            assert!(
                response["screen_dimensions"]["width_points"]
                    .as_u64()
                    .is_some()
            );
            // A stale companion may still report dimensions but reject HID events.
            sim.frame("live").unwrap();
            let mut home = sim.command("live").unwrap();
            home.args(["ui", "button", "--udid", &id, "HOME"]);
            run(home, "Home during streaming failed").unwrap();
            let mut received = 0;
            let started = Instant::now();
            while started.elapsed() < Duration::from_secs(3) {
                let frame = sim.frame("live").unwrap();
                assert!(
                    sim.with("live", |s| s.video.is_some()).unwrap(),
                    "unexpected screenshot fallback"
                );
                if !frame.is_empty() {
                    assert!(frame.starts_with(&[0xff, 0xd8]) && frame.ends_with(&[0xff, 0xd9]));
                    received += 1;
                }
                std::thread::sleep(Duration::from_millis(30));
            }
            println!("{received} distinct stream updates in three seconds");
            assert!(received > 10);
            std::thread::sleep(STREAM_IDLE + Duration::from_millis(500));
            assert!(sim.with("live", |s| s.video.is_none()).unwrap());
        }
        sim.frame("live").unwrap();
        let socket = sim
            .with("live", |s| {
                s.companion
                    .as_ref()
                    .unwrap()
                    .socket_dir
                    .path()
                    .join("idb.sock")
            })
            .unwrap();
        assert!(socket.exists());
        sim.stop();
        assert!(!socket.exists());
        assert!(sim.frame("live").is_err());
    }

    #[test]
    fn gestures_use_points_and_reject_invalid_frames() {
        let d = serde_json::json!({"width_points":393,"height_points":852});
        assert_eq!(point(0.5, 1., 393. / 852., &d).unwrap(), ["196", "851"]);
        assert_eq!(point(1., 0., 852. / 393., &d).unwrap(), ["851", "0"]);
        assert!(point(-0.2, 1., 393. / 852., &d).is_err());
        assert!(point(0., 0., 1., &d).is_err());
        assert!(
            input_args(
                Input::Text {
                    text: "a\nb".into()
                },
                &d
            )
            .is_err()
        );
        assert_eq!(
            input_args(
                Input::Text {
                    text: "--help".into()
                },
                &d
            )
            .unwrap(),
            ["text", "--", "--help"]
        );
    }

    #[test]
    fn capture_cleans_up_after_success_and_invalid_frames() {
        for valid in [true, false] {
            let mut path = std::path::PathBuf::new();
            let result = capture("fixture", |args| {
                path = args[4].into();
                assert!(path.is_absolute());
                let data: &[u8] = if valid { &[255, 216, 255, 217] } else { &[] };
                std::fs::write(&path, data).unwrap();
                Ok(vec![])
            });
            assert_eq!(result.is_ok(), valid);
            assert!(!path.parent().unwrap().exists());
        }
    }

    #[test]
    fn only_available_ios_devices_ready_for_attach() {
        let raw = br#"{"devices":{
          "com.apple.CoreSimulator.SimRuntime.iOS-27-2-iPhone19-4":[
            {"name":"A","udid":"one","isAvailable":true,"state":"Shutdown"},
            {"name":"B","udid":"two","isAvailable":true,"state":"Booted"},
            {"name":"C","udid":"three","isAvailable":false,"state":"Booted"},
            {"name":"D","udid":"four","isAvailable":true,"state":"Shutting Down"}],
          "com.apple.CoreSimulator.SimRuntime.watchOS-27":[
            {"name":"Watch","udid":"five","isAvailable":true,"state":"Booted"}]}}"#;
        let list = devices(raw).unwrap();
        assert_eq!(list.len(), 2);
        assert_eq!(list[0].name, "B");
        assert_eq!(list[0].runtime, "iOS 27.2");
        assert!(!list[1].booted);
        assert!(devices(b"{}").is_err());
    }

    #[test]
    fn stale_detach_cannot_interrupt_current_device() {
        let simulator = Simulator::default();
        *simulator.0.lock().unwrap() = Some(Session {
            token: "new".into(),
            id: "ios".into(),
            ..Session::default()
        });
        simulator.detach("previous").unwrap();
        assert!(simulator.attached("previous").is_err());
        assert_eq!(simulator.attached("new").unwrap(), "ios");
        simulator.detach("new").unwrap();
        assert!(simulator.attached("new").is_err());
    }
}
