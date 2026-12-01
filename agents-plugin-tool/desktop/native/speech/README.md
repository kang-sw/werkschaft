# werkschaft-speech

Native speech-to-text addon (napi-rs) for the Werkschaft Electron shell,
Thin Electron Shell Stage E2. `electron/speech-loader.cjs` loads it and
documents the interface; without the addon the dashboard keeps its browser
speech path.

It ports the Tauri shell's speech stack, removed in Stage E1 (dceacb0ed):
`src/speech.rs` (SpeechEvent, SpeechAccumulator, SessionState, Controller),
`src/macos/speech.rs` (SFSpeechRecognizer + AVAudioEngine) and
`src/windows_speech.rs` (Windows.Media.SpeechRecognition). Use
`git show dceacb0ed~1:agents-plugin-tool/desktop/<path>` to read the originals.

## Layout

| File | Contents |
| --- | --- |
| `src/event.rs` | `SpeechEvent` (serde tag `type`, snake_case, `None` omitted), `sanitize_locale`, `match_supported_locale` |
| `src/text.rs` | Hangul NFC folding, token / prefix / disjoint-jump helpers |
| `src/session.rs` | `SpeechAccumulator`, `SessionState` (busy, stopping, fallback finals, error rescue) |
| `src/controller.rs` | `Controller`, the `Backend` trait, the event `Sink`, `NullBackend` |
| `src/macos.rs` | macOS backend and the app-hide / system-sleep observers |
| `src/windows.rs` | Windows backend |
| `src/addon.rs` | napi exports (feature `napi`, on by default) |
| `src/tests.rs`, `src/tests_controller.rs` | unit tests (no microphone, no napi) |
| `build.cjs` | builds and copies the cdylib to `werkschaft-speech.node` |

## Interface

`available()`, `start(locale?)`, `stop()`, `cancel()`, `status(locale?)`,
`onEvent(cb)`, `teardown(reason)`, `shutdown()`. These are the functions
speech-loader.cjs expects. `onEvent` takes the one listener (a later call
replaces it) and wraps it in a *weak* napi ThreadsafeFunction. Every event
is queued non-blocking from whichever thread produced it, and the callback
runs on the JS thread with the event's `detail` object. Because the function
is weak, it never keeps a plain `node` process alive. `shutdown()` cancels
silently and detaches the listener.

`available()` is false when:
- the crate was built for a platform other than macOS or Windows; or
- on macOS, the main bundle lacks `NSSpeechRecognitionUsageDescription` or
  `NSMicrophoneUsageDescription`.

TCC kills an app that requests access without those strings.
`desktop/Info.plist` has both, so a packaged app reports true. A dev
`electron .` run (stock Electron.app) and plain `node` report false and fall
back to browser speech.

## Threading

- **macOS:** all capture state stays on the main thread. Tauri reached the
  main thread with `AppHandle::run_on_main_thread`. Here it is GCD's main
  queue (`dispatch2::DispatchQueue::main().exec_async`), which works because
  Electron's main process runs the Cocoa run loop on the main thread and that
  loop drains the main dispatch queue.
  - Speech.framework calls the result handler on the recognizer's default
    queue, the main operation queue.
  - `cancel`, `teardown` and `shutdown` from JS already run on the main
    thread and release the microphone synchronously.
  - `status` probes on a worker thread.
- **Windows:** unchanged from Tauri. `start` and `stop` run on worker
  threads, and WinRT raises recognizer events on its thread pool.

Window minimize, close-to-tray and navigation teardown come from `main.cjs`
(`speechTeardown`). On macOS the addon also tears down on app hide
(`hidden`) and system sleep (`suspend`), as the Tauri shell did.

## Build and test

```sh
cargo test --no-default-features   # pure core + macOS/Windows backend code, no napi
cargo test                         # same tests, napi layer compiled too
cargo check --target x86_64-pc-windows-msvc   # needs `rustup target add x86_64-pc-windows-msvc`
node build.cjs                     # release build for the host -> dist/<platform>-<arch>/werkschaft-speech.node
node build.cjs --platform win32 --arch x64 --dry-run   # print the plan
```

Each target builds natively on its own OS:

| Target | Runner | Command | Cargo artifact |
| --- | --- | --- | --- |
| darwin-arm64 | macOS arm64 | `cargo build --release --target aarch64-apple-darwin` | `target/aarch64-apple-darwin/release/libwerkschaft_speech.dylib` |
| win32-x64 | Windows x64 (MSVC) | `cargo build --release --target x86_64-pc-windows-msvc` | `target/x86_64-pc-windows-msvc/release/werkschaft_speech.dll` |

`build.cjs` runs one of these commands and copies the artifact to
`dist/<platform>-<arch>/werkschaft-speech.node`. Packaging places that file
at `<resources>/native/werkschaft-speech.node`
(`process.resourcesPath/native/`, outside the asar). For a dev run, point
`WERKSCHAFT_SPEECH_ADDON` at the file instead.

On macOS, the copied `.node` is a Mach-O library and must be code-signed
along with the app under the hardened runtime. Capture also needs the
`com.apple.security.device.audio-input` entitlement, which
`desktop/entitlements.plist` already has.
