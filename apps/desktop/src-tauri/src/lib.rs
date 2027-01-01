use tauri::Manager as _;
mod browser;
mod onboarding;
mod sidecar;
mod simulator;
mod terminal;

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let dispatch: Box<dyn Fn(tauri::ipc::Invoke<tauri::Wry>) -> bool + Send + Sync> =
        Box::new(tauri::generate_handler![
            browser::browser_control,
            terminal::terminal_start,
            terminal::terminal_input,
            terminal::terminal_read,
            terminal::terminal_resize,
            terminal::terminal_stop,
            simulator::devices::simulator_catalog,
            simulator::devices::simulator_create,
            simulator::devices::simulator_shutdown,
            simulator::media::simulator_screenshot,
            simulator::media::simulator_record_start,
            simulator::media::simulator_record_stop,
            simulator::simulator_rotate,
            simulator::simulator_list,
            simulator::simulator_attach,
            simulator::simulator_frame,
            simulator::simulator_input_available,
            simulator::simulator_input,
            simulator::simulator_detach,
            onboarding::open_browser,
            onboarding::open_connection_browser,
            sidecar::get_server_port
        ]);
    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .manage(sidecar::Sidecar::default())
        .manage(terminal::Terminals::default())
        .manage(simulator::Simulator::default())
        .invoke_handler(move |invoke| {
            // Only Conduit's own UI can reach the sidecar or native tools.
            if invoke.message.webview_ref().label() != "main" {
                invoke
                    .resolver
                    .reject("Desktop commands require the main webview");
                return true;
            }
            dispatch(invoke)
        })
        .on_window_event(|window, event| {
            if window.label() == "main" && matches!(event, tauri::WindowEvent::Destroyed) {
                window.state::<terminal::Terminals>().stop();
                window.state::<simulator::Simulator>().stop();
                window.state::<sidecar::Sidecar>().stop();
            }
        })
        .run(tauri::generate_context!())
        .expect("error while running tauri application");
}
