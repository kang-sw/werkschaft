//! macOS native STT backend using `SFSpeechRecognizer` + `AVAudioEngine`,
//! ported from the Tauri shell's `desktop/src/macos/speech.rs`.
//!
//! Audio buffers flow strictly in memory from `AVAudioEngine.inputNode`'s tap
//! directly into `SFSpeechAudioBufferRecognitionRequest.appendAudioPCMBuffer`:
//! zero audio bytes are ever written to disk. On stop, cancel, hide, or
//! system sleep the tap is removed and the engine is stopped and reset
//! immediately to release the microphone handle.
//!
//! ## Threading
//!
//! All Objective-C capture state (`ACTIVE`) lives on the main thread. The
//! Tauri version reached it with `AppHandle::run_on_main_thread`, which
//! posts to tao's Cocoa event loop. Here the same hop is GCD's main queue
//! (`DispatchQueue::main().exec_async`): Electron's main process runs the
//! Cocoa run loop (`NSApplication`) on the main thread, and that run loop
//! drains the main dispatch queue, so the blocks run on the main thread
//! between JS tasks. (In a plain `node` process nothing drains the main
//! queue, so `start` would never begin capture there; `available()` is false
//! there anyway because `node` has no bundle Info.plist, see below.)
//!
//! - `start`: always hops to the main queue, then checks authorization;
//!   `requestAuthorization`'s completion runs on an arbitrary queue and hops
//!   back to the main queue (as Tauri did).
//! - Speech.framework calls the recognition result handler on the
//!   recognizer's `queue`, which defaults to the main operation queue, so the
//!   handler may touch `ACTIVE` directly.
//! - `stop`: main-queue hop to end audio, plus a worker thread that, after
//!   `STOP_FINAL_TIMEOUT`, settles a still-stopping session with its last
//!   partial on the main queue.
//! - `cancel`: synchronous when already on the main thread (every JS call,
//!   and the hide/sleep observers), otherwise a main-queue hop.
//! - `status`: runs on the controller's probe thread, like Tauri's.
//!
//! The controller's state lock is never held while these run, and capture
//! state is taken out of the `RefCell` before any Objective-C call that
//! might re-enter the result handler.
#![allow(unused_unsafe)]

use std::{cell::RefCell, ptr::NonNull, sync::{Arc, Mutex, PoisonError, Weak}, time::Duration};

use block2::RcBlock;
use dispatch2::DispatchQueue;
use objc2::{class, msg_send, rc::Retained, runtime::AnyClass, runtime::AnyObject, AnyThread};
use objc2_avf_audio::{AVAudioEngine, AVAudioPCMBuffer, AVAudioTime};
use objc2_foundation::{ns_string, MainThreadMarker, NSBundle, NSError, NSLocale, NSString};
use objc2_speech::{
    SFSpeechAudioBufferRecognitionRequest, SFSpeechRecognitionResult, SFSpeechRecognitionTask,
    SFSpeechRecognizer, SFSpeechRecognizerAuthorizationStatus,
};

use crate::controller::{Backend, Controller};
use crate::event::SpeechEvent;

const STOP_FINAL_TIMEOUT: Duration = Duration::from_millis(2500);

const PERMISSION_DENIED: &str = "macOS Speech Recognition permission is denied. Enable Werkschaft in System Settings > Privacy & Security > Speech Recognition.";

/// Objective-C capture state kept strictly on the macOS main thread.
struct ActiveCapture {
    id: u64,
    engine: Retained<AVAudioEngine>,
    request: Retained<SFSpeechAudioBufferRecognitionRequest>,
    task: Retained<SFSpeechRecognitionTask>,
    _recognizer: Retained<SFSpeechRecognizer>,
    _tap_block: RcBlock<dyn Fn(NonNull<AVAudioPCMBuffer>, NonNull<AVAudioTime>)>,
    _result_block: RcBlock<dyn Fn(*mut SFSpeechRecognitionResult, *mut NSError)>,
    audio_stopped: bool,
}

fn stop_audio_handles(engine: &AVAudioEngine, request: &SFSpeechAudioBufferRecognitionRequest) {
    unsafe {
        let input = engine.inputNode();
        input.removeTapOnBus(0);
        engine.stop();
        engine.reset();
        request.endAudio();
    }
}

impl ActiveCapture {
    fn stop_audio(&mut self) {
        if self.audio_stopped {
            return;
        }
        self.audio_stopped = true;
        stop_audio_handles(&self.engine, &self.request);
    }

    fn cancel_all(&mut self) {
        self.stop_audio();
        unsafe {
            self.task.cancel();
        }
    }
}

static LIFECYCLE_SPEECH: Mutex<Weak<Controller>> = Mutex::new(Weak::new());

thread_local! {
    static ACTIVE: RefCell<Option<ActiveCapture>> = const { RefCell::new(None) };
    static LIFECYCLE_OBSERVERS: RefCell<Vec<Retained<AnyObject>>> = const { RefCell::new(Vec::new()) };
}

/// Runs `work` on the main thread via GCD's main queue (see module docs).
fn on_main(work: impl FnOnce() + Send + 'static) {
    DispatchQueue::main().exec_async(work);
}

fn has_info_key(key: &NSString) -> bool {
    unsafe { NSBundle::mainBundle().objectForInfoDictionaryKey(key).is_some() }
}

pub(crate) struct MacBackend;

impl Backend for MacBackend {
    /// TCC terminates a process that requests speech or microphone access
    /// without the matching usage string, so native speech is offered only
    /// when the main bundle declares both (desktop/Info.plist does; a dev
    /// `electron .` run of the stock Electron.app or plain `node` does not,
    /// and falls back to the dashboard's browser speech path).
    fn available(&self) -> bool {
        has_info_key(ns_string!("NSSpeechRecognitionUsageDescription"))
            && has_info_key(ns_string!("NSMicrophoneUsageDescription"))
    }

    fn probe_status(&self, locale: Option<&str>) -> SpeechEvent {
        let not_ready = |on_device: bool, locale: Option<String>, code: &str, reason: &str| {
            SpeechEvent::Ready {
                available: false,
                on_device,
                locale,
                code: Some(code.to_owned()),
                reason: Some(reason.to_owned()),
            }
        };
        let auth = unsafe { SFSpeechRecognizer::authorizationStatus() };
        if auth == SFSpeechRecognizerAuthorizationStatus::Denied {
            return not_ready(false, locale.map(str::to_owned), "permission_denied", PERMISSION_DENIED);
        }
        if auth == SFSpeechRecognizerAuthorizationStatus::Restricted {
            return not_ready(
                false,
                locale.map(str::to_owned),
                "permission_denied",
                "Speech Recognition is restricted on this Mac.",
            );
        }
        let Some(recognizer) = create_recognizer(locale) else {
            return not_ready(
                false,
                locale.map(str::to_owned),
                "language_unavailable",
                "macOS Speech Recognition does not support the requested language.",
            );
        };
        let resolved_locale = unsafe { recognizer.locale().localeIdentifier().to_string() };
        let on_device = unsafe { recognizer.supportsOnDeviceRecognition() };
        let available = unsafe { recognizer.isAvailable() };
        if !available {
            return not_ready(
                on_device,
                Some(resolved_locale),
                "recognizer_unavailable",
                "macOS Speech Recognition is currently unavailable for this language. Check Dictation settings or network availability.",
            );
        }
        SpeechEvent::Ready {
            available: true,
            on_device,
            locale: Some(resolved_locale),
            code: None,
            reason: None,
        }
    }

    fn start(&self, controller: Arc<Controller>, id: u64, locale: Option<String>) {
        on_main(move || {
            if !controller.is_active(id) {
                return;
            }
            let auth = unsafe { SFSpeechRecognizer::authorizationStatus() };
            match auth {
                SFSpeechRecognizerAuthorizationStatus::Authorized => {
                    begin_capture(controller, id, locale.as_deref());
                }
                SFSpeechRecognizerAuthorizationStatus::NotDetermined => {
                    let block = RcBlock::new(move |status: SFSpeechRecognizerAuthorizationStatus| {
                        let ctrl = controller.clone();
                        let locale = locale.clone();
                        on_main(move || {
                            if !ctrl.is_active(id) {
                                return;
                            }
                            if status == SFSpeechRecognizerAuthorizationStatus::Authorized {
                                begin_capture(ctrl, id, locale.as_deref());
                            } else {
                                ctrl.deliver_error(
                                    id,
                                    "permission_denied",
                                    Some("macOS Speech Recognition permission was denied. Enable Werkschaft in System Settings > Privacy & Security > Speech Recognition.".to_owned()),
                                );
                            }
                        });
                    });
                    unsafe {
                        SFSpeechRecognizer::requestAuthorization(&block);
                    }
                }
                _ => {
                    controller.deliver_error(
                        id,
                        "permission_denied",
                        Some("macOS Speech Recognition permission is denied or restricted. Enable Werkschaft in System Settings > Privacy & Security > Speech Recognition.".to_owned()),
                    );
                }
            }
        });
    }

    fn stop(&self, controller: Arc<Controller>, id: u64) {
        on_main(move || {
            let handles = ACTIVE.with(|cell| {
                let mut slot = cell.borrow_mut();
                match slot.as_mut() {
                    Some(active) if active.id == id && !active.audio_stopped => {
                        active.audio_stopped = true;
                        Some((active.engine.clone(), active.request.clone()))
                    }
                    _ => None,
                }
            });
            if let Some((engine, request)) = handles {
                stop_audio_handles(&engine, &request);
            }
        });
        // Guarantee the frontend never hangs in `refining` if Speech.framework
        // finishes without emitting a final result after `endAudio()`.
        std::thread::spawn(move || {
            std::thread::sleep(STOP_FINAL_TIMEOUT);
            if !controller.is_stopping(id) {
                return;
            }
            on_main(move || {
                clear_active(id, true);
                controller.deliver_stopped_fallback(id);
            });
        });
    }

    fn cancel(&self, id: u64) {
        // Synchronous when already on the main thread (JS calls, hide/sleep
        // observers), ensuring immediate mic handle release.
        if MainThreadMarker::new().is_some() {
            clear_active(id, true);
        } else {
            on_main(move || clear_active(id, true));
        }
    }
}

fn clear_active(id: u64, cancel_task: bool) {
    let taken = ACTIVE.with(|cell| {
        let mut slot = cell.borrow_mut();
        if slot.as_ref().is_some_and(|active| active.id == id) {
            slot.take()
        } else {
            None
        }
    });
    if let Some(mut active) = taken {
        if cancel_task {
            active.cancel_all();
        } else {
            active.stop_audio();
        }
    }
}

fn create_recognizer(locale: Option<&str>) -> Option<Retained<SFSpeechRecognizer>> {
    unsafe {
        if let Some(tag) = locale.filter(|s| !s.trim().is_empty()) {
            let ns_tag = NSString::from_str(tag);
            let ns_locale = NSLocale::initWithLocaleIdentifier(NSLocale::alloc(), &ns_tag);
            SFSpeechRecognizer::initWithLocale(SFSpeechRecognizer::alloc(), &ns_locale)
        } else {
            SFSpeechRecognizer::init(SFSpeechRecognizer::alloc())
        }
    }
}

fn begin_capture(controller: Arc<Controller>, id: u64, locale: Option<&str>) {
    // Drop any leftover capture before starting.
    let leftover = ACTIVE.with(|cell| cell.borrow_mut().take());
    if let Some(mut prev) = leftover {
        prev.cancel_all();
    }

    let Some(recognizer) = create_recognizer(locale) else {
        controller.deliver_error(
            id,
            "language_unavailable",
            Some("macOS Speech Recognition does not support the requested language.".to_owned()),
        );
        return;
    };

    if !unsafe { recognizer.isAvailable() } {
        controller.deliver_error(
            id,
            "recognizer_unavailable",
            Some("macOS Speech Recognition is currently unavailable for this language.".to_owned()),
        );
        return;
    }

    let request = unsafe { SFSpeechAudioBufferRecognitionRequest::new() };
    unsafe {
        request.setShouldReportPartialResults(true);
        request.setAddsPunctuation(true);
        // Prefer on-device recognition whenever the locale supports it.
        if recognizer.supportsOnDeviceRecognition() {
            request.setRequiresOnDeviceRecognition(true);
        }
    }

    let engine = unsafe { AVAudioEngine::init(AVAudioEngine::alloc()) };
    let input = unsafe { engine.inputNode() };
    let format = unsafe { input.outputFormatForBus(0) };
    let sample_rate = unsafe { format.sampleRate() };
    let channels = unsafe { format.channelCount() };
    if sample_rate <= 0.0 || channels == 0 {
        controller.deliver_error(
            id,
            "audio_error",
            Some("Microphone input is unavailable. Enable microphone access for Werkschaft in System Settings > Privacy & Security > Microphone.".to_owned()),
        );
        return;
    }

    // The tap runs on an AVAudioEngine render thread; it only appends.
    let request_for_tap = request.clone();
    let tap_block = RcBlock::new(
        move |buffer: NonNull<AVAudioPCMBuffer>, _when: NonNull<AVAudioTime>| unsafe {
            request_for_tap.appendAudioPCMBuffer(buffer.as_ref());
        },
    );

    unsafe {
        input.installTapOnBus_bufferSize_format_block(
            0,
            1024,
            Some(&format),
            &*tap_block as *const _ as *mut _,
        );
        engine.prepare();
    }

    if let Err(err) = unsafe { engine.startAndReturnError() } {
        unsafe {
            input.removeTapOnBus(0);
            engine.stop();
            engine.reset();
        }
        let reason = err.localizedDescription().to_string();
        controller.deliver_error(id, "audio_error", Some(reason));
        return;
    }

    let ctrl_cb = controller.clone();
    let result_block = RcBlock::new(
        move |result_ptr: *mut SFSpeechRecognitionResult, error_ptr: *mut NSError| {
            let mut finished = false;
            if !result_ptr.is_null() {
                let result = unsafe { &*result_ptr };
                let text = unsafe { result.bestTranscription().formattedString().to_string() };
                let is_final = unsafe { result.isFinal() };
                if is_final {
                    finished = true;
                    clear_active(id, false);
                    ctrl_cb.deliver_final(id, text);
                } else {
                    ctrl_cb.deliver_partial(id, text);
                }
            }
            if !error_ptr.is_null() && !finished {
                let error = unsafe { &*error_ptr };
                let code = error.code();
                let desc = error.localizedDescription().to_string();
                clear_active(id, false);
                if ctrl_cb.is_stopping(id) {
                    // Stopping with silence or Apple's post-endAudio cancel
                    // settles cleanly with the last partial hypothesis.
                    ctrl_cb.deliver_stopped_fallback(id);
                } else if ctrl_cb.is_active(id) {
                    let mapped = match code {
                        102 => "language_unavailable",
                        201 => "recognizer_unavailable",
                        1700 => "permission_denied",
                        _ => "recognition_error",
                    };
                    ctrl_cb.deliver_error(id, mapped, Some(desc));
                }
            }
        },
    );

    let task = unsafe { recognizer.recognitionTaskWithRequest_resultHandler(&request, &result_block) };

    ACTIVE.with(|cell| {
        *cell.borrow_mut() = Some(ActiveCapture {
            id,
            engine,
            request,
            task,
            _recognizer: recognizer,
            _tap_block: tap_block,
            _result_block: result_block,
            audio_stopped: false,
        });
    });
}

/// Installs app-hide and system-sleep observers so they immediately tear
/// down initialized speech and output ducking without initializing either.
/// Window minimize, close-to-tray and navigation are torn down by main.cjs
/// (`speechTeardown`), so no `NSWindowWillMiniaturizeNotification` observer
/// is installed here. Must run on the main thread; elsewhere it is skipped.
pub(crate) fn install_lifecycle_observers(controller: Option<Arc<Controller>>) {
    if MainThreadMarker::new().is_none() {
        return;
    }
    if let Some(controller) = controller {
        *LIFECYCLE_SPEECH.lock().unwrap_or_else(PoisonError::into_inner) = Arc::downgrade(&controller);
    }
    LIFECYCLE_OBSERVERS.with(|slot| {
        if !slot.borrow().is_empty() {
            return;
        }
        let default_center: Retained<AnyObject> =
            unsafe { msg_send![class!(NSNotificationCenter), defaultCenter] };
        // AppKit is loaded in Electron; looked up dynamically so a plain
        // `node` process (no AppKit) does not panic in `class!`.
        let workspace: Option<Retained<AnyObject>> = AnyClass::get(c"NSWorkspace")
            .and_then(|cls| unsafe { msg_send![cls, sharedWorkspace] });
        let workspace_center: Option<Retained<AnyObject>> = workspace
            .as_deref()
            .and_then(|ws| unsafe { msg_send![ws, notificationCenter] });

        let add = |center: &AnyObject,
                   name: &NSString,
                   reason: &'static str|
         -> Option<Retained<AnyObject>> {
            let block = RcBlock::new(move |_: *mut AnyObject| {
                let controller = LIFECYCLE_SPEECH.lock().unwrap_or_else(PoisonError::into_inner).upgrade();
                if let Some(controller) = controller {
                    controller.teardown(reason);
                }
                #[cfg(feature = "napi")]
                if let Some(controller) = crate::AUDIO_DUCK.get() {
                    controller.restore(None);
                }
            });
            unsafe {
                msg_send![
                    center,
                    addObserverForName: name,
                    object: None::<&AnyObject>,
                    queue: None::<&AnyObject>,
                    usingBlock: &*block
                ]
            }
        };

        let mut tokens = Vec::new();
        if let Some(tok) = add(
            &default_center,
            ns_string!("NSApplicationWillHideNotification"),
            "hidden",
        ) {
            tokens.push(tok);
        }
        if let Some(ws_center) = workspace_center.as_deref() {
            if let Some(tok) = add(
                ws_center,
                ns_string!("NSWorkspaceWillSleepNotification"),
                "suspend",
            ) {
                tokens.push(tok);
            }
        }
        *slot.borrow_mut() = tokens;
    });
}
