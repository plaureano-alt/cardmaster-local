use std::{
    io::{self, BufRead, BufReader, Read, Write},
    net::{SocketAddr, TcpStream},
    path::PathBuf,
    process::{Child, Command, Stdio},
    sync::{mpsc, Mutex},
    thread,
    time::{Duration, Instant},
};
use tauri::{Manager, WebviewUrl, WebviewWindowBuilder};

fn readiness_url(line: &str) -> Result<String, String> {
    let value: serde_json::Value = serde_json::from_str(line).map_err(|e| e.to_string())?;
    let port = value["port"]
        .as_u64()
        .filter(|p| (1..=65535).contains(p))
        .ok_or("invalid port")?;
    let url = format!("http://127.0.0.1:{port}");
    if value["ready"] != true || value["url"].as_str() != Some(url.as_str()) {
        return Err("invalid readiness".into());
    }
    Ok(url)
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

fn start_sidecar(path: PathBuf) -> Result<(Sidecar, String), Box<dyn std::error::Error>> {
    let mut child = Sidecar(
        Command::new(path)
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
    let port: u16 = url.rsplit(':').next().ok_or("missing port")?.parse()?;
    let addr = SocketAddr::from(([127, 0, 0, 1], port));
    let deadline = Instant::now() + Duration::from_secs(15);
    loop {
        if let Ok(mut stream) = TcpStream::connect_timeout(&addr, Duration::from_millis(300)) {
            let _ = stream.set_read_timeout(Some(Duration::from_millis(500)));
            if stream
                .write_all(b"GET /api/local/status HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n")
                .is_ok()
            {
                let mut status = String::new();
                if BufReader::new(stream).read_line(&mut status).is_ok()
                    && (status.starts_with("HTTP/1.0 200 ") || status.starts_with("HTTP/1.1 200 "))
                {
                    return Ok((child, url));
                }
            }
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

fn main() {
    let app = tauri::Builder::default()
        .setup(|app| {
            let (sidecar, url) = start_sidecar(sidecar_path(app)?)?;
            app.manage(Mutex::new(Some(sidecar)));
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
            if let Some(state) = app.try_state::<Mutex<Option<Sidecar>>>() {
                if let Ok(mut child) = state.lock() {
                    child.take();
                }
            }
        }
    });
}

#[cfg(test)]
mod tests {
    use super::{readiness_url, start_sidecar};
    use std::{net::TcpListener, net::TcpStream, path::PathBuf, time::Duration};

    #[test]
    fn readiness_requires_matching_loopback_url_and_valid_port() {
        assert_eq!(
            readiness_url(
                r#"{"ready":true,"port":4321,"url":"http://127.0.0.1:4321","lan_urls":[]}"#
            )
            .unwrap(),
            "http://127.0.0.1:4321"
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
        let (sidecar, url) = start_sidecar(path).expect("sidecar must start");
        let port = url.rsplit(':').next().unwrap().parse::<u16>().unwrap();
        assert_ne!(port, 8765);
        let addr = ([127, 0, 0, 1], port).into();
        assert!(TcpStream::connect_timeout(&addr, Duration::from_millis(500)).is_ok());
        drop(sidecar);
        assert!(TcpStream::connect_timeout(&addr, Duration::from_millis(500)).is_err());
        drop(occupied);
    }
}
