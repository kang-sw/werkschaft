use super::*;
use tauri::{test::{mock_app, MockRuntime}, webview::WebviewWindowBuilder};

fn url(raw: &str) -> Url {
    Url::parse(raw).unwrap()
}

fn bounds() -> Bounds {
    Bounds { x: 10.0, y: 20.0, w: 300.0, h: 200.0 }
}

#[test]
fn a_page_zoom_and_the_dashboards_offset_place_the_child_in_window_pixels() {
    let at = place(bounds(), 1.0, (0.0, 0.0));
    assert_eq!(at, Placed { x: 10.0, y: 20.0, w: 300.0, h: 200.0 });
    let at = place(bounds(), 1.25, (0.0, 32.0));
    assert_eq!(at, Placed { x: 12.5, y: 57.0, w: 375.0, h: 250.0 });
    // A broken zoom never moves a child off its card.
    for zoom in [0.0, -1.0, f64::NAN, f64::INFINITY] {
        assert_eq!(place(bounds(), zoom, (0.0, 0.0)).x, 10.0);
    }
    assert!(!place(Bounds { x: 0.0, y: 0.0, w: 0.0, h: 40.0 }, 1.0, (0.0, 0.0)).usable());
    assert!(at.usable());
}

#[test]
fn only_the_main_windows_pinned_top_page_at_the_current_epoch_is_heard() {
    let pin = url("http://127.0.0.1:49015/");
    let page = url("http://127.0.0.1:49015/s/abc");
    assert!(authorized(close::MAIN_WINDOW, 2, 2, &page, Some(&pin)));
    assert!(!authorized(close::MAIN_WINDOW, 3, 2, &page, Some(&pin)), "stale epoch");
    assert!(!authorized(close::MAIN_WINDOW, 2, 2, &page, None), "no pin");
    // A child's page, whatever it claims, is neither the main window nor the origin.
    let child = url("https://example.com/");
    assert!(!authorized("ws-browser-1", 2, 2, &page, Some(&pin)));
    assert!(!authorized(close::MAIN_WINDOW, 2, 2, &child, Some(&pin)));
    assert!(!authorized("secondary-1", 2, 2, &page, Some(&pin)));
    assert!(!authorized(close::MAIN_WINDOW, 2, 2, &url("http://127.0.0.1:49016/"), Some(&pin)));
}

#[test]
fn the_state_script_reaches_only_the_pinned_top_frame() {
    let script = state_script("http://127.0.0.1:49015", &json!({ "id": "c1", "title": "</script>" }));
    assert!(script.starts_with(
        "if (window === window.top && location.origin === \"http://127.0.0.1:49015\") window.__werkschaftBrowserState?.("
    ));
    assert!(script.contains("\"id\":\"c1\""));
    assert_eq!(clip(&"é".repeat(300), MAX_TITLE).chars().count(), MAX_TITLE);
}

// The ACL matches a command's capability by the webview label or the
// window label (tauri ipc/authority.rs). A child is a webview of the main
// window, so a capability naming the window matches it by window label: it
// must grant nothing. The strip capability names its own webview.
#[test]
fn child_holds_no_permission() {
    let config: serde_json::Value =
        serde_json::from_str(include_str!("../../tauri.conf.json")).unwrap();
    assert_eq!(config["app"]["withGlobalTauri"], false);
    let label = format!("{LABEL_PREFIX}1");
    let names = |capability: &Value, key: &str| -> Vec<String> {
        capability[key]
            .as_array()
            .map(|list| list.iter().map(|item| item.as_str().unwrap().to_owned()).collect())
            .unwrap_or_default()
    };
    let glob = |pattern: &str, text: &str| match pattern.strip_suffix('*') {
        Some(prefix) => text.starts_with(prefix),
        None => pattern == text,
    };
    for capability in config["app"]["security"]["capabilities"].as_array().unwrap() {
        let by_webview = names(capability, "webviews").iter().any(|p| glob(p, &label));
        let by_window = names(capability, "windows").iter().any(|p| glob(p, close::MAIN_WINDOW));
        if by_webview || by_window {
            assert!(
                capability["permissions"].as_array().unwrap().is_empty(),
                "{} would grant a browser child a permission",
                capability["identifier"]
            );
            // Nor may a remote page be given the window's capability.
            assert!(capability.get("remote").is_none());
        }
        assert!(!by_webview, "a capability names the browser children");
    }
    // The only commands the app declares are the strip's, granted by label.
    let build = include_str!("../../build.rs");
    assert!(!build.contains(LABEL_PREFIX));
}

fn worker(profile: Result<Profile, Unavailable>) -> (Worker<MockRuntime>, Receiver<Job<MockRuntime>>) {
    let (jobs, inbox) = mpsc::channel();
    (Worker::new(Arc::new(Connection::default()), jobs, profile), inbox)
}

fn pinned() -> Arc<Connection> {
    let connection = Arc::new(Connection::default());
    connection.pin_for_test(crate::endpoint::Daemon::fixture(7, "0.52.1"));
    connection
}

fn owner(app: &tauri::App<MockRuntime>) -> Owner<MockRuntime> {
    let window = WebviewWindowBuilder::new(app, close::MAIN_WINDOW, WebviewUrl::App("index.html".into()))
        .build()
        .unwrap();
    Owner { window, epoch: 0, origin: "http://127.0.0.1:49015".into() }
}

fn open(worker: &mut Worker<MockRuntime>, owner: &Owner<MockRuntime>, id: &str, page: &str) {
    worker.request(
        owner,
        Request::Open { id: id.into(), url: page.into(), bounds: bounds(), visible: true },
    );
}

/// A worker with a pinned connection and an isolated profile, or `None` where
/// the system gives children no store of their own.
fn ready() -> Option<(Worker<MockRuntime>, Receiver<Job<MockRuntime>>)> {
    let profile = profile::resolve(Some(std::env::temp_dir().as_path())).ok()?;
    let (mut worker, inbox) = worker(Ok(profile));
    worker.connection = pinned();
    Some((worker, inbox))
}

#[test]
fn at_most_three_children_live_and_the_fourth_closes_the_least_recently_used() {
    let Some((mut worker, _inbox)) = ready() else {
        return; // This system gives children no isolated store, so none opens.
    };
    let app = mock_app();
    let owner = owner(&app);
    for id in ["a", "b", "c"] {
        open(&mut worker, &owner, id, "https://example.com/");
    }
    assert_eq!(worker.pool.ids(), ["a", "b", "c"]);
    // Using `a` makes `b` the oldest.
    worker.request(&owner, Request::SetVisible { id: "a".into(), visible: true });
    open(&mut worker, &owner, "d", "https://example.org/");
    assert_eq!(worker.pool.len(), 3);
    assert!(!worker.pool.contains("b"));
    assert!(worker.pool.contains("a") && worker.pool.contains("d"));
    // The labels are the browser's own, and never the dashboard's.
    for id in worker.pool.ids() {
        let label = worker.pool.peek(&id).unwrap().label.clone();
        assert!(label.starts_with(LABEL_PREFIX) && label != close::MAIN_WINDOW);
    }
    // Re-opening a live id reuses it; closing frees the place.
    open(&mut worker, &owner, "a", "https://example.net/");
    assert_eq!(worker.pool.len(), 3);
    worker.request(&owner, Request::Close { id: "a".into() });
    assert_eq!(worker.pool.len(), 2);
    worker.handle(Job::CloseAll);
    assert_eq!(worker.pool.len(), 0);
}

#[test]
fn a_child_remembers_the_normalized_url_the_engine_loads() {
    let Some((mut worker, _inbox)) = ready() else {
        return;
    };
    let app = mock_app();
    let owner = owner(&app);
    open(&mut worker, &owner, "a", "HTTPS://Example.COM:443/a b");
    assert_eq!(worker.pool.peek("a").unwrap().url, "https://example.com/a%20b");
}

#[test]
fn a_refused_url_or_an_old_system_opens_no_child() {
    let app = mock_app();
    let owner = owner(&app);
    let (mut worker, _inbox) = worker(Err(Unavailable::OldSystem));
    worker.connection = pinned();
    open(&mut worker, &owner, "a", "https://example.com/");
    assert_eq!(worker.pool.len(), 0, "no isolated store, no child");
    if let Ok(profile) = profile::resolve(Some(std::env::temp_dir().as_path())) {
        worker.profile = Ok(profile);
        for page in [
            "http://127.0.0.1:3000/",
            "http://localhost/",
            "http://127.0.0.1:49015/",
            "file:///etc/passwd",
            "javascript:alert(1)",
            "http://192.168.0.1/",
        ] {
            open(&mut worker, &owner, "a", page);
            assert_eq!(worker.pool.len(), 0, "{page}");
        }
    }
}

#[test]
fn a_request_of_an_earlier_page_is_dropped() {
    let Some((mut worker, _inbox)) = ready() else {
        return;
    };
    let app = mock_app();
    let mut stale = owner(&app);
    stale.epoch = worker.connection.window_epoch() + 1;
    worker.handle(Job::Request(
        stale,
        Request::Open { id: "a".into(), url: "https://example.com/".into(), bounds: bounds(), visible: true },
    ));
    assert_eq!(worker.pool.len(), 0);
}

#[test]
fn a_child_hidden_for_the_idle_time_is_closed_and_one_shown_again_is_kept() {
    let Some((mut worker, _inbox)) = ready() else {
        return;
    };
    let app = mock_app();
    let owner = owner(&app);
    open(&mut worker, &owner, "a", "https://example.com/");
    open(&mut worker, &owner, "b", "https://example.org/");
    let start = Instant::now();
    // A shown child never idles, however long the sweep runs.
    worker.sweep(start + IDLE_TTL * 3);
    assert_eq!(worker.pool.ids(), ["a", "b"]);

    worker.request(&owner, Request::SetVisible { id: "a".into(), visible: false });
    let hidden = worker.pool.peek("a").unwrap().idle_since.expect("the clock starts when it hides");
    // A brief hide (a popover, a toast) is not enough.
    worker.sweep(hidden + IDLE_TTL - Duration::from_secs(1));
    assert!(worker.pool.contains("a"));
    // Showing it cancels the clock at once, so a later sweep finds it shown.
    worker.request(&owner, Request::SetVisible { id: "a".into(), visible: true });
    assert!(worker.pool.peek("a").unwrap().idle_since.is_none());
    worker.sweep(hidden + IDLE_TTL * 2);
    assert!(worker.pool.contains("a"), "re-shown before the end");

    // Hidden again, the time counts from the new hide.
    worker.request(&owner, Request::SetVisible { id: "a".into(), visible: false });
    let again = worker.pool.peek("a").unwrap().idle_since.unwrap();
    worker.sweep(again + IDLE_TTL);
    assert_eq!(worker.pool.ids(), ["b"], "closed after the idle time; the shown one stays");
}

#[test]
fn a_child_of_an_unusable_box_counts_as_hidden() {
    let Some((mut worker, _inbox)) = ready() else {
        return;
    };
    let app = mock_app();
    let owner = owner(&app);
    open(&mut worker, &owner, "a", "https://example.com/");
    worker.request(&owner, Request::SetBounds { id: "a".into(), bounds: Bounds { x: 0.0, y: 0.0, w: 0.0, h: 0.0 } });
    let since = worker.pool.peek("a").unwrap().idle_since.expect("a zero box hides it");
    worker.sweep(since + IDLE_TTL);
    assert!(!worker.pool.contains("a"));
}

// Hiding the window to the tray hides its children without a word to the
// page, so the sweep reads the window itself. (The mock runtime does not track
// window visibility, so the rule is tested apart from the window.)
#[test]
fn a_hidden_or_minimized_window_shows_its_children_to_nobody() {
    assert!(seen_in_window(true, false));
    assert!(!seen_in_window(false, false), "hidden to the tray");
    assert!(!seen_in_window(true, true), "minimized");
    assert!(!seen_in_window(false, true));
    let app = mock_app();
    assert!(window_shown(&owner(&app).window), "an unreadable window counts as shown");
}

#[test]
fn a_child_is_shown_or_hidden_only_when_that_changes() {
    let Some((mut worker, _inbox)) = ready() else {
        return;
    };
    let app = mock_app();
    let owner = owner(&app);
    open(&mut worker, &owner, "a", "https://example.com/");
    assert_eq!(worker.pool.peek("a").unwrap().shown, Some(true), "applied once at open");
    let child = worker.pool.peek_mut("a").unwrap();
    assert_eq!(apply_visibility(child, Instant::now()), None, "already shown: no show again");
    worker.request(&owner, Request::SetBounds { id: "a".into(), bounds: Bounds { x: 1.0, ..bounds() } });
    assert_eq!(worker.pool.peek("a").unwrap().shown, Some(true));
    let child = worker.pool.peek_mut("a").unwrap();
    child.visible = false;
    assert_eq!(apply_visibility(child, Instant::now()), Some(false), "the hide is applied");
    assert_eq!(apply_visibility(child, Instant::now()), None, "once");
    assert!(child.idle_since.is_some(), "the idle clock runs whether or not the webview is touched");
    worker.request(&owner, Request::SetVisible { id: "a".into(), visible: true });
    assert_eq!(worker.pool.peek("a").unwrap().shown, Some(true));
    assert!(worker.pool.peek("a").unwrap().idle_since.is_none());
}

#[test]
fn a_burst_of_placements_coalesces_between_structural_jobs() {
    let app = mock_app();
    let owner = owner(&app);
    let request = |r: Request| Job::<MockRuntime>::Request(owner.clone(), r);
    let at = |x: f64| Request::SetBounds { id: "a".into(), bounds: Bounds { x, ..bounds() } };
    let jobs = vec![
        request(at(1.0)),
        request(Request::SetVisible { id: "a".into(), visible: false }),
        request(at(2.0)),
        request(Request::SetVisible { id: "a".into(), visible: true }),
        request(Request::Reload { id: "a".into() }),
        request(at(3.0)),
        Job::CloseAll,
        request(at(4.0)),
        request(at(5.0)),
    ];
    let kept: Vec<String> = batch::coalesce(jobs, Job::slot)
        .into_iter()
        .map(|job| match job {
            Job::Request(_, Request::SetBounds { bounds, .. }) => format!("bounds {}", bounds.x),
            Job::Request(_, Request::SetVisible { visible, .. }) => format!("visible {visible}"),
            Job::Request(_, request) => format!("fence {}", request.id()),
            Job::CloseAll => "close all".into(),
            _ => "other".into(),
        })
        .collect();
    assert_eq!(kept, ["bounds 2", "visible true", "fence a", "bounds 3", "close all", "bounds 5"]);
}

#[test]
fn drain_takes_what_queued_up_and_never_more_than_a_batch() {
    let (send, inbox) = mpsc::channel();
    for n in 1..=3 {
        send.send(n).unwrap();
    }
    assert_eq!(drain(0, &inbox), [0, 1, 2, 3]);
    for n in 0..BATCH + 10 {
        send.send(n).unwrap();
    }
    assert_eq!(drain(0, &inbox).len(), BATCH);
    assert_eq!(drain(0, &inbox).len(), 12, "the 11 left wait for the next batch");
}

// A window-level focus activates the app on macOS: the isolated browser never
// asks for one, only the guarded webview refocus.
#[test]
fn the_browser_never_focuses_the_window() {
    let source = include_str!("../browser.rs");
    assert!(!source.contains("chrome::focus("));
    assert!(!source.contains("window.set_focus("));
    assert!(source.contains("chrome::refocus("));
}

#[test]
fn an_open_is_a_fence_for_every_child() {
    let source = include_str!("../browser.rs");
    assert!(source.contains("Request::Open { .. }) => batch::Slot::FenceAll"));
}

#[test]
fn a_history_move_is_looked_at_again_only_after_it_settles() {
    let Some((mut worker, _inbox)) = ready() else {
        return;
    };
    let now = Instant::now();
    worker.due.push((now + SETTLE, "gone".into(), "ws-browser-9".into()));
    worker.settle(now);
    assert_eq!(worker.due.len(), 1, "too early");
    worker.settle(now + SETTLE);
    assert!(worker.due.is_empty(), "the check ran and was dropped");
}
