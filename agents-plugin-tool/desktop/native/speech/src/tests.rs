//! Ports of the Tauri `speech.rs` unit tests (the origin gate and
//! `werkschaft:speech:` message parsing moved to native-bridges.cjs /
//! speech-forward.cjs and are tested there), plus event serialization
//! checks against the shape speech-loader.cjs documents.

use serde_json::json;

use crate::event::{match_supported_locale, sanitize_locale, SpeechEvent, LOCALE_MAX};
use crate::session::{SessionState, StartError, StopAction};
use crate::text::{is_disjoint_jump, normalize_hangul_nfc};

fn partial(text: &str) -> Option<SpeechEvent> {
    Some(SpeechEvent::Partial { text: text.into() })
}

fn final_(text: &str) -> Option<SpeechEvent> {
    Some(SpeechEvent::Final { text: text.into() })
}

#[test]
fn sanitize_locale_matches_speech_rs_and_speech_loader() {
    assert_eq!(sanitize_locale(None), Some(None));
    assert_eq!(sanitize_locale(Some("   ")), Some(None));
    assert_eq!(sanitize_locale(Some(" ko_KR ")), Some(Some("ko-KR".into())));
    assert_eq!(sanitize_locale(Some("en-US")), Some(Some("en-US".into())));
    let max = "a".repeat(LOCALE_MAX);
    assert_eq!(sanitize_locale(Some(&max)), Some(Some(max.clone())));
    assert_eq!(sanitize_locale(Some(&"a".repeat(LOCALE_MAX + 1))), None);
    assert_eq!(sanitize_locale(Some("en-US; rm -rf")), None);
    assert_eq!(sanitize_locale(Some("en US")), None);
    assert_eq!(sanitize_locale(Some("en-US@x")), None);
}

#[test]
fn events_serialize_with_type_tag_snake_case_and_omitted_options() {
    let ready = SpeechEvent::Ready {
        available: false,
        on_device: false,
        locale: Some("ko-KR".into()),
        code: Some("privacy_disabled".into()),
        reason: Some("Enable Online speech recognition".into()),
    };
    assert_eq!(
        ready.to_json(),
        json!({"type": "ready", "available": false, "on_device": false, "locale": "ko-KR",
               "code": "privacy_disabled", "reason": "Enable Online speech recognition"})
    );
    let bare_ready = SpeechEvent::Ready {
        available: true,
        on_device: true,
        locale: None,
        code: None,
        reason: None,
    };
    assert_eq!(
        serde_json::to_string(&bare_ready).unwrap(),
        r#"{"type":"ready","available":true,"on_device":true}"#
    );
    assert_eq!(
        SpeechEvent::Partial { text: "hi".into() }.to_json(),
        json!({"type": "partial", "text": "hi"})
    );
    assert_eq!(
        SpeechEvent::Final { text: "".into() }.to_json(),
        json!({"type": "final", "text": ""})
    );
    assert_eq!(
        SpeechEvent::error("busy", "Native speech recognition is already active.").to_json(),
        json!({"type": "error", "code": "busy", "reason": "Native speech recognition is already active."})
    );
    assert_eq!(
        SpeechEvent::Error { code: "cancelled".into(), reason: None }.to_json(),
        json!({"type": "error", "code": "cancelled"})
    );
    assert_eq!(
        SpeechEvent::Hidden { reason: Some("tray".into()) }.to_json(),
        json!({"type": "hidden", "reason": "tray"})
    );
    assert_eq!(SpeechEvent::Hidden { reason: None }.to_json(), json!({"type": "hidden"}));
}

#[test]
fn session_state_enforces_single_owner_and_teardown_lifecycle() {
    let mut s = SessionState::default();
    let id1 = s.start().expect("first start succeeds");
    assert_eq!(s.start(), Err(StartError::Busy), "second start refused");

    assert_eq!(s.on_partial(id1, "hello".into()), partial("hello"));
    assert_eq!(s.on_partial(id1 + 99, "stale".into()), None, "stale session id ignored");

    assert_eq!(s.begin_stop(), StopAction::Stop(id1));
    assert_eq!(
        s.begin_stop(),
        StopAction::AlreadyStopping,
        "duplicate stop must not reset Stopping state"
    );
    assert_eq!(s.start(), Err(StartError::Busy), "still busy while stopping");
    assert_eq!(s.on_final(id1, "hello world".into()), final_("hello world"));
    assert_eq!(s.on_final(id1, "duplicate".into()), None);
    assert_eq!(s.begin_stop(), StopAction::Idle);

    // Fallback final when stop finishes without OS final callback.
    let id2 = s.start().expect("idle again");
    let _ = s.on_partial(id2, "partial text".into());
    assert_eq!(s.begin_stop(), StopAction::Stop(id2));
    assert_eq!(s.finish_stopping_with_fallback(id2), final_("partial text"));

    // Teardown cancels active session and produces hidden notice.
    let id3 = s.start().expect("idle after fallback");
    let (cancelled, hidden) = s.teardown("minimized");
    assert_eq!(cancelled, Some(id3));
    assert_eq!(hidden, SpeechEvent::Hidden { reason: Some("minimized".into()) });
    assert_eq!(s.on_partial(id3, "late".into()), None);

    // Teardown when idle still emits hidden notice with no cancelled id.
    let (cancelled_idle, hidden_idle) = s.teardown("tray");
    assert_eq!(cancelled_idle, None);
    assert_eq!(hidden_idle, SpeechEvent::Hidden { reason: Some("tray".into()) });

    // Cancel returns id and resets to idle; error returns to idle.
    let id4 = s.start().unwrap();
    assert_eq!(s.cancel(), Some(id4));
    assert_eq!(s.cancel(), None);

    let id5 = s.start().unwrap();
    assert_eq!(
        s.on_error(id5, "audio_error", Some("no mic".into())),
        Some(SpeechEvent::Error { code: "audio_error".into(), reason: Some("no mic".into()) })
    );
    assert!(s.start().is_ok());
}

#[test]
fn match_supported_locale_prefers_exact_then_primary_language() {
    let supported = vec!["en-US".into(), "ko-KR".into(), "ja-JP".into()];
    assert_eq!(match_supported_locale("ko-KR", &supported), Some("ko-KR"));
    assert_eq!(match_supported_locale("ko_kr", &supported), Some("ko-KR"));
    assert_eq!(match_supported_locale("ko", &supported), Some("ko-KR"));
    assert_eq!(match_supported_locale("en-GB", &supported), Some("en-US"));
    assert_eq!(match_supported_locale("fr-FR", &supported), None);
}

#[test]
fn session_state_accumulates_across_pause_clear_and_disjoint_jump() {
    let mut s = SessionState::default();

    // 1. Clear-to-empty followed by new phrase and empty final.
    let id1 = s.start().unwrap();
    assert_eq!(s.on_partial(id1, "첫 번째 문장입니다".into()), partial("첫 번째 문장입니다"));
    assert_eq!(s.on_partial(id1, "".into()), partial("첫 번째 문장입니다"));
    assert_eq!(
        s.on_partial(id1, "두 번째 문장".into()),
        partial("첫 번째 문장입니다 두 번째 문장")
    );
    assert_eq!(s.on_final(id1, "".into()), final_("첫 번째 문장입니다 두 번째 문장"));

    // 2. Guarded disjoint jump without empty frame.
    let id2 = s.start().unwrap();
    assert_eq!(s.on_partial(id2, "첫 번째 문장입니다".into()), partial("첫 번째 문장입니다"));
    assert_eq!(s.on_partial(id2, "두 번째".into()), partial("첫 번째 문장입니다 두 번째"));
    assert_eq!(
        s.on_final(id2, "두 번째 문장".into()),
        final_("첫 번째 문장입니다 두 번째 문장")
    );

    // 3. Fallback when stopping preserves all accumulated segments.
    let id3 = s.start().unwrap();
    let _ = s.on_partial(id3, "첫 문장입니다".into());
    let _ = s.on_partial(id3, "".into());
    let _ = s.on_partial(id3, "둘째 문장".into());
    assert_eq!(s.begin_stop(), StopAction::Stop(id3));
    assert_eq!(s.finish_stopping_with_fallback(id3), final_("첫 문장입니다 둘째 문장"));
}

#[test]
fn session_state_refines_minor_hangul_and_nfd_in_place_and_dedups_cumulative_reemission() {
    let mut s = SessionState::default();

    // Short hypothesis and Hangul refinement must NOT false-promote.
    let id1 = s.start().unwrap();
    assert_eq!(s.on_partial(id1, "고양이".into()), partial("고양이"));
    assert_eq!(s.on_partial(id1, "거야 이".into()), partial("거야 이"));
    assert_eq!(s.on_final(id1, "거야 이".into()), final_("거야 이"));

    let id2 = s.start().unwrap();
    assert_eq!(s.on_partial(id2, "안녕 하세".into()), partial("안녕 하세"));
    assert_eq!(s.on_partial(id2, "안녕하세요".into()), partial("안녕하세요"));
    assert_eq!(s.on_final(id2, "안녕하세요".into()), final_("안녕하세요"));

    // Transient empty flicker followed by NFD/NFC cumulative re-emission must not duplicate.
    let nfd_first = "\u{110E}\u{1165}\u{11BA} \u{1107}\u{1165}\u{11AB}\u{110D}\u{1162} \u{1106}\u{116E}\u{11AB}\u{110C}\u{1161}\u{11BC}\u{110B}\u{1175}\u{11B8}\u{1102}\u{1175}\u{1103}\u{1161}";
    let id3 = s.start().unwrap();
    assert_eq!(s.on_partial(id3, nfd_first.into()), partial(nfd_first));
    assert_eq!(s.on_partial(id3, "".into()), partial("첫 번째 문장입니다"));
    assert_eq!(
        s.on_partial(id3, "첫 번째 문장입니다 두 번째".into()),
        partial("첫 번째 문장입니다 두 번째")
    );
    assert_eq!(
        s.on_final(id3, "첫 번째 문장입니다 두 번째".into()),
        final_("첫 번째 문장입니다 두 번째")
    );

    // Windows-style cumulative partials stay single and clean.
    let id4 = s.start().unwrap();
    assert_eq!(s.on_partial(id4, "hello".into()), partial("hello"));
    assert_eq!(s.on_partial(id4, "hello world".into()), partial("hello world"));
    assert_eq!(s.on_partial(id4, "hello world again".into()), partial("hello world again"));
    assert_eq!(s.on_final(id4, "hello world".into()), final_("hello world"));
}

#[test]
fn session_state_rescues_spoken_text_on_non_cancelled_error() {
    let mut s = SessionState::default();
    let id1 = s.start().unwrap();
    let _ = s.on_partial(id1, "첫 번째 문장입니다".into());
    let _ = s.on_partial(id1, "".into());
    let _ = s.on_partial(id1, "두 번째".into());
    assert_eq!(
        s.on_error(id1, "recognition_error", Some("No speech detected".into())),
        final_("첫 번째 문장입니다 두 번째")
    );
    // Zero-speech error still emits Error (also verifies error rescue returned to idle).
    let id2 = s.start().expect("returns to idle after error rescue");
    let _ = s.on_partial(id2, "   ".into());
    assert_eq!(
        s.on_error(id2, "recognizer_unavailable", Some("LSR 201".into())),
        Some(SpeechEvent::Error {
            code: "recognizer_unavailable".into(),
            reason: Some("LSR 201".into())
        })
    );
    // A cancelled error never rescues text.
    let id3 = s.start().unwrap();
    let _ = s.on_partial(id3, "spoken".into());
    assert_eq!(
        s.on_error(id3, "cancelled", None),
        Some(SpeechEvent::Error { code: "cancelled".into(), reason: None })
    );
}

#[test]
fn session_state_multi_pause_suffix_dedup_and_punctuation_guard() {
    let mut s = SessionState::default();

    // 1. 2 pauses + Final(seg2) on Stop must not duplicate seg2.
    let id1 = s.start().unwrap();
    let _ = s.on_partial(id1, "첫 번째 문장입니다".into());
    let _ = s.on_partial(id1, "".into());
    let _ = s.on_partial(id1, "두 번째 문장입니다".into());
    let _ = s.on_partial(id1, "".into());
    assert_eq!(
        s.on_final(id1, "두 번째 문장입니다".into()),
        final_("첫 번째 문장입니다 두 번째 문장입니다")
    );

    // 2. Pause 1 (reset) + Pause 2 (transient empty flicker) + continuation of seg2.
    let id2 = s.start().unwrap();
    let _ = s.on_partial(id2, "첫 번째 문장입니다".into());
    let _ = s.on_partial(id2, "".into());
    let _ = s.on_partial(id2, "두 번째".into());
    let _ = s.on_partial(id2, "".into());
    assert_eq!(
        s.on_partial(id2, "두 번째 문장입니다".into()),
        partial("첫 번째 문장입니다 두 번째 문장입니다")
    );
    assert_eq!(
        s.on_final(id2, "두 번째 문장입니다".into()),
        final_("첫 번째 문장입니다 두 번째 문장입니다")
    );

    // 3. Disjoint jump + transient empty flicker + continuation.
    let id3 = s.start().unwrap();
    let _ = s.on_partial(id3, "첫 번째 문장입니다".into());
    let _ = s.on_partial(id3, "두 번째".into());
    let _ = s.on_partial(id3, "".into());
    assert_eq!(
        s.on_partial(id3, "두 번째 문장입니다".into()),
        partial("첫 번째 문장입니다 두 번째 문장입니다")
    );
    assert_eq!(
        s.on_final(id3, "두 번째 문장입니다".into()),
        final_("첫 번째 문장입니다 두 번째 문장입니다")
    );

    // 4. Punctuation-only incoming partial must not falsely trigger disjoint jump.
    assert!(!is_disjoint_jump("첫 번째 문장입니다", "."));
    assert!(!is_disjoint_jump("첫 번째 문장입니다", "..."));
    assert!(!is_disjoint_jump("첫 번째 문장입니다", "?"));
    let id4 = s.start().unwrap();
    let _ = s.on_partial(id4, "첫 번째 문장입니다".into());
    assert_eq!(s.on_partial(id4, ".".into()), partial("."));
    assert_eq!(
        s.on_final(id4, "첫 번째 문장입니다.".into()),
        final_("첫 번째 문장입니다.")
    );
}

#[test]
fn normalize_hangul_nfc_boundaries() {
    assert_eq!(normalize_hangul_nfc("hello"), "hello");
    assert_eq!(normalize_hangul_nfc("\u{1100}\u{1161}"), "가"); // L + V
    assert_eq!(normalize_hangul_nfc("\u{1100}\u{1161}\u{11A8}"), "각"); // L + V + T
    assert_eq!(normalize_hangul_nfc("\u{AC00}\u{11A8}"), "각"); // LV + T
    assert_eq!(normalize_hangul_nfc("\u{AC01}\u{11A8}"), "\u{AC01}\u{11A8}"); // LVT + T stays distinct
    assert_eq!(normalize_hangul_nfc("\u{1100}\u{11A8}"), "\u{1100}\u{11A8}"); // L + T stays distinct
    assert_eq!(normalize_hangul_nfc("e\u{0301}"), "e\u{0301}"); // Non-Hangul combining mark untouched
}
