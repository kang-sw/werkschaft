//! Memory-only output ducking, independent of speech recognition.
use std::{
    error::Error,
    fmt,
    sync::{Mutex, PoisonError},
};

pub const DIVERGENCE_EPSILON: f32 = 0.02;

#[derive(Clone, Debug)]
pub struct OutputState {
    pub device_id: String,
    pub volume: f32,
    pub muted: bool,
    pub volume_settable: bool,
    pub mute_settable: bool,
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum DuckError {
    Unavailable,
}

impl fmt::Display for DuckError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Unavailable => f.write_str("audio output is unavailable"),
        }
    }
}

impl Error for DuckError {}

pub trait AudioDuckBackend: Send + Sync {
    fn default_output(&self) -> Option<OutputState>;
    fn output(&self, device_id: &str) -> Option<OutputState>;
    fn set_volume(&self, device_id: &str, volume: f32) -> Result<(), DuckError>;
    fn set_muted(&self, device_id: &str, muted: bool) -> Result<(), DuckError>;
}

pub struct NullAudioDuckBackend;
impl AudioDuckBackend for NullAudioDuckBackend {
    fn default_output(&self) -> Option<OutputState> {
        None
    }
    fn output(&self, _: &str) -> Option<OutputState> {
        None
    }
    fn set_volume(&self, _: &str, _: f32) -> Result<(), DuckError> {
        Err(DuckError::Unavailable)
    }
    fn set_muted(&self, _: &str, _: bool) -> Result<(), DuckError> {
        Err(DuckError::Unavailable)
    }
}

#[derive(Clone)]
struct Ducked {
    token: u32,
    device_id: String,
    saved_volume: f32,
    saved_muted: bool,
    target_volume: f32,
    target_muted: bool,
    volume_changed: bool,
}

#[derive(Default)]
struct State {
    next_token: u32,
    active: Option<Ducked>,
}

pub struct AudioDuckController<B: AudioDuckBackend> {
    backend: B,
    state: Mutex<State>,
}

impl<B: AudioDuckBackend> AudioDuckController<B> {
    pub fn new(backend: B) -> Self {
        Self {
            backend,
            state: Mutex::new(State::default()),
        }
    }

    pub fn duck(&self, percent: u32) -> Option<u32> {
        let percent = percent.min(100);
        if percent == 100 {
            return None;
        }
        let mut state = self.state.lock().unwrap_or_else(PoisonError::into_inner);
        let live = match state.active.as_ref() {
            Some(active) => self.backend.output(&active.device_id)?,
            None => self.backend.default_output()?,
        };
        if state.active.is_none() && live.muted {
            return None;
        }
        if (percent == 0 && !live.mute_settable) || (percent != 0 && !live.volume_settable) {
            return None;
        }
        let mut active = state.active.clone().unwrap_or(Ducked {
            token: 0,
            device_id: live.device_id,
            saved_volume: live.volume,
            saved_muted: live.muted,
            target_volume: live.volume,
            target_muted: false,
            volume_changed: false,
        });
        if percent == 0 {
            self.backend.set_muted(&active.device_id, true).ok()?;
            active.target_muted = true;
        } else {
            if active.target_muted && !live.mute_settable {
                return None;
            }
            let target = (active.saved_volume * (percent as f32 / 100.0)).clamp(0.0, 1.0);
            self.backend.set_volume(&active.device_id, target).ok()?;
            active.target_volume = target;
            active.volume_changed = true;
            if active.target_muted {
                // Keep the successful volume write recoverable even if unmute fails.
                state.active = Some(active.clone());
                self.backend.set_muted(&active.device_id, false).ok()?;
                active.target_muted = false;
            }
        }
        state.next_token = state.next_token.wrapping_add(1).max(1);
        active.token = state.next_token;
        state.active = Some(active);
        Some(state.next_token)
    }

    pub fn restore(&self, token: Option<u32>) -> bool {
        // Serialize restoration with duck: an old restore must finish before
        // another call can capture its baseline or change the same device.
        let mut state = self.state.lock().unwrap_or_else(PoisonError::into_inner);
        let Some(active) = state.active.as_ref() else {
            return false;
        };
        if token.is_some_and(|requested| requested != active.token) {
            return false;
        }
        let active = state.active.take().unwrap();
        let Some(live) = self.backend.output(&active.device_id) else {
            return true;
        };
        let volume_matches = (live.volume - active.target_volume).abs() <= DIVERGENCE_EPSILON;
        if active.target_muted {
            if active.volume_changed && volume_matches && live.volume_settable {
                let _ = self
                    .backend
                    .set_volume(&active.device_id, active.saved_volume);
            }
            if live.muted && live.mute_settable {
                let _ = self
                    .backend
                    .set_muted(&active.device_id, active.saved_muted);
            }
        } else if active.volume_changed && !live.muted && volume_matches && live.volume_settable {
            let _ = self
                .backend
                .set_volume(&active.device_id, active.saved_volume);
        }
        true
    }

    #[cfg(test)]
    pub(crate) fn seed_token(&self, token: u32) {
        self.state.lock().unwrap().next_token = token;
    }
}

impl<B: AudioDuckBackend> Drop for AudioDuckController<B> {
    fn drop(&mut self) {
        self.restore(None);
    }
}
