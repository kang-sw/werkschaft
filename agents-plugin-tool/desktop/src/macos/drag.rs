//! The macOS side of the explorer's native drag-out (../drag.rs): an
//! `NSDraggingSession` over file URLs, begun on the dashboard's WKWebView.
//!
//! The source offers `NSDragOperationCopy` for every context, so a Finder
//! window, Slack, VS Code or any other target copies the files and none can
//! ask for a move: the workspace's files are never moved or deleted by a drop.
//! The pasteboard items are the files' own `NSURL`s (file URLs, which AppKit
//! also writes in the legacy filename list form), not promises.

use std::{cell::RefCell, path::PathBuf};

use objc2::{
    define_class, msg_send,
    rc::{Retained, Weak},
    runtime::{AnyObject, ProtocolObject},
    AnyThread, DefinedClass, MainThreadMarker, MainThreadOnly,
};
use objc2_app_kit::{
    NSDragOperation, NSDraggingContext, NSDraggingItem, NSDraggingSession, NSDraggingSource,
    NSEvent, NSEventModifierFlags, NSEventType, NSWorkspace,
};
use objc2_foundation::{
    NSArray, NSObjectProtocol, NSPoint, NSProcessInfo, NSRect, NSSize, NSString, NSURL,
};
use objc2_web_kit::WKWebView;

/// What the source calls when the session is over: true when a target took
/// the files.
type Done = Box<dyn FnOnce(bool)>;

pub(super) struct SourceState {
    done: RefCell<Option<Done>>,
    webview: Weak<WKWebView>,
}

define_class!(
    #[unsafe(super(objc2::runtime::NSObject))]
    #[thread_kind = MainThreadOnly]
    #[ivars = SourceState]
    pub(super) struct FileDragSource;

    unsafe impl NSObjectProtocol for FileDragSource {}

    unsafe impl NSDraggingSource for FileDragSource {
        // Copy, inside the app and outside it: the only operation offered.
        #[unsafe(method(draggingSession:sourceOperationMaskForDraggingContext:))]
        fn mask(&self, _: &NSDraggingSession, _: NSDraggingContext) -> NSDragOperation {
            NSDragOperation::Copy
        }

        #[unsafe(method(draggingSession:endedAtPoint:operation:))]
        fn ended(&self, _: &NSDraggingSession, screen: NSPoint, operation: NSDragOperation) {
            // The page's mouse-down never saw its mouse-up: the drag session
            // took it. Tell WebKit the button is up (click count 0: no click).
            if let Some(webview) = self.ivars().webview.load() {
                release_web_mouse(&webview, screen);
            }
            let done = self.ivars().done.borrow_mut().take();
            if let Some(done) = done {
                done(operation != NSDragOperation::None);
            }
        }
    }
);

thread_local! {
    // The source of the session under way. AppKit does not promise to keep
    // the source alive; one drag runs at a time (drag.rs), and the next one
    // replaces it, never the session's own end callback.
    static LIVE: RefCell<Option<Retained<FileDragSource>>> = const { RefCell::new(None) };
}

fn uptime() -> f64 {
    NSProcessInfo::processInfo().systemUptime()
}

fn release_web_mouse(webview: &WKWebView, screen: NSPoint) {
    let Some(window) = webview.window() else {
        return;
    };
    let point = window.convertPointFromScreen(screen);
    if let Some(up) = NSEvent::mouseEventWithType_location_modifierFlags_timestamp_windowNumber_context_eventNumber_clickCount_pressure(
        NSEventType::LeftMouseUp,
        point,
        NSEventModifierFlags::empty(),
        uptime(),
        window.windowNumber(),
        None,
        0,
        0,
        0.0,
    ) {
        webview.mouseUp(&up);
    }
}

/// Begins the drag session of `paths` (absolute, already validated by the
/// daemon) on `webview`, from the mouse position now. Must run on the main
/// thread. `done` runs once, when the session ends; it never runs when this
/// returns an error.
pub(crate) fn begin(
    webview: &WKWebView,
    paths: &[PathBuf],
    done: impl FnOnce(bool) + 'static,
) -> Result<(), &'static str> {
    let marker = MainThreadMarker::new().ok_or("drag_unavailable")?;
    // A drag begins with the left button down; one released while the daemon
    // answered must not start a session that has no way to end by a release.
    if NSEvent::pressedMouseButtons() & 1 == 0 {
        return Err("no_drag");
    }
    let window = webview.window().ok_or("drag_unavailable")?;
    let here = window.mouseLocationOutsideOfEventStream();
    let event = NSEvent::mouseEventWithType_location_modifierFlags_timestamp_windowNumber_context_eventNumber_clickCount_pressure(
        NSEventType::LeftMouseDragged,
        here,
        NSEventModifierFlags::empty(),
        uptime(),
        window.windowNumber(),
        None,
        0,
        1,
        1.0,
    )
    .ok_or("drag_unavailable")?;
    let origin = webview.convertPoint_fromView(here, None);
    let workspace = NSWorkspace::sharedWorkspace();
    let mut items = Vec::with_capacity(paths.len());
    for (index, path) in paths.iter().enumerate() {
        let text = NSString::from_str(path.to_str().ok_or("drag_unavailable")?);
        let url = NSURL::fileURLWithPath_isDirectory(&text, path.is_dir());
        let item = NSDraggingItem::initWithPasteboardWriter(
            NSDraggingItem::alloc(),
            ProtocolObject::from_ref(&*url),
        );
        let icon = workspace.iconForFile(&text);
        // Items fan out a little so a multi-file drag reads as a stack.
        let step = (index.min(4) * 6) as f64;
        let frame = NSRect::new(
            NSPoint::new(origin.x - 16.0 + step, origin.y - 16.0 - step),
            NSSize::new(32.0, 32.0),
        );
        unsafe { item.setDraggingFrame_contents(frame, Some(&**icon as &AnyObject)) };
        items.push(item);
    }
    let owner = unsafe { Retained::retain((webview as *const WKWebView).cast_mut()) };
    let source = marker.alloc::<FileDragSource>().set_ivars(SourceState {
        done: RefCell::new(Some(Box::new(done))),
        webview: owner.as_ref().map(Weak::from_retained).unwrap_or_default(),
    });
    let source: Retained<FileDragSource> = unsafe { msg_send![super(source), init] };
    let items = NSArray::from_retained_slice(&items);
    // AppKit answers nil when it declines to start a session. The binding types
    // the answer as never nil (and would panic on one), so it is asked for as an
    // `Option`: a session that did not start is an error here, the slot is
    // freed at once, and `done` (which holds the slot's guard) is dropped
    // without running.
    let protocol: &ProtocolObject<dyn NSDraggingSource> = ProtocolObject::from_ref(&*source);
    let session: Option<Retained<NSDraggingSession>> = unsafe {
        msg_send![
            webview,
            beginDraggingSessionWithItems: &*items,
            event: &*event,
            source: protocol
        ]
    };
    if session.is_none() {
        return Err("drag_unavailable");
    }
    // Held only for a session that began; the next drag replaces it. A session
    // that never reports its end is bounded by the slot's watchdog (drag.rs),
    // not by this reference.
    LIVE.with(|live| *live.borrow_mut() = Some(source));
    Ok(())
}
