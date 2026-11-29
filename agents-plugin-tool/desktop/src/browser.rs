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
// (guard.rs) on every frame, popup and redirect. At most `pool::MAX_LIVE` exist.
//
// One worker thread owns every child and runs the requests in order. Callbacks
// of the main thread (bridge messages, navigation and page events) only queue a
// job: Tauri runs a main-thread dispatch inline, and webview calls made inside a
// native callback deadlock (see `chrome::queue`); on Windows `add_child` also
// deadlocks off a worker (wry#583).

mod guard;
mod msg;
mod pool;
mod profile;

use std::{
    sync::{
        mpsc::{self, Receiver, Sender},
        Arc,
    },
    time::Duration,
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

pub struct Browser {
    connection: Arc<Connection>,
    jobs: Sender<Job<Wry>>,
    available: bool,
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
    Refresh { id: String, label: String },
    CloseAll,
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
}

struct Worker<R: Runtime> {
    connection: Arc<Connection>,
    jobs: Sender<Job<R>>,
    profile: Result<Profile, Unavailable>,
    pool: Pool<Child<R>>,
    next: usize,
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
    let available = profile.is_ok();
    let worker = Worker::<Wry>::new(connection.clone(), jobs.clone(), profile);
    let spawned = std::thread::Builder::new()
        .name("browser".into())
        .spawn(move || worker.run(inbox));
    if spawned.is_err() {
        crate::shell_log!("Could not start the isolated browser");
        return;
    }
    app.manage(Arc::new(Browser {
        connection,
        jobs,
        available,
    }));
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

/// Installs the browser bridge in the main window's pinned dashboard page.
pub fn inject(window: &WebviewWindow, source: &Url) {
    let Some(browser) = window.try_state::<Arc<Browser>>() else {
        return;
    };
    let pin = browser.connection.pinned_url();
    if !browser.available
        || !close::checks_draft(window.label())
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
        }
    }

    fn run(mut self, inbox: Receiver<Job<R>>) {
        while let Ok(job) = inbox.recv() {
            self.handle(job);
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
            Job::Refresh { id, label } => self.refresh(&id, &label),
            Job::CloseAll => {
                for (_, child) in self.pool.drain() {
                    self.retire(child, "closed");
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
                        self.retire(child, "closed");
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
        if let Some((_, oldest)) = self.pool.make_room(&id) {
            self.retire(oldest, "evicted");
        }
        let label = format!("{LABEL_PREFIX}{}", self.next);
        self.next += 1;
        let rect = place(bounds, zoom_of(&owner.window), offset_of(&owner.window));
        let tell = Tell {
            jobs: self.jobs.clone(),
            id: id.clone(),
            label: label.clone(),
        };
        let builder = self.builder(&label, url, tell);
        let Ok(webview) = owner.window.as_ref().window().add_child(
            builder,
            LogicalPosition::new(rect.x, rect.y),
            LogicalSize::new(rect.w.max(1.0), rect.h.max(1.0)),
        ) else {
            return say(owner, json!({ "id": id, "event": "error", "code": "create_failed" }));
        };
        #[cfg(windows)]
        install_frame_guard(&webview, self.connection.clone());
        self.pool.insert(
            &id,
            Child {
                id: id.clone(),
                label,
                webview,
                owner: owner.clone(),
                url: raw.to_owned(),
                title: String::new(),
                loading: true,
                back: false,
                forward: false,
                rect,
                visible,
            },
        );
        if let Some(child) = self.pool.peek(&id) {
            apply_visibility(child);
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
            apply_visibility(child);
        }
    }

    fn set_visible(&mut self, owner: &Owner<R>, id: &str, visible: bool) {
        if let Some(child) = self.owned(owner, id) {
            child.visible = visible;
            apply_visibility(child);
            if !visible {
                chrome::focus(&owner.window);
            }
        }
    }

    fn step(&mut self, owner: &Owner<R>, id: &str, step: Step) {
        let jobs = self.jobs.clone();
        let Some(child) = self.owned(owner, id) else {
            return;
        };
        let label = child.label.clone();
        navigate_history(&child.webview, step);
        let id = id.to_owned();
        // History moves inside a page raise no load event; look again later.
        std::thread::spawn(move || {
            std::thread::sleep(SETTLE);
            let _ = jobs.send(Job::Refresh { id, label });
        });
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

    fn retire(&self, child: Child<R>, reason: &str) {
        let _ = child.webview.close();
        say(&child.owner, json!({ "id": child.id, "event": "closed", "reason": reason }));
        // Input returns to the dashboard, not to a webview that is gone.
        chrome::focus(&child.owner.window);
    }
}

fn say<R: Runtime>(owner: &Owner<R>, payload: Value) {
    let _ = owner.window.eval(state_script(&owner.origin, &payload));
}

fn apply_visibility<R: Runtime>(child: &Child<R>) {
    let _ = if child.visible && child.rect.usable() {
        child.webview.show()
    } else {
        child.webview.hide()
    };
}

fn zoom_of<R: Runtime>(window: &WebviewWindow<R>) -> f64 {
    window
        .app_handle()
        .try_state::<Zoom>()
        .map_or(1.0, |zoom| zoom.current())
}

/// Where the dashboard webview starts in its window, in logical pixels.
fn offset_of<R: Runtime>(window: &WebviewWindow<R>) -> (f64, f64) {
    let scale = window.scale_factor().unwrap_or(1.0);
    window
        .as_ref()
        .position()
        .map_or((0.0, 0.0), |at| (f64::from(at.x) / scale, f64::from(at.y) / scale))
}

#[cfg(target_os = "macos")]
fn navigate_history<R: Runtime>(webview: &Webview<R>, step: Step) {
    use objc2_web_kit::WKWebView;
    let _ = webview.with_webview(move |platform| {
        let view = unsafe { &*platform.inner().cast::<WKWebView>() };
        unsafe {
            match step {
                Step::Back => drop(view.goBack()),
                Step::Forward => drop(view.goForward()),
                Step::Reload => drop(view.reload()),
            }
        }
    });
}

#[cfg(windows)]
fn navigate_history<R: Runtime>(webview: &Webview<R>, step: Step) {
    let _ = webview.with_webview(move |platform| unsafe {
        if let Ok(core) = platform.controller().CoreWebView2() {
            let _ = match step {
                Step::Back => core.GoBack(),
                Step::Forward => core.GoForward(),
                Step::Reload => core.Reload(),
            };
        }
    });
}

#[cfg(target_os = "macos")]
fn history_flags(platform: &tauri::webview::PlatformWebview) -> (bool, bool) {
    use objc2_web_kit::WKWebView;
    let view = unsafe { &*platform.inner().cast::<WKWebView>() };
    unsafe { (view.canGoBack(), view.canGoForward()) }
}

#[cfg(windows)]
fn history_flags(platform: &tauri::webview::PlatformWebview) -> (bool, bool) {
    use windows::core::BOOL;
    unsafe {
        let Ok(core) = platform.controller().CoreWebView2() else {
            return (false, false);
        };
        let (mut back, mut forward) = (BOOL::default(), BOOL::default());
        let _ = core.CanGoBack(&mut back);
        let _ = core.CanGoForward(&mut forward);
        (back.as_bool(), forward.as_bool())
    }
}

/// WebView2 reports a frame's navigation separately from the top document's;
/// cancel any the guard refuses, failing closed on a URL that cannot be read.
#[cfg(windows)]
fn install_frame_guard<R: Runtime>(webview: &Webview<R>, connection: Arc<Connection>) {
    use webview2_com::{take_pwstr, NavigationStartingEventHandler};
    use windows::core::PWSTR;
    let _ = webview.with_webview(move |platform| unsafe {
        let Ok(core) = platform.controller().CoreWebView2() else {
            return;
        };
        let mut token = 0;
        let _ = core.add_FrameNavigationStarting(
            &NavigationStartingEventHandler::create(Box::new(move |_, args| {
                if let Some(args) = args {
                    args.SetCancel(true)?;
                    let mut raw = PWSTR::null();
                    args.Uri(&mut raw)?;
                    let uri = take_pwstr(raw);
                    if Url::parse(&uri).ok().is_some_and(|url| {
                        guard::allows_navigation(&url, connection.pinned_url().as_ref()).is_ok()
                    }) {
                        args.SetCancel(false)?;
                    }
                }
                Ok(())
            })),
            &mut token,
        );
    });
}

#[cfg(test)]
mod tests {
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
            serde_json::from_str(include_str!("../tauri.conf.json")).unwrap();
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
        let build = include_str!("../build.rs");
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

    #[test]
    fn at_most_three_children_live_and_the_fourth_closes_the_least_recently_used() {
        let Ok(profile) = profile::resolve(Some(std::env::temp_dir().as_path())) else {
            return; // This system gives children no isolated store, so none opens.
        };
        let app = mock_app();
        let owner = owner(&app);
        let (mut worker, _inbox) = worker(Ok(profile));
        worker.connection = pinned();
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
        let Ok(profile) = profile::resolve(Some(std::env::temp_dir().as_path())) else {
            return;
        };
        let app = mock_app();
        let mut stale = owner(&app);
        let (mut worker, _inbox) = worker(Ok(profile));
        worker.connection = pinned();
        stale.epoch = worker.connection.window_epoch() + 1;
        worker.handle(Job::Request(
            stale,
            Request::Open { id: "a".into(), url: "https://example.com/".into(), bounds: bounds(), visible: true },
        ));
        assert_eq!(worker.pool.len(), 0);
    }
}
