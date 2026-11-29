// The window set the shell knows, and the title strip's hook into titles.
//
// A window with a second webview stops being a webview window to Tauri:
// `get_webview_window` and `webview_windows` no longer return it. A Windows
// main window carries the title strip's webview, and any main window carries
// the isolated browser's children (browser.rs) while a Web Card shows an
// external page. The shell therefore keeps its own registry of the dashboard
// windows it builds and every lookup goes through here, so the dashboard
// webview stays what each caller means by "the window".

use tauri::WebviewWindow;

pub use registry::{all, get, manage, register};

/// Sets the window title, which the Windows title strip also shows.
pub fn set_title(window: &WebviewWindow, title: &str) {
    let _ = window.set_title(title);
    #[cfg(windows)]
    crate::strip::title_changed(window, title);
}

/// Runs `action` on the main thread after the caller's stack has unwound.
///
/// Tauri runs a main-thread dispatch inline when the caller already is on the
/// main thread, so a task sent from inside a native callback runs nested in
/// it. `with_webview` holds the webview's window-ID lock for the whole inline
/// call, and `url`, `eval`, `navigate` and `show` take that same non-reentrant
/// lock: shell code that touches the webview from inside the callback
/// deadlocks the main thread. Dispatching from a worker queues the task on the
/// event loop, which runs it once the callback has returned.
pub(crate) fn queue<R: tauri::Runtime>(
    window: &tauri::WebviewWindow<R>,
    action: impl FnOnce(tauri::WebviewWindow<R>) + Send + 'static,
) {
    let window = window.clone();
    std::thread::spawn(move || {
        let target = window.clone();
        if window.run_on_main_thread(move || action(target)).is_err() {
            crate::shell_log!("Could not queue a shell action");
        }
    });
}

mod registry {
    use std::{collections::HashMap, sync::Mutex};

    use tauri::{AppHandle, Manager, Runtime, Wry, WebviewWindow};

    /// The windows by label. Generic only so that a test can use the mock
    /// runtime; the shell has one, `Windows<Wry>`.
    pub struct Windows<R: Runtime = Wry>(Mutex<HashMap<String, WebviewWindow<R>>>);

    impl<R: Runtime> Default for Windows<R> {
        fn default() -> Self {
            Self(Mutex::default())
        }
    }

    impl<R: Runtime> Windows<R> {
        pub fn add(&self, window: &WebviewWindow<R>) {
            self.0
                .lock()
                .unwrap()
                .insert(window.label().to_owned(), window.clone());
        }

        pub fn find(&self, label: &str) -> Option<WebviewWindow<R>> {
            self.0.lock().unwrap().get(label).cloned()
        }

        pub fn drop_label(&self, label: &str) {
            self.0.lock().unwrap().remove(label);
        }

        pub fn list(&self) -> Vec<WebviewWindow<R>> {
            self.0.lock().unwrap().values().cloned().collect()
        }
    }

    /// Adds a window; it leaves the registry when destroyed, before the shell
    /// can rebuild one with the same label.
    pub fn register(app: &AppHandle, window: &WebviewWindow) {
        app.state::<Windows>().add(window);
        let (app, label) = (app.clone(), window.label().to_owned());
        window.on_window_event(move |event| {
            if matches!(event, tauri::WindowEvent::Destroyed) {
                app.state::<Windows>().drop_label(&label);
                if crate::close::checks_draft(&label) {
                    crate::browser::close_all(&app);
                    #[cfg(windows)]
                    crate::strip::detach(&app);
                }
            }
        });
    }

    pub fn get(app: &AppHandle, label: &str) -> Option<WebviewWindow> {
        app.state::<Windows>().find(label)
    }

    pub fn all(app: &AppHandle) -> Vec<WebviewWindow> {
        app.state::<Windows>().list()
    }

    pub fn manage(app: &AppHandle) {
        app.manage(Windows::<Wry>::default());
    }
}

/// Gives the webview keyboard focus. With the isolated browser's children in
/// the window, the dashboard webview is one of several siblings of one native
/// window, so a window-level focus can land on a child; focusing the webview
/// itself puts input back where the shell means it.
pub fn focus<R: tauri::Runtime>(window: &WebviewWindow<R>) {
    let _ = window.set_focus();
    if let Some(webview) = tauri::Manager::get_webview(window, window.label()) {
        let _ = webview.set_focus();
    }
}

/// Gives keyboard input back to the dashboard webview after an isolated
/// browser child hides or closes (browser.rs), only while the window is
/// already the focused (key) window. Unlike `focus` it never focuses the
/// window: on macOS that is `makeKeyAndOrderFront` and activating the app,
/// which steals focus from another app and fights a full-screen Space
/// transition. A webview's focus is only the window's first responder.
/// `was_focused` is `is_focused` read before the hide or close: afterwards,
/// Windows reports the loss of focus asynchronously and the read races.
pub fn refocus<R: tauri::Runtime>(window: &WebviewWindow<R>, was_focused: bool) {
    if !was_focused {
        return;
    }
    if let Some(webview) = tauri::Manager::get_webview(window, window.label()) {
        let _ = webview.set_focus();
    }
}

/// Whether the window is focused now, for `refocus` after a hide or close:
/// read it before. Only a window known to be focused counts.
pub fn was_focused<R: tauri::Runtime>(window: &WebviewWindow<R>) -> bool {
    refocuses(window.is_focused().ok())
}

/// Whether a focus as read (`None` when unreadable) is a focused window.
fn refocuses(focused: Option<bool>) -> bool {
    focused.unwrap_or(false)
}

#[cfg(test)]
mod tests {
    use std::{sync::mpsc, thread, time::Duration};

    use tauri::{test::mock_app, webview::WebviewWindowBuilder, Manager, WebviewUrl};

    use super::{queue, registry::Windows};

    // The shell's `ready` hook runs the first connect, which reads the webview
    // URL. Run on the caller's stack inside `with_webview`, that read waits
    // on a lock the caller holds. The queued action must never run there, and
    // must still run once the caller has finished.
    #[test]
    fn queued_action_runs_after_the_caller_returns_and_never_on_its_stack() {
        let app = mock_app();
        let window = WebviewWindowBuilder::new(&app, "main", WebviewUrl::App("index.html".into()))
            .build()
            .unwrap();
        let caller = thread::current().id();
        let (sender, receiver) = mpsc::channel();

        queue(&window, move |target| {
            let url = target.url().map(|url| url.to_string());
            let _ = sender.send((thread::current().id(), url));
        });

        let (ran_on, url) = receiver
            .recv_timeout(Duration::from_secs(5))
            .expect("the queued action runs");
        assert_ne!(ran_on, caller);
        assert!(url.is_ok());
    }

    // With the isolated browser's child in the window, Tauri no longer calls
    // it a webview window, so only the registry still finds the dashboard.
    #[test]
    fn the_registry_finds_the_dashboard_window_once_a_child_webview_joins_it() {
        let app = mock_app();
        let window = WebviewWindowBuilder::new(&app, "main", WebviewUrl::App("index.html".into()))
            .build()
            .unwrap();
        let windows = Windows::<tauri::test::MockRuntime>::default();
        windows.add(&window);
        assert!(app.get_webview_window("main").is_some());

        window
            .as_ref()
            .window()
            .add_child(
                tauri::webview::WebviewBuilder::new(
                    "ws-browser-1",
                    WebviewUrl::External("https://example.com/".parse().unwrap()),
                ),
                tauri::LogicalPosition::new(0.0, 0.0),
                tauri::LogicalSize::new(10.0, 10.0),
            )
            .unwrap();

        assert!(app.get_webview_window("main").is_none(), "the premise of the registry");
        let found = windows.find("main").expect("the registry still has it");
        assert_eq!(found.label(), "main");
        assert_eq!(windows.list().len(), 1);
        windows.drop_label("main");
        assert!(windows.find("main").is_none());
    }

    // A background, transitioning or unreadable window is never focused by the
    // isolated browser's hide or close.
    #[test]
    fn refocus_acts_only_on_a_window_known_to_be_focused() {
        assert!(super::refocuses(Some(true)));
        assert!(!super::refocuses(Some(false)), "another app or a Space transition has the focus");
        assert!(!super::refocuses(None), "an unreadable state is not a focused window");
        let app = mock_app();
        let window = WebviewWindowBuilder::new(&app, "main", WebviewUrl::App("index.html".into()))
            .build()
            .unwrap();
        super::refocus(&window, false);
        super::refocus(&window, super::was_focused(&window));
    }
}
