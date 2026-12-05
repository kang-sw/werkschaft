use crate::audio_duck::{
    AudioDuckBackend, AudioDuckController, DuckError, NullAudioDuckBackend, OutputState,
};
use std::{
    collections::HashMap,
    sync::{Arc, Mutex},
};

#[derive(Default)]
struct FakeState {
    default: String,
    devices: HashMap<String, OutputState>,
    writes: Vec<(String, &'static str)>,
    fail_volume: bool,
    fail_mute: bool,
}
#[derive(Clone, Default)]
struct FakeAudioDuckBackend(Arc<Mutex<FakeState>>);
impl FakeAudioDuckBackend {
    fn new() -> Self {
        let backend = Self::default();
        {
            let mut state = backend.0.lock().unwrap();
            state.default = "speakers".into();
            for (id, volume) in [("speakers", 0.8), ("headphones", 0.6)] {
                state.devices.insert(
                    id.into(),
                    OutputState {
                        device_id: id.into(),
                        volume,
                        muted: false,
                        volume_settable: true,
                        mute_settable: true,
                    },
                );
            }
        }
        backend
    }
    fn edit(&self, id: &str, f: impl FnOnce(&mut OutputState)) {
        f(self.0.lock().unwrap().devices.get_mut(id).unwrap());
    }
    fn speakers(&self) -> OutputState {
        self.output("speakers").unwrap()
    }
}
impl AudioDuckBackend for FakeAudioDuckBackend {
    fn default_output(&self) -> Option<OutputState> {
        let state = self.0.lock().unwrap();
        state.devices.get(&state.default).cloned()
    }
    fn output(&self, id: &str) -> Option<OutputState> {
        self.0.lock().unwrap().devices.get(id).cloned()
    }
    fn set_volume(&self, id: &str, volume: f32) -> Result<(), DuckError> {
        let mut state = self.0.lock().unwrap();
        if state.fail_volume {
            return Err(DuckError::Unavailable);
        }
        let device = state.devices.get_mut(id).ok_or(DuckError::Unavailable)?;
        assert!(device.volume_settable);
        device.volume = volume;
        state.writes.push((id.into(), "volume"));
        Ok(())
    }
    fn set_muted(&self, id: &str, muted: bool) -> Result<(), DuckError> {
        let mut state = self.0.lock().unwrap();
        if state.fail_mute {
            return Err(DuckError::Unavailable);
        }
        let device = state.devices.get_mut(id).ok_or(DuckError::Unavailable)?;
        assert!(device.mute_settable);
        device.muted = muted;
        state.writes.push((id.into(), "mute"));
        Ok(())
    }
}
fn fixture() -> (
    FakeAudioDuckBackend,
    AudioDuckController<FakeAudioDuckBackend>,
) {
    let backend = FakeAudioDuckBackend::new();
    let controller = AudioDuckController::new(backend.clone());
    (backend, controller)
}
fn near(actual: f32, expected: f32) {
    assert!(
        (actual - expected).abs() < 0.000001,
        "{actual} != {expected}"
    );
}

#[test]
fn audio_duck_relative_and_restore() {
    for percent in [1, 15, 50, 99] {
        let (backend, controller) = fixture();
        let token = controller.duck(percent).unwrap();
        assert_ne!(token, 0);
        near(backend.speakers().volume, 0.8 * percent as f32 / 100.0);
        assert!(controller.restore(Some(token)));
        near(backend.speakers().volume, 0.8);
        assert!(!backend.speakers().muted);
        assert!(!controller.restore(Some(token)));
        assert!(!controller.restore(None));
    }
}

#[test]
fn audio_duck_nested_transitions_preserve_baseline() {
    for percents in [
        vec![50, 25],
        vec![50, 0],
        vec![0, 25],
        vec![0, 0],
        vec![25, 0, 50, 0],
    ] {
        let (backend, controller) = fixture();
        let mut previous = 0;
        let mut expected_volume = 0.8;
        for percent in percents {
            let token = controller.duck(percent).unwrap();
            assert!(token > previous);
            if previous != 0 {
                assert!(!controller.restore(Some(previous)));
            }
            previous = token;
            if percent != 0 {
                expected_volume = 0.8 * percent as f32 / 100.0;
            }
            near(backend.speakers().volume, expected_volume);
            assert_eq!(backend.speakers().muted, percent == 0);
        }
        assert!(controller.restore(Some(previous)));
        near(backend.speakers().volume, 0.8);
        assert!(!backend.speakers().muted);
    }
}

#[test]
fn audio_duck_force_restore_and_token_wrap_skip_zero() {
    let (backend, controller) = fixture();
    controller.seed_token(u32::MAX - 1);
    assert_eq!(controller.duck(50), Some(u32::MAX));
    assert_eq!(controller.duck(25), Some(1));
    assert!(!controller.restore(Some(u32::MAX)));
    near(backend.speakers().volume, 0.2);
    assert!(controller.restore(None));
    near(backend.speakers().volume, 0.8);
    assert_eq!(controller.duck(50), Some(2));
}

#[test]
fn audio_duck_already_muted_is_idle() {
    for percent in [0, 15] {
        let (backend, controller) = fixture();
        backend.edit("speakers", |device| device.muted = true);
        assert_eq!(controller.duck(percent), None);
        assert!(!controller.restore(None));
        assert!(backend.speakers().muted);
        assert!(backend.0.lock().unwrap().writes.is_empty());
    }
}

#[test]
fn audio_duck_mute_and_manual_unmute() {
    for manual_unmute in [false, true] {
        let (backend, controller) = fixture();
        let token = controller.duck(0).unwrap();
        assert!(backend.speakers().muted);
        near(backend.speakers().volume, 0.8);
        if manual_unmute {
            backend.edit("speakers", |device| device.muted = false);
        }
        let before = backend.0.lock().unwrap().writes.len();
        assert!(controller.restore(Some(token)));
        assert!(!backend.speakers().muted);
        assert_eq!(
            backend.0.lock().unwrap().writes.len(),
            before + usize::from(!manual_unmute)
        );
    }
}

#[test]
fn audio_duck_volume_divergence_and_quantization() {
    // A zero baseline makes exactly +/-0.02 representable at the boundary.
    for delta in [-0.021, -0.02, -0.019, 0.0, 0.019, 0.02, 0.021] {
        let (backend, controller) = fixture();
        backend.edit("speakers", |device| {
            device.volume = if delta < 0.0 { 0.08 } else { 0.0 }
        });
        let saved = backend.speakers().volume;
        controller.duck(50).unwrap();
        let adjusted = backend.speakers().volume + delta;
        backend.edit("speakers", |device| device.volume = adjusted);
        assert!(controller.restore(None));
        near(
            backend.speakers().volume,
            if delta.abs() <= 0.02 { saved } else { adjusted },
        );
    }
}

#[test]
fn audio_duck_preserves_manual_mute() {
    let (backend, controller) = fixture();
    controller.duck(50).unwrap();
    backend.edit("speakers", |device| device.muted = true);
    assert!(controller.restore(None));
    assert!(backend.speakers().muted);
    near(backend.speakers().volume, 0.4);
}

#[test]
fn audio_duck_nested_mute_preserves_manual_volume() {
    for manual_unmute in [false, true] {
        let (backend, controller) = fixture();
        controller.duck(50).unwrap();
        controller.duck(0).unwrap();
        backend.edit("speakers", |device| {
            device.volume = 0.7;
            if manual_unmute {
                device.muted = false;
            }
        });
        assert!(controller.restore(None));
        near(backend.speakers().volume, 0.7);
        assert!(!backend.speakers().muted);
    }
}

#[test]
fn audio_duck_device_switch_uses_original_even_on_nested_duck() {
    let (backend, controller) = fixture();
    controller.duck(50).unwrap();
    backend.0.lock().unwrap().default = "headphones".into();
    controller.duck(25).unwrap();
    near(backend.speakers().volume, 0.2);
    assert!(controller.restore(None));
    near(backend.speakers().volume, 0.8);
    near(backend.output("headphones").unwrap().volume, 0.6);
    assert!(backend
        .0
        .lock()
        .unwrap()
        .writes
        .iter()
        .all(|(id, _)| id == "speakers"));
}

#[test]
fn audio_duck_unplug_clears_active_session() {
    let (backend, controller) = fixture();
    controller.duck(50).unwrap();
    backend.0.lock().unwrap().devices.remove("speakers");
    backend.0.lock().unwrap().default = "headphones".into();
    assert_eq!(controller.duck(25), None);
    assert!(controller.restore(None));
    assert!(!controller.restore(None));
    near(backend.output("headphones").unwrap().volume, 0.6);
    assert!(controller.duck(50).is_some());
}

#[test]
fn audio_duck_unsettable_controls_are_idle() {
    for percent in [0, 15] {
        let (backend, controller) = fixture();
        backend.edit("speakers", |device| {
            device.volume_settable = false;
            device.mute_settable = false;
        });
        assert_eq!(controller.duck(percent), None);
        assert!(!controller.restore(None));
        assert!(backend.0.lock().unwrap().writes.is_empty());
    }
    let (backend, controller) = fixture();
    backend.edit("speakers", |device| device.volume_settable = false);
    assert!(controller.duck(0).is_some());
    assert!(controller.restore(None));
}

#[test]
fn audio_duck_disabled_does_not_mutate_idle_or_active() {
    let (backend, controller) = fixture();
    for percent in [100, 101, u32::MAX] {
        assert_eq!(controller.duck(percent), None);
    }
    assert!(!controller.restore(None));
    let token = controller.duck(50).unwrap();
    let before = backend.0.lock().unwrap().writes.len();
    for percent in [100, 101, u32::MAX] {
        assert_eq!(controller.duck(percent), None);
    }
    assert_eq!(backend.0.lock().unwrap().writes.len(), before);
    assert!(controller.restore(Some(token)));
    near(backend.speakers().volume, 0.8);
}

#[test]
fn audio_duck_drop_force_restores_saved_device() {
    let (backend, controller) = fixture();
    controller.duck(50).unwrap();
    controller.duck(0).unwrap();
    backend.0.lock().unwrap().default = "headphones".into();
    drop(controller);
    near(backend.speakers().volume, 0.8);
    assert!(!backend.speakers().muted);
    near(backend.output("headphones").unwrap().volume, 0.6);
}

#[test]
fn audio_duck_backend_failures_do_not_create_session() {
    for percent in [0, 15] {
        let (backend, controller) = fixture();
        backend.0.lock().unwrap().fail_volume = true;
        backend.0.lock().unwrap().fail_mute = true;
        assert_eq!(controller.duck(percent), None);
        assert!(!controller.restore(None));
        near(backend.speakers().volume, 0.8);
        assert!(!backend.speakers().muted);
    }
    let controller = AudioDuckController::new(NullAudioDuckBackend);
    assert_eq!(controller.duck(15), None);
    assert!(!controller.restore(None));
}

#[test]
fn audio_duck_failed_nested_unmute_keeps_successful_volume_recoverable() {
    let (backend, controller) = fixture();
    let token = controller.duck(0).unwrap();
    backend.0.lock().unwrap().fail_mute = true;
    assert_eq!(controller.duck(50), None);
    near(backend.speakers().volume, 0.4);
    assert!(backend.speakers().muted);
    backend.0.lock().unwrap().fail_mute = false;
    assert!(controller.restore(Some(token)));
    near(backend.speakers().volume, 0.8);
    assert!(!backend.speakers().muted);
}
