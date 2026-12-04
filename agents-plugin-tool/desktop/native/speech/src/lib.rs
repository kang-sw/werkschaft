//! `werkschaft-speech`: native speech-to-text for the Werkschaft Electron
//! shell (Thin Electron Shell, Stage E2).
//!
//! A napi-rs addon loaded by `desktop/electron/speech-loader.cjs` from
//! `<resources>/native/werkschaft-speech.node` (or the `@werkschaft/speech`
//! package, or `WERKSCHAFT_SPEECH_ADDON`). It exports exactly the interface
//! documented at the top of speech-loader.cjs:
//!
//! ```text
//! available(): boolean
//! start(locale?: string): void      // busy => error{code:'busy'}
//! stop(): void                      // idle => error{code:'not_recording'}
//! cancel(): void
//! status(locale?: string): void     // answers with one `ready` event
//! onEvent(cb: (detail) => void): void
//! teardown(reason: string): void    // cancel + hidden{reason}
//! shutdown(): void                  // cancel without an event
//! audioDuck(percent: number): number | null
//! audioRestore(token?: number): boolean
//! ```
//!
//! Layout:
//! - [`event`], [`text`], [`session`]: pure Rust ports of the removed Tauri
//!   `desktop/src/speech.rs` (SpeechEvent, SpeechAccumulator, SessionState).
//! - [`controller`]: the Controller with a pluggable event [`controller::Sink`]
//!   and [`controller::Backend`].
//! - `macos` (SFSpeechRecognizer + AVAudioEngine via objc2) and `windows`
//!   (Windows.Media.SpeechRecognition via the `windows` crate): ports of
//!   `desktop/src/macos/speech.rs` and `desktop/src/windows_speech.rs`.
//! - `addon` (feature `napi`, on by default): the napi exports.
//!
//! The core builds and tests without napi: `cargo test --no-default-features`.

pub mod audio_duck;
pub mod controller;
pub mod event;
pub mod session;
pub(crate) mod text;

#[cfg(target_os = "macos")]
mod audio_duck_macos;
#[cfg(windows)]
mod audio_duck_windows;
#[cfg(target_os = "macos")]
mod macos;
#[cfg(windows)]
mod windows;

#[cfg(feature = "napi")]
mod addon;

#[cfg(test)]
mod tests;
#[cfg(test)]
mod tests_audio_duck;
#[cfg(test)]
mod tests_controller;

use std::sync::Arc;

pub use controller::{Backend, Controller, Sink};
pub use event::SpeechEvent;

/// The backend for the platform this crate was built for.
pub fn platform_backend() -> Box<dyn Backend> {
    #[cfg(target_os = "macos")]
    {
        Box::new(macos::MacBackend)
    }
    #[cfg(windows)]
    {
        Box::new(windows::WinBackend::default())
    }
    #[cfg(not(any(target_os = "macos", windows)))]
    {
        Box::new(controller::NullBackend)
    }
}

/// Platform hooks that need the controller (macOS: app-hide and system-sleep
/// observers that tear speech down, as the Tauri shell installed them).
pub fn install_platform_hooks(controller: &Arc<Controller>) {
    #[cfg(target_os = "macos")]
    macos::install_lifecycle_observers(Some(controller.clone()));
    #[cfg(not(target_os = "macos"))]
    let _ = controller;
}

#[cfg(not(any(target_os = "macos", windows)))]
use audio_duck::NullAudioDuckBackend as PlatformAudioDuckBackend;
#[cfg(target_os = "macos")]
use audio_duck_macos::MacAudioDuckBackend as PlatformAudioDuckBackend;
#[cfg(windows)]
use audio_duck_windows::WinAudioDuckBackend as PlatformAudioDuckBackend;

// Static destructors never run; addon shutdown and environment cleanup restore
// this slot explicitly. Lifecycle observers also use get() to avoid creation.
#[cfg(feature = "napi")]
pub(crate) static AUDIO_DUCK: std::sync::OnceLock<
    audio_duck::AudioDuckController<PlatformAudioDuckBackend>,
> = std::sync::OnceLock::new();

/// Independent platform backend, also available to pure-Rust callers.
pub fn platform_audio_duck_backend() -> impl audio_duck::AudioDuckBackend {
    PlatformAudioDuckBackend
}
