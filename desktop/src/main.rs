use std::{
    io::{self, BufRead, BufReader, Read, Write},
    net::{IpAddr, SocketAddr, TcpStream},
    path::{Path, PathBuf},
    process::{Child, Command, Stdio},
    sync::{mpsc, Mutex},
    thread,
    time::{Duration, Instant},
};
use tauri::{
    menu::{CheckMenuItem, Menu, Submenu},
    Manager, WebviewUrl, WebviewWindowBuilder,
};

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

fn status_matches(addr: SocketAddr, expected: &str) -> bool {
    let check = || -> io::Result<bool> {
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
            return Ok(false);
        }
        loop {
            let mut line = String::new();
            if reader.read_line(&mut line)? == 0 {
                return Ok(false);
            }
            if line == "\r\n" || line == "\n" {
                break;
            }
        }
        let mut body = Vec::new();
        reader.read_to_end(&mut body)?;
        let value: serde_json::Value = match serde_json::from_slice(&body) {
            Ok(value) => value,
            Err(_) => return Ok(false),
        };
        Ok(value["instance_id"].as_str() == Some(expected))
    };
    check().unwrap_or(false)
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
    restarting: bool,
    exiting: bool,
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
            let network = Submenu::with_items(app, "Network", true, &[&toggle])?;
            let menu = match app.menu() {
                Some(menu) => menu,
                None => Menu::default(app.handle())?,
            };
            menu.append(&network)?;
            app.set_menu(menu)?;
            app.on_menu_event(move |app, event| {
                if event.id().as_ref() != "localhost-only" {
                    return;
                }
                let state = app.state::<Mutex<RuntimeState>>();
                let (path, settings, old_mode, next, old_child) = {
                    let Ok(mut state) = state.lock() else { return };
                    if state.restarting || state.exiting {
                        return;
                    }
                    state.restarting = true;
                    (
                        state.path.clone(),
                        state.settings.clone(),
                        state.localhost_only,
                        !state.localhost_only,
                        state.sidecar.take(),
                    )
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
            });
            WebviewWindowBuilder::new(app, "main", WebviewUrl::External(url.parse()?))
                .title("CardMaster Local")
                .inner_size(1280.0, 800.0)
                .min_inner_size(1024.0, 700.0)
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
                write!(
                    stream,
                    "HTTP/1.0 {code} Status\r\nContent-Length: {}\r\n\r\n{}",
                    body.len(),
                    body
                )
                .unwrap();
            });
            assert_eq!(status_matches(addr, "expected"), matches);
            server.join().unwrap();
        }
    }
}
