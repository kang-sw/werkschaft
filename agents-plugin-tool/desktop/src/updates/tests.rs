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

#[test]
fn update_pre_drain_hits_daemon_only_shutdown_and_never_blocks_install() {
    use std::{
        io::{Read, Write},
        net::TcpListener,
        thread,
    };
    let temp = tempfile::tempdir().unwrap();
    let dash = temp.path().join("dashboard");
    std::fs::create_dir_all(&dash).unwrap();
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let token = "b".repeat(64);
    let health = r#"{"service":"ws-dashboard","pid":12,"started_at":"s","version":"0.54.0"}"#;
    let server = thread::spawn(move || {
        let mut seen = Vec::new();
        for (status, body) in [("200 OK", health), ("200 OK", health), ("202 Accepted", "{}")] {
            let (mut stream, _) = listener.accept().unwrap();
            let mut buf = [0u8; 1024];
            let n = stream.read(&mut buf).unwrap();
            seen.push(String::from_utf8_lossy(&buf[..n]).to_lowercase());
            let resp = format!(
                "HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(resp.as_bytes());
        }
        seen
    });
    std::fs::write(
        dash.join("endpoint.json"),
        format!(r#"{{"port":{port},"pid":12,"token":"{token}"}}"#),
    )
    .unwrap();
    let daemon = endpoint::discover_at(temp.path()).unwrap();
    let connection = Connection::default();
    connection.pin_for_test(daemon);
    let order = RefCell::new(Vec::new());
    let outcome = apply_update_with(
        || {
            pre_drain_daemon(&connection);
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
    let seen = server.join().unwrap();
    assert!(seen[2].starts_with("post /shutdown "));
    assert!(!seen[2].contains("/shutdown/all"));

    // Unreachable daemon must never block or abort install + restart.
    let unreachable = Connection::default();
    unreachable.pin_for_test(endpoint::Daemon::fixture(99, "0.53.0"));
    let mut restarted = false;
    let outcome = apply_update_with(
        || pre_drain_daemon(&unreachable),
        || Ok(()),
        || restarted = true,
    );
    assert_eq!(outcome, None);
    assert!(restarted);

    // Install failure skips restart.
    let mut restarted_on_err = false;
    let outcome = apply_update_with(|| {}, || Err(()), || restarted_on_err = true);
    assert!(outcome.is_some());
    assert!(!restarted_on_err);
}
