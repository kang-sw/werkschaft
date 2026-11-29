// The engine calls of a child that differ per platform: history moves, the
// history flags, and (Windows) the frame navigation guard. Each runs inside
// `with_webview`, on the main thread.

use tauri::{Runtime, Webview};

use super::Step;

#[cfg(target_os = "macos")]
pub fn navigate_history<R: Runtime>(webview: &Webview<R>, step: Step) {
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
pub fn navigate_history<R: Runtime>(webview: &Webview<R>, step: Step) {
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
pub fn history_flags(platform: &tauri::webview::PlatformWebview) -> (bool, bool) {
    use objc2_web_kit::WKWebView;
    let view = unsafe { &*platform.inner().cast::<WKWebView>() };
    unsafe { (view.canGoBack(), view.canGoForward()) }
}

#[cfg(windows)]
pub fn history_flags(platform: &tauri::webview::PlatformWebview) -> (bool, bool) {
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
pub fn install_frame_guard<R: Runtime>(
    webview: &Webview<R>,
    connection: std::sync::Arc<crate::shell::Connection>,
) {
    use url::Url;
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
                        super::guard::allows_navigation(&url, connection.pinned_url().as_ref())
                            .is_ok()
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
