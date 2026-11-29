// The isolated browser of the Web Card: native child webviews that show an
// external https page over the card's body (Phase 0 of the free-browsing
// ticket). The dashboard's pinned top frame drives them over the browser bridge
// (browser-bridge.js) with the same security model as the capture bridge: only
// the main window's top frame on the exact dashboard origin, at the current
// navigation epoch, is heard, and no child page is ever given the bridge.
//
// A child is a separate webview of the main window with its own label
// (`ws-browser-N`), its own cookie store (profile.rs), no shell permission
// (`child_holds_no_permission`), no dashboard hooks, and a navigation guard
// (guard.rs) on every frame, popup and redirect. At most `pool::MAX_LIVE` exist,
// and a child that stays off screen for `IDLE_TTL` is closed (its card opens it
// again when it is shown), so a page nobody sees does not keep running.
//
// One worker thread owns every child and runs the requests in order. Callbacks
// of the main thread (bridge messages, navigation and page events) only queue a
// job: Tauri runs a main-thread dispatch inline, and webview calls made inside a
// native callback deadlock (see `chrome::queue`). `add_child` must not run on
// the main thread either: on Windows it deadlocks inside a synchronous command
// or event handler (wry#583; the `Window::add_child` docs of tauri say to use
// async commands and separate threads). So the worker thread, which is neither,
// builds every child, and nothing on the main thread does.
//
// A new child is built before the least recently used one is closed, so a failed
// build costs no live page; for the moment of the build four exist.
//
// The worker drains what has queued up and applies only each child's latest
// placement (batch.rs), and shows or hides a child only when that changes.
// Hiding or closing a child gives keyboard input back to the dashboard webview
// only while the window is already the key window (`chrome::refocus`): never a
// window-level focus, which on macOS activates the app and orders the window
// front, fighting a full-screen Space transition and stealing focus from other
// apps.

mod batch;
mod guard;
mod msg;
mod platform;
mod pool;
mod profile;
#[cfg(test)]
mod tests;

use std::{
    sync::{
        mpsc::{self, Receiver, RecvTimeoutError, Sender},
        Arc,
    },
    time::{Duration, Instant},
};

use serde_json::{json, Value};
use tauri::{
    webview::{NewWindowResponse, PageLoadEvent, PermissionResponse, WebviewBuilder},
    AppHandle, LogicalPosition, LogicalSize, Manager, Position, Rect, Runtime, Size, Webview,
    WebviewUrl, WebviewWindow, Wry,
};
use url::Url;

use crate::{capture, chrome, close, navigation::{destination, Destination}, shell::Connection, zoom::Zoom};
use guard::MAX_URL;
use msg::{Bounds, Request};
use platform::{history_flags, navigate_history};
use pool::Pool;
use profile::{Profile, Unavailable};

#[cfg(windows)]
pub use msg::{MAX_MESSAGE, PREFIX};

const SCRIPT: &str = include_str!("browser-bridge.js");
/// The label prefix of every child. No capability names it.
pub const LABEL_PREFIX: &str = "ws-browser-";
const MAX_TITLE: usize = 200;
/// Back, forward and reload report their result once the page has settled.
const SETTLE: Duration = Duration::from_millis(350);
/// How long a child may stay off screen before it is closed. A popover or a
/// toast hides a child for seconds; a card on another tab, a covered window or
/// a hidden tray window does for longer, and a hidden page keeps running its
/// scripts and media.
const IDLE_TTL: Duration = Duration::from_secs(60);
/// How often the worker looks for children past `IDLE_TTL`.
const TICK: Duration = Duration::from_secs(5);
/// The most queued jobs the worker takes in one batch, so the settled history
/// moves and the idle sweep still run under a flood.
const BATCH: usize = 256;

pub struct Browser {
    connection: Arc<Connection>,
    jobs: Sender<Job<Wry>>,
}

/// Who a child answers to: the main window's page that opened it.
struct Owner<R: Runtime> {
    window: WebviewWindow<R>,
    epoch: usize,
    origin: String,
}

// Not derived: `R` itself is never cloned.
impl<R: Runtime> Clone for Owner<R> {
    fn clone(&self) -> Self {
        Self {
            window: self.window.clone(),
            epoch: self.epoch,
            origin: self.origin.clone(),
        }
    }
}

enum Job<R: Runtime> {
    Request(Owner<R>, Request),
    Seen { id: String, label: String, change: Change },
    Flags { id: String, label: String, url: Option<String>, back: bool, forward: bool },
    CloseAll,
}

impl<R: Runtime> Job<R> {
    /// What the job is to the coalescing of a batch (batch.rs).
    fn slot(&self) -> batch::Slot {
        match self {
            Job::Request(_, Request::SetBounds { id, .. }) => batch::Slot::Bounds(id.clone()),
            Job::Request(_, Request::SetVisible { id, visible }) => batch::Slot::Visible(id.clone(), *visible),
            // An open evicts the least recently used child, and a placement
            // touches its child: none may move across it, whichever child.
            Job::Request(_, Request::Open { .. }) => batch::Slot::FenceAll,
            Job::Request(_, request) => batch::Slot::Fence(request.id().to_owned()),
            Job::CloseAll => batch::Slot::FenceAll,
            Job::Seen { .. } | Job::Flags { .. } => batch::Slot::Free,
        }
    }
}

enum Change {
    Loading(bool),
    Title(String),
    Blocked { url: String, code: &'static str },
    Popup(Url),
}

#[derive(Clone, Copy)]
enum Step {
    Back,
    Forward,
    Reload,
}

/// A child's rectangle in logical pixels of its window.
#[derive(Debug, Clone, Copy, PartialEq)]
struct Placed {
    x: f64,
    y: f64,
    w: f64,
    h: f64,
}

impl Placed {
    fn usable(&self) -> bool {
        self.w >= 1.0 && self.h >= 1.0
    }

    fn rect(&self) -> Rect {
        Rect {
            position: Position::Logical(LogicalPosition::new(self.x, self.y)),
            size: Size::Logical(LogicalSize::new(self.w.max(1.0), self.h.max(1.0))),
        }
    }
}

/// The page's CSS pixels to the window's logical pixels: the page zoom scales
/// them, and the dashboard webview may sit below the window's top (the Windows
/// title strip).
fn place(bounds: Bounds, zoom: f64, offset: (f64, f64)) -> Placed {
    let zoom = if zoom.is_finite() && zoom > 0.0 { zoom } else { 1.0 };
    Placed {
        x: offset.0 + bounds.x * zoom,
        y: offset.1 + bounds.y * zoom,
        w: bounds.w * zoom,
        h: bounds.h * zoom,
    }
}

struct Child<R: Runtime> {
    id: String,
    label: String,
    webview: Webview<R>,
    owner: Owner<R>,
    url: String,
    title: String,
    loading: bool,
    back: bool,
    forward: bool,
    rect: Placed,
    visible: bool,
    /// The visibility last applied to the webview; `None` before the first.
    shown: Option<bool>,
    /// Since when the child has been off screen; `None` while it is shown.
    idle_since: Option<Instant>,
}

impl<R: Runtime> Child<R> {
    /// Whether the dashboard wants the child on screen: shown, and sized.
    fn asked(&self) -> bool {
        self.visible && self.rect.usable()
    }
}

struct Worker<R: Runtime> {
    connection: Arc<Connection>,
    jobs: Sender<Job<R>>,
    profile: Result<Profile, Unavailable>,
    pool: Pool<Child<R>>,
    next: usize,
    /// History moves to look at again once the page has settled: when, id, label.
    due: Vec<(Instant, String, String)>,
}

/// What a child's callbacks hold: a way to tell the worker, never the webview.
struct Tell<R: Runtime> {
    jobs: Sender<Job<R>>,
    id: String,
    label: String,
}

impl<R: Runtime> Clone for Tell<R> {
    fn clone(&self) -> Self {
        Self {
            jobs: self.jobs.clone(),
            id: self.id.clone(),
            label: self.label.clone(),
        }
    }
}

impl<R: Runtime> Tell<R> {
    fn send(&self, change: Change) {
        let _ = self.jobs.send(Job::Seen {
            id: self.id.clone(),
            label: self.label.clone(),
            change,
        });
    }
}

pub fn manage(app: &AppHandle, connection: Arc<Connection>) {
    let (jobs, inbox) = mpsc::channel();
    let directory = app.path().app_local_data_dir().ok();
    let profile = profile::resolve(directory.as_deref());
    if let Err(why) = &profile {
        crate::shell_log!("The isolated browser is unavailable: {}", why.code());
    }
    let worker = Worker::<Wry>::new(connection.clone(), jobs.clone(), profile);
    let spawned = std::thread::Builder::new()
        .name("browser".into())
        .spawn(move || worker.run(inbox));
    if spawned.is_err() {
        crate::shell_log!("Could not start the isolated browser");
        return;
    }
    app.manage(Arc::new(Browser { connection, jobs }));
}

/// Closes every child. Called when the dashboard page is replaced or its
/// window goes: the page's cards are gone, so nothing may keep a child.
pub fn close_all(app: &AppHandle) {
    if let Some(browser) = app.try_state::<Arc<Browser>>() {
        let _ = browser.jobs.send(Job::CloseAll);
    }
}

/// Whether a bridge message from `window_label` at `epoch` and `source` may
/// drive the browser: the capture bridge's rule, for the same pinned page.
pub fn authorized(
    window_label: &str,
    expected_epoch: usize,
    epoch: usize,
    source: &Url,
    pin: Option<&Url>,
) -> bool {
    capture::authorized(window_label, expected_epoch, epoch, source, pin)
}

/// Installs the browser bridge in the main window's pinned dashboard page. The
/// bridge is installed even where no child can open (an old macOS): the card
/// then learns why from the error `open` answers with.
pub fn inject(window: &WebviewWindow, source: &Url) {
    let Some(browser) = window.try_state::<Arc<Browser>>() else {
        return;
    };
    let pin = browser.connection.pinned_url();
    if !close::checks_draft(window.label())
        || destination(source, pin.as_ref()) != Destination::Dashboard
    {
        return;
    }
    let origin = json!(source.origin().ascii_serialization());
    let _ = window.eval(format!(
        "(() => {{ {SCRIPT}\ninstallWerkschaftBrowserBridge({origin}); }})()"
    ));
}

/// Handles a browser bridge message from the main window's top frame.
pub fn receive(window: WebviewWindow, epoch: usize, source: Url, message: &str) {
    let Some(browser) = window.try_state::<Arc<Browser>>() else {
        return;
    };
    let browser = browser.inner().clone();
    let pin = browser.connection.pinned_url();
    if !authorized(
        window.label(),
        browser.connection.window_epoch(),
        epoch,
        &source,
        pin.as_ref(),
    ) {
        return;
    }
    let (Some(request), Some(pin)) = (msg::parse(message), pin) else {
        return;
    };
    let owner = Owner {
        window,
        epoch,
        origin: pin.origin().ascii_serialization(),
    };
    let _ = browser.jobs.send(Job::Request(owner, request));
}

/// The script that hands a child's state to the pinned top frame, and to no
/// other page or frame.
fn state_script(origin: &str, payload: &Value) -> String {
    let origin = json!(origin);
    format!(
        "if (window === window.top && location.origin === {origin}) window.__werkschaftBrowserState?.({payload});"
    )
}

fn clip(text: &str, limit: usize) -> String {
    text.chars().take(limit).collect()
}

impl<R: Runtime> Worker<R> {
    fn new(
        connection: Arc<Connection>,
        jobs: Sender<Job<R>>,
        profile: Result<Profile, Unavailable>,
    ) -> Self {
        Self {
            connection,
            jobs,
            profile,
            pool: Pool::default(),
            next: 1,
            due: Vec::new(),
        }
    }

    /// Runs the jobs in order, waking for a settled history move or the next
    /// look at the idle children, whichever is first. What queued up meanwhile
    /// is taken as one batch, its superseded placements dropped.
    fn run(mut self, inbox: Receiver<Job<R>>) {
        let mut sweep_at = Instant::now() + TICK;
        loop {
            let wake = self.due.iter().map(|due| due.0).min().map_or(sweep_at, |at| at.min(sweep_at));
            match inbox.recv_timeout(wake.saturating_duration_since(Instant::now())) {
                Ok(job) => {
                    for job in batch::coalesce(drain(job, &inbox), Job::slot) {
                        self.handle(job);
                    }
                }
                Err(RecvTimeoutError::Timeout) => {}
                Err(RecvTimeoutError::Disconnected) => break,
            }
            let now = Instant::now();
            self.settle(now);
            if now >= sweep_at {
                self.sweep(now);
                sweep_at = now + TICK;
            }
        }
    }

    fn handle(&mut self, job: Job<R>) {
        match job {
            Job::Request(owner, request) => {
                // The page that asked may have been replaced while the job waited.
                if self.connection.window_epoch() == owner.epoch {
                    self.request(&owner, request);
                }
            }
            Job::Seen { id, label, change } => self.seen(&id, &label, change),
            Job::Flags { id, label, url, back, forward } => {
                if let Some(child) = self.live(&id, &label) {
                    child.back = back;
                    child.forward = forward;
                    if let Some(url) = url {
                        child.url = url;
                    }
                    self.announce(&id);
                }
            }
            Job::CloseAll => {
                let mut back = None;
                for (_, child) in self.pool.drain() {
                    if child.shown == Some(true) {
                        // Read before the first close of a shown child.
                        let window = child.owner.window.clone();
                        let focused = back.as_ref().map_or_else(|| chrome::was_focused(&window), |b: &(_, bool)| b.1);
                        back = Some((window, focused));
                    }
                    self.retire(child, "closed");
                }
                // Input returns to the dashboard once, not once per child, and
                // only if a shown child could have held it.
                if let Some((window, focused)) = back {
                    chrome::refocus(&window, focused);
                }
            }
        }
    }

    fn request(&mut self, owner: &Owner<R>, request: Request) {
        match request {
            Request::Open { id, url, bounds, visible } => self.open(owner, id, &url, bounds, visible),
            Request::Navigate { id, url } => {
                match guard::parse(&url, self.connection.pinned_url().as_ref()) {
                    Ok(url) => self.navigate(owner, &id, url),
                    Err(why) => say(owner, json!({ "id": id, "event": "error", "code": why.code() })),
                }
            }
            Request::SetBounds { id, bounds } => self.set_bounds(owner, &id, bounds),
            Request::SetVisible { id, visible } => self.set_visible(owner, &id, visible),
            Request::GoBack { id } => self.step(owner, &id, Step::Back),
            Request::GoForward { id } => self.step(owner, &id, Step::Forward),
            Request::Reload { id } => self.step(owner, &id, Step::Reload),
            Request::Close { id } => {
                if self.owned(owner, &id).is_some() {
                    if let Some(child) = self.pool.remove(&id) {
                        let was_shown = child.shown == Some(true);
                        let focused = was_shown && chrome::was_focused(&owner.window);
                        self.retire(child, "closed");
                        if was_shown {
                            chrome::refocus(&owner.window, focused);
                        }
                    }
                }
            }
        }
    }

    /// The child `id` names, if the same page opened it; using it makes it the
    /// most recently used.
    fn owned(&mut self, owner: &Owner<R>, id: &str) -> Option<&mut Child<R>> {
        self.pool
            .touch(id)
            .filter(|child| child.owner.epoch == owner.epoch)
    }

    /// The child a callback of the engine speaks for; a closed child's late
    /// callbacks find nobody (labels are never reused).
    fn live(&mut self, id: &str, label: &str) -> Option<&mut Child<R>> {
        self.pool.peek_mut(id).filter(|child| child.label == label)
    }

    fn open(&mut self, owner: &Owner<R>, id: String, raw: &str, bounds: Bounds, visible: bool) {
        let pin = self.connection.pinned_url();
        let url = match guard::parse(raw, pin.as_ref()) {
            Ok(url) => url,
            Err(why) => return say(owner, json!({ "id": id, "event": "error", "code": why.code() })),
        };
        if self.pool.contains(&id) {
            self.navigate(owner, &id, url);
            self.set_bounds(owner, &id, bounds);
            return self.set_visible(owner, &id, visible);
        }
        if let Err(why) = &self.profile {
            return say(owner, json!({ "id": id, "event": "error", "code": why.code() }));
        }
        let label = format!("{LABEL_PREFIX}{}", self.next);
        self.next += 1;
        let rect = place(bounds, zoom_of(&owner.window), offset_of(&owner.window));
        let tell = Tell {
            jobs: self.jobs.clone(),
            id: id.clone(),
            label: label.clone(),
        };
        // What the engine will load, as the guard normalized it.
        let shown = url.as_str().to_owned();
        let builder = self.builder(&label, url, tell);
        // Built first: a failure leaves the pool, and its pages, as they were.
        let Ok(webview) = owner.window.as_ref().window().add_child(
            builder,
            LogicalPosition::new(rect.x, rect.y),
            LogicalSize::new(rect.w.max(1.0), rect.h.max(1.0)),
        ) else {
            return say(owner, json!({ "id": id, "event": "error", "code": "create_failed" }));
        };
        #[cfg(windows)]
        platform::install_frame_guard(&webview, self.connection.clone());
        let evicted = self.pool.insert(
            &id,
            Child {
                id: id.clone(),
                label,
                webview,
                owner: owner.clone(),
                url: shown,
                title: String::new(),
                loading: true,
                back: false,
                forward: false,
                rect,
                visible,
                shown: None,
                idle_since: None,
            },
        );
        if let Some((_, oldest)) = evicted {
            let was_shown = oldest.shown == Some(true);
            let focused = was_shown && chrome::was_focused(&owner.window);
            self.retire(oldest, "evicted");
            if was_shown {
                chrome::refocus(&owner.window, focused);
            }
        }
        if let Some(child) = self.pool.peek_mut(&id) {
            apply_visibility(child, Instant::now());
        }
        self.announce(&id);
    }

    fn builder(&self, label: &str, url: Url, tell: Tell<R>) -> WebviewBuilder<R> {
        let connection = self.connection.clone();
        let navigation = tell.clone();
        let popups = tell.clone();
        let titles = tell.clone();
        let loads = tell;
        let popup_connection = self.connection.clone();
        let builder = WebviewBuilder::new(label, WebviewUrl::External(url))
            .disable_drag_drop_handler()
            .devtools(false)
            // Every navigation of every frame, redirects included.
            .on_navigation(move |target| {
                match guard::allows_navigation(target, connection.pinned_url().as_ref()) {
                    Ok(()) => true,
                    Err(why) => {
                        navigation.send(Change::Blocked { url: clip(target.as_str(), MAX_URL), code: why.code() });
                        false
                    }
                }
            })
            // A popup is never a window: an allowed one loads in the child.
            .on_new_window(move |target, _features| {
                match guard::check(&target, popup_connection.pinned_url().as_ref()) {
                    Ok(()) => popups.send(Change::Popup(target)),
                    Err(why) => popups.send(Change::Blocked { url: clip(target.as_str(), MAX_URL), code: why.code() }),
                }
                NewWindowResponse::Deny
            })
            .on_document_title_changed(move |_, title| titles.send(Change::Title(title)))
            .on_page_load(move |_, payload| {
                loads.send(Change::Loading(payload.event() == PageLoadEvent::Started));
            })
            // Camera, microphone, location and the rest are never granted.
            .on_permission_request(|_, _| PermissionResponse::Deny);
        match &self.profile {
            Ok(profile) => profile.apply(builder),
            Err(_) => builder,
        }
    }

    fn navigate(&mut self, owner: &Owner<R>, id: &str, url: Url) {
        if let Some(child) = self.owned(owner, id) {
            child.url = url.to_string();
            child.loading = true;
            let _ = child.webview.navigate(url);
            self.announce(id);
        }
    }

    fn set_bounds(&mut self, owner: &Owner<R>, id: &str, bounds: Bounds) {
        let rect = place(bounds, zoom_of(&owner.window), offset_of(&owner.window));
        if let Some(child) = self.owned(owner, id) {
            if child.rect != rect {
                child.rect = rect;
                let _ = child.webview.set_bounds(rect.rect());
            }
            apply_visibility(child, Instant::now());
        }
    }

    fn set_visible(&mut self, owner: &Owner<R>, id: &str, visible: bool) {
        if let Some(child) = self.owned(owner, id) {
            child.visible = visible;
            // Only a child that was shown and now hides could have held input;
            // the window's focus is read before the hide.
            let hiding = child.shown == Some(true) && !child.asked();
            let focused = hiding && chrome::was_focused(&owner.window);
            if apply_visibility(child, Instant::now()) == Some(false) {
                chrome::refocus(&owner.window, focused);
            }
        }
    }

    fn step(&mut self, owner: &Owner<R>, id: &str, step: Step) {
        let Some(child) = self.owned(owner, id) else {
            return;
        };
        let label = child.label.clone();
        navigate_history(&child.webview, step);
        // History moves inside a page raise no load event; look again later,
        // from the worker's own clock.
        self.due.push((Instant::now() + SETTLE, id.to_owned(), label));
    }

    /// Looks again at every history move whose page has had time to settle.
    fn settle(&mut self, now: Instant) {
        if self.due.is_empty() {
            return;
        }
        let (ready, later): (Vec<_>, Vec<_>) = std::mem::take(&mut self.due)
            .into_iter()
            .partition(|due| due.0 <= now);
        self.due = later;
        for (_, id, label) in ready {
            self.refresh(&id, &label);
        }
    }

    /// Closes the children that have been off screen for `IDLE_TTL`: hidden by
    /// the dashboard (another tab, a covered card), or in a window the user
    /// cannot see (minimized, hidden to the tray, which hides the window
    /// without telling the page). A child shown again before then keeps its
    /// page; one closed here is opened again by its card on its next show.
    fn sweep(&mut self, now: Instant) {
        let mut idle = Vec::new();
        for (id, child) in self.pool.iter_mut() {
            if child.asked() && window_shown(&child.owner.window) {
                child.idle_since = None;
                continue;
            }
            let since = *child.idle_since.get_or_insert(now);
            if now.saturating_duration_since(since) >= IDLE_TTL {
                idle.push(id.clone());
            }
        }
        for id in idle {
            if let Some(child) = self.pool.remove(&id) {
                // No focus: nothing the user sees changes, and a tray-hidden
                // window must stay hidden.
                self.retire(child, "idle");
            }
        }
    }

    fn seen(&mut self, id: &str, label: &str, change: Change) {
        let Some(child) = self.live(id, label) else {
            return;
        };
        let owner = child.owner.clone();
        match change {
            Change::Loading(loading) => {
                child.loading = loading;
                self.refresh(id, label);
            }
            Change::Title(title) => {
                child.title = clip(&title, MAX_TITLE);
                self.refresh(id, label);
            }
            Change::Blocked { url, code } => {
                say(&owner, json!({ "id": id, "event": "blocked", "url": url, "code": code }));
            }
            Change::Popup(url) => self.navigate(&owner, id, url),
        }
    }

    /// Reads the engine's own URL and history flags, then reports them.
    fn refresh(&mut self, id: &str, label: &str) {
        let jobs = self.jobs.clone();
        let Some(child) = self.live(id, label) else {
            return;
        };
        let url = child.webview.url().ok().map(|url| clip(url.as_str(), MAX_URL));
        let (id, label) = (id.to_owned(), label.to_owned());
        let _ = child.webview.with_webview(move |platform| {
            let (back, forward) = history_flags(&platform);
            let _ = jobs.send(Job::Flags { id, label, url, back, forward });
        });
    }

    fn announce(&mut self, id: &str) {
        let Some(child) = self.pool.peek(id) else {
            return;
        };
        say(
            &child.owner,
            json!({
                "id": child.id,
                "event": "state",
                "url": child.url,
                "title": child.title,
                "loading": child.loading,
                "canGoBack": child.back,
                "canGoForward": child.forward,
            }),
        );
    }

    /// Closes the child and tells its card. Giving input back to the dashboard
    /// is the caller's, once for however many it retires.
    fn retire(&self, child: Child<R>, reason: &str) {
        let _ = child.webview.close();
        say(&child.owner, json!({ "id": child.id, "event": "closed", "reason": reason }));
    }
}

fn say<R: Runtime>(owner: &Owner<R>, payload: Value) {
    let _ = owner.window.eval(state_script(&owner.origin, &payload));
}

/// Takes the jobs queued behind `first`, at most `BATCH` in all, without
/// waiting for more.
fn drain<T>(first: T, inbox: &Receiver<T>) -> Vec<T> {
    let mut jobs = vec![first];
    while jobs.len() < BATCH {
        match inbox.try_recv() {
            Ok(job) => jobs.push(job),
            Err(_) => break,
        }
    }
    jobs
}

/// Shows or hides the child as the dashboard asked, and starts or ends its
/// time off screen. The webview is shown or hidden only when that changes:
/// each call is a round trip to the main thread. Returns what was applied.
fn apply_visibility<R: Runtime>(child: &mut Child<R>, now: Instant) -> Option<bool> {
    let want = child.asked();
    if want {
        child.idle_since = None;
    } else {
        child.idle_since.get_or_insert(now);
    }
    let change = batch::visibility_change(child.shown, want)?;
    // Recorded only once applied, so a failure is tried again.
    let applied = if change { child.webview.show() } else { child.webview.hide() };
    applied.ok()?;
    child.shown = Some(change);
    Some(change)
}

/// Whether the user can see the window: not hidden (tray) and not minimized.
fn window_shown<R: Runtime>(window: &WebviewWindow<R>) -> bool {
    seen_in_window(
        window.is_visible().unwrap_or(true),
        window.is_minimized().unwrap_or(false),
    )
}

fn seen_in_window(visible: bool, minimized: bool) -> bool {
    visible && !minimized
}

fn zoom_of<R: Runtime>(window: &WebviewWindow<R>) -> f64 {
    window
        .app_handle()
        .try_state::<Zoom>()
        .map_or(1.0, |zoom| zoom.current())
}

/// Where the dashboard webview starts in its window, in logical pixels. On
/// macOS it fills the window from its top-left, so the two blocking
/// main-thread round trips of the reads are skipped on every placement.
#[cfg(target_os = "macos")]
fn offset_of<R: Runtime>(_window: &WebviewWindow<R>) -> (f64, f64) {
    (0.0, 0.0)
}

/// Where the dashboard webview starts in its window, in logical pixels: below
/// the Windows title strip.
#[cfg(not(target_os = "macos"))]
fn offset_of<R: Runtime>(window: &WebviewWindow<R>) -> (f64, f64) {
    let scale = window.scale_factor().unwrap_or(1.0);
    window
        .as_ref()
        .position()
        .map_or((0.0, 0.0), |at| (f64::from(at.x) / scale, f64::from(at.y) / scale))
}
