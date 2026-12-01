//! `Controller`: the Tauri `speech.rs` Controller minus the webview plumbing.
//!
//! The Tauri version gated commands on the pinned dashboard origin and pushed
//! each event into the main webview with `window.eval`. In Electron the main
//! process does both (native-bridges.cjs checks the sender, speech-loader.cjs
//! forwards events), so the controller only owns the session state, the OS
//! backend, and a [`Sink`] that receives every event. The napi layer
//! (`addon.rs`) installs a sink that forwards into a ThreadsafeFunction.
//!
//! Every event is computed under the state lock and emitted after the lock is
//! released (as in speech.rs), so a sink may call back into the controller.

use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use crate::event::SpeechEvent;
use crate::session::{SessionState, StartError, StopAction};

/// Receives every event, from any thread.
pub type Sink = Arc<dyn Fn(&SpeechEvent) + Send + Sync>;

/// An OS speech-to-text backend. Implementations deliver results back
/// through the `deliver_*` methods, which drop stale session ids.
pub trait Backend: Send + Sync + 'static {
    /// Whether this backend can run at all in this process (false makes
    /// speech-loader.cjs report no native speech).
    fn available(&self) -> bool;
    /// Blocking readiness probe; the controller runs it on a worker thread.
    fn probe_status(&self, locale: Option<&str>) -> SpeechEvent;
    /// Begins capture for session `id`, which is already `Listening`. Must
    /// end every path in a delivered final/error or a later cancel.
    fn start(&self, controller: Arc<Controller>, id: u64, locale: Option<String>);
    /// Ends audio for session `id`, which is already `Stopping`.
    fn stop(&self, controller: Arc<Controller>, id: u64);
    /// Releases every OS handle of session `id` (the state already dropped it).
    fn cancel(&self, id: u64);
}

pub struct Controller {
    state: Mutex<SessionState>,
    sink: Mutex<Option<Sink>>,
    backend: Box<dyn Backend>,
}

fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    // Never panic across the FFI boundary because some callback panicked.
    mutex.lock().unwrap_or_else(PoisonError::into_inner)
}

impl Controller {
    pub fn new(backend: Box<dyn Backend>) -> Arc<Self> {
        Arc::new(Self {
            state: Mutex::new(SessionState::default()),
            sink: Mutex::new(None),
            backend,
        })
    }

    /// Replaces the event sink (`onEvent`); `None` detaches it.
    pub fn set_sink(&self, sink: Option<Sink>) {
        *lock(&self.sink) = sink;
    }

    pub fn emit(&self, event: &SpeechEvent) {
        let sink = lock(&self.sink).clone();
        if let Some(sink) = sink {
            sink(event);
        }
    }

    pub fn available(&self) -> bool {
        self.backend.available()
    }

    pub fn is_active(&self, id: u64) -> bool {
        lock(&self.state).is_active(id)
    }

    pub fn is_stopping(&self, id: u64) -> bool {
        lock(&self.state).is_stopping(id)
    }

    pub fn deliver_partial(&self, id: u64, text: String) {
        let event = lock(&self.state).on_partial(id, text);
        if let Some(event) = event {
            self.emit(&event);
        }
    }

    pub fn deliver_final(&self, id: u64, text: String) {
        let event = lock(&self.state).on_final(id, text);
        if let Some(event) = event {
            self.emit(&event);
        }
    }

    pub fn deliver_stopped_fallback(&self, id: u64) {
        let event = lock(&self.state).finish_stopping_with_fallback(id);
        if let Some(event) = event {
            self.emit(&event);
        }
    }

    pub fn deliver_error(&self, id: u64, code: impl Into<String>, reason: Option<String>) {
        let event = lock(&self.state).on_error(id, code, reason);
        if let Some(event) = event {
            self.emit(&event);
        }
    }

    /// `status(locale?)`: answers with exactly one `ready` event, probed off
    /// the caller's thread (the JS main thread must not block on WinRT /
    /// Speech.framework).
    pub fn status(self: &Arc<Self>, locale: Option<String>) {
        let controller = self.clone();
        std::thread::spawn(move || {
            let event = controller.backend.probe_status(locale.as_deref());
            controller.emit(&event);
        });
    }

    /// `start(locale?)`: a second start while a session is listening or
    /// stopping emits `error{code:'busy'}`.
    pub fn start(self: &Arc<Self>, locale: Option<String>) {
        let started = lock(&self.state).start();
        match started {
            Ok(id) => self.backend.start(self.clone(), id, locale),
            Err(StartError::Busy) => self.emit(&SpeechEvent::error(
                "busy",
                "Native speech recognition is already active.",
            )),
        }
    }

    /// `stop()`: idle emits `error{code:'not_recording'}`; a duplicate stop
    /// while already stopping is ignored.
    pub fn stop(self: &Arc<Self>) {
        let action = lock(&self.state).begin_stop();
        match action {
            StopAction::Stop(id) => self.backend.stop(self.clone(), id),
            StopAction::AlreadyStopping => {}
            StopAction::Idle => self.emit(&SpeechEvent::error(
                "not_recording",
                "No active speech recognition session.",
            )),
        }
    }

    /// `cancel()`: drops the session silently and releases the microphone.
    pub fn cancel(&self) {
        let id = lock(&self.state).cancel();
        if let Some(id) = id {
            self.backend.cancel(id);
        }
    }

    /// `teardown(reason)`: cancel plus `hidden{reason}` (emitted even when idle).
    pub fn teardown(&self, reason: &str) {
        let (cancelled, event) = lock(&self.state).teardown(reason);
        if let Some(id) = cancelled {
            self.backend.cancel(id);
        }
        self.emit(&event);
    }

    /// `shutdown()`: cancel without an event; releases audio handles.
    pub fn shutdown(&self) {
        self.cancel();
    }
}

/// Backend for platforms without a native recognizer: never available, and
/// every start settles immediately so the session returns to idle.
#[cfg_attr(any(target_os = "macos", windows), allow(dead_code))]
pub struct NullBackend;

impl Backend for NullBackend {
    fn available(&self) -> bool {
        false
    }

    fn probe_status(&self, locale: Option<&str>) -> SpeechEvent {
        SpeechEvent::Ready {
            available: false,
            on_device: false,
            locale: locale.map(str::to_owned),
            code: Some("unsupported_platform".to_owned()),
            reason: Some("Native speech recognition is not available on this platform.".to_owned()),
        }
    }

    fn start(&self, controller: Arc<Controller>, id: u64, _locale: Option<String>) {
        controller.deliver_error(
            id,
            "unsupported_platform",
            Some("Native speech recognition is not available on this platform.".to_owned()),
        );
    }

    fn stop(&self, controller: Arc<Controller>, id: u64) {
        controller.deliver_stopped_fallback(id);
    }

    fn cancel(&self, _id: u64) {}
}
