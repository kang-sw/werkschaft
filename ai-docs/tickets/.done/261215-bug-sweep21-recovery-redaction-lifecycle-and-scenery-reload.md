---
title: "스윕 21 R1 — Electron 자격증명 마스킹·복구 배너/마커/비동기 덤프·배경 리포팅·시너리 리로드·WebCard 정지 수선"
blocked-by:
  - 261215-feat-frontend-whitescreen-crash-detection-and-recovery
  - 261215-bug-sweep16-r2-scn03-reload-and-lease-reconciliation
related:
  261215-feat-frontend-whitescreen-crash-detection-and-recovery: Target #3 feature audited by Sweep 21 (45e35668..981928d9); Phase 2/3, (4487), (4490), and (4616) with browser marker timing amended by (4773)=a
  261215-bug-sweep16-r2-scn03-reload-and-lease-reconciliation: Sweep 16 scenery fallback quarantine hold contract (4118)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 52cf02aeadf18bba
sage-review-completeness-reviewed: 52cf02aeadf18bba
completed: 2026-12-15
---

# Sweep 21 R1: Electron Credential Scrubbing, Recovery Banner/Postmortem/Hidden-HTTP/Async-Dump Lifecycle, Scenery Null-Reload Settlement, and Retired Web Card Quiescence

## Background

Immediate Review Sweep 21 (`45e356680c1adc87d42672cc5e087762f4803637..981928d983dda2171076e78424e66131bffe9dac`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@7d8e784d/review-paths/a3269140-01-findings.md`) returned `outcome: fix` with 1 Critical and 7 Important findings:

- **`S21-01` (Critical — already landed on `develop`):** `TestFlatDirectory1000Acquisitions` timed out twice at `981928d9`. The per-op `WaitDeadline` fix already landed on `develop` at `eab1903e978890b84f6ca592832514b56d1d9348` and is inherited by basing this repair on current `develop`; post-repair targeted `review-handler` closes `S21-01` via the full declared suite.
- **`S21-02` (Important — Electron diagnostic sinks retain standalone credentials):** `agents-plugin-tool/desktop/electron/crash-diagnostics.cjs:46` (`scrubText`) and `desktop/electron/preload.cjs:511-520` (`scrubBreadcrumb`) only mask `eyJ...` JWTs and 32+ hex strings, omitting the standalone non-hex API-key shapes (`sk-`, `ghp_`, `AIza`) masked in `frontend/src/frontend-recovery/wire.ts:44`. A direct mirror IPC batch bypasses `wire.ts` and retains standalone `sk-`, `ghp_`, and `AIza` credentials unchanged in the main breadcrumb ring (`crash-breadcrumbs.cjs:65,126`) and `shell-log.cjs:93`.
- **`S21-03` (Important — Recovery dismisses dashboard's pending update action):** `agents-plugin-tool/frontend/src/frontend-recovery/banner.ts:309-330,445-455` empties `#dash-banner` on mount and hides/clears `#dash-banner` (removing `data-dash-banner` and `--dash-banner-height`) on dismiss. When `internal/wsdashboard/assets/dashboard-stream.js:265,770-790` displays a draft-aware manual Reload banner after setting `assetsSkewed`, a fatal recovery burst followed by dismiss permanently removes the update warning and manual Reload button while `assetsSkewed` continues suppressing region updates (`dashboard-stream.js:1091,1112`).
- **`S21-04` (Important — Canceled navigation disarms the browser crash marker):** `agents-plugin-tool/frontend/src/frontend-recovery/postmortem.ts:29-44` clears the top-level postmortem crash marker on `beforeunload`. The `beforeReload = clear` assignment also removes it before the recovery and stream Reload requests (`banner.ts:289-296`, `dashboard-stream.js:652-653,674-675`). When the unsaved Settings guard (`internal/wsdashboard/assets/dashboard-settings-extras.js:80-88`) calls `preventDefault()` and the user chooses "Stay", neither `pagehide` nor a persisted `pageshow` fires, so `reporter.ts:65-94` never rearms the marker and a subsequent crash of the surviving document goes undetected.
- **`S21-05` (Important — Reload leaves scenery overlay busy after pack removal):** `agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts:213,226,362-367` holds back shader replay while quarantined; if the active pack is removed before the user clicks Reload (`dashboard-scenery-manager.js:81-83,123-132`, `dashboard-shader-pack-overlay.js:64-68,117-122,148-156`), `clearQuarantine()` sees `lastPack === null`, clears the internal hold and `reloadSerial`, and returns without emitting a terminal settlement, leaving the overlay permanently stuck on `Reloading` with the Reload button disabled.
- **`S21-06` (Important — Nonfatal errors from hidden documents reach the daemon):** `agents-plugin-tool/frontend/src/frontend-recovery/reporter.ts:28-52` computes `fatal(raw)` (ignoring stackless ResizeObserver warnings and requiring a 3-in-5s burst for non-boot errors), but calls `reports.report(entry, raw.stack)` without passing the fatal flag. `frontend/src/frontend-recovery/http.ts:58,73` then treats every `error` and `unhandledrejection` as `urgent`, bypassing hidden-document deferral and exhausting the shared 30-attempt/min POST budget from background tabs.
- **`S21-07` (Important — Synchronous Crashpad dump discovery precedes renderer recovery):** `agents-plugin-tool/desktop/electron/crash-diagnostics.cjs:51-64` (`latestDump`) synchronously lists Crashpad subdirectories and calls `statSync` on every `.dmp` file on Electron's main thread. `desktop/electron/main.cjs:320-325,346` calls `breadcrumbs.flush()` (which calls `latestDump()` and synchronous `save()`) before `recover({reload: true})`, and escalation at `main.cjs:358` invokes `crashPayload()` -> `latestDump()` a second time (`2N` sync stats for `N` dumps), stalling immediate recovery and unresponsive/fatal handling.
- **`S21-08` (Important — Retired crashed Web Cards continue measuring layout):** `agents-plugin-tool/internal/wsdashboard/assets/webcard-native.js:130-136,207-227` leaves a crashed Web Card that transitions to `closed`/`idle` manual-only hold (`crashed=true, hold=true, open=false`) inside the global `live` array with its `ResizeObserver` connected. The global `rAF` loop runs indefinitely and `sync()` calls `measure(slot)` (style, geometry, clipping, modal/float queries) before checking `hold`.

Per the Immediate Sweep repair rule, this pure-T0 ticket restores the contracts as amended by (4773)=a so Sweep 21 can clear via targeted re-review.

## Decisions

Except for the marker timing change in (4773)=a, the repairs follow Target #3 (`261215-feat-frontend-whitescreen-crash-detection-and-recovery`), Sweep 16 (`261215-bug-sweep16-r2-scn03-reload-and-lease-reconciliation`), and `ai-docs/manuals/frontend-authoring.md`:

- **Target #3 Phase 2 — Independent Electron standalone-credential redaction (`S21-02`):**
  - Both `desktop/electron/preload.cjs` (`scrubBreadcrumb`) and `desktop/electron/crash-diagnostics.cjs` (`scrubText`, shared by `crash-breadcrumbs.cjs` and `shell-log.cjs`) must independently redact the exact standalone non-hex credential patterns scrubbed by `frontend/src/frontend-recovery/wire.ts:44` (`/\b(?:sk-[\w-]{16,}|ghp_\w{20,}|AIza[\w-]{20,})/`), alongside existing `eyJ...` JWT and 32+ hex masking.
  - Rejected alternative: relying on renderer-side `wire.ts` alone (violates Phase 2 independent per-sink redaction and fails direct mirror IPC batches).
- **Target #3 Phase 3 — Non-intrusive recovery banner host isolation (`S21-03`):**
  - (4558) Technical. Use `#ws-recovery-banner-host.ws-rb-host` when `#dash-banner` is occupied or absent. Preserve the empty dashboard host's normal layout and height tracking (`acee54ed24`, `frontend-recovery.browser.cjs:124`). Only release spacing while recovery still owns that host.
  - Rejected: unconditional fixed positioning changes the normal dashboard layout and bypasses its height tracking.
  - Rejected alternative: cloning/saving and restoring `#dash-banner` HTML on dismiss (drops live event listeners on `.dash-banner-btn` and risks overwriting newer stream notices).
- **(4773)=a (Owner confirmed, Office WB) — Browser postmortem marker timing (`S21-04`).**
  - This decision supersedes 261215-feat-frontend-whitescreen-crash-detection-and-recovery (4490) and Phase 3 §3 only for clean-departure marker clearing. Clear the current top-level browser marker only on confirmed `pagehide`. Neither `beforeunload` nor the callable `beforeReload` hook may clear it. Settings can veto an ordinary navigation or controlled Reload after either early clear, leaving the surviving document unable to report a later crash.
  - Preserve one-time stale-marker consumption, persisted `pageshow` rearm, and the top-browser-only scope of (4616), including frame and Electron exclusions.
  - Rejected alternative: clearing on `beforeunload` and guessing Stay cancellation via timers (racy against slow dialogs and violates `frontend-authoring.md` timer discipline).
- **Sweep 16 `(4118)` — Explicit terminal settlement for null-source scenery quarantine Reload (`S21-05`):**
  - (4557) Technical. When Reload ends a held quarantine with `lastPack === null`, have the proxy synchronously emit one local `{ type: "reload-no-source" }` through `emitPack`. Add that variant to `ShaderPackEngineEvent` in `frontend/src/shader-pack/engine-types.ts`. This reuses the existing subscription and requires no new worker message or host method. The signal is consumed by `dashboard-scenery-manager.js` and `dashboard-shader-pack-overlay.js` to clear `busy` and hide the quarantine banner while preserving `explicitNull`, generation guards, and `releaseApplied()` lease release. Repeated null catalog updates must remain idempotent and re-adding the exact revision must apply cleanly.
  - Rejected: a parallel callback would duplicate subscription and teardown. A synthetic commit would falsely imply a visible pack.
  - (4559) Technical. Cover quarantine first reported by the main fallback engine separately from an inherited worker hold. Track its outstanding notice independently so a null-source Reload still emits (4557) when `quarantineHeld` is false (`scenery-worker-proxy.ts:191-195,360-361`, `shader-pack/engine.ts:430-446`).
  - Rejected: setting the worker hold for every fallback quarantine would suppress native non-null replacements (`scenery-worker-fallback.test.ts:424-440`).
- **Target #3 Phase 3 & `frontend-authoring.md` §5 — Fatal-aware hidden-document HTTP deferral (`S21-06`):**
  - Pass the computed `fatal` decision from `reporter.ts` into `http.ts` (`report(entry, stack, urgent)`). Treat only `urgent === true` (boot fatal or fatal burst) as immediate while hidden; defer nonfatal errors and rejections (including stackless ResizeObserver warnings and lone errors/rejections) while hidden. When coalescing same-kind pending entries, preserve urgency (`previous.urgent || urgent`) and retain the urgent representative rather than overwriting it with later nonfatal noise. Drain deferred nonfatal items once on visibility resume / persisted `pageshow` and discard on final `pagehide`.
- **Target #3 `(4487)` — Off-critical-path async Crashpad discovery and incident persistence (`S21-07`):**
  - On `render-process-gone`, `unresponsive`, `preload-error`, or accepted fatal IPC, capture the timestamp, scrubbed context, and bounded RAM breadcrumb snapshot synchronously, then start immediate reload or recovery UI **without awaiting** Crashpad directory scans or disk writes.
  - Share one lazy asynchronous Crashpad dump lookup promise per incident between diagnostic file persistence and escalation (`crashPayload` / `showCrashRecovery`), using bounded `fs.promises.stat` concurrency, tolerating disappearing files, emitting sanitized filename-only metadata, and guarding late completions by incident identity and recovery-card lifetime so an older scan never updates a newer incident. Keep unique filenames, 10-file retention, and fatal throttling intact.
- **`frontend-authoring.md` §5 — Quiescent retired crashed Web Cards (`S21-08`):**
  - Separate crashed Web Card controller lifetime from active placement participation in `webcard-native.js`. When a crashed card transitions to `closed`/`idle` manual-only hold, remove it from active placement scheduling and disconnect its `ResizeObserver` (canceling the global `rAF` frame when no active controllers remain) while preserving its URL, crash notice, and manual actions. Explicit `start()` or Reload re-registers placement and observation once and reopens once, preserving stale-ID filtering and live crashed-still-open behavior.
- **Compatibility tier — `T0 transparent`:**
  - Changes stay inside Electron main/preload helpers, frontend recovery/scenery bundles, dashboard client JS, and tests. Zero MCP tool, `/mcp` hello, shared store on-disk schema, tracker event, or manifest changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **File-size caps (`40,960 B` soft / `81,920 B` hard, measured at `330752ee99cd`):**
  - `agents-plugin-tool/desktop/electron/main.cjs` (`37,597 B`, only `3,363 B` headroom): MUST stay `< 40,960 B`; place new async incident/dump helper logic in `crash-diagnostics.cjs` (`6,508 B`) and `crash-breadcrumbs.cjs` (`6,040 B`).
  - `agents-plugin-tool/desktop/test/main.test.cjs` (`60,098 B`, already `> 40,960 B`): MUST stay `< 81,920 B`; place new `S21-07` async-recovery tests in a dedicated sibling test file (e.g., `desktop/test/main-crash-recovery-async.test.cjs`) instead of expanding `main.test.cjs`.
  - `agents-plugin-tool/desktop/test/preload.test.cjs` (`38,260 B`, `2,700 B` headroom): MUST stay `< 40,960 B` (keep additions compact or split into a sibling test file).
  - `agents-plugin-tool/internal/wsdashboard/testdata/webcard-native.test.cjs` (`37,041 B`, `3,919 B` headroom): MUST stay `< 40,960 B` (keep additions compact or split new quiescence test into a sibling `testdata/` file).
  - Do NOT edit `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js` (`66,630 B`) for `S21-03`.
  - All other modified handwritten files MUST remain `< 40,960 B`.
- **Unified test wait criteria & OS/CI guards (`testing.md`, `frontend-authoring.md`):** Condition-based waits only; zero new `waitForTimeout` / raw sleeps / per-test timeout literals / baseline rows; zero `exec.Command("node")` outside `//go:build browser`; Go 1.23.0 compatible; rebuild frontend bundles (`node frontend/build.mjs --install`) AND verify package asset parity (`generate-package-assets.py --check`).
- **Out of scope:** Sweep 21's six deferred Minor follow-ups (`agy_stall_cutoff_test.go:743`, `crash-breadcrumbs.test.cjs:129`, `frontend-recovery.browser.cjs:74`, `banner.ts:264`, `scenery-worker-runtime.test.ts:224`, `preload.test.cjs:248`), unrelated provider prefixes not in `wire.ts:44` (such as `github_pat_`), and `S21-01` (already landed at `eab1903e9788`; full declared suite verification is owned by Home Main's post-repair `review-handler`).

## Prior Decisions

- 261215-feat-frontend-whitescreen-crash-detection-and-recovery (2026-12-15, Decisions): "Use ReportingObserver for supported intervention reports. Infer unclean termination once on the next browser load via a top-level sessionStorage sentinel cleared on pagehide/beforeunload per (4616)." — Historical timing only. (4773)=a replaces both the early `beforeunload` clear and the intentional pre-reload clear in Phase 3 §3. The top-level owner and single inference remain binding.
- 3144ad0646 (2026-12-15, commit): "Use local Crashpad blobs under the resolved userData directory, check the path before startup, and inspect dump metadata only on escalation. Scrub messages at the shared log sink" — Phase 1 context. Phase 2 added per-incident snapshots (`a751a932a4`). Retain the ten-file cap, exclusive filenames and ten-second fatal cooldown while sharing discovery on escalation.
- acee54ed24 (2026-12-15, commit): "Mount inside #dash-banner with ResizeObserver height tracking and MutationObserver yield when dashboard-stream replaces #dash-banner, falling back to fixed #ws-recovery-banner-host" — bearing: constrains
- 2c26cddc3f (2026-12-15, commit): "webcard-native.js preserves manual-only crash hold on confirmed cards through idle retirement, hide/reshow, late state/blocked/evicted events, and stale child IDs" — bearing: constrains
- 7339d8eca2 (2026-12-15, commit): "Only a visible pack commit or Reload with no retained source ends the worker quarantine hold. ... Calling clearQuarantine alone cannot prove a rebuild succeeded." — bearing: constrains
- d04d31eeb7 (2026-12-15, commit): "SCN-03b: Keep synchronous committed emission while stats.pack is visible so dashboard-shader-pack-overlay clears its banner before inner.setShaderPack(null) unloads" — bearing: constrains
- 20ea15b9a6 (2026-12-15, commit): "Moving explicitNull = false into the guarded current() callback right before mounted.setShaderPack(source) keeps explicitNull authoritative across pending loads, suspension, and transport failures." — bearing: constrains
- 97b29d124a (2026-12-15, commit): "Fallback rule: failure before transfer -> main mount on the untouched canvas (proxy-created canvas removed first). Unsupported reply / worker error / DataCloneError on init or setShaderPack post" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/desktop/electron/{preload,crash-diagnostics,crash-breadcrumbs,main}.cjs`, `frontend/src/frontend-recovery/{banner,postmortem,reporter,http}.ts`, `frontend/src/scenery/scenery-worker-proxy.ts`, `frontend/src/shader-pack/engine-types.ts`, `internal/wsdashboard/assets/{dashboard-scenery-manager,dashboard-shader-pack-overlay,webcard-native}.js`, rebuilt bundles, and tests |
| scope.surface | cross-module | Electron preload/main diagnostics, frontend-recovery bundle, scenery worker proxy/manager/overlay, and webcard-native.js |
| scope.new_public_symbol | no | Preserves the methods of `SceneryHostHandle`, `WsFrontendLog`, `WsFrontendRecoveryBanner`, `WsWebNative`, Electron IPC channels, and HTTP routes |
| scope.new_type_contract | yes | `frontend/src/shader-pack/engine-types.ts` adds the internal `reload-no-source` variant (4557). `http.ts` accepts `report(entry, stack, urgent)`. Crashpad discovery becomes asynchronous. |
| scope.test_surface | new-files | New `desktop/test/main-crash-recovery-async.test.cjs` plus extensions to `desktop/test/{main,preload,crash-diagnostics,crash-breadcrumbs,shell-log}.test.cjs`, `frontend/src/frontend-recovery/reporter.test.ts`, `frontend/src/scenery/scenery-worker-fallback.test.ts`, and `internal/wsdashboard/testdata/{frontend-recovery.browser.cjs,webcard-native.test.cjs,shader-pack-overlay.test.cjs,scenery-manager-pack.test.cjs}` |
| complexity.reuse_points | confirmed | Reuses `wire.ts:44` regex, `banner.ts` `#ws-recovery-banner-host.ws-rb-host`, `reporter.ts:28-52` `fatal(raw)` and `hide`/`show`, `scenery-worker-proxy.ts` `clearQuarantine`/`reloadSerial`, `dashboard-scenery-manager.js` `explicitNull`/`releaseApplied`, `local-pages.cjs` `showRecovery`, and `webcard-native.js` `unlive`/`c.start` |
| complexity.side_effect_risk | moderate | Modifies async Crashpad scan and incident persistence lifecycle, browser `pagehide`-only departure clearing across navigation and both Reload paths (4773)=a, recovery banner host isolation, scenery quarantine Reload settlement, and `webcard-native.js` `ResizeObserver`/`rAF` scheduling |
| risk.correctness | high | Multi-defect repair with async races across `S21-07` stale-incident/lookup completion, `S21-05` null-source quarantine Reload settlement, `S21-04` Stay vs `pagehide` marker lifetime, and `S21-06` urgency-preserving coalescing |
| risk.fit | moderate | Must preserve `T0` compatibility, 40 KiB soft / 80 KiB hard file caps (`main.cjs`, `preload.test.cjs`, `webcard-native.test.cjs`, `main.test.cjs`), `DebtCeiling`, and tracked generated bundle parity |
| risk.test | high | Requires real Chromium Playwright (`TestFrontendRecoveryBrowser`) and Electron acceptance (`TestFrontendRecoveryElectronAcceptance`) alongside Node/Go unit suites under strict unified wait criteria and file-size limits |
| risk.security_or_contract | moderate | `S21-02` closes standalone `sk-`/`ghp_`/`AIza` credential scrubbing gaps in Electron main/preload rings and `S21-07` preserves filename-only Crashpad reporting; zero wire/MCP/store schema changes |

## Phases

### Phase 1: Repair All Seven Sweep 21 Important Findings (`S21-02`..`S21-08`)

Repair `S21-02` through `S21-08` from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@7d8e784d/review-paths/a3269140-01-findings.md` cleanly on an isolated feature branch off current `develop`:

#### 1. `S21-02` — Independent Electron standalone-credential redaction (`desktop/electron/preload.cjs`, `desktop/electron/crash-diagnostics.cjs`)
- Add standalone non-hex API-key redaction (`/\b(?:sk-[\w-]{16,}|ghp_\w{20,}|AIza[\w-]{20,})/g` -> `[redacted]`, matching `frontend/src/frontend-recovery/wire.ts:44`) independently in both `preload.cjs` (`scrubBreadcrumb`) and `crash-diagnostics.cjs` (`scrubText`, protecting `crash-breadcrumbs.cjs` and `shell-log.cjs`).
- **Regression tests:** Extend `desktop/test/preload.test.cjs` (keeping `< 40,960 B`), `desktop/test/crash-diagnostics.test.cjs`, `desktop/test/crash-breadcrumbs.test.cjs`, and `desktop/test/shell-log.test.cjs` with synthetic standalone `ghp_`, `sk-`, and `AIza` non-hex strings (36 repeated non-hex letters) across direct IPC mirror batches, saved incident snapshots, and shell log output.

#### 2. `S21-03` — Recovery banner independent host isolation (`frontend/src/frontend-recovery/banner.ts`)
- For (4558), use the independent host for absent or occupied dashboard banners, including text-only notices. Preserve the original controls, listeners and spacing (`data-dash-banner`, `--dash-banner-height`). Replace unconditional teardown in `releaseDashBannerOwnership` with a current ownership check, including when the stream replaces the card before its mutation observer fires. Keep normal empty-host mounting. Leave `dashboard-stream.js` untouched.
- **Regression tests:** Add a real browser regression in `internal/wsdashboard/testdata/frontend-recovery.browser.cjs` exercising loop-blocked asset skew update banner (`assetsSkewed`) -> fatal recovery burst -> recovery dismissal -> original update banner remains visible and its manual Reload button still fires its callback. Also add unit coverage in `frontend/src/frontend-recovery/` for independent host mount/dismiss and concurrent spacing, including dismissal after ownership changes. Check light and dark captures with both notices visible and controls reachable per `frontend-authoring.md` §8 and `live-ui-workflow.md`.

#### 3. `S21-04` — Keep browser crash marker armed across canceled `beforeunload` (`frontend/src/frontend-recovery/postmortem.ts`, `reporter.ts`)
- For (4773)=a, remove the `beforeunload` clear listener and its cleanup. Replace `log.beforeReload = clear` with a callable hook that leaves the marker armed. Preserve existing banner and stream calls without editing `dashboard-stream.js`. Clear on confirmed `pagehide` only, including entry into bfcache. Rearm on persisted `pageshow` without a second inference.
- **Regression tests:** Update both early-clear cases in `frontend/src/frontend-recovery/reporter.test.ts:308-310,381-399`. For assets, bootId and manual stream reloads, expect the marker to remain armed when reload is requested. Simulate `pagehide`, verify the marker clears, then boot with the same storage and assert no inferred crash. In `frontend-recovery.browser.cjs` trigger an ordinary navigation, recovery banner Reload and stream manual Reload separately. Choose Stay in each real `beforeunload` dialog and assert the same document remains armed. For each path simulate an unclean exit without `pagehide` and verify that the next top-level boot consumes the surviving marker once, with one inferred incident and POST. Isolate these cases from the existing clean-reload assertion. Test actual clean departure, successful controlled reloads, bfcache restore, iframe and Electron exclusions.

#### 4. `S21-05` — Explicit terminal no-source settlement for scenery quarantine Reload (`frontend/src/scenery/scenery-worker-proxy.ts`, `internal/wsdashboard/assets/dashboard-scenery-manager.js`, `dashboard-shader-pack-overlay.js`)
- For (4557) and (4559), settle the held null-source Reload once in both proxy paths (worker and main fallback). Include a quarantine first raised after switching to main, before the proxy's `!quarantineHeld` early return. Preserve engine ownership of native non-null replacements and retries. Clear pending Reload state before emitting `reload-no-source`. Preserve cancellation of any superseded compile. In `dashboard-scenery-manager.js` clear `appliedPack`, call `releaseApplied()` and forward the event without reacquiring a lease from stale stats. Preserve `explicitNull` and generation guards. In `dashboard-shader-pack-overlay.js` clear `busy` and the banner even with null stats. Do not synthesize a commit.
- **Regression tests:** Extend `frontend/src/scenery/scenery-worker-fallback.test.ts` (and `shader-pack-overlay.test.cjs` / `scenery-manager-pack.test.cjs` as needed) to test pack removal **before** the real overlay Reload click (clearing busy and banner with 0 retained leases), repeated null catalog updates, and re-adding the exact revision cleanly. Cover proxy delivery in worker and fallback modes, no duplicate settlement, and unchanged non-null Reload behavior. Repeat removal before the real click after the fallback engine itself raises quarantine. Assert one settlement, no busy banner or leases, and a fresh visible re-add. Retain the native non-null replacement test at `scenery-worker-fallback.test.ts:424-440`.

#### 5. `S21-06` — Defer hidden nonfatal recovery HTTP reports (`frontend/src/frontend-recovery/reporter.ts`, `http.ts`)
- Propagate the computed `fatal` decision from `reporter.ts` into `http.ts` (`report(entry, stack, urgent)`). Defer nonfatal errors/rejections while `document.hidden`; preserve urgency when coalescing same-kind pending entries (`previous.urgent || urgent`, retaining the urgent representative); drain deferred nonfatal entries once on visibility resume / persisted `pageshow`; discard on final `pagehide`.
- **Regression tests:** Update `frontend/src/frontend-recovery/reporter.test.ts:261-276` and add coverage for hidden stackless ResizeObserver warning (deferred), lone hidden error/rejection (deferred), true 3-in-5s fatal burst (immediate), urgent item surviving subsequent nonfatal coalescing, single drain on resume, and final-`pagehide` discard.

#### 6. `S21-07` — Async Crashpad dump discovery and off-critical-path persistence (`desktop/electron/crash-diagnostics.cjs`, `crash-breadcrumbs.cjs`, `main.cjs`)
- Capture timestamp, scrubbed context, and bounded RAM breadcrumb snapshot synchronously, then run immediate reload / recovery UI without awaiting filesystem I/O.
- Implement a shared per-incident async Crashpad dump lookup (`fs.promises.readdir`/`stat` with bounded concurrency, disappearing-file resilience, filename-only sanitized output) shared between off-critical-path incident JSON persistence and escalation (`crashPayload` / `showCrashRecovery`), guarded by incident identity and recovery-card lifetime so stale completions never overwrite newer incidents. Preserve unique filenames, 10-file retention, fatal throttling, and keep `main.cjs < 40,960 B`.
- **Regression tests:** Update/extend `desktop/test/crash-diagnostics.test.cjs`, `desktop/test/crash-breadcrumbs.test.cjs`, adapt existing synchronous snapshot and latest-dump expectations in `desktop/test/main.test.cjs:815-859,935` to await completion, and add a sibling test file (e.g., `desktop/test/main-crash-recovery-async.test.cjs`) verifying immediate reload/recovery under an injected stalled dump lookup, exactly one Crashpad scan shared across flush + escalation, disappearing-file handling, and stale-incident guard when a newer incident supersedes an in-flight lookup.

#### 7. `S21-08` — Suspend placement and ResizeObserver for retired crashed Web Cards (`internal/wsdashboard/assets/webcard-native.js`)
- Remove retired manual-only crashed controllers (`crashed=true, hold=true, open=false`) from active placement participation (`live`) and disconnect their `ResizeObserver`, canceling the global `rAF` frame when no active controllers remain, while keeping controller state, URL, crash notice, and manual actions. Re-register placement/observation once on explicit `start()` or Reload, preserving stale-ID filtering and live crashed-still-open behavior.
- **Regression tests:** Extend `internal/wsdashboard/testdata/webcard-native.test.cjs` (keeping `< 40,960 B`, or adding a sibling `testdata/` file wired into `webcard_native_test.go`) asserting zero queued placement frames and zero `measure`/geometry reads during the retired crashed hold, then exactly one reopen and resumed placement on explicit Reload.

#### Verification
Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` or `exclusive: true` for heavy builds/suites; set Home Mac Playwright env vars `NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1` for browser/Electron checks):
1. `npm --prefix desktop test`
2. `node frontend/build.mjs --install` (include changed tracked `internal/wsdashboard/assets/generated/gallery-scenery.mjs` per Sweep 16 R2 Result, leave ignored outputs untracked)
3. `npm run --prefix frontend verify`
4. `node --test internal/wsdashboard/testdata/webcard-native.test.cjs internal/wsdashboard/testdata/shader-pack-overlay.test.cjs internal/wsdashboard/testdata/scenery-manager.test.cjs internal/wsdashboard/testdata/scenery-manager-pack.test.cjs` (plus any newly added sibling `testdata/*.test.cjs`)
5. `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
6. `go test -count=1 ./internal/frontendcontract/...`
7. `go test -count=1 ./internal/wsdashboard`
8. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
9. `go test -tags browser -count=1 ./internal/wsdashboard -run '^TestFrontendRecoveryBrowser$'` (include all three Stay-then-crash paths from (4773)=a and clean reload controls)
10. `WS_ELECTRON_ACCEPTANCE=1 go test -tags browser -count=1 ./internal/wsdashboard -run '^TestFrontendRecoveryElectronAcceptance$'`
11. `wc -c` check confirming `main.cjs < 40,960 B`, `preload.test.cjs < 40,960 B`, `webcard-native.test.cjs < 40,960 B`, `main.test.cjs < 81,920 B`, `dashboard-stream.js` untouched, and all other modified handwritten files `< 40,960 B`; `git diff --check` clean.
12. Independent `code-review-lite` and `code-review-performance` before recording `### Result` and closing this ticket to `.done/` on the feature branch. Post-repair targeted `review-handler` with the full declared suite (required before clearing `S21-01`..`S21-08`) is owned by Home Main.

### Result (12e031e297) - 2026-12-15

Implemented S21-02 through S21-08 on `impl/develop/blip-doing-canon`. S21-01 was already on the base. The compatibility tier remains T0. No IPC, HTTP, worker message, or persistent schema changed.

- Electron masks standalone credentials independently in preload and main. Each incident freezes its scrubbed snapshot synchronously. A single asynchronous Crashpad scan feeds both the Type 5 file and the live recovery card. Escalation went from two scans to one with at most four concurrent stats per lookup and no discovery before recovery. Writes are ordered by logs directory across window replacements. A delayed result can refresh only its original card. The acceptance fixture now waits for persistence before reading the file.
- An occupied dashboard banner keeps its controls and spacing. The browser marker stays armed until pagehide, including when Settings vetoes Reload. Hidden nonfatal reports defer and cannot replace a pending fatal report. Retired crashed Web Cards disconnect observation and stop placement until explicit restart.
- The scenery proxy emits one local `reload-no-source` when the selection disappears, including quarantine first raised after fallback. It clears the overlay and releases the lease without claiming a visible commit. Native replacements still belong to the engine.

#### Verification

- `npm --prefix desktop test` passed 778 tests with five Windows-only skips on rerun. The unchanged AppImage rollback case at `update-appimage.test.cjs:101` failed intermittently on the initial suite and once alone, then passed in isolation and in the full rerun.
- `node frontend/build.mjs --install` rebuilt 82 bundles. Only the tracked `gallery-scenery.mjs` changed. Both classic recovery bundles remain ignored. Package generation and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` passed. The frontend manual's placeholder-only description is stale for this checkout.
- `npm run --prefix frontend verify` passed typechecks, 4,217 tests and source contracts. The five Node suites for Web Cards, visibility, scenery management, pack handling and overlay passed 90 tests. Go 1.23.0 frontendcontract, TestTestwaitRatchet and TestWindowsTestStaticGuards passed.
- The untagged dashboard suite exceeded Go's default 10-minute package deadline, with three late failures and a wait budget clamped to 76 ms. The unchanged suite passed in 792.691 s with `go test -count=1 -timeout 40m ./internal/wsdashboard`.
- Chromium `TestFrontendRecoveryBrowser` passed. Ordinary navigation and both Reload paths each showed a real Stay dialog, retained the marker and produced exactly one inferred incident and intercepted POST after simulated document loss. Clean departures passed. Inspected `/private/tmp/s21-blip-doing-canon/shots/recovery-both-{light,dark}.png` and the single-banner captures from the isolated live-source fixture. The notices do not overlap and all controls are reachable.
- `TestFrontendRecoveryElectronAcceptance` passed with Electron 45.3.2. Three real renderer crashes created distinct snapshots and dumps, with two automatic reloads and the local card on the third crash. The first and third captures were 1,413 ms apart. No Windows scanner latency measurement was available on this Mac.
- `git diff --check` and all size caps passed. `main.cjs` was 38,559 B, `preload.test.cjs` 38,637 B, `webcard-native.test.cjs` 40,951 B and `main.test.cjs` 52,805 B. `dashboard-stream.js` is unchanged. One pre-existing size advisory for `remote-chat.mjs` was the only build or test warning.
- Independent `code-review-lite:medium` (`8ad098f0-01-findings.md`) and `code-review-performance:medium` (`e9a8d0aa-01-findings.md`) both found no issues in `b82ab29c6d..12e031e297`.

#### Scope and handoff

Per lead confirmation, worker-ineligible direct main mounts at `scenery-mount.ts:76` bypass both covered proxy paths. That path may also lack a Reload outcome after removal and remains untested for the post-v0.55.9 backlog. Home Main owns the targeted review-handler and full declared sweep suite. No broad browser sweep or shared daemon swap was run.
