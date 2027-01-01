//! One temporary child webview for the workspace. Only the main UI owns its lifecycle.
use serde::Deserialize;
use tauri::webview::{NewWindowResponse, PermissionResponse};
use tauri::{
    LogicalPosition, LogicalSize, Manager, Rect, Url, Webview, WebviewBuilder, WebviewUrl,
};

const LABEL: &str = "workspace-browser";

fn allowed(url: &Url) -> bool {
    matches!(url.scheme(), "http" | "https")
        && url.username().is_empty()
        && url.password().is_none()
        && url.host_str().is_some_and(|host| {
            !matches!(
                host.trim_end_matches('.'),
                "tauri.localhost" | "ipc.localhost" | "asset.localhost"
            )
        })
}

#[derive(Deserialize)]
pub struct Bounds {
    x: u32,
    y: u32,
    bottom: u32,
    width: u32,
    height: u32,
}

impl Bounds {
    fn place(self, child: &Webview) -> Result<(), String> {
        #[cfg(not(target_os = "macos"))]
        return child.set_bounds(self.rect()?).map_err(describe);
        #[cfg(target_os = "macos")]
        {
            self.rect()?;
            // DOM and AppKit share the bottom edge even when WebKit
            // insets its content beneath the title bar.
            child
                .with_webview(move |page| {
                    use objc2_app_kit::NSView;
                    // SAFETY: Tauri lends a live WKWebView (NSView subclass)
                    // on the main thread. Both views stay inside this callback.
                    let view = unsafe { &*page.inner().cast::<NSView>() };
                    if let Some(parent) = unsafe { view.superview() } {
                        let mut frame = view.frame();
                        frame.origin.x = self.x as f64;
                        frame.origin.y = self.bottom as f64;
                        frame.size.width = self.width as f64;
                        frame.size.height = self.height as f64;
                        view.setFrame(parent.convertRect_fromView(frame, None));
                    }
                })
                .map_err(describe)
        }
    }

    fn rect(&self) -> Result<Rect, String> {
        if self.bottom > 65535
            || self.width == 0
            || self.height == 0
            || self.x.saturating_add(self.width) > 65535
            || self.y.saturating_add(self.height) > 65535
        {
            return Err("Invalid browser dimensions".into());
        }
        Ok(Rect {
            position: LogicalPosition::new(self.x, self.y).into(),
            size: LogicalSize::new(self.width, self.height).into(),
        })
    }
}

#[derive(Deserialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum Action {
    Open { address: String, bounds: Bounds },
    Show { bounds: Bounds },
    Hide,
    Back,
    Forward,
    Reload,
    Location,
    Close,
}

fn describe(err: tauri::Error) -> String {
    format!("Browser unavailable: {err}")
}

#[tauri::command]
pub async fn browser_control(webview: Webview, action: Action) -> Result<Option<String>, String> {
    if webview.label() != "main" {
        return Err("Browser controls require the main view".into());
    }
    let child = webview.get_webview(LABEL);
    if let Action::Open { address, bounds } = action {
        let url = Url::parse(&address)
            .ok()
            .filter(allowed)
            .ok_or("Use an HTTP or HTTPS address without credentials.")?;
        let rect = bounds.rect()?;
        if let Some(view) = child {
            view.navigate(url).map_err(describe)?;
        } else {
            let builder = WebviewBuilder::new(LABEL, WebviewUrl::External(url))
                .incognito(true)
                .devtools(false)
                .disable_drag_drop_handler()
                .on_navigation(allowed)
                .on_permission_request(|_, _| PermissionResponse::Deny)
                .on_download(|_, _| false)
                .on_new_window(|_, _| NewWindowResponse::Deny);
            let page = webview
                .window()
                .add_child(builder, rect.position, rect.size)
                .map_err(describe)?;
            bounds.place(&page)?;
        }
        return Ok(None);
    }
    let Some(view) = child else { return Ok(None) };
    match action {
        Action::Open { .. } => unreachable!(),
        Action::Show { bounds } => {
            bounds.place(&view)?;
            view.show()
        }
        Action::Hide => view.hide(),
        Action::Back => view.eval("window.history.back()"),
        Action::Forward => view.eval("window.history.forward()"),
        Action::Reload => view.reload(),
        Action::Location => {
            return view
                .url()
                .map(|url| allowed(&url).then(|| url.into()))
                .map_err(describe);
        }
        Action::Close => view.close(),
    }
    .map_err(describe)?;
    Ok(None)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn remote_navigation_excludes_internal_schemes_and_embedded_credentials() {
        for url in [
            "https://example.org",
            "http://localhost:5173",
            "http://[::1]:1234/path",
        ] {
            assert!(allowed(&Url::parse(url).unwrap()));
        }
        for url in [
            "file:///tmp/index.html",
            "data:,test",
            "javascript:void(0)",
            "tauri://localhost",
            "http://tauri.localhost./",
            "http://ipc.localhost",
            "https://user:pwd@example.org/",
        ] {
            assert!(!allowed(&Url::parse(url).unwrap()));
        }
    }
    #[test]
    fn invalid_child_dimensions_are_rejected() {
        for width in [0, u32::MAX] {
            assert!(
                Bounds {
                    x: 3,
                    y: 4,
                    bottom: 12,
                    width,
                    height: 200
                }
                .rect()
                .is_err()
            );
        }
    }
}
