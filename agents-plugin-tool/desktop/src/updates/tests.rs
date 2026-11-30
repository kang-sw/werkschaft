use super::*;
use std::cell::RefCell;

#[test]
fn fixed_commands_and_verified_top_level_origin() {
    let pinned = Url::parse("http://127.0.0.1:52315/").unwrap();
    assert_eq!(
        authorized(true, &pinned.join("/sessions").unwrap(), Some(&pinned)),
        Some(Origin::Dashboard)
    );
    assert_eq!(authorized(false, &pinned, Some(&pinned)), None);
    assert_eq!(authorized(true, &pinned, None), None);
    for source in [
        "http://127.0.0.1:52316/",
        "http://localhost:52315/",
        "tauri://localhost/index.html",
        "http://tauri.localhost/index.html",
        "https://example.com/",
        "blob:http://127.0.0.1:52315/object",
    ] {
        assert_eq!(
            authorized(true, &Url::parse(source).unwrap(), Some(&pinned)),
            None,
            "{source}"
        );
    }
    assert_eq!(
        Command::parse("werkschaft:update:download"),
        Some(Command::Download)
    );
    assert_eq!(
        Command::parse("werkschaft:update:download:https://example.com"),
        None
    );
    assert_eq!(Command::parse("werkschaft:update:skip:1.2.3"), None);
}

// Connected, only the dashboard; disconnected, only the exact recovery
// page. Never both at once.
#[test]
fn the_dashboard_and_recovery_page_gates_are_mutually_exclusive() {
    let pin = Url::parse("http://127.0.0.1:52315/").unwrap();
    let local = local_view(CONNECT_VIEW);
    assert_eq!(authorized(true, &local, None), Some(Origin::Local));
    assert_eq!(authorized(true, &local, Some(&pin)), None);
    assert_eq!(authorized(true, &pin, None), None);
    assert_eq!(authorized(false, &local, None), None);
    for suffix in ["?retry=1", "#retry", "/../python-missing.html"] {
        let source = Url::parse(&format!("{LOCAL_ORIGIN}{CONNECT_VIEW}{suffix}")).unwrap();
        assert_eq!(authorized(true, &source, None), None, "{suffix}");
    }
    for path in ["/python-missing.html", "/strip.html", "/", "/index.htm"] {
        let source = Url::parse(&format!("{LOCAL_ORIGIN}{path}")).unwrap();
        assert_eq!(authorized(true, &source, None), None, "{path}");
    }
    let other = if LOCAL_ORIGIN.starts_with("tauri") {
        "http://tauri.localhost/index.html"
    } else {
        "tauri://localhost/index.html"
    };
    assert_eq!(authorized(true, &Url::parse(other).unwrap(), None), None);
    assert_eq!(page_origin(&local, None).as_deref(), Some(LOCAL_ORIGIN));
    assert_eq!(
        page_origin(&pin, Some(&pin)).as_deref(),
        Some("http://127.0.0.1:52315")
    );
}

#[test]
fn a_recovery_message_needs_the_current_window_and_no_close() {
    let connection = Connection::default();
    let local = local_view(CONNECT_VIEW);
    let epoch = connection.window_epoch();
    assert_eq!(
        admit(&connection, epoch, true, &local, Some(&local)),
        Some(Origin::Local)
    );
    // A subframe, a stale window, and a window that left the page.
    assert_eq!(admit(&connection, epoch, false, &local, Some(&local)), None);
    assert_eq!(admit(&connection, epoch + 1, true, &local, Some(&local)), None);
    let python = local_view(crate::navigation::PYTHON_VIEW);
    assert_eq!(admit(&connection, epoch, true, &local, Some(&python)), None);
    assert_eq!(admit(&connection, epoch, true, &local, None), None);
    connection.closing.store(true, Ordering::Release);
    assert_eq!(admit(&connection, epoch, true, &local, Some(&local)), None);
}

#[test]
fn while_connected_only_the_dashboard_is_admitted_and_never_for_recovery() {
    let connection = Connection::default();
    let daemon = crate::endpoint::Daemon::fixture(7, "0.52.1");
    let pin = daemon.url.clone();
    connection.pin_for_test(daemon);
    let epoch = connection.window_epoch();
    let page = pin.join("/settings").unwrap();
    let local = local_view(CONNECT_VIEW);
    assert_eq!(
        admit(&connection, epoch, true, &page, Some(&page)),
        Some(Origin::Dashboard)
    );
    // The recovery page is not admitted while connected, even as current.
    assert_eq!(admit(&connection, epoch, true, &local, Some(&local)), None);
    // The window left the dashboard after the message was sent.
    assert_eq!(admit(&connection, epoch, true, &page, Some(&local)), None);
    assert_eq!(admit(&connection, epoch, false, &page, Some(&page)), None);
    assert_eq!(
        route(Command::Recovery(Recovery::Retry), Origin::Dashboard),
        Route::Drop
    );
    assert_eq!(
        route(Command::Recovery(Recovery::OpenLogs), Origin::Local),
        Route::Recovery(Recovery::OpenLogs)
    );
    assert_eq!(
        route(Command::Download, Origin::Local),
        Route::Update(Command::Download)
    );
    assert_eq!(
        route(Command::Restart, Origin::Dashboard),
        Route::Update(Command::Restart)
    );
}

#[test]
fn recovery_actions_are_a_fixed_set_the_transports_pass_on() {
    for (message, action) in [
        ("werkschaft:recovery:retry", Recovery::Retry),
        ("werkschaft:recovery:open-logs", Recovery::OpenLogs),
        (
            "werkschaft:recovery:copy-diagnostics",
            Recovery::CopyDiagnostics,
        ),
    ] {
        assert_eq!(Command::parse(message), Some(Command::Recovery(action)));
        assert!(bridged(message), "{message}");
    }
    for message in [
        "werkschaft:recovery:open-logs:/etc",
        "werkschaft:recovery:open",
        "werkschaft:recovery:run:cmd.exe",
        "werkschaft:recovery:",
    ] {
        assert_eq!(Command::parse(message), None, "{message}");
    }
    assert!(bridged("werkschaft:update:stable-return"));
    assert!(!bridged("werkschaft:recovery:copy-diagnostics-and-more-text"));
    assert!(!bridged("werkschaft:notify:x"));
}

struct Item(RefCell<String>);

impl Label for Item {
    fn set_label(&self, text: &str) {
        *self.0.borrow_mut() = text.to_owned();
    }
}

#[test]
fn the_menu_and_tray_items_follow_the_update_state() {
    let items = [
        Item(RefCell::new(CHECK_LABEL.into())),
        Item(RefCell::new(CHECK_LABEL.into())),
    ];
    relabel(&items[..], Some("0.52.1"));
    for item in &items {
        assert_eq!(*item.0.borrow(), "Restart to Update (v0.52.1)");
    }
    relabel(&items[..], None);
    for item in &items {
        assert_eq!(*item.0.borrow(), "Check for Updates…");
    }
    // The tray shows these labels: they name no holder and no daemon.
    for label in [CHECK_LABEL.to_owned(), menu_label(Some("1.2.3"))] {
        assert!(!label.to_lowercase().contains("holder"));
        assert!(!label.to_lowercase().contains("daemon"));
    }
}

struct MockDaemonServer {
    port: u16,
    done: Arc<std::sync::atomic::AtomicBool>,
    requests: Arc<Mutex<Vec<String>>>,
    handle: Option<std::thread::JoinHandle<()>>,
}

impl MockDaemonServer {
    fn start(health_body: &str, hang_health: bool, hang_shutdown: bool) -> Self {
        use std::{
            io::{Read, Write},
            net::TcpListener,
            sync::atomic::AtomicBool,
            thread,
        };
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        listener.set_nonblocking(true).unwrap();
        let done = Arc::new(AtomicBool::new(false));
        let requests = Arc::new(Mutex::new(Vec::new()));
        let done_flag = done.clone();
        let recorded = requests.clone();
        let health = health_body.to_owned();
        let handle = thread::spawn(move || {
            while !done_flag.load(Ordering::Acquire) {
                let Ok((mut stream, _)) = listener.accept() else {
                    thread::sleep(Duration::from_millis(10));
                    continue;
                };
                let _ = stream.set_nonblocking(false);
                let _ = stream.set_read_timeout(Some(Duration::from_millis(500)));
                let mut raw = Vec::new();
                let mut buf = [0u8; 1024];
                loop {
                    match stream.read(&mut buf) {
                        Ok(0) => break,
                        Ok(n) => {
                            raw.extend_from_slice(&buf[..n]);
                            if raw.windows(4).any(|w| w == b"\r\n\r\n") {
                                break;
                            }
                        }
                        Err(_) => break,
                    }
                }
                let text = String::from_utf8_lossy(&raw).to_lowercase();
                recorded.lock().unwrap().push(text.clone());
                let wait_if_hung = || {
                    let start = Instant::now();
                    while !done_flag.load(Ordering::Acquire) && start.elapsed() < Duration::from_secs(6)
                    {
                        thread::sleep(Duration::from_millis(20));
                    }
                };
                let (status, body) = if text.starts_with("get /health ") {
                    if hang_health {
                        wait_if_hung();
                        continue;
                    }
                    ("200 OK", health.as_str())
                } else if text.starts_with("post /shutdown ") {
                    if hang_shutdown {
                        wait_if_hung();
                        continue;
                    }
                    ("202 Accepted", "{}")
                } else {
                    ("404 Not Found", "{}")
                };
                let resp = format!(
                    "HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
                let _ = stream.write_all(resp.as_bytes());
            }
        });
        Self {
            port,
            done,
            requests,
            handle: Some(handle),
        }
    }

    fn finish(mut self) -> Vec<String> {
        self.done.store(true, Ordering::Release);
        if let Some(handle) = self.handle.take() {
            let _ = handle.join();
        }
        self.requests.lock().unwrap().clone()
    }
}

impl Drop for MockDaemonServer {
    fn drop(&mut self) {
        self.done.store(true, Ordering::Release);
        if let Some(handle) = self.handle.take() {
            let _ = handle.join();
        }
    }
}

fn write_endpoint(root: &std::path::Path, port: u16, token: &str) {
    let dash = root.join("dashboard");
    std::fs::create_dir_all(&dash).unwrap();
    std::fs::write(
        dash.join("endpoint.json"),
        format!(r#"{{"port":{port},"pid":12,"token":"{token}"}}"#),
    )
    .unwrap();
}

#[test]
fn update_pre_drain_respects_version_guard_and_never_blocks_install() {
    let token = "b".repeat(64);

    // 1. Running daemon is older (0.54.0 < target 0.54.1): sends daemon-only POST /shutdown with bearer.
    let temp = tempfile::tempdir().unwrap();
    let older = MockDaemonServer::start(
        r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.54.0"}"#,
        false,
        false,
    );
    write_endpoint(temp.path(), older.port, &token);
    let daemon = endpoint::discover_at(temp.path()).unwrap();
    let connection = Connection::default();
    connection.pin_for_test(daemon);
    let order = RefCell::new(Vec::new());
    let outcome = apply_update_with(
        || {
            pre_drain_daemon(&connection, "0.54.1");
            order.borrow_mut().push("pre_drain");
        },
        || {
            order.borrow_mut().push("install");
            Ok(())
        },
        || order.borrow_mut().push("restart"),
    );
    assert_eq!(outcome, None);
    assert_eq!(*order.borrow(), ["pre_drain", "install", "restart"]);
    let seen = older.finish();
    let shutdowns: Vec<_> = seen
        .iter()
        .filter(|req| req.starts_with("post /shutdown"))
        .collect();
    assert_eq!(shutdowns.len(), 1, "expected POST /shutdown: {seen:?}");
    assert!(shutdowns[0].starts_with("post /shutdown "));
    assert!(!shutdowns[0].contains("/shutdown/all"));
    assert!(shutdowns[0].contains(&format!("authorization: bearer {token}")));

    // 2. Prerelease upgrade (0.54.1-dev < target 0.54.1) and unversioned daemon also drain.
    for health in [
        r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.54.1-dev"}"#,
        r#"{"service":"ws-dashboard","pid":12,"started_at":"s"}"#,
    ] {
        let dir = tempfile::tempdir().unwrap();
        let server = MockDaemonServer::start(health, false, false);
        write_endpoint(dir.path(), server.port, &token);
        let conn = Connection::default();
        conn.pin_for_test(endpoint::discover_at(dir.path()).unwrap());
        pre_drain_daemon(&conn, "0.54.1");
        let reqs = server.finish();
        assert!(
            reqs.iter().any(|req| req.starts_with("post /shutdown ")),
            "expected drain for {health}: {reqs:?}"
        );
    }

    // 3. Strictly newer running daemon (0.55.0 > target 0.54.1, and release 0.54.1 > target 0.54.1-dev)
    // must NOT receive POST /shutdown, even if a pinned handle initially saw an older version.
    for (health, target) in [
        (
            r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.55.0"}"#,
            "0.54.1",
        ),
        (
            r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.54.1"}"#,
            "0.54.1-dev",
        ),
    ] {
        let dir = tempfile::tempdir().unwrap();
        let server = MockDaemonServer::start(health, false, false);
        write_endpoint(dir.path(), server.port, &token);
        let conn = Connection::default();
        conn.pin_for_test(endpoint::discover_at(dir.path()).unwrap());
        pre_drain_daemon(&conn, target);
        let reqs = server.finish();
        assert!(
            reqs.iter().any(|req| req.starts_with("get /health ")),
            "expected /health check: {reqs:?}"
        );
        assert!(
            !reqs.iter().any(|req| req.contains("/shutdown")),
            "newer daemon ({health}) must not be shut down for update {target}: {reqs:?}"
        );
    }

    // Also verify a stale pinned handle (0.54.0) respects live /health (0.55.0) and skips shutdown.
    let dir = tempfile::tempdir().unwrap();
    let newer_live = MockDaemonServer::start(
        r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.55.0"}"#,
        false,
        false,
    );
    write_endpoint(dir.path(), newer_live.port, &token);
    let mut stale_pin = endpoint::discover_at(dir.path()).unwrap();
    stale_pin.version = "0.54.0".to_owned();
    let conn = Connection::default();
    conn.pin_for_test(stale_pin);
    pre_drain_daemon(&conn, "0.54.1");
    let reqs = newer_live.finish();
    assert!(!reqs.iter().any(|req| req.contains("/shutdown")));

    // 4. Hung /shutdown or hung /health server returns within the bounded 2s timeout without blocking install.
    for (hang_health, hang_shutdown) in [(false, true), (true, false)] {
        let dir = tempfile::tempdir().unwrap();
        let live_or_hung = MockDaemonServer::start(
            r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.54.0"}"#,
            false,
            hang_shutdown,
        );
        write_endpoint(dir.path(), live_or_hung.port, &token);
        let conn = Connection::default();
        conn.pin_for_test(endpoint::discover_at(dir.path()).unwrap());
        let target_server = if hang_health {
            drop(live_or_hung);
            let hung = MockDaemonServer::start(
                r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.54.0"}"#,
                true,
                false,
            );
            write_endpoint(dir.path(), hung.port, &token);
            hung
        } else {
            live_or_hung
        };
        let started = Instant::now();
        let mut restarted = false;
        let outcome = apply_update_with(
            || pre_drain_daemon(&conn, "0.54.1"),
            || Ok(()),
            || restarted = true,
        );
        let elapsed = started.elapsed();
        let reqs = target_server.finish();
        assert_eq!(outcome, None);
        assert!(restarted);
        assert!(
            elapsed < Duration::from_secs(4),
            "hung server exceeded bounded timeout ({elapsed:?}); reqs={reqs:?}"
        );
        if hang_shutdown {
            assert!(reqs.iter().any(|req| req.starts_with("post /shutdown ")));
        } else {
            assert!(!reqs.iter().any(|req| req.contains("/shutdown")));
        }
    }

    // 5. Unreachable synthetic fixture never blocks or aborts install + restart.
    let unreachable = Connection::default();
    unreachable.pin_for_test(endpoint::Daemon::fixture(99, "0.53.0"));
    let mut restarted = false;
    let outcome = apply_update_with(
        || pre_drain_daemon(&unreachable, "0.54.1"),
        || Ok(()),
        || restarted = true,
    );
    assert_eq!(outcome, None);
    assert!(restarted);

    // 6. Install failure skips restart.
    let mut restarted_on_err = false;
    let outcome = apply_update_with(|| {}, || Err(()), || restarted_on_err = true);
    assert!(outcome.is_some());
    assert!(!restarted_on_err);
}
