use std::{
    io::{self, BufRead, BufReader, Read, Write},
    net::{IpAddr, SocketAddr, TcpStream},
    path::{Path, PathBuf},
    process::{Child, Command, Stdio},
    sync::{
        atomic::{AtomicU8, Ordering},
        mpsc, Arc, Mutex,
    },
    thread,
    time::{Duration, Instant},
};
use tauri::{
    menu::{CheckMenuItem, Menu, MenuItem, Submenu},
    Manager, WebviewUrl, WebviewWindowBuilder,
};

fn is_allowed_app_url(url: &tauri::Url, local_port: u16) -> bool {
    if url.as_str() == "about:blank" {
        return true;
    }
    if !url.username().is_empty() || url.password().is_some() {
        return false;
    }
    match (url.scheme(), url.host_str(), url.port_or_known_default()) {
        ("http", Some("127.0.0.1"), Some(port)) => port == local_port,
        ("https", Some("cardmaster.plaureano.com" | "appleid.apple.com"), Some(443)) => true,
        _ => false,
    }
}

fn external_browser_url(url: &tauri::Url, local_port: u16) -> Option<String> {
    let target = url.as_str();
    if matches!(url.scheme(), "http" | "https")
        && !is_allowed_app_url(url, local_port)
        && !target.bytes().any(|b| {
            b.is_ascii_control()
                || b.is_ascii_whitespace()
                || matches!(b, b'"' | b'\'' | b'<' | b'>')
        })
    {
        Some(target.to_string())
    } else {
        None
    }
}

#[cfg(any(target_os = "windows", test))]
fn launch_external_browser_command(target: &str) -> Command {
    let mut command = Command::new("rundll32");
    command.args(["url.dll,FileProtocolHandler", target]);
    command
}

fn read_localhost_only(path: &Path) -> io::Result<bool> {
    match std::fs::read(path) {
        Ok(data) => {
            let value: serde_json::Value =
                serde_json::from_slice(&data).map_err(io::Error::other)?;
            value["localhost_only"].as_bool().ok_or_else(|| {
                io::Error::new(io::ErrorKind::InvalidData, "invalid network setting")
            })
        }
        Err(err) if err.kind() == io::ErrorKind::NotFound => Ok(false),
        Err(err) => Err(err),
    }
}

fn write_localhost_only(path: &Path, localhost_only: bool) -> io::Result<()> {
    let parent = path
        .parent()
        .ok_or_else(|| io::Error::other("missing settings directory"))?;
    std::fs::create_dir_all(parent)?;
    let temp = path.with_extension("tmp");
    std::fs::write(
        &temp,
        serde_json::json!({"localhost_only": localhost_only}).to_string(),
    )?;
    std::fs::rename(temp, path)
}

fn sidecar_args(localhost_only: bool) -> Vec<String> {
    vec![format!("-localhost-only={localhost_only}")]
}

fn readiness_url(line: &str) -> Result<String, String> {
    let value: serde_json::Value = serde_json::from_str(line).map_err(|e| e.to_string())?;
    let port = value["port"]
        .as_u64()
        .filter(|p| (1..=65535).contains(p))
        .ok_or("invalid port")?;
    let raw = value["url"].as_str().ok_or("missing URL")?;
    let url = tauri::Url::parse(raw).map_err(|e| e.to_string())?;
    let ip: IpAddr = url
        .host_str()
        .ok_or("missing host")?
        .trim_start_matches('[')
        .trim_end_matches(']')
        .parse()
        .map_err(|_| "invalid host")?;
    if value["ready"] != true
        || url.scheme() != "http"
        || !ip.is_loopback()
        || url.port_or_known_default() != Some(port as u16)
        || !url.username().is_empty()
        || url.password().is_some()
        || url.path() != "/"
        || url.query().is_some()
        || url.fragment().is_some()
    {
        return Err("invalid readiness".into());
    }
    Ok(raw.to_string())
}

fn readiness_instance(line: &str) -> Result<String, String> {
    let value: serde_json::Value = serde_json::from_str(line).map_err(|e| e.to_string())?;
    let id = value["instance_id"].as_str().ok_or("missing identity")?;
    if id.len() != 32 || !id.bytes().all(|b| b.is_ascii_hexdigit()) {
        return Err("invalid identity".into());
    }
    Ok(id.to_string())
}

fn status_body(addr: SocketAddr) -> io::Result<String> {
    let mut stream = TcpStream::connect_timeout(&addr, Duration::from_millis(300))?;
    stream.set_read_timeout(Some(Duration::from_millis(500)))?;
    stream.set_write_timeout(Some(Duration::from_millis(500)))?;
    write!(
        stream,
        "GET /api/local/status HTTP/1.0\r\nHost: {addr}\r\nConnection: close\r\n\r\n"
    )?;
    let mut reader = BufReader::new(stream).take(65536);
    let mut status = String::new();
    reader.read_line(&mut status)?;
    if !(status.starts_with("HTTP/1.0 200 ") || status.starts_with("HTTP/1.1 200 ")) {
        return Err(io::Error::other("status endpoint unavailable"));
    }
    loop {
        let mut line = String::new();
        if reader.read_line(&mut line)? == 0 {
            return Err(io::Error::other("invalid HTTP headers"));
        }
        if line == "\r\n" || line == "\n" {
            break;
        }
    }
    let mut body = String::new();
    reader.read_to_string(&mut body)?;
    Ok(body)
}

fn status_matches(addr: SocketAddr, expected: &str) -> bool {
    status_body(addr)
        .ok()
        .and_then(|body| serde_json::from_str::<serde_json::Value>(&body).ok())
        .and_then(|value| value["instance_id"].as_str().map(|id| id == expected))
        .unwrap_or(false)
}

fn status_active_rooms(body: &str) -> Option<u64> {
    serde_json::from_str::<serde_json::Value>(body).ok()?["active_rooms"].as_u64()
}

fn query_active_rooms(addr: SocketAddr) -> Option<u64> {
    status_active_rooms(&status_body(addr).ok()?)
}

fn requires_restart_confirmation(active_rooms: Option<u64>) -> bool {
    active_rooms != Some(0)
}

fn confirm_network_mode_html() -> &'static str {
    r#"<style>
body { font: 14px system-ui, sans-serif; margin: 22px; }
p { line-height: 1.4; }
.actions { display: flex; justify-content: flex-end; gap: 12px; margin-top: 24px; }
a { padding: 7px 14px; border: 1px solid #888; border-radius: 5px; color: inherit; text-decoration: none; }
</style>
<p>Changing network mode restarts the local server and ends active rooms. Continue?</p>
<div class="actions">
<a href="http://confirm.invalid/cancel">Cancel</a>
<a href="http://confirm.invalid/restart">Restart</a>
</div>"#
}

fn confirmation_script() -> String {
    format!(
        "window.addEventListener('DOMContentLoaded', () => {{ document.body.innerHTML = {}; }});",
        serde_json::to_string(confirm_network_mode_html()).expect("static HTML is serializable")
    )
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum ConfirmationAction {
    Load,
    Restart,
    Cancel,
    Block,
}

fn confirmation_action(url: &tauri::Url) -> ConfirmationAction {
    match url.as_str() {
        "about:blank" => ConfirmationAction::Load,
        "http://confirm.invalid/restart" => ConfirmationAction::Restart,
        "http://confirm.invalid/cancel" => ConfirmationAction::Cancel,
        _ => ConfirmationAction::Block,
    }
}

#[derive(Default)]
struct DialogDecision(AtomicU8);

impl DialogDecision {
    fn choice(action: &ConfirmationAction) -> u8 {
        match action {
            ConfirmationAction::Restart => 1,
            ConfirmationAction::Cancel => 2,
            _ => 0,
        }
    }

    fn choose(&self, action: &ConfirmationAction) -> bool {
        let choice = Self::choice(action);
        choice != 0
            && self
                .0
                .compare_exchange(0, choice, Ordering::SeqCst, Ordering::SeqCst)
                .is_ok()
    }

    fn is_current(&self, action: &ConfirmationAction) -> bool {
        let choice = Self::choice(action);
        choice != 0 && self.0.load(Ordering::SeqCst) == choice
    }

    fn close(&self) {
        self.0.store(3, Ordering::SeqCst);
    }
}

fn url_socket_addr(url: &str) -> Option<SocketAddr> {
    let url = tauri::Url::parse(url).ok()?;
    let ip = url.host_str()?.trim_matches(['[', ']']).parse().ok()?;
    Some(SocketAddr::new(ip, url.port_or_known_default()?))
}

fn sidecar_path(app: &tauri::App) -> io::Result<PathBuf> {
    let name = if cfg!(windows) {
        "locald.exe"
    } else {
        "locald"
    };
    let exe = std::env::current_exe()?;
    let mut paths = vec![exe
        .parent()
        .unwrap_or_else(|| std::path::Path::new("."))
        .join(name)];
    if let Ok(resources) = app.path().resource_dir() {
        paths.push(resources.join(name));
    }
    paths.push(
        PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(format!(
                "locald-{}{}",
                env!("TAURI_ENV_TARGET_TRIPLE"),
                if cfg!(windows) { ".exe" } else { "" }
            )),
    );
    paths
        .into_iter()
        .find(|p| p.is_file())
        .ok_or_else(|| io::Error::new(io::ErrorKind::NotFound, "locald sidecar not found"))
}

struct Sidecar(Child);

impl Drop for Sidecar {
    fn drop(&mut self) {
        self.0.stdin.take();
        let deadline = Instant::now() + Duration::from_millis(1700);
        while Instant::now() < deadline {
            match self.0.try_wait() {
                Ok(Some(_)) => return,
                Ok(None) => thread::sleep(Duration::from_millis(25)),
                Err(_) => break,
            }
        }
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

fn start_sidecar(
    path: PathBuf,
    localhost_only: bool,
) -> Result<(Sidecar, String), Box<dyn std::error::Error>> {
    start_sidecar_with_args(path, localhost_only, &[])
}

fn start_sidecar_with_args(
    path: PathBuf,
    localhost_only: bool,
    extra: &[&str],
) -> Result<(Sidecar, String), Box<dyn std::error::Error>> {
    let mut child = Sidecar(
        Command::new(path)
            .args(sidecar_args(localhost_only))
            .args(extra)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()?,
    );
    let stdout = child.0.stdout.take().ok_or("missing sidecar output")?;
    let (tx, rx) = mpsc::channel();
    thread::spawn(move || {
        let mut line = String::new();
        let result = BufReader::new(stdout)
            .take(65536)
            .read_line(&mut line)
            .map(|_| line);
        let _ = tx.send(result);
    });
    let line = rx.recv_timeout(Duration::from_secs(15))??;
    let url = readiness_url(&line).map_err(io::Error::other)?;
    let instance_id = readiness_instance(&line).map_err(io::Error::other)?;
    let parsed = tauri::Url::parse(&url)?;
    let ip: IpAddr = parsed
        .host_str()
        .ok_or("missing host")?
        .trim_start_matches('[')
        .trim_end_matches(']')
        .parse()?;
    let addr = SocketAddr::new(ip, parsed.port_or_known_default().ok_or("missing port")?);
    let deadline = Instant::now() + Duration::from_secs(15);
    loop {
        if status_matches(addr, &instance_id) {
            return Ok((child, url));
        }
        if let Some(status) = child.0.try_wait()? {
            return Err(format!("locald exited before becoming ready: {status}").into());
        }
        if Instant::now() >= deadline {
            return Err("locald status timed out".into());
        }
        thread::sleep(Duration::from_millis(100));
    }
}

fn restart_sidecar(
    old: Option<Sidecar>,
    path: PathBuf,
    settings: &Path,
    localhost_only: bool,
    extra: &[&str],
) -> Result<(Sidecar, String), Box<dyn std::error::Error>> {
    drop(old);
    let (child, url) = start_sidecar_with_args(path, localhost_only, extra)?;
    write_localhost_only(settings, localhost_only)?;
    Ok((child, url))
}

struct RuntimeState {
    sidecar: Option<Sidecar>,
    path: PathBuf,
    settings: PathBuf,
    localhost_only: bool,
    addr: Option<SocketAddr>,
    local_url: Option<String>,
    confirming: bool,
    restarting: bool,
    exiting: bool,
}

#[derive(Debug, PartialEq, Eq)]
enum ConfirmationRequest {
    Check,
    Focus,
    Busy,
}

type RestartInfo = (PathBuf, PathBuf, bool, bool, Option<Sidecar>);

impl RuntimeState {
    fn set_local_url(&mut self, url: Option<String>) {
        self.addr = url.as_deref().and_then(url_socket_addr);
        self.local_url = url;
    }

    fn request_confirmation(&mut self) -> ConfirmationRequest {
        if self.restarting || self.exiting {
            ConfirmationRequest::Busy
        } else if self.confirming {
            ConfirmationRequest::Focus
        } else {
            self.confirming = true;
            ConfirmationRequest::Check
        }
    }

    fn begin_restart(&mut self) -> Option<RestartInfo> {
        if !self.confirming || self.restarting || self.exiting {
            return None;
        }
        self.restarting = true;
        self.set_local_url(None);
        Some((
            self.path.clone(),
            self.settings.clone(),
            self.localhost_only,
            !self.localhost_only,
            self.sidecar.take(),
        ))
    }
}

fn begin_network_restart(app: &tauri::AppHandle, toggle: &CheckMenuItem<tauri::Wry>) {
    let state = app.state::<Mutex<RuntimeState>>();
    let info = match state.lock() {
        Ok(mut state) => state.begin_restart(),
        Err(_) => None,
    };
    let Some((path, settings, old_mode, next, old_child)) = info else {
        return;
    };
    let _ = toggle.set_enabled(false);
    let app = app.clone();
    let toggle = toggle.clone();
    thread::spawn(move || {
        let result = restart_sidecar(old_child, path.clone(), &settings, next, &[]);
        let (child, url, mode) = match result {
            Ok((child, url)) => (Some(child), Some(url), next),
            Err(err) => {
                eprintln!("network mode restart failed: {err}");
                match start_sidecar(path, old_mode) {
                    Ok((child, url)) => (Some(child), Some(url), old_mode),
                    Err(err) => {
                        eprintln!("network mode recovery failed: {err}");
                        (None, None, old_mode)
                    }
                }
            }
        };
        let state = app.state::<Mutex<RuntimeState>>();
        if let Ok(mut state) = state.lock() {
            if state.exiting {
                return;
            }
            state.sidecar = child;
            state.localhost_only = mode;
            state.set_local_url(url.clone());
            state.restarting = false;
        }
        if let (Some(window), Some(url)) = (app.get_webview_window("main"), url) {
            if let Ok(url) = url.parse() {
                let _ = window.navigate(url);
            }
        }
        let _ = toggle.set_checked(mode);
        let _ = toggle.set_enabled(true);
    });
}

fn show_network_confirmation(
    app: &tauri::AppHandle,
    toggle: &CheckMenuItem<tauri::Wry>,
) -> tauri::Result<()> {
    let main = app
        .get_webview_window("main")
        .ok_or_else(|| tauri::Error::WindowNotFound)?;
    let navigation_app = app.clone();
    let navigation_toggle = toggle.clone();
    let decision = Arc::new(DialogDecision::default());
    let navigation_decision = decision.clone();
    let dialog = WebviewWindowBuilder::new(
        app,
        "confirm-network-mode",
        WebviewUrl::External("about:blank".parse().expect("valid URL")),
    )
    .parent(&main)?
    .title("Restart local server?")
    .inner_size(420.0, 190.0)
    .resizable(false)
    .center()
    .visible(false)
    .initialization_script(confirmation_script())
    .on_navigation(move |url| {
        let action = confirmation_action(url);
        if action == ConfirmationAction::Load {
            return true;
        }
        if navigation_decision.choose(&action) {
            let app = navigation_app.clone();
            let toggle = navigation_toggle.clone();
            let decision = navigation_decision.clone();
            // Queue window destruction after the webview's navigation callback returns.
            thread::spawn(move || {
                let scheduler = app.clone();
                let _ = scheduler.run_on_main_thread(move || {
                    if !decision.is_current(&action) {
                        return;
                    }
                    if action == ConfirmationAction::Restart {
                        begin_network_restart(&app, &toggle);
                    }
                    if let Some(dialog) = app.get_webview_window("confirm-network-mode") {
                        let _ = dialog.close();
                    }
                });
            });
        }
        false
    })
    .build()?;
    let close_app = app.clone();
    dialog.on_window_event(move |event| {
        if matches!(event, tauri::WindowEvent::Destroyed) {
            decision.close();
            if let Some(state) = close_app.try_state::<Mutex<RuntimeState>>() {
                if let Ok(mut state) = state.lock() {
                    state.confirming = false;
                }
            }
            if let Some(main) = close_app.get_webview_window("main") {
                let _ = main.set_enabled(true);
            }
        }
    });
    if let Err(err) = main.set_enabled(false).and_then(|_| dialog.show()) {
        let _ = main.set_enabled(true);
        let _ = dialog.close();
        return Err(err);
    }
    let _ = dialog.set_focus();
    Ok(())
}

fn main() {
    let app = tauri::Builder::default()
        .setup(|app| {
            let path = sidecar_path(app)?;
            let settings = app.path().app_config_dir()?.join("settings.json");
            let localhost_only = read_localhost_only(&settings)?;
            let (sidecar, url) = start_sidecar(path.clone(), localhost_only)?;
            app.manage(Mutex::new(RuntimeState {
                sidecar: Some(sidecar),
                path,
                settings,
                localhost_only,
                addr: url_socket_addr(&url),
                local_url: Some(url.clone()),
                confirming: false,
                restarting: false,
                exiting: false,
            }));
            let toggle = CheckMenuItem::with_id(
                app,
                "localhost-only",
                "Localhost-Only Mode (Disable LAN)",
                true,
                localhost_only,
                None::<&str>,
            )?;
            let back_to_local = MenuItem::with_id(
                app,
                "back-to-local",
                "Back to Local",
                true,
                Some("CmdOrCtrl+L"),
            )?;
            let network = Submenu::with_items(app, "Network", true, &[&toggle, &back_to_local])?;
            let menu = match app.menu() {
                Some(menu) => menu,
                None => Menu::default(app.handle())?,
            };
            menu.append(&network)?;
            app.set_menu(menu)?;
            app.on_menu_event(move |app, event| {
                if event.id().as_ref() == "back-to-local" {
                    let state = app.state::<Mutex<RuntimeState>>();
                    let url = state.lock().ok().and_then(|state| state.local_url.clone());
                    if let (Some(window), Some(url)) = (app.get_webview_window("main"), url) {
                        if let Ok(url) = url.parse() {
                            let _ = window.navigate(url);
                        }
                    }
                    return;
                }
                if event.id().as_ref() != "localhost-only" {
                    return;
                }
                let state = app.state::<Mutex<RuntimeState>>();
                let (old_mode, addr, request) = {
                    let Ok(mut state) = state.lock() else { return };
                    let request = state.request_confirmation();
                    (state.localhost_only, state.addr, request)
                };
                let _ = toggle.set_checked(old_mode);
                match request {
                    ConfirmationRequest::Busy => return,
                    ConfirmationRequest::Focus => {
                        if let Some(dialog) = app.get_webview_window("confirm-network-mode") {
                            let _ = dialog.set_focus();
                        }
                        return;
                    }
                    ConfirmationRequest::Check => {}
                }
                let app = app.clone();
                let toggle = toggle.clone();
                thread::spawn(move || {
                    let active_rooms = addr.and_then(query_active_rooms);
                    let scheduler = app.clone();
                    let recovery_app = app.clone();
                    if scheduler
                        .run_on_main_thread(move || {
                            let state = app.state::<Mutex<RuntimeState>>();
                            if !state
                                .lock()
                                .map(|state| state.confirming && !state.exiting)
                                .unwrap_or(false)
                            {
                                return;
                            }
                            if requires_restart_confirmation(active_rooms) {
                                if let Err(err) = show_network_confirmation(&app, &toggle) {
                                    eprintln!("network mode confirmation failed: {err}");
                                    if let Ok(mut state) = state.lock() {
                                        state.confirming = false;
                                    }
                                }
                            } else {
                                begin_network_restart(&app, &toggle);
                                if let Ok(mut state) = state.lock() {
                                    state.confirming = false;
                                }
                            }
                        })
                        .is_err()
                    {
                        if let Ok(mut state) = recovery_app.state::<Mutex<RuntimeState>>().lock() {
                            state.confirming = false;
                        }
                    }
                });
            });
            let navigation_app = app.handle().clone();
            WebviewWindowBuilder::new(app, "main", WebviewUrl::External(url.parse()?))
                .title("CardMaster Local")
                .inner_size(1280.0, 800.0)
                .min_inner_size(1024.0, 700.0)
                .on_navigation(move |url| {
                    if url.as_str() == "about:blank" {
                        return true;
                    }
                    let state = navigation_app.state::<Mutex<RuntimeState>>();
                    let port = state
                        .lock()
                        .ok()
                        .and_then(|state| state.addr.map(|addr| addr.port()));
                    let Some(port) = port else {
                        return false;
                    };
                    if is_allowed_app_url(url, port) {
                        return true;
                    }
                    if let Some(target) = external_browser_url(url, port) {
                        thread::spawn(move || {
                            #[cfg(target_os = "macos")]
                            let _ = Command::new("open").arg(&target).status();
                            #[cfg(target_os = "linux")]
                            let _ = Command::new("xdg-open").arg(&target).status();
                            #[cfg(target_os = "windows")]
                            let _ = launch_external_browser_command(&target).status();
                        });
                    }
                    false
                })
                .build()?;
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("failed to build desktop application");
    app.run(|app, event| {
        if matches!(
            event,
            tauri::RunEvent::Exit | tauri::RunEvent::ExitRequested { .. }
        ) {
            if let Some(state) = app.try_state::<Mutex<RuntimeState>>() {
                if let Ok(mut state) = state.lock() {
                    state.exiting = true;
                    state.sidecar.take();
                }
            }
        }
    });
}

#[cfg(test)]
mod tests {
    use super::{readiness_instance, readiness_url, start_sidecar_with_args, status_matches};
    use std::{
        io::{BufRead, BufReader, Write},
        net::TcpListener,
        net::TcpStream,
        path::PathBuf,
        thread,
        time::Duration,
    };

    #[test]
    fn app_navigation_allows_only_local_and_approved_secure_sites() {
        for (raw, expected) in [
            ("about:blank", true),
            ("http://127.0.0.1:8765/?join=ABCD", true),
            ("https://cardmaster.plaureano.com/?client=app", true),
            ("https://cardmaster.plaureano.com:443/", true),
            ("https://appleid.apple.com/sign-in", true),
            ("http://cardmaster.plaureano.com/", false),
            ("https://cardmaster.plaureano.com.evil.example/", false),
            ("https://appleid.apple.com.evil.example/", false),
            ("https://cardmaster.plaureano.com:444/", false),
            ("https://user@cardmaster.plaureano.com/", false),
            ("http://user@127.0.0.1:8765/", false),
            ("http://127.0.0.1:8766/", false),
            ("javascript:alert(1)", false),
        ] {
            assert_eq!(
                super::is_allowed_app_url(&raw.parse().unwrap(), 8765),
                expected,
                "{raw}"
            );
        }
    }

    #[test]
    fn external_browser_receives_only_unapproved_web_urls() {
        for (raw, expected) in [
            (
                "https://plaureano.com/cardmaster/en/",
                Some("https://plaureano.com/cardmaster/en/"),
            ),
            (
                "http://cardmaster.plaureano.com/",
                Some("http://cardmaster.plaureano.com/"),
            ),
            (
                "https://cardmaster.plaureano.com.evil.example/",
                Some("https://cardmaster.plaureano.com.evil.example/"),
            ),
            (
                "https://plaureano.com/search?a=1&b=2",
                Some("https://plaureano.com/search?a=1&b=2"),
            ),
            ("https://plaureano.com/it's", None),
            ("http://127.0.0.1:8765/", None),
            ("https://cardmaster.plaureano.com/?client=app", None),
            ("https://appleid.apple.com/auth/authorize", None),
            ("about:blank", None),
            ("javascript:alert(1)", None),
        ] {
            assert_eq!(
                super::external_browser_url(&raw.parse().unwrap(), 8765).as_deref(),
                expected,
                "{raw}"
            );
        }
    }

    #[test]
    fn external_browser_serialization_escapes_unsafe_input_characters() {
        let url: tauri::Url = "https://plaureano.com/a b\"<>?a=one two\n&b=2"
            .parse()
            .unwrap();
        let target = super::external_browser_url(&url, 8765).unwrap();
        assert_eq!(
            target,
            "https://plaureano.com/a%20b%22%3C%3E?a=one%20two&b=2"
        );
        assert!(!target.bytes().any(|b| b.is_ascii_whitespace()
            || b.is_ascii_control()
            || matches!(b, b'"' | b'\'' | b'<' | b'>')));
    }

    #[test]
    fn windows_external_browser_command_avoids_shell_parsing() {
        let target = "https://plaureano.com/search?a=1&b=2|x^y%20z";
        let command = super::launch_external_browser_command(target);
        assert_eq!(command.get_program(), "rundll32");
        assert_eq!(
            command.get_args().collect::<Vec<_>>(),
            ["url.dll,FileProtocolHandler", target]
        );
    }

    #[test]
    fn local_destination_tracks_restart_and_recovery() {
        let mut state = super::RuntimeState {
            sidecar: None,
            path: PathBuf::from("locald"),
            settings: PathBuf::from("settings.json"),
            localhost_only: false,
            addr: None,
            local_url: None,
            confirming: true,
            restarting: false,
            exiting: false,
        };
        state.set_local_url(Some("http://127.0.0.1:8765".into()));
        assert_eq!(state.local_url.as_deref(), Some("http://127.0.0.1:8765"));
        state.begin_restart().unwrap();
        assert_eq!(state.local_url, None);
        state.set_local_url(Some("http://127.0.0.1:9876".into()));
        assert_eq!(state.local_url.as_deref(), Some("http://127.0.0.1:9876"));
        assert_eq!(state.addr.unwrap().port(), 9876);
        state.set_local_url(None);
        assert_eq!(state.local_url, None);
        assert_eq!(state.addr, None);
    }

    #[test]
    fn active_room_status_parses_unsigned_count_or_unknown() {
        for (body, expected) in [
            (r#"{"active_rooms":0}"#, Some(0)),
            (r#"{"active_rooms":2}"#, Some(2)),
            (r#"{}"#, None),
            (r#"{"active_rooms":-1}"#, None),
            (r#"{"active_rooms":"0"}"#, None),
            ("not json", None),
        ] {
            assert_eq!(super::status_active_rooms(body), expected, "{body}");
        }
    }

    #[test]
    fn restart_confirmation_is_required_unless_status_is_zero() {
        assert!(!super::requires_restart_confirmation(Some(0)));
        assert!(super::requires_restart_confirmation(Some(2)));
        assert!(super::requires_restart_confirmation(None));
    }

    #[test]
    fn confirmation_html_offers_restart_and_cancel() {
        let html = super::confirm_network_mode_html();
        assert!(html.contains("http://confirm.invalid/restart"));
        assert!(html.contains("http://confirm.invalid/cancel"));
        let script = super::confirmation_script();
        assert!(script.contains("DOMContentLoaded"));
        assert!(script.contains("http://confirm.invalid/restart"));
        assert!(script.contains("http://confirm.invalid/cancel"));
    }

    #[test]
    fn confirmation_navigation_accepts_only_the_exact_choices() {
        use super::ConfirmationAction::*;
        for (url, expected) in [
            ("about:blank", Load),
            ("http://confirm.invalid/restart", Restart),
            ("http://confirm.invalid/cancel", Cancel),
            ("http://confirm.invalid/restart?x=1", Block),
            ("https://confirm.invalid/restart", Block),
            ("http://example.com/restart", Block),
        ] {
            assert_eq!(super::confirmation_action(&url.parse().unwrap()), expected);
        }
    }

    #[test]
    fn confirmation_accepts_only_the_first_live_choice() {
        use super::ConfirmationAction::*;
        let dialog = super::DialogDecision::default();
        assert!(dialog.choose(&Cancel));
        assert!(!dialog.choose(&Restart));
        assert!(dialog.is_current(&Cancel));
        dialog.close();
        assert!(!dialog.is_current(&Cancel));
        assert!(!dialog.choose(&Restart));
        let other = super::DialogDecision::default();
        assert!(other.choose(&Restart));
        other.close();
        assert!(!other.is_current(&Restart));
    }

    #[test]
    fn confirmation_requests_are_serialized_and_cancel_keeps_mode() {
        use super::ConfirmationRequest::*;
        let mut state = super::RuntimeState {
            sidecar: None,
            path: PathBuf::from("locald"),
            settings: PathBuf::from("settings.json"),
            localhost_only: false,
            addr: None,
            local_url: None,
            confirming: false,
            restarting: false,
            exiting: false,
        };
        assert_eq!(state.request_confirmation(), Check);
        assert_eq!(state.request_confirmation(), Focus);
        state.confirming = false; // window closed or cancelled
        assert!(!state.restarting);
        assert!(!state.localhost_only);
        assert_eq!(state.request_confirmation(), Check);
        let (_, _, old_mode, next, _) = state.begin_restart().unwrap();
        assert!(!old_mode);
        assert!(next);
        assert_eq!(state.request_confirmation(), Busy);
        assert!(state.begin_restart().is_none());
    }

    #[test]
    fn queries_active_rooms_from_http_status() {
        for (body, code, expected) in [
            (r#"{"active_rooms":0}"#, 200, Some(0)),
            (r#"{"active_rooms":2}"#, 200, Some(2)),
            (r#"{}"#, 200, None),
            (r#"{"active_rooms":0}"#, 503, None),
        ] {
            let listener = TcpListener::bind(("127.0.0.1", 0)).unwrap();
            let addr = listener.local_addr().unwrap();
            let server = thread::spawn(move || {
                let (mut stream, _) = listener.accept().unwrap();
                let mut reader = BufReader::new(&mut stream);
                let mut request = String::new();
                reader.read_line(&mut request).unwrap();
                assert_eq!(request, "GET /api/local/status HTTP/1.0\r\n");
                loop {
                    let mut line = String::new();
                    reader.read_line(&mut line).unwrap();
                    if line == "\r\n" || line.is_empty() {
                        break;
                    }
                }
                let response = format!(
                    "HTTP/1.0 {code} Status\r\nContent-Length: {}\r\n\r\n{body}",
                    body.len()
                );
                if let Err(err) = stream.write_all(response.as_bytes()) {
                    assert!(
                        matches!(
                            err.kind(),
                            std::io::ErrorKind::BrokenPipe | std::io::ErrorKind::ConnectionReset
                        ),
                        "unexpected write error: {err}"
                    );
                }
            });
            assert_eq!(super::query_active_rooms(addr), expected);
            server.join().unwrap();
        }
    }

    #[test]
    fn localhost_only_setting_persists_and_defaults_to_lan() {
        let dir = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("target")
            .join(format!("settings-test-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let path = dir.join("settings.json");
        assert!(!super::read_localhost_only(&path).unwrap());
        super::write_localhost_only(&path, true).unwrap();
        assert!(super::read_localhost_only(&path).unwrap());
        super::write_localhost_only(&path, false).unwrap();
        assert!(!super::read_localhost_only(&path).unwrap());
        std::fs::remove_file(path).unwrap();
        std::fs::remove_dir(dir).unwrap();
    }

    #[test]
    fn sidecar_args_include_explicit_network_mode() {
        assert_eq!(super::sidecar_args(true), vec!["-localhost-only=true"]);
        assert_eq!(super::sidecar_args(false), vec!["-localhost-only=false"]);
    }

    #[test]
    fn restart_changes_mode_and_saves_setting() {
        let base = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("target")
            .join(format!("restart-test-{}", std::process::id()));
        std::fs::create_dir(&base).unwrap();
        let cache = base.join("cache");
        let settings = base.join("settings.json");
        let path = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(format!(
                "locald-{}{}",
                env!("TAURI_ENV_TARGET_TRIPLE"),
                if cfg!(windows) { ".exe" } else { "" }
            ));
        let args = [
            "-addr=127.0.0.1:0",
            "-upstream-origin=http://127.0.0.1:1",
            "-upstream-ws=ws://127.0.0.1:1/ws",
            "-cache-dir",
            cache.to_str().unwrap(),
        ];
        let (old, _) = start_sidecar_with_args(path.clone(), false, &args).unwrap();
        let (new, url) = super::restart_sidecar(Some(old), path, &settings, true, &args).unwrap();
        assert!(super::read_localhost_only(&settings).unwrap());
        let port = url.rsplit(':').next().unwrap().parse::<u16>().unwrap();
        assert!(TcpStream::connect_timeout(
            &([127, 0, 0, 1], port).into(),
            Duration::from_millis(500)
        )
        .is_ok());
        drop(new);
    }

    #[test]
    fn readiness_requires_matching_loopback_url_and_valid_port() {
        assert_eq!(
            readiness_url(
                r#"{"ready":true,"port":4321,"url":"http://127.0.0.1:4321","lan_urls":[]}"#
            )
            .unwrap(),
            "http://127.0.0.1:4321"
        );
        assert_eq!(
            readiness_url(r#"{"ready":true,"port":4321,"url":"http://[::1]:4321"}"#).unwrap(),
            "http://[::1]:4321"
        );
        for value in [
            r#"{"ready":false,"port":4321,"url":"http://127.0.0.1:4321"}"#,
            r#"{"ready":true,"port":0,"url":"http://127.0.0.1:0"}"#,
            r#"{"ready":true,"port":4321,"url":"http://example.com:4321"}"#,
            r#"{"ready":true,"port":65536,"url":"http://127.0.0.1:65536"}"#,
            "not json",
        ] {
            assert!(readiness_url(value).is_err(), "{value}");
        }
    }

    #[test]
    fn readiness_rejects_missing_or_invalid_instance_identity() {
        assert_eq!(
            readiness_instance(r#"{"instance_id":"0123456789abcdef0123456789abcdef"}"#).unwrap(),
            "0123456789abcdef0123456789abcdef"
        );
        for value in [
            r#"{}"#,
            r#"{"instance_id":"short"}"#,
            r#"{"instance_id":"gggggggggggggggggggggggggggggggg"}"#,
        ] {
            assert!(readiness_instance(value).is_err());
        }
    }

    #[test]
    fn starts_real_sidecar_on_fallback_port_and_shuts_it_down() {
        let occupied = TcpListener::bind(("127.0.0.1", 8765)).expect("test needs port 8765");
        let name = format!(
            "locald-{}{}",
            env!("TAURI_ENV_TARGET_TRIPLE"),
            if cfg!(windows) { ".exe" } else { "" }
        );
        let path = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(name);
        let cache = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("target")
            .join(format!("sidecar-cache-test-{}", std::process::id()));
        std::fs::create_dir(&cache).expect("unique test cache");
        let (sidecar, url) = start_sidecar_with_args(
            path,
            false,
            &[
                "-upstream-origin=http://127.0.0.1:1",
                "-upstream-ws=ws://127.0.0.1:1/ws",
                "-cache-dir",
                cache.to_str().unwrap(),
            ],
        )
        .expect("sidecar must start");
        let port = url.rsplit(':').next().unwrap().parse::<u16>().unwrap();
        assert_ne!(port, 8765);
        let addr = ([127, 0, 0, 1], port).into();
        assert!(TcpStream::connect_timeout(&addr, Duration::from_millis(500)).is_ok());
        drop(sidecar);
        assert!(TcpStream::connect_timeout(&addr, Duration::from_millis(500)).is_err());
        drop(occupied);
    }

    #[test]
    fn rejects_wrong_status_identity_even_when_http_succeeds() {
        for (body_id, code, matches) in [
            ("other", 200, false),
            ("expected", 200, true),
            ("expected", 503, false),
        ] {
            let listener = TcpListener::bind(("127.0.0.1", 0)).unwrap();
            let addr = listener.local_addr().unwrap();
            let server = thread::spawn(move || {
                let (mut stream, _) = listener.accept().unwrap();
                let mut reader = BufReader::new(&mut stream);
                loop {
                    let mut line = String::new();
                    reader.read_line(&mut line).unwrap();
                    if line == "\r\n" || line.is_empty() {
                        break;
                    }
                }
                let body = format!(r#"{{"instance_id":"{body_id}"}}"#);
                let response = format!(
                    "HTTP/1.0 {code} Status\r\nContent-Length: {}\r\n\r\n{}",
                    body.len(),
                    body
                );
                if let Err(err) = stream.write_all(response.as_bytes()) {
                    assert!(
                        matches!(
                            err.kind(),
                            std::io::ErrorKind::BrokenPipe | std::io::ErrorKind::ConnectionReset
                        ),
                        "unexpected write error: {err}"
                    );
                }
            });
            assert_eq!(status_matches(addr, "expected"), matches);
            server.join().unwrap();
        }
    }
}
