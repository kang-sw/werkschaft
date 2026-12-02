//! Controller command semantics against a fake backend (no OS, no napi):
//! the busy / not_recording errors, stop/cancel/teardown/shutdown routing,
//! stale deliveries, and the one-`ready` status answer.

use std::sync::{mpsc, Arc, Mutex};
use std::time::Duration;

use crate::controller::{Backend, Controller, NullBackend, Sink};
use crate::event::SpeechEvent;

#[derive(Debug, Clone, PartialEq, Eq)]
enum Call {
    Start(u64, Option<String>),
    Stop(u64),
    Cancel(u64),
}

#[derive(Default)]
struct Fake {
    calls: Arc<Mutex<Vec<Call>>>,
}

impl Backend for Fake {
    fn available(&self) -> bool {
        true
    }
    fn probe_status(&self, locale: Option<&str>) -> SpeechEvent {
        SpeechEvent::Ready {
            available: true,
            on_device: true,
            locale: locale.map(str::to_owned),
            code: None,
            reason: None,
        }
    }
    fn start(&self, _: Arc<Controller>, id: u64, locale: Option<String>) {
        self.calls.lock().unwrap().push(Call::Start(id, locale));
    }
    fn stop(&self, _: Arc<Controller>, id: u64) {
        self.calls.lock().unwrap().push(Call::Stop(id));
    }
    fn cancel(&self, id: u64) {
        self.calls.lock().unwrap().push(Call::Cancel(id));
    }
}

struct Harness {
    controller: Arc<Controller>,
    calls: Arc<Mutex<Vec<Call>>>,
    events: Arc<Mutex<Vec<SpeechEvent>>>,
}

impl Harness {
    fn new() -> Self {
        let fake = Fake::default();
        let calls = fake.calls.clone();
        let controller = Controller::new(Box::new(fake));
        let events = Arc::new(Mutex::new(Vec::new()));
        let sink_events = events.clone();
        let sink: Sink = Arc::new(move |event| sink_events.lock().unwrap().push(event.clone()));
        controller.set_sink(Some(sink));
        Harness { controller, calls, events }
    }
    fn take_events(&self) -> Vec<SpeechEvent> {
        std::mem::take(&mut *self.events.lock().unwrap())
    }
    fn take_calls(&self) -> Vec<Call> {
        std::mem::take(&mut *self.calls.lock().unwrap())
    }
}

fn error_code(event: &SpeechEvent) -> Option<&str> {
    match event {
        SpeechEvent::Error { code, .. } => Some(code.as_str()),
        _ => None,
    }
}

#[test]
fn start_twice_is_busy_and_stop_when_idle_is_not_recording() {
    let h = Harness::new();
    h.controller.start(Some("ko-KR".into()));
    assert_eq!(h.take_calls(), vec![Call::Start(1, Some("ko-KR".into()))]);
    assert!(h.take_events().is_empty());

    h.controller.start(None);
    let events = h.take_events();
    assert_eq!(events.len(), 1);
    assert_eq!(error_code(&events[0]), Some("busy"));
    assert!(h.take_calls().is_empty(), "busy start never reaches the backend");

    h.controller.stop();
    assert_eq!(h.take_calls(), vec![Call::Stop(1)]);
    h.controller.stop();
    assert!(h.take_calls().is_empty(), "duplicate stop while stopping is ignored");
    assert!(h.take_events().is_empty());

    h.controller.deliver_final(1, "hello".into());
    assert_eq!(h.take_events(), vec![SpeechEvent::Final { text: "hello".into() }]);

    h.controller.stop();
    let events = h.take_events();
    assert_eq!(events.len(), 1);
    assert_eq!(error_code(&events[0]), Some("not_recording"));
}

#[test]
fn deliveries_accumulate_and_stale_ids_are_dropped() {
    let h = Harness::new();
    h.controller.start(None);
    h.controller.deliver_partial(1, "첫 번째 문장입니다".into());
    h.controller.deliver_partial(1, "".into());
    h.controller.deliver_partial(1, "두 번째".into());
    h.controller.deliver_partial(7, "stale".into());
    h.controller.deliver_error(7, "recognition_error", None);
    assert_eq!(
        h.take_events(),
        vec![
            SpeechEvent::Partial { text: "첫 번째 문장입니다".into() },
            SpeechEvent::Partial { text: "첫 번째 문장입니다".into() },
            SpeechEvent::Partial { text: "첫 번째 문장입니다 두 번째".into() },
        ]
    );
    h.controller.stop();
    h.controller.deliver_stopped_fallback(1);
    h.controller.deliver_stopped_fallback(1);
    assert_eq!(
        h.take_events(),
        vec![SpeechEvent::Final { text: "첫 번째 문장입니다 두 번째".into() }]
    );
    assert!(!h.controller.is_active(1));
}

#[test]
fn cancel_teardown_and_shutdown_release_the_backend() {
    let h = Harness::new();
    h.controller.cancel();
    assert!(h.take_calls().is_empty() && h.take_events().is_empty(), "idle cancel is silent");

    h.controller.start(None);
    h.controller.cancel();
    assert_eq!(h.take_calls(), vec![Call::Start(1, None), Call::Cancel(1)]);
    assert!(h.take_events().is_empty(), "cancel emits nothing");
    h.controller.deliver_partial(1, "late".into());
    assert!(h.take_events().is_empty(), "callbacks after cancel are stale");

    h.controller.start(None);
    h.controller.teardown("navigation");
    assert_eq!(h.take_calls(), vec![Call::Start(2, None), Call::Cancel(2)]);
    assert_eq!(h.take_events(), vec![SpeechEvent::Hidden { reason: Some("navigation".into()) }]);

    h.controller.teardown("tray");
    assert!(h.take_calls().is_empty());
    assert_eq!(
        h.take_events(),
        vec![SpeechEvent::Hidden { reason: Some("tray".into()) }],
        "teardown while idle still emits hidden"
    );

    h.controller.start(None);
    h.controller.shutdown();
    assert_eq!(h.take_calls(), vec![Call::Start(3, None), Call::Cancel(3)]);
    assert!(h.take_events().is_empty(), "shutdown emits nothing");
}

#[test]
fn status_answers_with_one_ready_event_from_a_worker_thread() {
    let controller = Controller::new(Box::new(Fake::default()));
    let (tx, rx) = mpsc::channel();
    let tx = Mutex::new(tx);
    controller.set_sink(Some(Arc::new(move |event| {
        let _ = tx.lock().unwrap().send((event.clone(), std::thread::current().id()));
    })));
    controller.status(Some("en-US".into()));
    let (event, thread) = rx.recv_timeout(Duration::from_secs(5)).expect("ready event");
    assert_eq!(
        event,
        SpeechEvent::Ready {
            available: true,
            on_device: true,
            locale: Some("en-US".into()),
            code: None,
            reason: None
        }
    );
    assert_ne!(thread, std::thread::current().id());
    assert!(rx.recv_timeout(Duration::from_millis(100)).is_err(), "exactly one event");
}

#[test]
fn events_without_a_sink_are_dropped_and_null_backend_settles_starts() {
    let controller = Controller::new(Box::new(NullBackend));
    assert!(!controller.available());
    controller.start(None); // no sink yet: must not panic
    assert!(!controller.is_active(1), "null backend returns the session to idle");

    let events = Arc::new(Mutex::new(Vec::new()));
    let sink_events = events.clone();
    controller.set_sink(Some(Arc::new(move |e| sink_events.lock().unwrap().push(e.clone()))));
    controller.start(None);
    let got = events.lock().unwrap().clone();
    assert_eq!(got.len(), 1);
    assert_eq!(error_code(&got[0]), Some("unsupported_platform"));

    controller.set_sink(None);
    controller.teardown("tray");
    assert_eq!(events.lock().unwrap().len(), 1, "detached sink receives nothing");
}

/// The real platform backend constructs without touching the microphone.
/// `available()` only reads the main bundle's Info.plist on macOS, which a
/// test binary lacks, so it must report false there.
#[test]
fn platform_backend_constructs_without_capture() {
    let controller = Controller::new(crate::platform_backend());
    #[cfg(target_os = "macos")]
    assert!(!controller.available(), "test binary has no speech usage strings");
    #[cfg(not(any(target_os = "macos", windows)))]
    assert!(!controller.available());
    controller.cancel();
    controller.shutdown();
}
