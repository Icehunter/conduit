// Only the authorization endpoints used by the Go sign-in flows may launch.
fn authorization_url(url: &str) -> Result<tauri::Url, String> {
    let parsed = tauri::Url::parse(url).map_err(|e| e.to_string())?;
    if parsed.scheme() != "https"
        || parsed.port().is_some()
        || !parsed.username().is_empty()
        || parsed.password().is_some()
        || !matches!(
            (parsed.host_str(), parsed.path()),
            (Some("claude.ai" | "auth.openai.com"), "/oauth/authorize")
                | (Some("auth.x.ai"), "/oauth2/authorize")
                | (Some("github.com"), "/login/device")
        )
    {
        return Err("Expected a supported provider authorization URL".into());
    }
    Ok(parsed)
}

#[tauri::command]
pub fn open_browser(url: String) -> Result<(), String> {
    launch(authorization_url(&url)?)
}

fn connection_url(url: &str, server: &str, provider: &str) -> Result<tauri::Url, String> {
    let base = tauri::Url::parse(server).map_err(|e| e.to_string())?;
    let target = tauri::Url::parse(url).map_err(|e| e.to_string())?;
    let path = match provider {
        "github" => "/login/device",
        "gitlab" => "/oauth/authorize",
        "gitea" => "/login/oauth/authorize",
        _ => return Err("Unsupported repository service".into()),
    };
    if base.scheme() != "https"
        || base.origin() != target.origin()
        || !base.username().is_empty()
        || base.password().is_some()
        || base.query().is_some()
        || base.fragment().is_some()
        || !target.username().is_empty()
        || target.password().is_some()
        || target.fragment().is_some()
        || target.path() != format!("{}{}", base.path().trim_end_matches('/'), path)
    {
        return Err("Unexpected repository authorization URL".into());
    }
    if provider == "github" {
        if target.query().is_some() {
            return Err("Unexpected device login parameters".into());
        }
    } else {
        let redirects: Vec<_> = target
            .query_pairs()
            .filter(|(key, _)| key == "redirect_uri")
            .collect();
        if redirects.len() != 1 || redirects[0].1 != "http://127.0.0.1:17879/callback" {
            return Err("Unexpected connector callback".into());
        }
    }
    Ok(target)
}

#[tauri::command]
pub fn open_connection_browser(
    url: String,
    server: String,
    provider: String,
) -> Result<(), String> {
    launch(connection_url(&url, &server, &provider)?)
}

fn launch(parsed: tauri::Url) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    let mut cmd = std::process::Command::new("open");
    #[cfg(target_os = "linux")]
    let mut cmd = std::process::Command::new("xdg-open");
    #[cfg(target_os = "windows")]
    let mut cmd = {
        let mut command = std::process::Command::new("rundll32.exe");
        command.arg("url.dll,FileProtocolHandler");
        command
    };
    cmd.arg(parsed.as_str())
        .spawn()
        .map_err(|e| format!("open browser: {e}"))?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::{authorization_url, connection_url};

    #[test]
    fn check_repository_authorization_destinations() {
        let base = "https://git.example.org:8443/team";
        for (service, path) in [
            ("github", "/login/device"),
            ("gitlab", "/oauth/authorize"),
            ("gitea", "/login/oauth/authorize"),
        ] {
            let query = if service == "github" {
                ""
            } else {
                "?redirect_uri=http%3A%2F%2F127.0.0.1%3A17879%2Fcallback"
            };
            let url = format!("{base}{path}{query}");
            assert!(connection_url(&url, base, service).is_ok());
            for bad in [
                url.replace("https:", "http:"),
                url.replace("8443", "443"),
                url.replace("team", "other"),
                url.replace("git.example.org", "bad.example.org"),
                format!("{url}?redirect_uri=https://example.org"),
            ] {
                assert!(connection_url(&bad, base, service).is_err());
            }
        }
    }

    #[test]
    fn allow_provider_authorization_urls_only() {
        for url in [
            "https://claude.ai/oauth/authorize?state=one",
            "https://auth.openai.com/oauth/authorize?state=two",
            "https://auth.x.ai/oauth2/authorize?state=three",
            "https://github.com/login/device",
        ] {
            assert_eq!(authorization_url(url).unwrap().as_str(), url);
        }
        for url in [
            "http://github.com/login/device",
            "https://github.com/oauth/authorize",
            "https://auth.openai.com/oauth/token",
            "https://auth.openai.com.example.org/oauth/authorize",
            "https://auth.x.ai:8000/oauth2/authorize",
            "https://user@claude.ai/oauth/authorize",
        ] {
            assert!(authorization_url(url).is_err(), "{url}");
        }
    }
}
