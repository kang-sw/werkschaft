---
title: "프론트엔드 백화·크래시 감지, 사전 흔적 보존 및 자동 복구 구축"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2fc39e2431648f6e
sage-review-completeness-reviewed: 2fc39e2431648f6e
---

# Frontend White-Screen & Crash Detection, Pre-Crash Breadcrumb Preservation, and Auto-Recovery

## Background

The owner-confirmed incident history in (4464) prompted an inspection of the Electron shell, dashboard assets and Go daemon. The current code exposes the following recovery and diagnostic gaps.

1. **White-screen reload bug on `render-process-gone` (`agents-plugin-tool/desktop/electron/main.cjs`):**
   - `wireContents(contents, isMainWindow)` (`:251-322`) attaches `render-process-gone` (`:315-321`), which restores audio ducking (`:316`), logs only `Dashboard renderer gone: ${details && details.reason}` (`:317`, omitting `exitCode`), returns if `state.quitting` (`:318`), and calls `recover()` for `Destination.Dashboard` (`:319`) or `contents.reload()` otherwise (`:320`).
   - `recover()` (`main.cjs:387-395`) calls `connect('recover')` **without** `{ reload: true }`. Both `connect()` (`:359-385`) and `recover()` return early on `state.connecting` (`:360,393`). During updater installation, `recover()` defers recovery to `resumeRecovery()` (`:397-401`).
   - `attach(result, { reload = false })` (`:407-426`) takes an early return whenever `urlOf(contents)` still matches the pinned dashboard origin and `reload === false`, skipping `contents.reload()` / `loadURL()` and leaving the dead renderer permanently white. Meanwhile, `desktop/test/main.test.cjs:384,551-552` intentionally assert `keepDocument: true` on non-crash `recover()`, so healthy reconnects must preserve the live document while `render-process-gone` forces a reload.
2. **Missing secondary-window, child/GPU-process, unresponsive, minidump, and startup-boundary diagnostics:**
   - `wireContents` (`main.cjs:291`) short-circuits `if (!isMainWindow) return;`, skipping `did-fail-load` (`:309-314`) and `render-process-gone` (`:315-321`) on secondary windows created by `openSecondary` (`:225-237`).
   - `main.cjs:85-90` sets up `shell.log` (`shell-log.cjs:10-12,14-17,41-64,78-99`, `identity.cjs:17-47,57,72`) and catches `app.whenReady().then(start)`, but registers no `process.on('uncaughtException')` / `unhandledRejection`, no `crashReporter`, no `app.on('render-process-gone')`, no `app.on('child-process-gone')`, and no `unresponsive` / `responsive` handlers.
   - Following the Tauri -> Electron cutover (`dceacb0edf`), Electron stopped emitting an unconditional startup boundary marker to `shell.log` (last `starting` line was `2026-12-01T23:53:32Z`), and dev `userData` had no `Crashpad` directory or minidumps for any of the 5 `crashed` events.
3. **Pre-crash breadcrumbs lost on renderer death, no automatic JS fatal-error reporting, and no browser post-mortem / recovery UX:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-capture.js:1-131` (injected early in `<head>` via `internal/wsdashboard/pages.go:525,957` `CaptureScript`) maintains a passive 500-entry in-memory ring `window.WsFrontendLog` (`console.error/warn` `:56-68`, `error`/resource `:70-79`, `unhandledrejection` `:80-82`, `securitypolicyviolation` `:83-86`, WebGL/canvas context loss `:88-105`, lifecycle events `:107-111`, `snapshot()/contextOf()/clear()` `:113-130`). When the renderer crashes natively, that RAM ring vanishes with the process.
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

- **(4486)=ok (Owner confirmed 2026-12-15, technical):** Use feature stem `261215-feat-frontend-whitescreen-crash-detection-and-recovery` (`todo/` -> `ready/` for v0.55.9 Target #3), because the scope approved in `(4463)=a` spans both fixing the existing `render-process-gone` reload bug and adding minidump, breadcrumb mirroring, daemon ingestion, recovery banner, and browser post-mortem capabilities.
  - *Rejected:* Using a narrow bug-only stem.
- **(4487)=ok (Owner confirmed 2026-12-15, technical):** Auto-reload immediately on initial `render-process-gone` (fixing `recover()` to force reload), escalating to the local recovery view (`ui/index.html` / `ui/recovery.js`) with crash reason, exit code, minidump path, and Retry/Open Logs/Copy Diagnostics actions once `>= 3` renderer crashes occur within a `60s` sliding window — recovers transient crashes seamlessly while preventing infinite white-screen/flicker loops.
  - *Rejected:* Unbounded auto-reload or showing recovery UI on the first crash.
- **(4488)=ok (Owner confirmed 2026-12-15, technical):** Enable local-only Electron `crashReporter.start({ uploadToServer: false, compress: false })` writing minidumps under `<userData>/Crashpad` (zero network upload), emit an unconditional Electron startup marker line in `shell.log`, and register `app.on('render-process-gone')`, `app.on('child-process-gone')`, and `unresponsive`/`responsive` logging `reason`, `exitCode`, and `processType` — honors corporate-PC no-external-telemetry posture while closing both blind spots found in `(4464)=a`.
  - *Rejected:* Leaving crash dumps disabled or uploading externally.
- **(4489)=ok (Owner confirmed 2026-12-15, technical):** Mirror bounded `window.WsFrontendLog` breadcrumbs into Electron main-process RAM via a throttled/coalesced preload IPC channel and flush to disk (`<userData>/logs/crash-breadcrumbs-*.json`, capped at 10 files) ONLY on crash/unresponsive/fatal error, paired with a `TrustedWrite`-gated, size-capped, rate-limited `POST /api/frontend-errors` daemon endpoint writing delta-appends to a rotating `$WS_CACHE_HOME/dashboard/frontend-errors.log` (8 MiB + `.1`) — avoids hot-path disk I/O and AV/V3 syscall overhead (`performance.md`).
  - *Rejected:* Writing every breadcrumb to disk immediately.
- **(4490)=ok (Owner confirmed 2026-12-15, technical):** Use `ReportingObserver` for supported `intervention` reports. Infer unclean termination once on the next browser load via a top-level `sessionStorage` sentinel cleared on `pagehide`/`beforeunload` per (4616). Add a compact, dismissible top recovery banner (`#dash-banner` / fallback DOM) on fatal boot failure or uncaught-error burst with one-click Dump and Reload buttons — provides actionable recovery without interrupting normal sessions.
  - *Rejected:* Continuous polling or full-screen modal takeover on minor warnings.
- **(4491)=ok (Owner confirmed 2026-12-15, announced) — Compatibility tier `T0` (transparent, patch-safe for `v0.55.9`):** Per `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md`, all changes are internal Electron bug fixes, additive local diagnostic files, an additive optional HTTP route (`POST /api/frontend-errors`), and feature-detected preload IPC; zero changes to MCP tools/args, `/mcp` hello, shared store schemas, tracker events, or config/rsrc manifests.

- **(4492) Technical.** Keep the healthy runtime pin. While the shell has latched a renderer crash loop, enable only recovery initialization, its diagnostic payload, notices and the three user-activated recovery actions on the exact bundled connect page of the main window. This keeps a renderer failure separate from daemon lifecycle and updater authority.
  - *Rejected:* Clearing the healthy daemon pin or lifting the pinned restriction on all local IPC. Either would change unrelated runtime behavior.
- **(4493) Technical.** On renderer loss, force one document replacement on the existing pinned dashboard independently of the daemon's two-recoveries-per-30s budget. Merge pending reload intent into any active connect or updater deferral so its completion cannot keep a dead document.
  - *Rejected:* Always invoking `runtime.recover()`. A recent health reconnect could exhaust `allowRecovery()` before the second renderer crash, and `state.connecting` can discard a second request.

- **(4494)=a (Owner confirmed 2026-12-15).** Auto-reload only the affected secondary window on its first two crashes within 60s. Stop on the third. Native Web Cards show a local error and require manual reload to avoid replaying external navigation. Neither affects the main window's counter.
  - *Rejected:* Bounded automatic reload of native Web Cards.
- **(4495)=a (Owner confirmed 2026-12-15).** Include sanitized, coalesced deltas from live same-origin dashboard session frames through the top shell, with message validation and one aggregate breadcrumb cap. Exclude nested external content and Web Cards.
  - *Rejected:* Shell-only capture loses session evidence when the renderer dies.

- **(4616) Announced.** Under (4490), observe supported interventions and infer an unclean exit once on the next top-level browser load. The [Reporting API](https://developer.mozilla.org/en-US/docs/Web/API/Reporting_API#report_types) excludes crash reports from JavaScript observers. Same-origin frames share [tab storage](https://developer.mozilla.org/en-US/docs/Web/API/Window/sessionStorage), so only the top document owns the sentinel.
- **(4498) Technical.** Bootstrap the recovery controls independently of the dashboard bundle. Reuse the authorized dump collector, ZIP and delivery code via an independently loadable entry when the normal trigger is unavailable.
  - *Rejected:* Depending solely on `frontendDumpTrigger`. The bundle that installs it and its localization helpers can fail before initialization (`pages.go:40-57`, `dashboard-frontend-dump.js:121-145`).
- **(4499) Announced.** Preserve the native card's manual-only crash state through idle retirement and visibility changes, with a localized crash error. Automatic reopening and the default refusal message would violate (4494) and misidentify renderer loss (`webcard-native.js:197-221,281-297`).

## Compatibility Tier Analysis (`T0` Confirmed per `(4491)=ok`)

Per `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md`, the highest tier across all touched paths is **T0 (transparent, patch-safe for `v0.55.9`)**:

1. **Daemon HTTP mux (`agents-plugin-tool/internal/wsdashboard/daemon_http.go:43-176`):**
   - Adds optional `POST /api/frontend-errors` alongside `/api/frontend-dump` (`:88`, `frontend_dump_route.go:24-27,148-223`) and `/api/self/latency-log` (`:161`), gated by the same `TrustedWrite` loopback/same-origin/cookie policy (`frontend_dump_route.go:152`).
   - *Forward (new page -> old daemon):* An authenticated local POST to the unknown route reaches the root handler and gets `404` (`daemon_http.go:170`, `page_routes.go:19-23`). The reporter must silently drop non-2xx and network failures without recursive reporting or disruption to UI, composer or streams.
   - *Backward (old page -> new daemon):* An older cached page never calls `POST /api/frontend-errors`; `/health` (`:45`, `handleHealth :267`), `/events` (`:76`), `/dev/ems` (`:81`), `/api/frontend-dump` (`:88`), and `/api/self/*` (`:160-161`) are completely unchanged.
2. **Local diagnostic files (no shared store or config mutation):**
   - Electron `Crashpad` minidumps (`<userData>/Crashpad`), `shell.log` startup/crash lines (`shell-log.cjs:10-17,41-64,78-99`, `identity.cjs:17-47,57,72`), and crash-only `<userData>/logs/crash-breadcrumbs-*.json` are read/written locally by the Electron shell and human operators; no older or newer daemon parses them.
   - Daemon `$WS_CACHE_HOME/dashboard/frontend-errors.log` (and `.1` rotation, following `cmd/ws-mcp/dashboard_log.go:15,29-83` and `dashboard_crash.go:12-20`) is an append-only local diagnostic log ignored by older binaries and read only on demand/inspection.
3. **Electron preload & local-page IPC (`desktop/electron/preload.cjs`, `local-pages.cjs`, `local-preload.cjs`):**
   - Feature-detect the optional mirror at use time (`preload.cjs:463-466,530-556`). An older shell still supports in-page capture and optional daemon reporting. An older page never initiates the new IPC. Local crash recovery remains shell-internal (`local-pages.cjs:113-132`, `local-preload.cjs:89-98`).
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
  - Maintain `isTop()` + pinned dashboard origin checks on all new `desktop/electron/preload.cjs` APIs and `LOCAL_CHANNELS` / `CHANNELS` parity in `local-pages.cjs` / `local-preload.cjs` (`desktop/test/local-pages.test.cjs:224`).
  - Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces `--wb-card`, `--wb-fail`, `--wb-warn`, `--wb-shadow-hi`, no boxy `1px solid` outlines) and `ai-docs/manuals/frontend-authoring.md` (strict TypeScript in `frontend/src/`, zero committed build outputs under `assets/generated/` except `PLACEHOLDER`, register any new classic fragment in `pages.go` and `asset_source_test.go`, add UI strings across all `11` locale tables in `internal/wsi18n/tables/`, zero `:has()` selectors or CSS collisions).
  - Electron dogfood acceptance MUST target `AppData\Local\Werkschaft-Dev` only, never `AppData\Local\Werkschaft`.

## Prior Art

- `agents-plugin-tool/desktop/electron/main.cjs:309-322,387-426` — existing `did-fail-load` / `render-process-gone`, `recover()`, and `attach()`.
- `agents-plugin-tool/desktop/electron/shell-log.cjs:10-17,41-64,78-99` & `identity.cjs:17-47,57,72` — rotating 256 KiB UTC `shell.log` + `.1` under `<userData>/logs`.
- `agents-plugin-tool/desktop/ui/index.html:14-64` & `ui/recovery.js:1-377` (`STAGE_LABELS :50-58`, user-activation guard `:22-35`, `retry` / `copy-diagnostics` / `open-logs` actions via `local-pages.cjs:5-11,48-55,230-243` and `local-preload.cjs:15-34,118-126,144-148`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-capture.js:1-131` — existing 500-entry RAM ring `window.WsFrontendLog` (`CaptureScript` in `pages.go:525,957`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump.js:19-90` & `frontend-dump-shortcut.cjs:4-11` — manual diagnostic zip export (`POST /api/frontend-dump?save=1`).
- `agents-plugin-tool/internal/wsdashboard/frontend_dump_route.go:148-223` & `cmd/ws-mcp/dashboard_log.go:15,29-83`, `dashboard_crash.go:12-20` — `TrustedWrite` gate and `8 MiB + .1` rotating daemon log patterns under `$WS_CACHE_HOME/dashboard/`.

## Prior Decisions

- `740a6f1eeb` keeps automatic recovery suppressed during staged verification, pre-drain and install, and waits for the active connection before draining. Preserve that ordering in Phase 1.
- `28b78c3bc1` places capture first in each head, inline for the shell and external for session frames, with independent per-frame handling and secret redaction on diagnostic export. Preserve those boundaries for automated capture.
- `dceacb0edf` isolates Web Cards in their own session and restricts dashboard preload access to a pinned top frame. Its test notes and `desktop/package.json` specify test file globs because passing a directory to Node's test runner can fail.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/desktop/electron/{main,main-policy,preload,local-pages,local-preload,browser-cards}.cjs`, `desktop/ui/{index.html,recovery.js}`, `desktop/test/*.test.cjs`, `internal/wsdashboard/{daemon_http.go,pages.go,frontend_error_route.go,assets/*}`, `frontend/src/*`, `internal/wsi18n/tables/*` |
| scope.surface | cross-module | Electron main/preload/local-pages/browser-cards/recovery UI, dashboard frontend capture/banner/post-mortem, and Go daemon `POST /api/frontend-errors` + rotating log |
| scope.new_public_symbol | yes | Electron preload breadcrumb/crash bridge helpers, `POST /api/frontend-errors` handler/store, and TypeScript reporter/banner helpers |
| scope.new_type_contract | yes | Throttled preload breadcrumb IPC payload, local `crash-breadcrumbs-*.json` schema, and `POST /api/frontend-errors` JSON payload / JSONL log record |
| scope.test_surface | new-files | Updates `desktop/test/{main,local-pages,recovery,preload,browser-cards}.test.cjs`; adds Electron crash-loop/breadcrumb tests, Go `frontend_error_route_test.go`, and TS/Node tests for capture, banner, and browser post-mortem |
| complexity.reuse_points | confirmed | `shell-log.cjs`, `identity.cjs`, `ui/recovery.js`, `window.WsFrontendLog`, `dashboard-frontend-dump.js`, `TrustedWrite`, `dashboard_log.go` 8 MiB rotation |
| complexity.side_effect_risk | moderate | Must force reload on `render-process-gone` while preserving `keepDocument: true` on non-crash reconnects and the pinned local-page gates. Avoid introducing hot-path disk I/O |
| risk.correctness | high | Interaction among `render-process-gone`, `state.connecting` early returns, `updater.installing` deferral, `RuntimeManager.allowRecovery` 2-per-30s burst vs 3-per-60s crash window, `local-pages.cjs` `!pinned()` gate, and first-head `CaptureScript` order |
| risk.fit | moderate | Spans Electron `main`/`preload`/`local-pages`/`browser-cards`, top-shell vs `?frame=1` iframe isolation, and Go `wsdashboard` HTTP/i18n/asset assembly |
| risk.test | high | Requires Electron unit fakes across `main`/`local-pages`/`browser-cards`/`preload`/`recovery`, Go HTTP/rotation tests, `TestFrontendCaptureInstalledFirstInEveryHead`, wait/static ratchets, and `Werkschaft-Dev` crash acceptance |
| risk.security_or_contract | moderate | New preload channels require `isTop()` + pinned origin, `local-pages.cjs` must preserve pinned Origin::Local isolation, `POST /api/frontend-errors` needs `TrustedWrite` + size/rate caps, and Crashpad must keep `uploadToServer: false` |

## Phases

### Phase 1: Electron White-Screen Reload Fix, Full Process/Secondary/Unresponsive Hooks, Local Minidumps, Startup Marker, and Crash-Loop Recovery UI

1. **Fix `render-process-gone` white-screen reload bug (`agents-plugin-tool/desktop/electron/main.cjs`, `main-policy.cjs`):**
   - Replace the reason-only main dashboard crash path (`main.cjs:315-321`) with `recover({ reload: true })`. For an idle, still-pinned dashboard, reuse the forced `attach` branch (`reloadIgnoringCache()` for an unchanged URL) without spending a `RuntimeManager.allowRecovery()` slot (`runtime-manager.cjs:245-257`). On actual pin loss, retain bounded daemon recovery and carry reload intent to `attach`.
   - Preserve `keepDocument: true` (`main.test.cjs:384,551-552`) on all non-crash `recover()` / reconnect calls (such as daemon health recovery at `runtime-manager.cjs:262-271` + `main.cjs:708-711`), handle `state.connecting` early returns (`main.cjs:360,393`) so in-flight connects do not drop `{ reload: true }`, and retain `resumeRecovery` deferral during updater installation (`main.cjs:397-401`, ensuring deferred post-crash recovery remembers `{ reload: true }`).
   - If installation fails after `drainAttempted`, reconnect immediately even with a stale pin, passing any pending force-reload into that reconnect (`shell-install-recovery.test.cjs:115-132`). Main recovery via menu Retry or Reload on the crash page shares the Retry reset path. Preserve focused card/secondary routing (`main.cjs:470-488`).
   - OR pending force-reload intent into the active attempt. Consume it once on successful attach for the affected live window. Preserve install suppression through `resumeRecovery` on failure and discard stale work on quit, window disposal, successful installation or crash-loop escalation. While the crash card is active, late attach, daemon watch and reconnect events cannot navigate it away or erase the payload.
   - Log both `details.reason` and `details.exitCode` (replacing the reason-only log at `main.cjs:317`).
2. **Cover secondary windows, Web Card views, & full Electron process/GPU/unresponsive lifecycle (`main.cjs`, `browser-cards.cjs`):**
   - Remove or scope the `if (!isMainWindow) return;` guard in `wireContents` (`main.cjs:291`) so secondary windows (`openSecondary` `:225-237`) also attach `did-fail-load` and `render-process-gone` logging. Auto-reload only that secondary for crashes one and two within 60s, then stop on the third and leave manual reload available. Dispose its counter on close. Preserve main-only navigation and teardown hooks.
   - Wire `render-process-gone` and `unresponsive`/`responsive` handling for Web Card `WebContentsView`s inside `BrowserCards._wire(child)` (`browser-cards.cjs:416-472`, which owns Web Cards separately from `main.cjs` `wireContents` and currently wires `did-fail-load` at `:464-466`). Report failures to the dashboard via card-local `_say` error state and retain manual reload only. Preserve the isolated session, navigation guards and absence of a dashboard preload. App-level observers log only. Count crashes and initiate recovery once per affected view, with no automatic reload on unresponsiveness.
   - Map the card crash code in `internal/wsdashboard/assets/webcard-native.js` (`failed`) to a dedicated message in all 11 locales. Keep a crash hold on the card across native child idle retirement (`browser-cards.cjs:229-246`), hide/show and replacement of its child ID. Only explicit user navigation or reload may resume it, including when `webcard.js:315-318` must reopen a retired child.
   - Register `app.on('render-process-gone')`, `app.on('child-process-gone')` (logging `type`, `reason`, `exitCode`, `serviceName`, `name`), window `unresponsive` / `responsive` listeners, and main-process `process.on('uncaughtException')` / `process.on('unhandledRejection')` guards writing structured lines to `shell.log`.
3. **Local Crashpad minidumps and unconditional startup marker (`main.cjs`, `identity.cjs`, `shell-log.cjs`):**
   - Initialize `crashReporter.start({ uploadToServer: false, compress: false })` at Electron startup (before `app.whenReady()`) so native renderer/GPU/child crashes write local minidumps under `<userData>/Crashpad` (verifying `app.getPath('crashDumps')` alignment with `identity.cjs` dev/portable `userData`) with zero network upload (`(4488)`).
   - Emit an unconditional startup boundary marker line in `shell.log` (`main.cjs:85-90`) recording app version, Electron/Chromium version, and `userData`/logs path to restore the startup boundary lost in `dceacb0edf`.
4. **Sliding-window crash-loop escalation to recovery UI (`main.cjs`, `local-pages.cjs`, `local-preload.cjs`, `ui/index.html`, `ui/recovery.js`):**
   - Track main dashboard renderer crash timestamps separately from secondary windows and Web Cards in a bounded sliding window (`>= 3` `render-process-gone` events within `60s` per `(4487)`).
   - On crashes `1`–`2` in the window, auto-reload immediately (`{ reload: true }`); on crash `>= 3` within `60s`, escalate to the local recovery page (`ui/index.html` / `ui/recovery.js`) displaying a crash-loop diagnostic state with crash `reason`, `exitCode`, `Crashpad` minidump directory/latest file info, and user-activated `retry` (resets window/crash-loop state and reloads dashboard), `open-logs`, and `copy-diagnostics` actions (noting `local-pages.cjs:105-107,113-132` currently gates local pushes/actions on `!runtime.pinned()` and `ui/recovery.js:132-229` currently renders `Diagnostics` daemon-start fields from `diagnostics.cjs:28-45`).
   - For (4492), check current main `webContents`, exact sender main frame and exact `isConnectUrl` on each request. Gate outgoing pushes by the same window, document and crash state. While pinned, allow only recovery `INIT` with `update: null`, `RECOVERY`, `NOTICE` and `ACTION` for the crash view. Keep updates, status and startup progress fenced. Clear the exception on departure, disposal or Retry. Use a tagged `renderer-crash-loop` record with redacted `reason`, `exitCode`, `crashDumpsPath` and nullable `latestDump`. Render and copy it separately from daemon-start failures. Retry clears the counter and latch before one fresh dashboard load.
   - Keep `LOCAL_CHANNELS` / `CHANNELS` parity intact across `local-pages.cjs` and `local-preload.cjs`.
5. **Phase 1 verification:**
   - Update/add Node unit tests in `agents-plugin-tool/desktop/test/` (`main.test.cjs`, `local-pages.test.cjs`, `recovery.test.cjs`, `preload.test.cjs`) covering: forced reload on `render-process-gone`, preserved `keepDocument: true` on non-crash `recover()`, secondary-window crash hooks, `child-process-gone` / `unresponsive` / startup marker logging, local `crashReporter` config (`uploadToServer: false`), and `>= 3` / `60s` crash-loop recovery escalation.
   - In `testdata/webcard-native*.test.cjs` test crash messaging, idle close and reshow with no automatic reopen, then a single user-initiated reload. Test immediate reconnect after a failed installation following pre-drain with a stale pin. Verify menu latch reset.
   - Test isolated secondary counters and the third-crash stop, cleanup on close, manual-only native card recovery and unchanged main count through app and per-view notifications.
   - Exercise a healthy pin with an exhausted daemon recovery budget, an in-flight connect, updater failure/success, stale completion after escalation, Retry reset and once-only navigation. Test the pinned crash card actions and payload, unchanged pinned denial outside the card, wrong sender/frame/URL, updater denial and revocation after Retry.
   - Run `npm test --prefix desktop` from `agents-plugin-tool/` and `go test -count=1 ./internal/frontendcontract/... -run TestJSTestwaitRatchet` via `ws/exec.locked`.

### Result (a6ffa9d7b5) - 2026-12-15

The shell forces a fresh document on renderer loss while preserving healthy reconnects. The third crash within 60 seconds latches a restricted local recovery card. Secondary windows have independent counters. Native Web Cards require explicit navigation or reload after a crash, including after idle retirement. The existing dashboard reload action already delegates to the controller. Startup diagnostics, process hooks, local-only Crashpad and 11 translations landed in this phase.

The focused Node group passed 212 tests. After installing pinned Desktop dependencies offline, the locked Desktop run with Chromium passed 752 tests with five Windows-only skips. The unrelated AppImage swap test failed once and passed alone and in the integrated rerun. TestJSTestwaitRatchet and the wsi18n package passed. Zero warnings.

Performance review found no defects. Correctness review led to 87d8936d21, preserving ordinary diagnostic prose, punctuation and safe fields during credential scrubbing. Its 78 focused tests passed before the final integrated rerun. If the local recovery page itself crashes while latched, the menu remains the manual fallback to prevent another automatic loop. Native crash acceptance follows in Phase 3.

### Phase 2: Pre-Crash Breadcrumb Mirroring IPC, Crash-Only RAM Flush, and Daemon `POST /api/frontend-errors` Rotating Log

Depends on Phase 1 for process hooks and renderer lifecycle. The renderer producer follows in Phase 3.

1. **Throttled/coalesced breadcrumb mirroring into Electron main-process RAM (`desktop/electron/preload.cjs`, `main.cjs`):**
   - Expose a pinned top-frame preload helper (guarded by `isTop()` and pinned dashboard origin, feature-detected by renderer) allowing the renderer to mirror bounded `window.WsFrontendLog` breadcrumbs into Electron main-process RAM.
   - Preserve manual-export redaction (`dashboard-frontend-dump-collect.js:30-54`). Scrub shell/frame messages, URLs, stacks, nested breadcrumbs and crash context before automatic transmission. Independently validate and redact at Electron and daemon sinks before writing, including shell log lines. Test embedded credentials, query tokens, bearer values and cookies against crash JSON and daemon JSONL, including direct submissions bypassing client filters.
   - For (4495), accept session deltas only through the pinned shell. Validate exact origin, current direct session iframe membership and source window, message shape, size and sequence before merging. Reject stale, unrelated, nested and Web Card senders. Keep a single aggregate 500-entry budget for shell and session deltas. Validate the current pinned dashboard main frame and bounded payload again in the main process before accepting IPC.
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

### Result (64d1ba9aef) - 2026-12-15

The pinned main document sends up to 32 entries and 64 KiB per batch. Electron keeps 500 entries in RAM with no routine file operations. A committed navigation resets the sequence. Native incidents and fatal signals save at most ten whole snapshots. Fatal writes have a ten-second cooldown. The trusted local POST admits 30 attempts per minute and adds server time in Unix milliseconds. Each accepted report uses one warm append to an 8 MiB log with one retained generation and a handle closed on shutdown.

Tests first exposed HTML, screenshot cookie and short Basic credential leaks. The repair passed all 102 focused Desktop tests. The locked Desktop and JS wait run passed 766 tests with five Windows-only skips. Go 1.23.0 passed TestFrontendError*, TestFrontendDump*, TestTestwaitRatchet and TestWindowsTestStaticGuards, including admission, direct redaction, warm I/O and rotation. Zero warnings. Independent reviews found no blocking issues. Two minor cases of conservative masking remain. The preload can hide ordinary state labels and the daemon can absorb a trailing quote after a URL query. Producer and live session relay checks follow in Phase 3.

### Phase 3: Frontend Fatal-Error Auto-Reporting, Non-Intrusive Recovery Banner, Browser Post-Mortem Detection, and End-to-End Verification

Depends on the Phase 2 mirror and HTTP contract. Verify the full path together with Phase 1 recovery.

1. **Frontend automatic fatal-error reporter (`agents-plugin-tool/frontend/src/` + `internal/wsdashboard/assets/dashboard-frontend-capture.js`, `pages.go`):**
   - Extend `CaptureScript` / companion TS module (`frontend/src/` built to `assets/generated/*.mjs`, loaded lazily or wired cleanly with `dashboard-frontend-capture.js`) to auto-report uncaught `error`, `unhandledrejection`, `securitypolicyviolation`, WebGL/canvas context loss, and fatal boot failures via coalesced, rate-limited `POST /api/frontend-errors` (`keepalive: true` where appropriate; silently ignores `404` from older daemons per T0; suspends non-fatal work when hidden per `frontend-authoring.md` Section 5). Preserve `TestFrontendCaptureInstalledFirstInEveryHead` (`frontend_dump_route_test.go:309-332`, `dashboard.tmpl:32,34,122`, `frame_assets.go:146`): `dashboard-frontend-capture.js` must remain the first `<script>` starting with `/* Frontend capture` inline in `/` and served as external `FrameCaptureFile` with no inline script in `?frame=1`.
   - When running in Electron (top shell via `preload.cjs:73-75,537` `isTop()` gate and feature-detected mirror; `?frame=1` session iframes lack direct preload access), send sanitized, coalesced `window.WsFrontendLog` deltas from live same-origin dashboard session frames to the exact shell origin. Merge them with shell deltas under the Phase 2 validation and aggregate cap. Never expose direct preload access to frames.
2. **Non-intrusive dismissible recovery banner (`frontend/src/` / `internal/wsdashboard/assets/`, `internal/wsi18n/tables/`):**
   - On fatal boot failure (e.g., core bundle mount/init failure or repeated early error) or an uncaught-error burst threshold, render a compact, dismissible top recovery banner (`#dash-banner`, currently single-action `banner(text, action)` at `dashboard-stream.js:265-288` with `--wb-now` styling at `dashboard.css:289-294`, or a defensive self-contained fallback DOM injected when `#dash-banner` / full dashboard stylesheet is unavailable).
   - Follow `ai-docs/manuals/dashboard-style.md` borderless Material tonal surface tokens (`--wb-card`, `--wb-fail` / `--wb-warn`, `--wb-shadow-hi`, compact inline buttons, no boxy `1px solid` borders, no `:has()` selectors, no CSS class collisions).
   - Install recovery from early capture so a failed core bundle can still render controls as soon as DOM is available. Permit Dump only on the top window with server-rendered `data-sysopen` (`dashboard.tmpl:121`). Recheck on click. Use `window.frontendDumpTrigger` when ready, otherwise load the self-contained dump entry from (4498) on demand with guarded collection, redaction, existing server authorization and plain fallback status text.
   - Provide one-click **Dump** for authorized viewers, **Reload** (`location.reload()`), and **Dismiss** controls, with localized strings across all `11` locale tables in `internal/wsi18n/tables/` (plus English safe fallback text for pre-i18n boot failure).
3. **Regular-browser post-mortem crash detection (`frontend/src/` / `dashboard-frontend-capture.js`):**
   - Observe `intervention` with feature-detected `ReportingObserver` and forward supported reports to `POST /api/frontend-errors`. Treat missing APIs or inaccessible storage as best effort.
   - Only the regular-browser top document consumes a stale `sessionStorage` marker once at load, emits one inferred unclean-termination breadcrumb and POST, and arms its own marker. Clear on `pagehide` / `beforeunload` and before intentional banner or stream assets/bootId reload. Rearm after restored `pageshow` without consuming again. Frame creation, navigation and removal must never touch it.
4. **End-to-end & acceptance verification (host-neutral):**
   - Test intervention reporting separately from one-shot unclean-exit inference. Cover frame replacement, clean navigation, intentional reloads, back/forward cache restore, unavailable storage/observer and Electron exclusion. Fail core initialization before the bundle and i18n load. Verify a working authorized Dump, denial in frames and without `data-sysopen`, Reload, Dismiss, and failure isolation on 404 or network errors.
   - Add TS/Node coverage for accepted live session deltas alongside shell events, spoofed origin/source, stale and nested frames, Web Cards, malformed/oversized batches, coalescing and aggregate eviction. Verify preserved session evidence after renderer death.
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
     - `npm test --prefix desktop` from `agents-plugin-tool/`.
     - Isolated Electron acceptance in `AppData\Local\Werkschaft-Dev` (never `AppData\Local\Werkschaft`): verify `shell.log` startup marker, forced renderer crash creates a `<userData>/Crashpad` minidump, flushes `<userData>/logs/crash-breadcrumbs-*.json`, and auto-reloads cleanly without a white screen, and verify `>= 3` crashes in `60s` renders the `ui/recovery.js` diagnostic card.
     - Live-source visual peek/look check (`ai-docs/manuals/live-ui-workflow.md`) confirming recovery banner styling and controls in light/dark themes.
