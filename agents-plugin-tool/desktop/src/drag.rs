// Native drag-out of the file explorer's rows (dashboard `files-dnd.js`): the
// main window's pinned dashboard page invokes
// `window.wsDaemonNativeDrag.start(ticket)`, which posts a bounded request over
// the top-frame bridge (drag-bridge.js); the shell begins an OS drag session
// (macOS `NSDraggingSession`, macos/drag.rs; Windows `DoDragDrop` with a
// `CF_HDROP` payload, windows_drag.rs) over real files, so Finder, Explorer,
// Slack, VS Code and any other native target receive them as a copy. The
// answer goes back only to the pinned top frame when the session is over.
//
// Why a path can never come from the page. The page's request carries a
// ticket and nothing else. The ticket was issued by the daemon's
// `fs/drag-prepare` route after the same gate `fs/clipboard-copy` applies to
// every path: this machine's browser (localViewer), the daemon's own Origin,
// containment in the session's root or the picked browsing root both lexically
// and through every symlink, and the sensitive-path denylist as written and as
// resolved. The shell redeems the ticket itself (`Daemon::drag_paths`, over
// loopback with the browser credential, the daemon's Origin and the endpoint
// bearer, which the page never holds, so the page cannot redeem a ticket and
// read host paths); the daemon checks the entries again as they stand and
// answers the resolved paths once.
// Only what the daemon answered reaches the OS API, after one more local check
// here (absolute, existing, bounded). A script in the page, or any other frame
// or window, can therefore only ask for a drag of entries the daemon would have
// put on the clipboard; it cannot name `/etc/passwd`, a `..` path, a symlink
// out of the workspace, or a denied credential folder, because it never
// supplies a path, and a ticket it makes up is unknown to the daemon.
//
// Copy only: both platforms offer the copy operation and no other, so a drop
// never moves or deletes the workspace's file.

use std::{
    path::PathBuf,
    sync::{
        atomic::{AtomicU64, Ordering},
        Arc, Mutex,
    },
    time::{Duration, Instant},
};

use serde::Deserialize;
use serde_json::json;
use tauri::{AppHandle, Manager, WebviewWindow};
use url::Url;

use crate::{
    capture, chrome, close,
    navigation::{destination, Destination},
    shell::Connection,
};

const SCRIPT: &str = include_str!("drag-bridge.js");
pub const PREFIX: &str = "werkschaft:drag:";
/// The longest request message the drag bridge accepts, in bytes.
pub const MAX_MESSAGE: usize = 160;
/// The daemon's cap on one drag's paths (`fsClipboardMax`).
pub const MAX_PATHS: usize = 500;
const TICKET_LEN: usize = 32;

/// The longest a drag may hold the in-flight slot. A person drags for seconds;
/// a session that outlives this has lost its end callback (AppKit never called
/// `ended:`), and the slot is taken over rather than wedged until a restart.
const MAX_DRAG: Duration = Duration::from_secs(120);

/// Who holds the in-flight slot, since when, and in which window generation.
struct Slot {
    token: u64,
    since: Instant,
    epoch: usize,
}

pub struct Dragger {
    connection: Arc<Connection>,
    in_flight: Mutex<Option<Slot>>,
    next_token: AtomicU64,
}

impl Dragger {
    pub fn new(connection: Arc<Connection>) -> Self {
        Self {
            connection,
            in_flight: Mutex::new(None),
            next_token: AtomicU64::new(1),
        }
    }

    /// Takes the single in-flight drag slot; `None` while a live drag runs.
    /// A slot held past `MAX_DRAG`, or from an earlier window generation
    /// (`epoch`: the page that began it is gone), is stale and is taken over;
    /// the guard of the drag it belonged to then frees nothing.
    fn try_acquire(self: &Arc<Self>, epoch: usize) -> Option<InFlightGuard> {
        self.try_acquire_at(epoch, Instant::now())
    }

    fn try_acquire_at(self: &Arc<Self>, epoch: usize, now: Instant) -> Option<InFlightGuard> {
        let mut slot = self.in_flight.lock().unwrap_or_else(|e| e.into_inner());
        if let Some(held) = slot.as_ref() {
            let live = held.epoch == epoch && now.saturating_duration_since(held.since) < MAX_DRAG;
            if live {
                return None;
            }
        }
        let token = self.next_token.fetch_add(1, Ordering::Relaxed);
        *slot = Some(Slot {
            token,
            since: now,
            epoch,
        });
        Some(InFlightGuard {
            dragger: Arc::clone(self),
            token,
        })
    }
}

/// Holds the slot until dropped: when the drag is over, or never began. It
/// frees the slot only if the slot is still its own.
pub struct InFlightGuard {
    dragger: Arc<Dragger>,
    token: u64,
}

impl Drop for InFlightGuard {
    fn drop(&mut self) {
        let mut slot = self
            .dragger
            .in_flight
            .lock()
            .unwrap_or_else(|e| e.into_inner());
        if slot.as_ref().is_some_and(|held| held.token == self.token) {
            *slot = None;
        }
    }
}

pub fn manage(app: &AppHandle, connection: Arc<Connection>) {
    app.manage(Arc::new(Dragger::new(connection)));
}

/// One drag request posted by the dashboard page.
#[derive(Debug, PartialEq, Eq)]
pub struct DragRequest {
    pub id: u64,
    pub ticket: String,
}

pub fn parse(message: &str) -> Option<DragRequest> {
    #[derive(Deserialize)]
    #[serde(deny_unknown_fields)]
    struct Payload {
        id: u64,
        ticket: String,
    }
    if message.len() > MAX_MESSAGE {
        return None;
    }
    let payload: Payload = serde_json::from_str(message.strip_prefix(PREFIX)?).ok()?;
    let lower_hex = |b: u8| b.is_ascii_digit() || (b'a'..=b'f').contains(&b);
    (payload.id > 0 && payload.ticket.len() == TICKET_LEN && payload.ticket.bytes().all(lower_hex))
        .then_some(DragRequest {
            id: payload.id,
            ticket: payload.ticket,
        })
}

/// The paths the daemon answered, as the OS API may take them: at least one,
/// at most the daemon's cap, each absolute, free of NUL, and naming an
/// existing entry now. Anything else refuses the whole drag.
pub fn checked_paths(paths: Vec<String>) -> Result<Vec<PathBuf>, &'static str> {
    if paths.is_empty() || paths.len() > MAX_PATHS {
        return Err("ticket_refused");
    }
    paths
        .into_iter()
        .map(|text| {
            let path = PathBuf::from(&text);
            (!text.contains('\0') && path.is_absolute() && path.exists())
                .then_some(path)
                .ok_or("ticket_refused")
        })
        .collect()
}

/// The `DROPFILES` header and path list of a `CF_HDROP` payload, wide
/// (UTF-16LE): the 20-byte header (`pFiles` 20, a zero point, `fNC` 0, `fWide`
/// 1), each path and a NUL, and a closing NUL. A path that is empty or holds a
/// NUL would end the list early and is left out. This is the layout
/// `buildDropFilesUTF16` writes for the clipboard (fs_clipboard_windows.go).
#[cfg(any(windows, test))]
pub fn drop_files_utf16(paths: &[String]) -> Vec<u8> {
    let mut out = vec![0u8; 20];
    out[0] = 20;
    out[16] = 1;
    for path in paths.iter().filter(|p| !p.is_empty() && !p.contains('\0')) {
        for unit in path.encode_utf16().chain(std::iter::once(0)) {
            out.extend_from_slice(&unit.to_le_bytes());
        }
    }
    out.extend_from_slice(&[0, 0]);
    out
}

fn answer_script(origin: &str, id: u64, result: Result<(), &str>) -> String {
    let origin = json!(origin);
    let payload = match result {
        Ok(()) => json!({ "ok": true }),
        Err(error) => json!({ "ok": false, "error": error }),
    };
    format!(
        "if (window === window.top && location.origin === {origin}) window.__werkschaftDragResult?.({id}, {payload});"
    )
}

/// Answers the page, from a worker: the answer can be sent from inside a
/// native callback, where `eval` must not run (`chrome::queue`).
fn answer(window: &WebviewWindow, origin: &str, id: u64, result: Result<(), &str>) {
    let script = answer_script(origin, id, result);
    chrome::queue(window, move |target| {
        let _ = target.eval(script);
    });
}

/// Installs the drag bridge in the main window's pinned dashboard page.
pub fn inject(window: &WebviewWindow, source: &Url) {
    let Some(dragger) = window.try_state::<Arc<Dragger>>() else {
        return;
    };
    let pin = dragger.connection.pinned_url();
    if !close::checks_draft(window.label())
        || destination(source, pin.as_ref()) != Destination::Dashboard
    {
        return;
    }
    let origin = json!(source.origin().ascii_serialization());
    let _ = window.eval(format!(
        "(() => {{ {SCRIPT}\ninstallWerkschaftDragBridge({origin}); }})()"
    ));
}

/// The request id of a message `parse` refused, when it names one: the answer
/// to a malformed request still has to settle the page's promise.
fn loose_id(message: &str) -> Option<u64> {
    if message.len() > MAX_MESSAGE {
        return None;
    }
    let value: serde_json::Value = serde_json::from_str(message.strip_prefix(PREFIX)?).ok()?;
    value.get("id")?.as_u64().filter(|id| *id > 0)
}

/// Handles a drag bridge message from the main window's top frame at `source`.
///
/// Every message from the authorized frame is answered, a refusal as well as a
/// drag, so the page never waits on a request it was told nothing about. A
/// message from any other frame, window or page is not answered: there is no
/// trusted page to tell (the bridge's own timeout settles its promise).
pub fn receive(window: WebviewWindow, epoch: usize, source: Url, message: &str) {
    let Some(dragger) = window.try_state::<Arc<Dragger>>() else {
        return;
    };
    let dragger = dragger.inner().clone();
    let pin = dragger.connection.pinned_url();
    let window_epoch = dragger.connection.window_epoch();
    if !capture::authorized(window.label(), window_epoch, epoch, &source, pin.as_ref()) {
        return;
    }
    // Authorized: the frame is the pinned page's, so its origin is the pin's.
    let origin = source.origin().ascii_serialization();
    let Some(request) = parse(message) else {
        if let Some(id) = loose_id(message) {
            answer(&window, &origin, id, Err("bad_request"));
        }
        return;
    };
    let Some(guard) = dragger.try_acquire(window_epoch) else {
        answer(&window, &origin, request.id, Err("busy"));
        return;
    };
    let Some(daemon) = dragger.connection.pinned_daemon() else {
        answer(&window, &origin, request.id, Err("drag_unavailable"));
        return;
    };
    // The redeem is a round trip to the daemon; the message handler returns first.
    std::thread::spawn(move || {
        let paths = daemon
            .drag_paths(&request.ticket)
            .map_err(|_| "ticket_refused")
            .and_then(checked_paths);
        let paths = match paths {
            Ok(paths) => paths,
            Err(code) => {
                answer(&window, &origin, request.id, Err(code));
                return;
            }
        };
        let target = window.clone();
        let reply = (window.clone(), origin.clone());
        let queued = window.run_on_main_thread(move || {
            start(target, origin, request.id, paths, guard);
        });
        if queued.is_err() {
            answer(&reply.0, &reply.1, request.id, Err("drag_unavailable"));
        }
    });
}

/// Begins the session on the main thread. The guard goes with the session and
/// frees the slot when it is over, or at once when it never began.
#[cfg(target_os = "macos")]
fn start(
    window: WebviewWindow,
    origin: String,
    id: u64,
    paths: Vec<PathBuf>,
    guard: InFlightGuard,
) {
    use objc2_web_kit::WKWebView;

    let inner = (window.clone(), origin.clone());
    let outer = (window.clone(), origin);
    let setup = window.with_webview(move |platform| {
        let webview = unsafe { &*platform.inner().cast::<WKWebView>() };
        let done = inner.clone();
        let result = crate::macos::drag::begin(webview, &paths, move |accepted| {
            let _guard = guard;
            let result = if accepted { Ok(()) } else { Err("not_dropped") };
            answer(&done.0, &done.1, id, result);
        });
        // `answer` queues: this closure runs with the webview's lock held.
        if let Err(code) = result {
            answer(&inner.0, &inner.1, id, Err(code));
        }
    });
    if setup.is_err() {
        answer(&outer.0, &outer.1, id, Err("drag_unavailable"));
    }
}

/// Runs the whole session on the main thread (`DoDragDrop` returns when it is
/// over), then answers.
#[cfg(windows)]
fn start(
    window: WebviewWindow,
    origin: String,
    id: u64,
    paths: Vec<PathBuf>,
    guard: InFlightGuard,
) {
    let result = crate::windows_drag::drag(&paths);
    drop(guard);
    answer(&window, &origin, id, result);
}

#[cfg(test)]
mod tests {
    use super::*;

    const TICKET: &str = "0123456789abcdef0123456789abcdef";

    fn message(body: &str) -> String {
        format!("{PREFIX}{body}")
    }

    #[test]
    fn parses_only_a_bounded_id_and_ticket() {
        let good = message(&format!(r#"{{"id":7,"ticket":"{TICKET}"}}"#));
        assert_eq!(
            parse(&good),
            Some(DragRequest {
                id: 7,
                ticket: TICKET.to_owned()
            })
        );
        assert!(good.len() <= MAX_MESSAGE);
        let big = message(&format!(r#"{{"id":{},"ticket":"{TICKET}"}}"#, u64::MAX));
        assert!(big.len() <= MAX_MESSAGE && parse(&big).is_some());
        for bad in [
            "werkschaft:capture:{\"id\":1}".to_owned(),
            message("not json"),
            message(r#"{"id":0,"ticket":"0123456789abcdef0123456789abcdef"}"#),
            message(r#"{"id":1}"#),
            message(r#"{"id":1,"ticket":"short"}"#),
            message(r#"{"id":1,"ticket":"0123456789ABCDEF0123456789abcdef"}"#),
            message(r#"{"id":1,"ticket":"0123456789abcdef0123456789abcdeg"}"#),
            message(r#"{"id":1,"ticket":"0123456789abcdef0123456789abcdef0"}"#),
            message(&format!(
                r#"{{"id":1,"ticket":"{TICKET}","path":"/etc/passwd"}}"#
            )),
            message(&format!(
                r#"{{"id":1,"ticket":"{TICKET}","paths":["/etc"]}}"#
            )),
            message(&format!(
                r#"{{"id":1,"ticket":"{TICKET}","pad":"{}"}}"#,
                "x".repeat(MAX_MESSAGE)
            )),
        ] {
            assert_eq!(parse(&bad), None, "{bad}");
        }
    }

    #[test]
    fn the_bridge_posts_the_prefix_this_side_parses() {
        assert!(SCRIPT.contains(&format!("'{PREFIX}'")));
        assert!(SCRIPT.contains("werkschaftDrag"));
        assert!(
            SCRIPT.contains("{ id, ticket }"),
            "the request holds an id and a ticket only"
        );
    }

    #[test]
    fn only_absolute_existing_paths_the_daemon_named_reach_the_os() {
        let dir = tempfile::tempdir().unwrap();
        let file = dir.path().join("a b.txt");
        std::fs::write(&file, "x").unwrap();
        let text = |p: &std::path::Path| p.to_str().unwrap().to_owned();
        assert_eq!(
            checked_paths(vec![text(&file), text(dir.path())]).unwrap(),
            vec![file.clone(), dir.path().to_path_buf()]
        );
        let missing = text(&dir.path().join("gone"));
        for bad in [
            vec![],
            vec![String::new()],
            vec!["relative/a.txt".to_owned()],
            vec!["../a.txt".to_owned()],
            vec![missing],
            vec![format!("{}\0x", text(&file))],
            vec![text(&file), "rel".to_owned()],
            vec![text(&file); MAX_PATHS + 1],
        ] {
            assert_eq!(checked_paths(bad.clone()), Err("ticket_refused"), "{bad:?}");
        }
        assert_eq!(
            checked_paths(vec![text(&file); MAX_PATHS]).unwrap().len(),
            MAX_PATHS
        );
    }

    #[test]
    fn the_hdrop_payload_matches_the_clipboard_writers_layout() {
        let header = [
            0x14u8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0,
        ];
        let got = drop_files_utf16(&["C:\\a.txt".to_owned(), "D:\\\u{e9}\u{1F600}".to_owned()]);
        let mut want = header.to_vec();
        for unit in "C:\\a.txt".encode_utf16().chain([0]) {
            want.extend_from_slice(&unit.to_le_bytes());
        }
        for unit in "D:\\".encode_utf16() {
            want.extend_from_slice(&unit.to_le_bytes());
        }
        want.extend_from_slice(&[0xE9, 0x00, 0x3D, 0xD8, 0x00, 0xDE, 0, 0]);
        want.extend_from_slice(&[0, 0]);
        assert_eq!(got, want);
        let mut empty = header.to_vec();
        empty.extend_from_slice(&[0, 0]);
        for input in [vec![], vec![String::new()], vec!["a\0b".to_owned()]] {
            assert_eq!(drop_files_utf16(&input), empty, "{input:?}");
        }
    }

    #[test]
    fn the_answer_reaches_only_the_pinned_origin() {
        let ok = answer_script("http://127.0.0.1:1", 9, Ok(()));
        assert!(ok.contains(r#"location.origin === "http://127.0.0.1:1""#));
        assert!(ok.contains(r#"__werkschaftDragResult?.(9, {"ok":true})"#));
        let err = answer_script("http://127.0.0.1:1", 9, Err("busy"));
        assert!(err.contains(r#"{"error":"busy","ok":false}"#));
    }

    #[test]
    fn one_drag_runs_at_a_time_and_the_slot_returns() {
        let dragger = Arc::new(Dragger::new(Arc::new(Connection::default())));
        let first = dragger.try_acquire(3).expect("the slot is free");
        assert!(dragger.try_acquire(3).is_none());
        drop(first);
        assert!(dragger.try_acquire(3).is_some());
    }

    #[test]
    fn a_stale_slot_is_taken_over_and_never_wedges() {
        let dragger = Arc::new(Dragger::new(Arc::new(Connection::default())));
        let now = Instant::now();
        let lost = dragger.try_acquire_at(3, now).expect("the slot is free");
        // A drag whose end callback never came: busy while young, free once
        // it has outlived `MAX_DRAG`.
        let nearly = now + MAX_DRAG - Duration::from_secs(1);
        assert!(dragger.try_acquire_at(3, nearly).is_none());
        let later = now + MAX_DRAG;
        let next = dragger.try_acquire_at(3, later).expect("taken over");
        // The lost drag's guard frees nothing of the next drag's.
        drop(lost);
        assert!(dragger.try_acquire_at(3, later).is_none());
        drop(next);
        assert!(dragger.try_acquire_at(3, later).is_some());
    }

    #[test]
    fn a_slot_from_an_earlier_window_generation_is_taken_over() {
        let dragger = Arc::new(Dragger::new(Arc::new(Connection::default())));
        let old = dragger.try_acquire(3).expect("the slot is free");
        assert!(dragger.try_acquire(3).is_none());
        let fresh = dragger
            .try_acquire(4)
            .expect("the page that held it is gone");
        drop(old);
        assert!(
            dragger.try_acquire(4).is_none(),
            "the old guard frees nothing"
        );
        drop(fresh);
        assert!(dragger.try_acquire(4).is_some());
    }

    #[test]
    fn a_refused_message_still_names_the_request_to_answer() {
        assert_eq!(loose_id(&message(r#"{"id":7,"ticket":"short"}"#)), Some(7));
        assert_eq!(loose_id(&message(r#"{"id":7,"path":"/etc"}"#)), Some(7));
        for none in [
            "werkschaft:capture:{\"id\":1}".to_owned(),
            message("not json"),
            message(r#"{"id":0}"#),
            message(r#"{"id":"7"}"#),
            message(r#"{"ticket":"x"}"#),
            message(&format!(
                r#"{{"id":1,"pad":"{}"}}"#,
                "x".repeat(MAX_MESSAGE)
            )),
        ] {
            assert_eq!(loose_id(&none), None, "{none}");
        }
    }

    #[test]
    fn only_the_main_window_top_frame_of_the_current_page_may_drag() {
        let pin = Url::parse("http://127.0.0.1:49152/").unwrap();
        let page = Url::parse("http://127.0.0.1:49152/s/host0").unwrap();
        let other = Url::parse("http://127.0.0.1:49153/").unwrap();
        assert!(capture::authorized(
            close::MAIN_WINDOW,
            3,
            3,
            &page,
            Some(&pin)
        ));
        assert!(!capture::authorized("secondary-1", 3, 3, &page, Some(&pin)));
        assert!(!capture::authorized(
            close::MAIN_WINDOW,
            3,
            2,
            &page,
            Some(&pin)
        ));
        assert!(!capture::authorized(
            close::MAIN_WINDOW,
            3,
            3,
            &other,
            Some(&pin)
        ));
        assert!(!capture::authorized(close::MAIN_WINDOW, 3, 3, &page, None));
    }
}
