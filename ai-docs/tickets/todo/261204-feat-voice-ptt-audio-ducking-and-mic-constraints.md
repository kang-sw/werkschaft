---
title: "음성 PTT 홀드 중 시스템 볼륨 일시 덕킹 및 마이크 잡음제거 제약 보강"
related:
  261204-feat-voice-silence-chunked-stt-and-input-badge: shares dashboard-voice.js capture and voice settings surface
---

# Voice PTT Temporary System Audio Ducking & Microphone Audio Constraints

## Background

When listening to music or media in external applications (YouTube, Spotify, Apple Music, etc.) while using Push-to-Talk (Spacebar hold or mic-button hold), microphone capture currently calls `navigator.mediaDevices.getUserMedia({ audio: true })` without explicit audio-processing constraints (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js:294-301`), and browser-level `echoCancellation` cannot cancel audio output produced outside the browser/Electron process. As a result, background music bleeds into the microphone and degrades speech-to-text accuracy.

## Decisions

1. **PTT Temporary System Output Ducking + Explicit `getUserMedia` Constraints (`(2302)=a`):**
   - Temporarily duck OS default output audio while PTT recording is active, restoring the prior volume/mute state immediately on release or cancellation.
   - Always pass explicit `echoCancellation: true`, `noiseSuppression: true`, and `autoGainControl: true` in `dashboard-voice.js` external capture `getUserMedia` constraints (zero OS permission prompts; improves both Electron and plain-browser capture).
   - *Rejected alternatives:* System-Wide AEC (requires macOS Screen & System Audio Recording permission, full native mic-capture pipeline replacement, and struggles with vocal music); browser-only constraints alone (cannot attenuate external apps).
2. **Relative Ducking Target Setting — `dashboard.voice_ptt_duck_volume_percent` (Global, T0):**
   - *Compatibility Tier:* **T0 (transparent)**.
   - *Source-backed rationale:* Additive global key under `dashboard.` namespace in `agents-plugin-wsflow/dashboard-config-manifest.json:329-373` (`config_manifest.go:181-303`, `config_registry.go:91-94`), matching `ai-docs/tickets/ready/261204-feat-voice-silence-chunked-stt-and-input-badge.md:23-32`. Old binaries ignore unknown config keys and never invoke the new Electron IPC action.
   - Semantics: integer `0..100`, default `15`:
     - `100` = disabled (no system ducking).
     - `1..99` = duck default output volume to `savedVolume * (percent / 100)` (relative scaling so ducking never raises volume above the user's current level).
     - `0` = mute default output during PTT (restoring prior mute state on release).
   - If the output device is already muted at PTT start, leave it muted and restore muted state unchanged.
3. **Electron Native Addon Integration (Preserving Go Daemon `CGO_ENABLED=0`):**
   - Extend the existing cross-platform napi Rust addon (`agents-plugin-tool/desktop/native/speech/`, packaged as `resources/native/werkschaft-speech.node` by `desktop/native/speech/build.cjs:37-76`, `package-mac.cjs:145-149`, `package-win.cjs:54-59`, and `.github/workflows/werkschaft-tauri-build.yml:163-195`) rather than adding CGO to the Go daemon (`build-release-assets.sh:47-73`).
   - macOS: CoreAudio default output device (`kAudioHardwarePropertyDefaultOutputDevice`, `VirtualMainVolume` / `Mute`) — <1 ms, zero subprocesses, zero macOS privacy prompts.
   - Windows: WASAPI `IAudioEndpointVolume` on the default console/multimedia render endpoint — <1 ms, zero extra permissions.
   - Plain browser tabs (no Electron preload bridge): ducking is a clean no-op while explicit `getUserMedia` constraints still apply.
4. **Main-Process Ownership & Six-Layer Guaranteed Restoration:**
   - The Electron main process / native addon owns the active ducking token and saved `(wasMuted, savedVolume)` state (not the renderer).
   - Guarantee idempotent restore across all exit paths:
     1. Normal PTT stop (`keyup` / `pointerup`) and cancel (`Escape` / `blur` / mic click)
     2. Page lifecycle (`visibilitychange`, `pagehide`, `beforeunload`)
     3. Window navigation, minimize, and tray hide (`main.cjs:166,178-193,284-290`)
     4. Renderer crash/reload (`main.cjs:305-310` `render-process-gone` — currently missing teardown!)
     5. App shutdown (`main.cjs:682-712` `will-quit` / `shutdown()`) and Rust `Drop`
     6. Main-process safety watchdog timer (e.g., max hold ceiling / renderer heartbeat timeout) so a stuck or disconnected renderer can never leave system audio permanently ducked.
   - If the user manually changes system volume while ducked, detect divergence on restore and avoid clobbering the user's explicit manual volume adjustment (or document exact restoration rule clearly).

## Constraints

- `ai-docs/manuals/shipped-surface-boundary.md`: Keep shipped settings labels, IPC error strings, and docs project-neutral.
- `ai-docs/manuals/config-settings-ui.md`: Update `dashboard-config-manifest.json`, `dashboard-settings-catalog.json`, `dashboard-settings-voice.js`, and all 11 `wsi18n/tables/*.json` locale files together so `TestEveryUsedKeyIsInTheEnglishTable` / `TestEveryEnglishKeyIsUsed` pass.
- `ai-docs/manuals/release-compatibility.md`: Keep `dashboard.voice_ptt_duck_volume_percent` and Electron IPC strictly T0 additive; keep Go daemon `CGO_ENABLED=0`.
- `ai-docs/manuals/performance.md`: Zero file I/O on PTT press/release; native CoreAudio/WASAPI calls must stay non-blocking (<5 ms) and idempotent.
- `ai-docs/manuals/testing.md`: Deterministic unit/JS/Rust tests without wall-clock sleeps; verify macOS + Windows cross-platform compilation/tests.

## Prior Art

- Native speech addon & packaging: `agents-plugin-tool/desktop/native/speech/Cargo.toml:12-41`, `src/lib.rs:4-18`, `src/controller.rs:156-168`, `src/macos.rs:71-95,422-465`, `src/windows.rs:56-67,268-270`, `build.cjs:37-76`.
- Electron IPC & teardown hooks: `agents-plugin-tool/desktop/electron/ipc-channels.cjs:24-25`, `preload.cjs:262-290`, `native-bridges.cjs:193,268-288`, `main.cjs:166,178-193,284-310,682-712`.
- Voice settings & i18n: `agents-plugin-wsflow/dashboard-config-manifest.json:329-373`, `internal/wsdashboard/assets/dashboard-settings-catalog.json:90-95`, `dashboard-settings-voice.js:291-318,897-906`, `internal/wsi18n/tables/{en,ko,...}.json`.
- Frontend PTT lifecycle: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js:235-247,279-301,347-416,695-782,881-968`, `dashboard-voice-ptt.js:585-662,709-732,844-891`.
- Sibling ticket: `ai-docs/tickets/ready/261204-feat-voice-silence-chunked-stt-and-input-badge.md` (coordinate shared `dashboard-voice.js` and settings files cleanly).

## Phases

### Phase 1: Native Audio Ducking Bridge, Settings Wiring, Explicit `getUserMedia` Constraints, and Safety Verification

1. **Rust Native Output Ducking (`desktop/native/speech/`):**
   - Add minimal macOS CoreAudio (`VirtualMainVolume` + `Mute` on default output device) and Windows WASAPI (`IAudioEndpointVolume` on default render endpoint) duck/restore primitives inside the existing `werkschaft-speech` addon, maintaining locked Cargo builds (`Cargo.toml` + `Cargo.lock`) and clean `Drop` restoration.
   - Implement an idempotent state machine in Rust (`Idle` <-> `Ducked { saved_volume, saved_muted, target_volume, token }`): repeated `duck` calls do not overwrite `saved_volume`; `restore` is safe to call multiple times and skips clobbering if the live volume diverged from `target_volume` due to manual user adjustment.
   - Add unit tests for the Rust state machine (nested duck, already-muted no-op, 0% mute, 100% off, manual-volume-change guard, idempotent restore).
2. **Electron IPC & Six-Layer Teardown (`desktop/electron/`):**
   - Expose dedicated preload/IPC channel (`ws:audio-duck` with `duck(percent)` / `restore()` or token-scoped API) in `ipc-channels.cjs`, `preload.cjs`, and `native-bridges.cjs`.
   - Wire mandatory restore into `main.cjs` on navigation, minimize, tray hide, **`render-process-gone`**, `will-quit`/`shutdown`, plus a main-process safety watchdog timeout.
   - Add Electron unit tests covering IPC routing, `render-process-gone` teardown, `will-quit` restore, and watchdog expiration.
3. **Config Setting, Settings UI & 11 Locales:**
   - Add global `dashboard.voice_ptt_duck_volume_percent` (integer `0..100`, default `15`) to `agents-plugin-wsflow/dashboard-config-manifest.json`, `dashboard-settings-catalog.json`, `dashboard-settings-voice.js`, and all 11 `internal/wsi18n/tables/*.json` files.
   - Pass the configured value cleanly into the voice controller config snapshot.
4. **Frontend PTT Hooks & Explicit `getUserMedia` Constraints (`dashboard-voice.js`):**
   - Update `dashboard-voice.js:294-301` to pass `{ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } }` while preserving synchronous user-gesture `getUserMedia` invocation (with safe fallback to `{ audio: true }` if a browser/device throws `OverconstrainedError`).
   - Invoke Electron audio duck on PTT start (both external API and native OS STT paths, when `percent < 100`) and invoke restore on every stop/cancel/error/visibilitychange/pagehide/beforeunload exit path.
   - Add frontend/Go tests verifying `getUserMedia` constraints, duck/restore symmetry across start/stop/cancel/error/blur/visibility transitions, and `wsi18n` + config registry tests.
