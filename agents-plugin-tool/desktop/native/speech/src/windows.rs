//! Windows native STT backend using WinRT `Windows.Media.SpeechRecognition`,
//! ported from the Tauri shell's `desktop/src/windows_speech.rs`.
//!
//! Uses `SpeechRecognizer` + `ContinuousRecognitionSession` with zero audio
//! written to disk. Availability depends on installed Windows speech language
//! packs and the Windows Online Speech Recognition privacy setting (`0x80045509`);
//! Windows is never claimed to be offline (`on_device: false`).
//!
//! ## Threading
//!
//! Unchanged from Tauri: `start` and `stop` run on spawned worker threads
//! (WinRT objects are agile and the `windows` crate joins the MTA on first
//! activation), and WinRT raises `HypothesisGenerated` / `ResultGenerated` /
//! `Completed` on its own thread pool. Each handler hands its text to the
//! controller, which emits through the ThreadsafeFunction, so nothing here
//! touches the JS thread. `cancel` runs on the caller's thread, as the Tauri
//! window-event teardown did.
//!
//! The only structural change: the active-session slot is an
//! `Arc<Mutex<..>>` the worker threads clone, instead of being reached
//! through `Controller::backend_active()`.

use std::sync::{Arc, Mutex, PoisonError};

use windows::{
    core::{HRESULT, HSTRING},
    Foundation::TypedEventHandler,
    Globalization::Language,
    Media::SpeechRecognition::{
        SpeechContinuousRecognitionCompletedEventArgs,
        SpeechContinuousRecognitionResultGeneratedEventArgs, SpeechContinuousRecognitionSession,
        SpeechRecognitionHypothesisGeneratedEventArgs, SpeechRecognitionResultStatus,
        SpeechRecognizer,
    },
};

use crate::controller::{Backend, Controller};
use crate::event::{match_supported_locale, SpeechEvent};

/// WinRT `SPERR_SPEECH_PRIVACY_POLICY_NOT_DECLINED` (Online speech recognition
/// privacy toggle is off in Windows Settings -> Privacy & security -> Speech).
const HRES_PRIVACY_DISABLED: HRESULT = HRESULT(0x8004_5509_u32 as i32);
/// `SPERR_NOT_FOUND` (no matching installed speech language pack).
const HRES_LANGUAGE_NOT_FOUND: HRESULT = HRESULT(0x8004_503A_u32 as i32);

struct ActiveSession {
    id: u64,
    recognizer: SpeechRecognizer,
    session: SpeechContinuousRecognitionSession,
    hyp_token: i64,
    res_token: i64,
    done_token: i64,
    _committed: Arc<Mutex<String>>,
}

impl ActiveSession {
    fn detach_and_close(self, cancel: bool) {
        let _ = self.recognizer.RemoveHypothesisGenerated(self.hyp_token);
        let _ = self.session.RemoveResultGenerated(self.res_token);
        let _ = self.session.RemoveCompleted(self.done_token);
        if cancel {
            if let Ok(op) = self.session.CancelAsync() {
                let _ = op.join();
            }
        }
        let _ = self.recognizer.Close();
    }
}

type Slot = Arc<Mutex<Option<ActiveSession>>>;

#[derive(Default)]
pub(crate) struct WinBackend {
    active: Slot,
}

fn lock_slot(slot: &Slot) -> std::sync::MutexGuard<'_, Option<ActiveSession>> {
    slot.lock().unwrap_or_else(PoisonError::into_inner)
}

fn close_if(slot: &Slot, id: u64, cancel: bool) {
    let prev = {
        let mut guard = lock_slot(slot);
        if guard.as_ref().is_some_and(|active| active.id == id) {
            guard.take()
        } else {
            None
        }
    };
    if let Some(active) = prev {
        active.detach_and_close(cancel);
    }
}

fn supported_language_tags() -> Vec<String> {
    let Ok(list) = SpeechRecognizer::SupportedTopicLanguages() else {
        return Vec::new();
    };
    let mut tags = Vec::new();
    if let Ok(count) = list.Size() {
        for idx in 0..count {
            if let Ok(lang) = list.GetAt(idx) {
                if let Ok(tag) = lang.LanguageTag() {
                    tags.push(tag.to_string());
                }
            }
        }
    }
    tags
}

fn resolve_language(requested: Option<&str>) -> Result<(Language, String), (&'static str, String)> {
    let supported = supported_language_tags();
    if let Some(req) = requested.filter(|s| !s.trim().is_empty()) {
        if let Some(matched) = match_supported_locale(req, &supported) {
            let lang = Language::CreateLanguage(&HSTRING::from(matched)).map_err(|_| {
                (
                    "language_unavailable",
                    format!("Windows Speech language '{matched}' could not be initialized."),
                )
            })?;
            return Ok((lang, matched.to_owned()));
        }
        return Err((
            "language_unavailable",
            format!(
                "Windows Speech language pack for '{req}' is not installed. Install it in Settings > Time & language > Speech."
            ),
        ));
    }

    let sys = SpeechRecognizer::SystemSpeechLanguage().map_err(|_| {
        (
            "language_unavailable",
            "No Windows Speech language is configured. Configure one in Settings > Time & language > Speech."
                .to_owned(),
        )
    })?;
    let tag = sys.LanguageTag().map(|t| t.to_string()).unwrap_or_default();
    if !supported.is_empty() && !tag.is_empty() && match_supported_locale(&tag, &supported).is_none()
    {
        return Err((
            "language_unavailable",
            format!(
                "Windows Speech language pack for '{tag}' is not installed. Install it in Settings > Time & language > Speech."
            ),
        ));
    }
    Ok((sys, tag))
}

fn map_winrt_error(err: &windows::core::Error) -> (&'static str, String) {
    let code = err.code();
    if code == HRES_PRIVACY_DISABLED {
        return (
            "privacy_disabled",
            "Online speech recognition is disabled. Enable it in Windows Settings > Privacy & security > Speech."
                .to_owned(),
        );
    }
    if code == HRES_LANGUAGE_NOT_FOUND {
        return (
            "language_unavailable",
            "Required Windows Speech language pack is missing. Install it in Settings > Time & language > Speech."
                .to_owned(),
        );
    }
    (
        "recognizer_unavailable",
        format!("Windows Speech Recognition failed ({code:?})."),
    )
}

fn append_utterance(buf: &mut String, piece: &str) {
    let piece = piece.trim();
    if piece.is_empty() {
        return;
    }
    if !buf.is_empty() {
        buf.push(' ');
    }
    buf.push_str(piece);
}

fn not_ready(locale: Option<String>, code: &str, reason: String) -> SpeechEvent {
    SpeechEvent::Ready {
        available: false,
        on_device: false,
        locale,
        code: Some(code.to_owned()),
        reason: Some(reason),
    }
}

impl Backend for WinBackend {
    fn available(&self) -> bool {
        true
    }

    fn probe_status(&self, locale: Option<&str>) -> SpeechEvent {
        let (lang, tag) = match resolve_language(locale) {
            Ok(resolved) => resolved,
            Err((code, reason)) => return not_ready(locale.map(str::to_owned), code, reason),
        };
        let recognizer = match SpeechRecognizer::Create(&lang) {
            Ok(r) => r,
            Err(err) => {
                let (code, reason) = map_winrt_error(&err);
                return not_ready(Some(tag), code, reason);
            }
        };
        let compiled = recognizer.CompileConstraintsAsync().and_then(|op| op.join());
        let _ = recognizer.Close();
        match compiled {
            Ok(result) => match result.Status() {
                Ok(SpeechRecognitionResultStatus::Success) => SpeechEvent::Ready {
                    available: true,
                    on_device: false,
                    locale: Some(tag),
                    code: None,
                    reason: None,
                },
                Ok(SpeechRecognitionResultStatus::TopicLanguageNotSupported) => not_ready(
                    Some(tag),
                    "language_unavailable",
                    "The selected Windows Speech language does not support dictation.".to_owned(),
                ),
                _ => not_ready(
                    Some(tag),
                    "recognizer_unavailable",
                    "Windows Speech Recognition could not compile dictation constraints.".to_owned(),
                ),
            },
            Err(err) => {
                let (code, reason) = map_winrt_error(&err);
                not_ready(Some(tag), code, reason)
            }
        }
    }

    fn start(&self, controller: Arc<Controller>, id: u64, locale: Option<String>) {
        let slot = self.active.clone();
        std::thread::spawn(move || run_start(controller, slot, id, locale));
    }

    fn stop(&self, controller: Arc<Controller>, id: u64) {
        let session = {
            let guard = lock_slot(&self.active);
            guard
                .as_ref()
                .filter(|active| active.id == id)
                .map(|active| active.session.clone())
        };
        let slot = self.active.clone();
        std::thread::spawn(move || {
            if let Some(session) = session {
                if let Ok(op) = session.StopAsync() {
                    let _ = op.join();
                }
            }
            // Release the recognizer and settle with any buffered partial if
            // `Completed` has not already finalized the session.
            controller.deliver_stopped_fallback(id);
            close_if(&slot, id, false);
        });
    }

    fn cancel(&self, id: u64) {
        close_if(&self.active, id, true);
    }
}

fn run_start(controller: Arc<Controller>, slot: Slot, id: u64, locale: Option<String>) {
    if !controller.is_active(id) {
        return;
    }
    let fail = |code: &str, reason: String| controller.deliver_error(id, code, Some(reason));
    let (lang, _tag) = match resolve_language(locale.as_deref()) {
        Ok(pair) => pair,
        Err((code, reason)) => return fail(code, reason),
    };
    let recognizer = match SpeechRecognizer::Create(&lang) {
        Ok(r) => r,
        Err(err) => {
            let (code, reason) = map_winrt_error(&err);
            return fail(code, reason);
        }
    };
    match recognizer.CompileConstraintsAsync().and_then(|op| op.join()) {
        Ok(res) if res.Status().ok() == Some(SpeechRecognitionResultStatus::Success) => {}
        Ok(res) => {
            let _ = recognizer.Close();
            let (code, reason) = match res.Status().ok() {
                Some(SpeechRecognitionResultStatus::TopicLanguageNotSupported) => (
                    "language_unavailable",
                    "The selected Windows Speech language does not support dictation.".to_owned(),
                ),
                _ => (
                    "recognizer_unavailable",
                    "Windows Speech Recognition failed to prepare dictation.".to_owned(),
                ),
            };
            return fail(code, reason);
        }
        Err(err) => {
            let _ = recognizer.Close();
            let (code, reason) = map_winrt_error(&err);
            return fail(code, reason);
        }
    }
    let session = match recognizer.ContinuousRecognitionSession() {
        Ok(s) => s,
        Err(err) => {
            let _ = recognizer.Close();
            let (code, reason) = map_winrt_error(&err);
            return fail(code, reason);
        }
    };

    let committed = Arc::new(Mutex::new(String::new()));

    let hyp_ctrl = controller.clone();
    let hyp_committed = committed.clone();
    let hyp_token = match recognizer.HypothesisGenerated(&TypedEventHandler::new(
        move |_: windows::core::Ref<SpeechRecognizer>,
              args: windows::core::Ref<SpeechRecognitionHypothesisGeneratedEventArgs>| {
            if let Some(args) = args.as_ref() {
                if let Ok(hyp) = args.Hypothesis() {
                    if let Ok(text) = hyp.Text() {
                        let mut combined = hyp_committed
                            .lock()
                            .unwrap_or_else(PoisonError::into_inner)
                            .clone();
                        append_utterance(&mut combined, &text.to_string());
                        hyp_ctrl.deliver_partial(id, combined);
                    }
                }
            }
            Ok(())
        },
    )) {
        Ok(tok) => tok,
        Err(err) => {
            let _ = recognizer.Close();
            let (code, reason) = map_winrt_error(&err);
            return fail(code, reason);
        }
    };

    let res_ctrl = controller.clone();
    let res_committed = committed.clone();
    let res_token = match session.ResultGenerated(&TypedEventHandler::new(
        move |_: windows::core::Ref<SpeechContinuousRecognitionSession>,
              args: windows::core::Ref<SpeechContinuousRecognitionResultGeneratedEventArgs>| {
            if let Some(args) = args.as_ref() {
                if let Ok(result) = args.Result() {
                    if let Ok(text) = result.Text() {
                        let mut buf = res_committed.lock().unwrap_or_else(PoisonError::into_inner);
                        append_utterance(&mut buf, &text.to_string());
                        let snapshot = buf.clone();
                        drop(buf);
                        res_ctrl.deliver_partial(id, snapshot);
                    }
                }
            }
            Ok(())
        },
    )) {
        Ok(tok) => tok,
        Err(err) => {
            let _ = recognizer.RemoveHypothesisGenerated(hyp_token);
            let _ = recognizer.Close();
            let (code, reason) = map_winrt_error(&err);
            return fail(code, reason);
        }
    };

    let done_ctrl = controller.clone();
    let done_committed = committed.clone();
    let done_token = match session.Completed(&TypedEventHandler::new(
        move |_: windows::core::Ref<SpeechContinuousRecognitionSession>,
              args: windows::core::Ref<SpeechContinuousRecognitionCompletedEventArgs>| {
            let status = args
                .as_ref()
                .and_then(|a| a.Status().ok())
                .unwrap_or(SpeechRecognitionResultStatus::Unknown);
            if done_ctrl.is_stopping(id) || status == SpeechRecognitionResultStatus::Success {
                let final_text = done_committed
                    .lock()
                    .unwrap_or_else(PoisonError::into_inner)
                    .clone();
                done_ctrl.deliver_final(id, final_text);
            } else if done_ctrl.is_active(id) {
                let (code, reason) = match status {
                    SpeechRecognitionResultStatus::MicrophoneUnavailable => (
                        "audio_error",
                        "Microphone is unavailable. Check Windows Microphone privacy settings."
                            .to_owned(),
                    ),
                    SpeechRecognitionResultStatus::TopicLanguageNotSupported => (
                        "language_unavailable",
                        "Windows Speech language pack is not available.".to_owned(),
                    ),
                    SpeechRecognitionResultStatus::NetworkFailure => (
                        "recognizer_unavailable",
                        "Windows online speech recognition requires network connectivity."
                            .to_owned(),
                    ),
                    SpeechRecognitionResultStatus::UserCanceled => {
                        return Ok(());
                    }
                    _ => (
                        "recognition_error",
                        "Windows Speech Recognition stopped unexpectedly.".to_owned(),
                    ),
                };
                done_ctrl.deliver_error(id, code, Some(reason));
            }
            Ok(())
        },
    )) {
        Ok(tok) => tok,
        Err(err) => {
            let _ = recognizer.RemoveHypothesisGenerated(hyp_token);
            let _ = session.RemoveResultGenerated(res_token);
            let _ = recognizer.Close();
            let (code, reason) = map_winrt_error(&err);
            return fail(code, reason);
        }
    };

    if !controller.is_active(id) {
        let _ = recognizer.RemoveHypothesisGenerated(hyp_token);
        let _ = session.RemoveResultGenerated(res_token);
        let _ = session.RemoveCompleted(done_token);
        let _ = recognizer.Close();
        return;
    }

    let prev = lock_slot(&slot).replace(ActiveSession {
        id,
        recognizer: recognizer.clone(),
        session: session.clone(),
        hyp_token,
        res_token,
        done_token,
        _committed: committed,
    });
    if let Some(prev) = prev {
        prev.detach_and_close(true);
    }
    // A cancel that ran between the check above and the insert found an
    // empty slot; re-check so the microphone is never opened for it.
    // (Added over the Tauri port: the state is set before the slot is
    // checked on cancel, and the slot before the state here.)
    if !controller.is_active(id) {
        close_if(&slot, id, false);
        return;
    }

    if let Err(err) = session.StartAsync().and_then(|op| op.join()) {
        close_if(&slot, id, true);
        let (code, reason) = map_winrt_error(&err);
        fail(code, reason);
    }
}
