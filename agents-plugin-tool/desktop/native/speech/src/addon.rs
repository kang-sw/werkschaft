//! napi exports (the interface in electron/speech-loader.cjs).
//!
//! One process-wide [`Controller`] is created lazily on the first call, which
//! in Electron is the main process's JS thread - the Cocoa main thread on
//! macOS - so platform hooks that need the main thread install there.
//!
//! Events reach JavaScript through a napi ThreadsafeFunction (`onEvent`):
//! backends deliver from GCD's main queue, Speech.framework callbacks, WinRT
//! worker threads, or the status probe thread; each event is queued
//! non-blocking and the callback runs on the JS thread with the serde
//! `detail` object. The function is *weak* (unref'd), so a registered
//! listener never keeps a plain `node` process alive; Electron's own loop
//! keeps the main process running.

// napi-derive registers exports only outside `cfg(test)`, so the test build
// sees these functions as unused.
#![cfg_attr(test, allow(dead_code))]

use std::{
    collections::HashSet,
    sync::{Arc, Mutex, OnceLock, PoisonError},
};

use napi::bindgen_prelude::Function;
use napi::threadsafe_function::{ThreadsafeFunction, ThreadsafeFunctionCallMode};
use napi::Status;
use napi_derive::napi;

use crate::controller::Controller;
use crate::event::sanitize_locale;

/// `ThreadsafeFunction<T, Return, Args, ErrorStatus, CalleeHandled, Weak>`:
/// plain `cb(detail)` (no error-first argument), weak.
type EventFn = ThreadsafeFunction<serde_json::Value, (), serde_json::Value, Status, false, true>;

fn controller() -> &'static Arc<Controller> {
    static CONTROLLER: OnceLock<Arc<Controller>> = OnceLock::new();
    CONTROLLER.get_or_init(|| {
        let controller = Controller::new(crate::platform_backend());
        crate::install_platform_hooks(&controller);
        controller
    })
}

/// `Some(locale)` to run the command, `None` to drop it (malformed tag).
fn locale_arg(raw: Option<String>) -> Option<Option<String>> {
    sanitize_locale(raw.as_deref())
}

#[napi]
pub fn available() -> bool {
    controller().available()
}

#[napi]
pub fn start(locale: Option<String>) {
    if let Some(locale) = locale_arg(locale) {
        controller().start(locale);
    }
}

#[napi]
pub fn stop() {
    controller().stop();
}

#[napi]
pub fn cancel() {
    controller().cancel();
}

#[napi]
pub fn status(locale: Option<String>) {
    if let Some(locale) = locale_arg(locale) {
        controller().status(locale);
    }
}

/// Registers the single event listener (a later call replaces it).
#[napi]
pub fn on_event(callback: Function<serde_json::Value, ()>) -> napi::Result<()> {
    let tsfn: EventFn = callback
        .build_threadsafe_function::<serde_json::Value>()
        .weak::<true>()
        .build()?;
    let tsfn = Arc::new(tsfn);
    controller().set_sink(Some(Arc::new(move |event| {
        // NonBlocking: the queue is unbounded, and a closing environment
        // answers `Closing`, which is fine to drop.
        let _ = tsfn.call(event.to_json(), ThreadsafeFunctionCallMode::NonBlocking);
    })));
    Ok(())
}

#[napi]
pub fn teardown(reason: String) {
    let reason = if reason.trim().is_empty() { "teardown".to_owned() } else { reason };
    controller().teardown(&reason);
}

/// Cancels without an event, releases audio handles, and detaches the
/// listener so nothing is queued into a JS environment that is going away.
#[napi]
pub fn shutdown() {
    audio_restore(None);
    let controller = controller();
    controller.shutdown();
    controller.set_sink(None);
}

// An environment may call duck repeatedly. Remove its key at teardown so a
// later Node environment can safely reuse the same napi_env address.
static AUDIO_CLEANUP_ENVS: Mutex<Option<HashSet<usize>>> = Mutex::new(None);

#[napi]
pub fn audio_duck(env: napi::Env, percent: u32) -> napi::Result<Option<u32>> {
    let key = env.raw() as usize;
    {
        let mut envs = AUDIO_CLEANUP_ENVS
            .lock()
            .unwrap_or_else(PoisonError::into_inner);
        let envs = envs.get_or_insert_with(HashSet::new);
        if !envs.contains(&key) {
            env.add_env_cleanup_hook(key, |key| {
                audio_restore(None);
                if let Some(envs) = AUDIO_CLEANUP_ENVS
                    .lock()
                    .unwrap_or_else(PoisonError::into_inner)
                    .as_mut()
                {
                    envs.remove(&key);
                }
            })?;
            envs.insert(key);
        }
    }
    #[cfg(target_os = "macos")]
    crate::macos::install_lifecycle_observers(None);
    Ok(crate::AUDIO_DUCK
        .get_or_init(|| {
            crate::audio_duck::AudioDuckController::new(crate::PlatformAudioDuckBackend)
        })
        .duck(percent))
}

#[napi]
pub fn audio_restore(token: Option<u32>) -> bool {
    crate::AUDIO_DUCK
        .get()
        .is_some_and(|controller| controller.restore(token))
}
