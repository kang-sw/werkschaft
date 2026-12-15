---
title: "프론트엔드 백화·크래시 감지, 사전 흔적 보존 및 자동 복구 구축"
---

# Frontend White-Screen & Crash Detection, Pre-Crash Breadcrumb Preservation, and Auto-Recovery

## Background

Read-only inspection of the local dev Electron `shell.log` (`(4464)=a`, `%LOCALAPPDATA%\dev.werkschaft.desktop\logs\shell.log`, 353 lines, 2026-11-27 to 2026-12-15T05:06:40Z) confirmed **9** `render-process-gone` incidents (4 `killed`, 5 `crashed`), including a live cluster of **3 native `crashed` events in 88 minutes** on 2026-12-15 (`03:38:05Z`, `04:57:37Z`, `05:06:40Z`) following a `killed` -> `crashed` shift on 2026-12-14T09:59:15Z. The `04:57Z` and `05:06Z` crashes occurred with zero preceding daemon `/health` loss traces, demonstrating pure renderer crashes that severed detached DevTools and left the desktop window stuck on a permanent white screen.

Source inspection across the Electron shell, dashboard frontend assets, and Go daemon identified the exact causes and diagnostic blind spots:

1. **White-screen reload bug on `render-process-gone` (`agents-plugin-tool/desktop/electron/main.cjs`):**
   - `wireContents(contents, isMainWindow)` (`:251-322`) attaches `render-process-gone` (`:315-321`), which restores audio ducking (`:316`), logs only `Dashboard renderer gone: ${details && details.reason}` (`:317`, omitting `exitCode`), returns if `state.quitting` (`:318`), and calls `recover()` for `Destination.Dashboard` (`:319`) or `contents.reload()` otherwise (`:320`).
   - `recover()` (`:359, 374, 387-401`) calls `connect('recover')` **without** `{ reload: true }` (deferring via `resumeRecovery` during updater installation at `:397-401`).
   - `attach(result, { reload = false })` (`:407-426`) takes an early return whenever `urlOf(contents)` still matches the pinned dashboard origin and `reload === false`, skipping `contents.reload()` / `loadURL()` and leaving the dead renderer permanently white. Meanwhile, `desktop/test/main.test.cjs:384,551-552` intentionally assert `keepDocument: true` on non-crash `recover()`, so healthy reconnects must preserve the live document while `render-process-gone` forces a reload.
2. **Missing secondary-window, child/GPU-process, unresponsive, minidump, and startup-boundary diagnostics:**
   - `wireContents` (`main.cjs:291`) short-circuits `if (!isMainWindow) return;`, skipping `did-fail-load` (`:309-314`) and `render-process-gone` (`:315-321`) on secondary windows created by `openSecondary` (`:225-237`).
   - `main.cjs:85-90` sets up `shell.log` (`shell-log.cjs:10-12,14-17,41-64,78-99`, `identity.cjs:17-47,57,72`) and catches `app.whenReady().then(start)`, but registers no `process.on('uncaughtException')` / `unhandledRejection`, no `crashReporter`, no `app.on('render-process-gone')`, no `app.on('child-process-gone')`, and no `unresponsive` / `responsive` handlers.
   - Following the Tauri -> Electron cutover (`dceacb0edf`), Electron stopped emitting an unconditional startup boundary marker to `shell.log` (last `starting` line was `2026-12-01T23:53:32Z`), and dev `userData` had no `Crashpad` directory or minidumps for any of the 5 `crashed` events.
3. **Pre-crash breadcrumbs lost on renderer death, no automatic JS fatal-error reporting, and no browser post-mortem / recovery UX:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-capture.js:1-131` (injected early in `<head>` via `internal/wsdashboard/pages.go:525,957` `CaptureScript`) maintains a passive 500-entry in-memory ring `window.WsFrontendLog` (`console.error/warn` `:56-68`, `error`/resource `:70-79`, `unhandledrejection` `:80-82`, `securitypolicyviolation` `:83-86`, WebGL/canvas context loss `:88-105`, lifecycle events `:107-111`, `snapshot()/contextOf()/clear()` `:113-127`). When the renderer crashes natively, that RAM ring vanishes with the process.
   - Manual export (`dashboard-frontend-dump.js:19-90`, `Ctrl+F12` via `frontend-dump-shortcut.cjs:4-11`, handled by `POST /api/frontend-dump` at `daemon_http.go:88`, `frontend_dump_route.go:24-27,148-223`, `frontend_dump_save.go:35-93`) requires user action while the page is still alive; there is no automatic daemon error-ingestion route (alongside `/api/self/metrics :160` and `/api/self/latency-log :161`), no user-visible recovery banner on fatal JS/boot errors, and no regular-browser post-mortem crash detection.

## Decisions

- **(4463)=a (Owner confirmed 2026-12-15, scheduled as v0.55.9 Target #3, T0 patch-safe, disjoint from Targets #1 and #2):** Build full frontend white-screen/crash detection and auto-recovery scope:
  1. Fix the Electron desktop `render-process-gone` white-screen reload bug and add repeat-crash recovery UI.
  2. Add full Electron process-crash, GPU/child-process, secondary-window/Web Card, and `unresponsive`/`responsive` hooks, plus local minidump capture and shell startup logging.
  3. Add pre-crash breadcrumb mirroring (preserving recent frontend logs/state across renderer death) and automatic JS error/unhandled-rejection/CSP reporting to the daemon.
  4. Add a user-visible recovery banner on fatal JS errors / broken boot, plus regular-browser post-mortem crash detection.
- **(4464)=a (Owner confirmed 2026-12-15):** Local dev desktop `shell.log` read-only diagnosis completed (`%LOCALAPPDATA%\dev.werkschaft.desktop\logs\shell.log`, 353 lines, 2026-11-27 to 2026-12-15T05:06:40Z):
  - Observed 9 total `render-process-gone` events (4 `killed`, 5 `crashed`), including a live cluster of 3 native `crashed` events in 88 minutes on 2026-12-15 (`03:38:05Z`, `04:57:37Z`, `05:06:40Z`) following a `killed`->`crashed` shift on 2026-12-14T09:59:15Z. The `04:57Z` and `05:06Z` crashes had zero preceding daemon health-loss traces, confirming pure renderer crashes that severed detached DevTools and hit the `attach({ reload: false })` white-screen bug.
  - Uncovered two concrete diagnostic gaps to fix in this ticket: (a) dev `userData` had no `Crashpad` directory / minidumps for any of the 5 `crashed` events, and (b) Electron shell stopped writing a startup boundary marker to `shell.log` after Tauri->Electron cutover `dceacb0edf` (last `starting` line was `2026-12-01T23:53:32Z`).

## Open Decision Queue

Last ID: (4491)

- (4486) [open] [technical] Use feature stem `261215-feat-frontend-whitescreen-crash-detection-and-recovery` (`todo/` -> `ready/` for v0.55.9 Target #3) over a narrow bug-only stem — scope approved in `(4463)=a` spans both fixing the existing `render-process-gone` reload bug and adding minidump, breadcrumb mirroring, daemon ingestion, recovery banner, and browser post-mortem capabilities.
- (4487) [open] [technical] Auto-reload immediately on initial `render-process-gone` (fixing `recover()` to force reload), escalating to the local recovery view (`ui/index.html` / `ui/recovery.js`) with crash reason, exit code, minidump path, and Retry/Open Logs/Copy Diagnostics actions once `>= 3` renderer crashes occur within a `60s` sliding window over unbounded auto-reload or showing recovery UI on the first crash — recovers transient crashes seamlessly while preventing infinite white-screen/flicker loops.
- (4488) [open] [technical] Enable local-only Electron `crashReporter.start({ uploadToServer: false, compress: false })` writing minidumps under `<userData>/Crashpad` (zero network upload), emit an unconditional Electron startup marker line in `shell.log`, and register `app.on('render-process-gone')`, `app.on('child-process-gone')`, and `unresponsive`/`responsive` logging `reason`, `exitCode`, and `processType` over leaving crash dumps disabled or uploading externally — honors corporate-PC no-external-telemetry posture while closing both blind spots found in `(4464)=a`.
- (4489) [open] [technical] Mirror bounded `window.WsFrontendLog` breadcrumbs into Electron main-process RAM via a throttled/coalesced preload IPC channel and flush to disk (`<userData>/logs/crash-breadcrumbs-*.json`, capped at 10 files) ONLY on crash/unresponsive/fatal error, paired with a `TrustedWrite`-gated, size-capped, rate-limited `POST /api/frontend-errors` daemon endpoint writing delta-appends to a rotating `$WS_CACHE_HOME/dashboard/frontend-errors.log` (8 MiB + `.1`) over writing every breadcrumb to disk immediately — avoids hot-path disk I/O and AV/V3 syscall overhead (`performance.md`).
- (4490) [open] [technical] Add regular-browser post-mortem crash detection (`ReportingObserver` for `crash`/`intervention` where supported + `sessionStorage` clean-unload sentinel cleared on `pagehide`/`beforeunload` reporting inferred unclean termination once on next load) and a compact, dismissible top recovery banner (`#dash-banner` / fallback DOM) on fatal boot failure or uncaught-error burst with one-click Dump and Reload buttons over continuous polling or full-screen modal takeover on minor warnings — provides actionable recovery without interrupting normal sessions.
- (4491) [open] [announced] Compatibility tier T0 (patch-safe for `v0.55.9`): cited `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md` — all changes are internal Electron bug fixes, additive local diagnostic files, an additive optional HTTP route (`POST /api/frontend-errors`), and feature-detected preload IPC; zero changes to MCP tools/args, `/mcp` hello, shared store schemas, tracker events, or config/rsrc manifests.

## Compatibility Tier Analysis (Proposed `T0`, pending `(4491)` confirmation)

Per `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md`, the highest tier across all touched paths is **T0 (transparent, patch-safe for `v0.55.9`)**:

1. **Daemon HTTP mux (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:43-176`):**
   - Adds optional `POST /api/frontend-errors` alongside `/api/frontend-dump` (`:88`, `frontend_dump_route.go:24-27,148-223`) and `/api/self/latency-log` (`:161`), gated by the same `TrustedWrite` loopback/same-origin/cookie policy (`frontend_dump_route.go:152`).
   - *Forward (new page -> old daemon):* An older daemon returns `404` on `POST /api/frontend-errors`; the page-side reporter treats non-2xx/404 as best-effort telemetry drop with zero disruption to dashboard UI, composer, or WebSocket streams (`dashboard-stream.js:291-303`).
   - *Backward (old page -> new daemon):* An older cached page never calls `POST /api/frontend-errors`; `/health` (`:45`, `handleHealth :267`), `/events` (`:76`), `/dev/ems` (`:81`), `/api/frontend-dump` (`:88`), and `/api/self/*` (`:160-161`) are completely unchanged.
2. **Local diagnostic files (no shared store or config mutation):**
   - Electron `Crashpad` minidumps (`<userData>/Crashpad`), `shell.log` startup/crash lines (`shell-log.cjs:10-17,41-64,78-99`, `identity.cjs:17-47,57,72`), and crash-only `<userData>/logs/crash-breadcrumbs-*.json` are read/written locally by the Electron shell and human operators; no older or newer daemon parses them.
   - Daemon `$WS_CACHE_HOME/dashboard/frontend-errors.log` (and `.1` rotation, following `cmd/ws-mcp/dashboard_log.go:15,29-83` and `dashboard_crash.go:12-20`) is an append-only local diagnostic log ignored by older binaries and read only on demand/inspection.
3. **Electron preload & local-page IPC (`desktop/electron/preload.cjs`, `local-pages.cjs`, `local-preload.cjs`):**
   - Breadcrumb mirroring and crash-notice IPC bridges are feature-detected by the renderer (`dashboard-shell-controls.js:15-21`); an older shell without the preload bridge falls back cleanly to in-page `window.WsFrontendLog` + daemon `POST /api/frontend-errors`, and `local-pages.cjs` / `local-preload.cjs` (`:5-11,15-34,118-126,144-148`) extend only Electron-internal recovery diagnostics.
4. **Untouched compatibility boundaries:**
   - Zero changes to MCP tool schemas/arguments (`mcp/server_dispatch.go`, `mcp/tool_arguments.go`), `/mcp` hello/protocol (`wsdashboard/proxy.go`), SQLite/JSON shared stores (`metadata.sqlite`, `registration.json`, `account-slots.json`), tracker events, or `config-manifest.json` / `rsrc` manifests.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Disjoint from v0.55.9 Targets #1 and #2:** Do not modify agent mail/turn settlement (`261214-refactor-retire-turn-done-report-contract-and-unify-mail`) or quota-slot/credential preflight (`261215-bug-remove-quota-slot-auto-failover-and-windows-preflight`).
- **Host-neutral verification (`(3909)=a`):** Never hardcode any machine-specific remote profile name anywhere in plans, code, or verification commands. Run heavy Go/Node build and test commands through `ws/exec.locked` using the host's configured `exec.lock_profiles` (discovered via `ws/config.get(key: "exec.lock_profiles")`), or local `ws/exec.locked` (omitting `profile`) when no remote profile is configured.
- **Unified test wait criteria (`ai-docs/manuals/testing.md` & `ai-docs/manuals/frontend-authoring.md`):**
  - Every new or modified Go test MUST use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, an injected fake clock, or `wstestutil.ShortTimeoutContext` / `ShortTimeoutTimer` (`<= 2s`) for intentional timeout-error paths. Never add raw `time.Sleep`, `time.After`, raw timers/tickers, non-browser `context.WithTimeout`, positive-budget `WaitFor`/`Deadline`, or new `testwait-baseline` TSV rows. Must pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` (use `wstestutil.CanonicalTempDir(t)`, `CloseBeforeTempDir`, Windows guards on `Mode().Perm()`, and zero `node`/`esbuild` invocations outside `//go:build browser`).
  - Every new or modified JS/TS/Electron test MUST use `internal/wstestutil/js/testwait.{cjs,mjs,d.mts}` (`waitBudgetMs`, `suiteBudgetMs`, `applyDefaultTimeouts`, `shortTimeoutMs`, `waitUntil`) or omitted/inherited harness defaults; never add numeric timeout literals, `page.waitForTimeout`, or fixed `setTimeout(..., >0)` sleeps (except literal `0`-delay yields or `// testwait:allow-negative <reason>` with a shared named constant when a causal barrier is infeasible). Must pass `TestJSTestwaitRatchet` and `TestFrontendSourceContract*`.
- **Corporate Windows / V3 file-I/O discipline (`ai-docs/manuals/performance.md`):**
  - **Zero hot-path disk writes:** Renderer `window.WsFrontendLog` breadcrumbs stay in bounded RAM rings and mirror to Electron main-process RAM only via a throttled/coalesced IPC channel (no synchronous IPC, no per-log disk write, no polling timer when idle).
  - **Crash-only flush with whole-file rotation:** Flush `<userData>/logs/crash-breadcrumbs-*.json` ONLY on crash, `unresponsive`, or fatal error, deleting whole oldest files when exceeding the 10-file cap (Rule 3).
  - **Daemon log ingestion (Type 1 append-only log):** `POST /api/frontend-errors` MUST enforce a bounded request body size, rate limit bursts, hold/reuse an append handle under bounded locking without full-file rewrites or O(N) sweeps (Rules 2, 4, 9), and rotate `$WS_CACHE_HOME/dashboard/frontend-errors.log` at `8 MiB` + `.1` (matching `cmd/ws-mcp/dashboard_log.go:15,29-83`).
- **No remote telemetry (`uploadToServer: false`):** Crashpad minidumps MUST remain strictly local under `<userData>/Crashpad` (`uploadToServer: false`); zero external network telemetry or crash uploads.
- **Desktop/Electron vs Browser separation:** Keep Electron-native crash-time hooks (`crashReporter`, `render-process-gone`, `child-process-gone`, `unresponsive`/`responsive`, main-process RAM breadcrumb mirror + disk flush, local `ui/recovery.js` crash-loop view) strictly separate from regular-browser post-mortem detection (`ReportingObserver` + `sessionStorage` clean-unload sentinel) and in-page fatal-error reporting + recovery banner.
- **Preserve healthy reconnects & preload/UI invariants:**
  - Preserve `keepDocument: true` on non-crash `recover()` reconnects (`desktop/test/main.test.cjs:384,551-552`) and `resumeRecovery` deferral during updater install (`main.cjs:397-401`).
  - Maintain `isTop()` + pinned dashboard origin checks on all new `desktop/electron/preload.cjs` APIs and `LOCAL_CHANNELS` / `CHANNELS` parity in `local-pages.cjs` / `local-preload.cjs` (`desktop/test/local-pages.test.cjs:3-5`).
  - Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces `--wb-card`, `--wb-fail`, `--wb-warn`, `--wb-shadow-hi`, no boxy `1px solid` outlines) and `ai-docs/manuals/frontend-authoring.md` (strict TypeScript in `frontend/src/`, zero committed build outputs under `assets/generated/` except `PLACEHOLDER`, register any new classic fragment in `pages.go` and `asset_source_test.go`, add UI strings across all `11` locale tables in `internal/wsi18n/tables/`, zero `:has()` selectors or CSS collisions).
  - Electron dogfood acceptance MUST target `AppData\Local\Werkschaft-Dev` only, never `AppData\Local\Werkschaft`.

## Prior Art

- `agents-plugin-tool/desktop/electron/main.cjs:309-322,387-426` — existing `did-fail-load` / `render-process-gone`, `recover()`, and `attach()`.
- `agents-plugin-tool/desktop/electron/shell-log.cjs:10-17,41-64,78-99` & `identity.cjs:17-47,57,72` — rotating 256 KiB UTC `shell.log` + `.1` under `<userData>/logs`.
- `agents-plugin-tool/desktop/ui/index.html:14-64` & `ui/recovery.js:1-377` (`STAGE_LABELS :50-58`, user-activation guard `:22-35`, `retry` / `copy-diagnostics` / `open-logs` actions via `local-pages.cjs:5-11,48-55,230-243` and `local-preload.cjs:15-34,118-126,144-148`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-capture.js:1-131` — existing 500-entry RAM ring `window.WsFrontendLog` (`CaptureScript` in `pages.go:525,957`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump.js:19-90` & `frontend-dump-shortcut.cjs:4-11` — manual diagnostic zip export (`POST /api/frontend-dump?save=1`).
- `agents-plugin-tool/internal/wsdashboard/frontend_dump_route.go:148-223` & `cmd/ws-mcp/dashboard_log.go:15,29-83`, `dashboard_crash.go:12-20` — `TrustedWrite` gate and `8 MiB + .1` rotating daemon log patterns under `$WS_CACHE_HOME/dashboard/`.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/desktop/electron/{main,main-policy,preload,local-pages,local-preload}.cjs`, `desktop/ui/{index.html,recovery.js}`, `desktop/test/*.test.cjs`, `internal/wsdashboard/{daemon_http.go,pages.go,frontend_error_route.go,assets/*}`, `frontend/src/*`, `internal/wsi18n/tables/*` |
| scope.surface | cross-module | Electron main/preload/recovery UI, dashboard frontend capture/banner/post-mortem, and Go daemon `POST /api/frontend-errors` + rotating log |
| scope.new_public_symbol | yes | Electron preload breadcrumb/crash bridge helpers, `POST /api/frontend-errors` handler/store, and TypeScript reporter/banner helpers |
| scope.new_type_contract | yes | Throttled preload breadcrumb IPC payload, local `crash-breadcrumbs-*.json` schema, and `POST /api/frontend-errors` JSON payload / JSONL log record |
| scope.test_surface | new-files | Updates `desktop/test/{main,local-pages,recovery,preload}.test.cjs`; adds Electron crash-loop/breadcrumb tests, Go `frontend_error_route_test.go`, and TS/Node tests for capture, banner, and browser post-mortem |
| complexity.reuse_points | confirmed | `shell-log.cjs`, `identity.cjs`, `ui/recovery.js`, `window.WsFrontendLog`, `dashboard-frontend-dump.js`, `TrustedWrite`, `dashboard_log.go` 8 MiB rotation |
| complexity.side_effect_risk | moderate | Must force reload on `render-process-gone` without breaking `keepDocument: true` on non-crash reconnects or triggering hot-path disk I/O |

## Phases

> **Pending ODQ settlement note:** Items `(4486)`–`(4491)` in `## Open Decision Queue` capture the proposed technical choices below and must be confirmed with the owner before promoting this ticket to `ready/`.

### Phase 1: Electron White-Screen Reload Fix, Full Process/Secondary/Unresponsive Hooks, Local Minidumps, Startup Marker, and Crash-Loop Recovery UI

1. **Fix `render-process-gone` white-screen reload bug (`agents-plugin-tool/desktop/electron/main.cjs`, `main-policy.cjs`):**
   - Update the `render-process-gone` handler (`main.cjs:315-321`) so `Destination.Dashboard` invokes recovery with an explicit forced reload (`recover({ reload: true })` -> `connect('recover', { reload: true })` -> `attach(result, { reload: true })`), bypassing the early return at `main.cjs:407-426` when `urlOf(contents)` still equals the pinned dashboard origin.
   - Preserve `keepDocument: true` (`main.test.cjs:384,551-552`) on all non-crash `recover()` / reconnect calls (such as daemon health recovery at `runtime-manager.cjs:265-272`) and retain `resumeRecovery` deferral during updater installation (`main.cjs:397-401`, ensuring deferred post-crash recovery remembers `{ reload: true }`).
   - Log both `details.reason` and `details.exitCode` (replacing the reason-only log at `main.cjs:317`).
2. **Cover secondary windows & full Electron process/GPU/unresponsive lifecycle (`main.cjs`):**
   - Remove or scope the `if (!isMainWindow) return;` guard in `wireContents` (`main.cjs:291`) so secondary windows (`openSecondary` `:225-237`) and Web Card views also attach `did-fail-load` and `render-process-gone` logging and reload/recovery handling.
   - Register `app.on('render-process-gone')`, `app.on('child-process-gone')` (logging `type`, `reason`, `exitCode`, `serviceName`, `name`), window `unresponsive` / `responsive` listeners, and main-process `process.on('uncaughtException')` / `process.on('unhandledRejection')` guards writing structured lines to `shell.log`.
3. **Local Crashpad minidumps and unconditional startup marker (`main.cjs`, `identity.cjs`, `shell-log.cjs`):**
   - Initialize `crashReporter.start({ uploadToServer: false, compress: false })` at Electron startup (before `app.whenReady()`) so native renderer/GPU/child crashes write local minidumps under `<userData>/Crashpad` (verifying `app.getPath('crashDumps')` alignment with `identity.cjs` dev/portable `userData`) with zero network upload (`(4488)`).
   - Emit an unconditional startup boundary marker line in `shell.log` (`main.cjs:85-90`) recording app version, Electron/Chromium version, and `userData`/logs path to restore the startup boundary lost in `dceacb0edf`.
4. **Sliding-window crash-loop escalation to recovery UI (`main.cjs`, `local-pages.cjs`, `local-preload.cjs`, `ui/index.html`, `ui/recovery.js`):**
   - Track renderer crash timestamps in a bounded sliding window (`>= 3` `render-process-gone` events within `60s` per `(4487)`).
   - On crashes `1`–`2` in the window, auto-reload immediately (`{ reload: true }`); on crash `>= 3` within `60s`, escalate to the local recovery page (`ui/index.html` / `ui/recovery.js`) displaying a crash-loop diagnostic state with crash `reason`, `exitCode`, `Crashpad` minidump directory/latest file info, and user-activated `retry` (resets window and reloads dashboard), `open-logs`, and `copy-diagnostics` actions.
   - Keep `LOCAL_CHANNELS` / `CHANNELS` parity intact across `local-pages.cjs` and `local-preload.cjs`.
5. **Phase 1 verification:**
   - Update/add Node unit tests in `agents-plugin-tool/desktop/test/` (`main.test.cjs`, `local-pages.test.cjs`, `recovery.test.cjs`, `preload.test.cjs`) covering: forced reload on `render-process-gone`, preserved `keepDocument: true` on non-crash `recover()`, secondary-window crash hooks, `child-process-gone` / `unresponsive` / startup marker logging, local `crashReporter` config (`uploadToServer: false`), and `>= 3` / `60s` crash-loop recovery escalation.
   - Run `node --test` on `desktop/test/` and `go test -count=1 ./internal/frontendcontract/... -run TestJSTestwaitRatchet` via `ws/exec.locked`.

### Phase 2: Pre-Crash Breadcrumb Mirroring IPC, Crash-Only RAM Flush, and Daemon `POST /api/frontend-errors` Rotating Log

1. **Throttled/coalesced breadcrumb mirroring into Electron main-process RAM (`desktop/electron/preload.cjs`, `main.cjs`):**
   - Expose a pinned top-frame preload helper (guarded by `isTop()` and pinned dashboard origin, feature-detected by renderer) allowing the renderer to mirror bounded `window.WsFrontendLog` breadcrumbs into Electron main-process RAM.
   - Coalesce/throttle IPC sends (e.g., batched deltas or periodic/burst-coalesced snapshots when active, zero idle polling timers) into a bounded main-process ring buffer (mirroring the 500-entry cap) with **zero disk I/O** during normal operation (`performance.md`).
2. **Crash-only breadcrumb disk flush (`main.cjs` / dedicated small helper module under `desktop/electron/`):**
   - ONLY when `render-process-gone`, `unresponsive`, or a fatal renderer/preload error signal fires, flush the main-process RAM breadcrumb buffer plus window/crash context (`reason`, `exitCode`, `processType`, `url`, latest minidump filename if present) to `<userData>/logs/crash-breadcrumbs-<timestamp>.json`.
   - Enforce a 10-file cap on `crash-breadcrumbs-*.json` by deleting whole oldest files at flush time (never reading/rewriting existing breadcrumb files, `performance.md` Rule 3).
3. **Daemon `POST /api/frontend-errors` endpoint & rotating log (`internal/wsdashboard/daemon_http.go`, new `frontend_error_route.go`):**
   - Register `POST /api/frontend-errors` on `Handler()` (`daemon_http.go:43-176`) in a dedicated file (`frontend_error_route.go`, keeping `daemon_http.go` concise).
   - Enforce `TrustedWrite` authorization (same loopback/same-origin/cookie gate as `frontend_dump_route.go:152`), strict request body size limit (`io.LimitReader`, e.g. `<= 64 KiB` per POST), strict field validation/sanitization (kind, message, stack/source capped, session/tab context, breadcrumbs slice bounded), and an O(1) rate limiter (token bucket / fixed window) returning `429` cleanly on excess bursts.
   - Delta-append one JSONL line per accepted error report to `$WS_CACHE_HOME/dashboard/frontend-errors.log`, rotating at `8 MiB` to `frontend-errors.log.1` (matching `cmd/ws-mcp/dashboard_log.go:15,29-83` and `performance.md` Rules 2 & 4, reusing bounded state/handle without full-file rewrites or O(N) sweeps).
4. **Phase 2 verification:**
   - Add Go unit and HTTP tests (`internal/wsdashboard/frontend_error_route_test.go`) covering `TrustedWrite` rejection (cross-origin / untrusted LAN), payload cap, rate limiting, JSONL delta-append formatting, `8 MiB` -> `.1` rotation, and `TestTestwaitRatchet` / `TestWindowsTestStaticGuards` compliance (`CanonicalTempDir`, `CloseBeforeTempDir`, OS-guarded file permissions).
   - Add Electron unit tests covering preload `isTop()` / origin gating, RAM ring bounding, zero disk writes during normal mirroring, crash-triggered flush, and 10-file whole-file rotation.

### Phase 3: Frontend Fatal-Error Auto-Reporting, Non-Intrusive Recovery Banner, Browser Post-Mortem Detection, and End-to-End Verification

1. **Frontend automatic fatal-error reporter (`agents-plugin-tool/frontend/src/` + `internal/wsdashboard/assets/dashboard-frontend-capture.js`, `pages.go`):**
   - Extend `CaptureScript` / companion TS module (`frontend/src/` built to `assets/generated/*.mjs`, loaded lazily or wired cleanly with `dashboard-frontend-capture.js`) to auto-report uncaught `error`, `unhandledrejection`, `securitypolicyviolation`, WebGL/canvas context loss, and fatal boot failures via coalesced, rate-limited `POST /api/frontend-errors` (`keepalive: true` where appropriate; silently ignores `404` from older daemons per T0; suspends non-fatal work when hidden per `frontend-authoring.md` Section 5).
   - When running in Electron (`dashboard-shell-controls.js:15-21` / feature-detected preload bridge), feed `window.WsFrontendLog` deltas into the Phase 2 main-process RAM mirror.
2. **Non-intrusive dismissible recovery banner (`frontend/src/` / `internal/wsdashboard/assets/`, `internal/wsi18n/tables/`):**
   - On fatal boot failure (e.g., core bundle mount/init failure or repeated early error) or an uncaught-error burst threshold, render a compact, dismissible top recovery banner (`#dash-banner` or defensive self-contained fallback DOM injected when `#dash-banner` / full dashboard stylesheet is unavailable).
   - Follow `ai-docs/manuals/dashboard-style.md` borderless Material tonal surface tokens (`--wb-card`, `--wb-fail` / `--wb-warn`, `--wb-shadow-hi`, compact inline buttons, no boxy `1px solid` borders, no `:has()` selectors, no CSS class collisions).
   - Provide one-click **Dump** (invoking `window.frontendDumpTrigger` / `dashboard-frontend-dump.js`), **Reload** (`location.reload()`), and **Dismiss** controls, with localized strings across all `11` locale tables in `internal/wsi18n/tables/` (plus English safe fallback text for pre-i18n boot failure).
3. **Regular-browser post-mortem crash detection (`frontend/src/` / `dashboard-frontend-capture.js`):**
   - Register a feature-detected `ReportingObserver` (`types: ['crash', 'intervention']`, guarded by `typeof ReportingObserver === 'function'`) to forward Chromium crash/intervention reports to `POST /api/frontend-errors`.
   - Maintain a per-tab `sessionStorage` clean-unload sentinel cleared on `pagehide` / `beforeunload` (and updated cleanly across intentional reload triggers such as `dashboard-stream.js` `assets`/`bootId` auto-reload or the banner Reload button so intentional reloads do not false-positive); if the next load in the same tab finds an active uncleared sentinel, emit one inferred unclean-termination breadcrumb and post once to `POST /api/frontend-errors`.
4. **End-to-end & acceptance verification (host-neutral):**
   - **Frontend & asset parity gates (`agents-plugin-tool/`):**
     - `node frontend/build.mjs --install`
     - `npm run --prefix frontend verify` (runs `typecheck`, `npm test` including `testwait.test.{cjs,mjs}`, `TestFrontendSourceContract*`, and `TestJSTestwaitRatchet`)
     - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
   - **Go & cross-OS parity suites (run via `ws/exec.locked` using configured `exec.lock_profiles` or local `ws/exec.locked` when unset):**
     - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdashboard/... ./internal/frontendcontract/... ./internal/wstestutil/... ./internal/wsi18n/...`
     - `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/wsdashboard`
     - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`
     - Targeted `-tags browser` tests only if verifying a specific browser repro/protocol case (`frontend-authoring.md` Section 7; never run unfiltered `-tags browser` sweeps).
   - **Electron & live-UI acceptance:**
     - `node --test` over `desktop/test/` suites.
     - Isolated Electron acceptance in `AppData\Local\Werkschaft-Dev` (never `AppData\Local\Werkschaft`): verify `shell.log` startup marker, forced renderer crash creates a `<userData>/Crashpad` minidump, flushes `<userData>/logs/crash-breadcrumbs-*.json`, and auto-reloads cleanly without a white screen, and verify `>= 3` crashes in `60s` renders the `ui/recovery.js` diagnostic card.
     - Live-source visual peek/look check (`ai-docs/manuals/live-ui-workflow.md`) confirming recovery banner styling and controls in light/dark themes.
