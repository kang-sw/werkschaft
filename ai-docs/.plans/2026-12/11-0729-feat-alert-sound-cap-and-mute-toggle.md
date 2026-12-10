# UI Hotfix: Cap Default Alarm Sound to 3 Bursts + Add Browser-Local Sound Toggle Option

## Owner Directive & Settled Scope (`(3022)=a`, `(3023)=a`)
- Owner requested:
  1. Cap the default alarm sound repetition to **maximum 3 bursts** (currently `ALARM_CADENCE_INTERVAL_MS = 4500`, `ALARM_AUTO_STOP_MS = 120000`, which plays ~27 bursts over 2 minutes and feels endless).
  2. Add a **sound ON/OFF option** stored in browser-local `localStorage` (default: ON), exposed in **both**:
     - The dashboard **Settings** UI (browser-local preferences section), AND
     - The **alert history popover / alert banner** (quick one-click mute/unmute toggle).
  3. When toggled OFF, mute **both `alarm` and `normal`** alert sounds (visual banner, alert history, and OS notifications stay unaffected). If an alarm is currently ringing when muted, immediately stop playback (`synth.stopAll()`).
  4. Target branch: `develop` (`(3023)=a`, T0 frontend/UI change; no `dashboard-config-manifest.json` / backend daemon schema change required).

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/frontend-typescript.md`
- `ai-docs/manuals/live-ui-workflow.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/shipped-surface-boundary.md`

## Exact Implementation Requirements
1. **3-Burst Default Cap (`agents-plugin-tool/frontend/src/lib/user-alert-sound.ts`):**
   - Introduce `ALARM_MAX_BURSTS = 3` (and an optional constructor option `alarmMaxBursts?: number`, defaulting to `ALARM_MAX_BURSTS = 3`).
   - In `playAlarm(alertId)`: play burst #1 immediately (`burstCount = 1`). On each `alarmIntervalMs` tick, increment `burstCount` and play the burst; as soon as `burstCount >= maxBursts`, call `stop(alertId)` so no interval or timeout timer remains dangling!
   - Keep `alarmMaxDurationMs` (`ALARM_AUTO_STOP_MS`) as a secondary safety timeout guard (or clean it up on `stop(alertId)`).
   - Ensure `stop(alertId)` / `stopAll()` / `dispose()` still work cleanly if dismissed before 3 bursts complete.
2. **Browser-Local Sound Preference (`localStorage`, shared across `user-alert.ts` & Settings UI):**
   - Use a clean dedicated `localStorage` key (e.g., `ws.user_alert.sound_enabled` or check existing `ws.*` preference naming in `dashboard-settings-preferences.js` and `user-alert.ts:117-121` to follow the exact existing convention!). Default to `true` (sound ON) when unset or unreadable (`localStorage` unavailable/throws).
   - Gate BOTH `synth.playAlarm(...)` and `synth.playNormal(...)` inside `user-alert.ts` (`commitAndPlay` at `:552-580`) on this preference. Visual banner rendering, alert history recording, and OS notifications MUST still run normally when muted.
   - When the user turns sound OFF (in the alert popover/banner, in Settings, or via another tab's `storage` event / custom `window` event), immediately call `synth.stopAll()` and synchronize the toggle state across all open UI controls (banner/popover + Settings page + cross-tab `storage` event).
3. **UI Controls (per `dashboard-style.md` borderless Material tonal style):**
   - **Alert Popover / Banner:** Add a compact, unobtrusive mute/unmute icon button (volume-on / volume-off SVG) in the alert history popover header AND on the active alert toast/banner (if appropriate without crowding), with accessible `aria-pressed`, `aria-label`, and tooltip.
   - **Settings Screen:** Inspect `dashboard-settings-preferences.js`, `dashboard-settings-appearance.js`, `dashboard-settings.js`, and `dashboard-settings.tmpl`/HTML to place an "Alert sound" / "알림 소리" toggle cleanly alongside existing browser-local UI preferences (do NOT touch daemon-backed `dashboard-config-manifest.json` or `config_registry.go`).
   - **i18n (all 11 locales):** Add clean translation keys to ALL 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`en`, `ko`, `de`, `es`, `fr`, `it`, `ja`, `pt-BR`, `ru`, `zh-CN`, `zh-TW`) so `TestI18n*` passes with zero missing keys!
4. **Rebuild Generated Assets:**
   - Follow `ai-docs/manuals/frontend-typescript.md` to rebuild generated frontend bundles (e.g. `agents-plugin-tool/internal/wsdashboard/assets/generated/user-alert.mjs` and any companion generated files) so `generated_assets_test.go` passes cleanly.
5. **Tests:**
   - Update `agents-plugin-tool/frontend/src/user-alert.test.ts` (and `lib/user-alert-render.test.ts` if needed):
     - Verify default `playAlarm` plays **exactly 3 bursts** (t=0, t=4.5s, t=9.0s) and auto-stops with zero pending timers.
     - Verify custom `alarmMaxBursts` option works.
     - Verify mute toggle (`localStorage`) suppresses BOTH `playAlarm` and `playNormal` while keeping visual banner/history active.
     - Verify toggling mute OFF mid-alarm immediately stops active alarm playback (`stopAll`).
     - Verify cross-component/cross-tab `storage` sync.
   - Ensure Go tests (`TestI18n*`, `TestGeneratedAssets*`, `TestUserAlert*`, `TestAlertHistory*`) pass!

## Verification
Run inside `/Users/kang-sw/.ws-worktrees/devenv/backshift-darkening-threefold/agents-plugin-tool`:
1. `cd frontend && npm run build && npm test`
2. `go test -race -run 'TestUserAlert|TestGeneratedAssets|TestAssetSource|TestAlertHistory' ./internal/wsdashboard`
3. `go test -race ./internal/wsi18n`
4. Commit on `impl/develop/feat-alert-sound-cap-and-mute-toggle` via `ws/git.commit` with `## AI Context`, delete this plan file before reporting, and leave working tree clean. Do NOT merge or push.
