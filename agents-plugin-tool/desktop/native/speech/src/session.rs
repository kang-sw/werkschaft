//! `SpeechAccumulator` and the single-owner `SessionState` machine, ported
//! verbatim from the Tauri `speech.rs`. Pure Rust: no napi, no OS calls.

use crate::event::SpeechEvent;
use crate::text::{is_disjoint_jump, normalize_hangul_nfc, strip_committed_segments_prefix};

/// Accumulates pre-pause segments when an OS recognizer resets its partial
/// buffer across silence pauses while keeping normal in-place refinement intact.
#[derive(Debug, Default, Clone, PartialEq, Eq)]
pub(crate) struct SpeechAccumulator {
    committed_segments: Vec<String>,
    current_partial: String,
}

impl SpeechAccumulator {
    pub(crate) fn current_text(&self) -> String {
        let committed = self.committed_segments.join(" ");
        let cur = self.current_partial.trim();
        if committed.is_empty() {
            return self.current_partial.clone();
        }
        if cur.is_empty() {
            return committed;
        }
        format!("{committed} {cur}")
    }

    pub(crate) fn has_speech(&self) -> bool {
        !self.committed_segments.is_empty() || !self.current_partial.trim().is_empty()
    }

    fn apply_incoming(&mut self, raw: &str, promote_empty: bool) -> String {
        let next = if self.committed_segments.is_empty() || raw.trim().is_empty() {
            raw.to_owned()
        } else {
            strip_committed_segments_prefix(&self.committed_segments, raw)
                .unwrap_or_else(|| raw.to_owned())
        };
        if next.trim().is_empty() {
            if promote_empty && !self.current_partial.trim().is_empty() {
                self.committed_segments
                    .push(normalize_hangul_nfc(self.current_partial.trim()));
                self.current_partial.clear();
            }
            return self.current_text();
        }
        if is_disjoint_jump(&self.current_partial, &next) {
            self.committed_segments
                .push(normalize_hangul_nfc(self.current_partial.trim()));
        }
        self.current_partial = next;
        self.current_text()
    }

    pub(crate) fn on_partial(&mut self, raw: &str) -> String {
        self.apply_incoming(raw, true)
    }

    pub(crate) fn on_final(&mut self, raw: &str) -> String {
        self.apply_incoming(raw, false)
    }
}

/// Pure single-owner recognition session state machine.
///
/// Tracks an active monotonic session id so stale callbacks from a cancelled
/// or previously finished OS task are ignored and a concurrent `start` is
/// refused with `busy`.
#[derive(Debug, Default)]
pub struct SessionState {
    next_id: u64,
    phase: SessionPhase,
}

#[derive(Debug, Default, PartialEq, Eq)]
enum SessionPhase {
    #[default]
    Idle,
    Listening {
        id: u64,
        acc: SpeechAccumulator,
    },
    Stopping {
        id: u64,
        acc: SpeechAccumulator,
    },
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum StartError {
    Busy,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum StopAction {
    Stop(u64),
    AlreadyStopping,
    Idle,
}

impl SessionState {
    pub fn start(&mut self) -> Result<u64, StartError> {
        if !matches!(self.phase, SessionPhase::Idle) {
            return Err(StartError::Busy);
        }
        self.next_id += 1;
        let id = self.next_id;
        self.phase = SessionPhase::Listening {
            id,
            acc: SpeechAccumulator::default(),
        };
        Ok(id)
    }

    pub fn is_active(&self, id: u64) -> bool {
        matches!(
            self.phase,
            SessionPhase::Listening { id: cur, .. } | SessionPhase::Stopping { id: cur, .. }
                if cur == id
        )
    }

    pub fn is_stopping(&self, id: u64) -> bool {
        matches!(self.phase, SessionPhase::Stopping { id: cur, .. } if cur == id)
    }

    pub fn on_partial(&mut self, id: u64, text: String) -> Option<SpeechEvent> {
        match &mut self.phase {
            SessionPhase::Listening { id: cur, acc } | SessionPhase::Stopping { id: cur, acc }
                if *cur == id =>
            {
                let accumulated = acc.on_partial(&text);
                Some(SpeechEvent::Partial { text: accumulated })
            }
            _ => None,
        }
    }

    pub fn on_final(&mut self, id: u64, text: String) -> Option<SpeechEvent> {
        if !self.is_active(id) {
            return None;
        }
        let mut acc = match std::mem::take(&mut self.phase) {
            SessionPhase::Listening { acc, .. } | SessionPhase::Stopping { acc, .. } => acc,
            SessionPhase::Idle => return None,
        };
        let final_text = acc.on_final(&text);
        Some(SpeechEvent::Final { text: final_text })
    }

    /// Transitions `Listening -> Stopping` and returns the stop action without
    /// clobbering an already-stopping session on duplicate stop requests.
    pub fn begin_stop(&mut self) -> StopAction {
        match self.phase {
            SessionPhase::Idle => StopAction::Idle,
            SessionPhase::Stopping { .. } => StopAction::AlreadyStopping,
            SessionPhase::Listening { .. } => {
                let SessionPhase::Listening { id, acc } = std::mem::take(&mut self.phase) else {
                    unreachable!();
                };
                self.phase = SessionPhase::Stopping { id, acc };
                StopAction::Stop(id)
            }
        }
    }

    /// If session `id` is still in `Stopping`, finishes it with the accumulated
    /// partial text so the frontend never stalls waiting for a final event.
    pub fn finish_stopping_with_fallback(&mut self, id: u64) -> Option<SpeechEvent> {
        if !self.is_stopping(id) {
            return None;
        }
        let SessionPhase::Stopping { acc, .. } = std::mem::take(&mut self.phase) else {
            return None;
        };
        Some(SpeechEvent::Final {
            text: acc.current_text(),
        })
    }

    /// Records a fatal error for session `id`, returning to `Idle`.
    /// If non-cancelled accumulated speech is already present, rescues it into
    /// `SpeechEvent::Final` so a silence-pause error never wipes spoken text.
    pub fn on_error(
        &mut self,
        id: u64,
        code: impl Into<String>,
        reason: Option<String>,
    ) -> Option<SpeechEvent> {
        if !self.is_active(id) {
            return None;
        }
        let acc = match std::mem::take(&mut self.phase) {
            SessionPhase::Listening { acc, .. } | SessionPhase::Stopping { acc, .. } => acc,
            SessionPhase::Idle => return None,
        };
        let code_str = code.into();
        if code_str != "cancelled" && acc.has_speech() {
            return Some(SpeechEvent::Final {
                text: acc.current_text(),
            });
        }
        Some(SpeechEvent::Error {
            code: code_str,
            reason,
        })
    }

    /// Cancels an active session (`Listening` or `Stopping`), returning its id.
    pub fn cancel(&mut self) -> Option<u64> {
        match std::mem::take(&mut self.phase) {
            SessionPhase::Idle => None,
            SessionPhase::Listening { id, .. } | SessionPhase::Stopping { id, .. } => Some(id),
        }
    }

    /// Cancels any active session due to hide/minimize/tray/navigation/suspend.
    /// Returns `(cancelled_id, hidden_event)`.
    pub fn teardown(&mut self, reason: &str) -> (Option<u64>, SpeechEvent) {
        let cancelled = self.cancel();
        (
            cancelled,
            SpeechEvent::Hidden {
                reason: Some(reason.to_owned()),
            },
        )
    }
}
