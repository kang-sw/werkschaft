---
title: 대화 탭 ResizeObserver 동기 루프 스래싱 수정
related:
  261224-bug-daemon-hotpath-stat-and-alloc-churn: parallel backend daemon performance companion ticket under (7182)=a
  261224-refactor-split-dashboard-composer-core-wave2: overlaps dashboard-composer-status.js; Owner (7182)=a prioritizes this T0 fix ahead of the Wave 2 mechanical split
  261224-refactor-split-dashboard-composer-ucmd-exec-hud-wave2: overlaps dashboard-exec-hud.js; Owner (7182)=a prioritizes this T0 fix ahead of the Wave 2 mechanical split
  261213-epic-frontend-structural-perf-and-authoring-contract: applies ResizeObserver frame-phase coalescing and read/write separation to the 3 conversation-tab hotspots
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9513ea8212d2ac5e
sage-review-completeness-reviewed: 9513ea8212d2ac5e
completed: 2026-12-24
---

# Fix Conversation-Tab Synchronous ResizeObserver Loop Thrashing

## Background

Live performance profiling on Office PC Windows (`2026-12-24 14:00 KST`, `dashboard-cpu-spike-1400`) observed sustained Electron renderer (`PID 1076`: `110%` perf CPU, `1.53 GB` WS, `7,334s` cumulative CPU) and GPU process (`PID 20148`: `49%` perf CPU, `802 MB` WS, `4,861s` cumulative CPU) thrashing. `frontend-errors.log` recorded `585` of `587` (`99.66%`) entries as `ResizeObserver loop completed with undelivered notifications.`, with `583` occurring on `tab=convo` across 12 sessions (`37` entries in 35 minutes — hitting the 1-per-5s rate-limit ceiling in `http.ts:60`).

Static audit against `origin/develop` isolated the 3 unguarded synchronous `ResizeObserver` callbacks on the conversation tab:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js` (`agRO` / `agObserved` / `agMeasure` / `agApplyCompact` / `agReset`, `#L232-L389`, `#L484-L511`): `agObserved` (`#L236-L250`) clears `agDone = ""; agBox = undefined;` and calls `agMeasure()` synchronously with `phased` undefined (no `wsReadPhase`/`wsWritePhase`, no rAF coalescing, no entry size-change guard, no hidden-tab guard, and `agReset` at `#L484-L511` never prunes/unobserves stale entries in `agWatched`). In idle mode, `agMeasure()` (`#L362-L374`) performs synchronous inline style toggles and forced reflow (`void agisland.offsetWidth;` at `#L371`) inside the observer callback; in compact mode (`#L330-L349`) it synchronously reads `getComputedStyle`/`getBoundingClientRect` and calls `agApplyCompact` (`#L376-L389`, which already deduplicates unchanged `--ag-cw`/`--ag-ch`/`width`/`height` at `#L384`, but still writes synchronously during the observer callback whenever geometry shifts). The file also carries 3 existing `internal/frontendcontract/testdata/allowlist.tsv` debt rows (`#L141` `read-phase-unresolved` `agMeasure`, `#L153` `read-phase-write` `agApplyCompact`, `#L154` `read-phase-write` `agMeasure`).
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud.js` (`xhRo` / `xhLayout` / `xhLayoutNow` / `xhUnmount`, `#L20`, `#L201-L202`, `#L337-L438`, `#L676-L686`): `xhRo` ignores observer entries completely (no size-change guard, no rAF/phase coalescing, no hidden-tab guard) and calls `xhLayout()` -> `xhLayoutNow()` synchronously. Every invocation performs Write 1 (`#L364-L402`, unhiding all slots and clearing/rebuilding `xhAgg.textContent = ""`) -> Read (`#L404-L410`, `offsetWidth`/`scrollWidth`/`clientWidth`/`getComputedStyle`) -> Write 2 (`#L423-L437`, re-hiding overflow and toggling `.compact`), mutating inside the observed `.cbadges` container. Three external badge modules (`dashboard-composer-exec.js:859`, `dashboard-composer-ucmd.js:412`, `dashboard-cron.js:98`) also register nodes on `xhRo` once at creation (and `xhUnmount` at `#L676-L686` does not disconnect/unobserve `xhRo`).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js` (`consentResize` / `setConsentBannerHidden` `#L4-L21`, `dashBannerResize` / `setDashBannerSpace` `#L232-L257`): Both observers synchronously write root CSS custom properties (`--account-banner-height` as raw unrounded floats with no equality guard or missing-`entry`/`borderBoxSize[0]` guard at `#L15-L17`, and `--dash-banner-height` via `Math.ceil` with no equality guard at `#L243-L254`) directly inside the `ResizeObserver` callback without frame-phase deferral or hidden-tab suppression.

## Decisions

- `(7182)=a` (confirmed): Fix all 3 conversation-tab synchronous `ResizeObserver` loops in a standalone T0 frontend bug ticket running in parallel with the backend daemon hot-path ticket (`261224-bug-daemon-hotpath-stat-and-alloc-churn`).
  - Rejected: `(7182)=b` (deferring frontend `ResizeObserver` fixes until after Wave 2 file splits complete) and `(7182)=c` (holding backend hot-path work behind Canary #105).
- `(7183)` (confirmed `ok`, announced): Remove production immediate-execution fallbacks for absent `wsReadPhase`/`wsWritePhase` across all 3 files (`dashboard-composer-status.js`, `dashboard-exec-hud.js`, `dashboard-stream.js`) and instead inject the scheduler (`testdata/scheduler-source.cjs` + `wsLayoutFlush()`, or deterministic `wsReadPhase`/`wsWritePhase` stubs matching `agents-island.test.cjs#L664-L691`) into the affected standalone VM tests (`agents-island.test.cjs#L291-L298`, `frontend-idle.test.js#L380`, `exec-hud-strip.test.js`, `exec-hud-filter.test.js`), per `ai-docs/manuals/frontend-authoring.md` §3 ("with no immediate-execution fallback"), `pages.go#L48` (`wb/layout-phase.js` always loads first in production), `6bf7426f0455`, and `3369373c9382`.
  - Rejected: Adding production immediate-execution fallbacks around `wsReadPhase`/`wsWritePhase` (`a43ebfa25cab`'s ad-hoc fallback pattern).
- Compatibility tier: `T0` transparent (`ai-docs/manuals/release-compatibility.md`) — strictly internal dashboard frontend asset and test changes; zero wire, HTTP/SSE, MCP, persistence, or config changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Frontend authoring & scheduler contract (`frontend-authoring.md`):** Use the single per-document `wsReadPhase`/`wsWritePhase` scheduler (`agents-plugin-tool/internal/wswhiteboard/assets/layout-phase.js`, Read -> Compute -> Write, no DOM writes in read phase, no layout geometry reads in write phase, `{ owner, key, gen }` coalescing/cancellation), enforce hidden/off-screen zero-work invariant (§5), reuse `ResizeObserverEntry.borderBoxSize`/`contentRect` with change deduplication (§6), respect `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` `#convo` ceilings (`schedulerReadPassFlush: 1`, `optedOutConvoSchedulerReadPassFlush: 6`, `convoScrollForced: 0`, §7), and keep these classic `.js` fragments without opportunistic TypeScript conversion.
- **No naive phase wrapping of `xhLayoutNow`:** Because `xhLayoutNow` (`dashboard-exec-hud.js#L362-L438`) currently mixes Write 1 -> Read -> Write 2, wrapping it verbatim inside `wsReadPhase` or `wsWritePhase` would violate `wsLayoutPhaseAssert`. Separate read/write phases cleanly (or guard/cache dimensions from `ResizeObserverEntry.borderBoxSize`/`contentRect` before mutating) so zero phase-assert violations occur, while preserving `xhLayout`'s focus restoration (`held` active-element preservation) and the `function xhLayoutNow()` slice extracted by `internal/wsdashboard/exec-hud-filter.test.js#L24` (which extracts from `  function xhLayoutNow()` through `\n  // The group is a toolbar`, capturing `xhLayoutNow`, `xhFoldKey`, `xhFoldSet`, `xhRefold`, and `xhMoreDraw`).
- **External `xhRo` badge observers:** Preserve badge observation across `dashboard-composer-exec.js:859`, `dashboard-composer-ucmd.js:412`, and `dashboard-cron.js:98` (plus test stubs `testdata/composer-usercmd-v2.test.cjs:20` and `testdata/usercmd-harness.cjs:276`) — never break or lose those registrations if `xhRo` is guarded or rebound.
- **Standalone VM test compatibility:** Existing pure-Node VM tests execute these scripts without `wsReadPhase`/`wsWritePhase` injected by default and inspect specific source slices:
  - `internal/wsdashboard/testdata/agents-island.test.cjs#L292-L296` invokes `ro.cb([{ target: hudCanvas }])` with no `borderBoxSize`/`contentRect` and asserts synchronous `island.style['--ag-cw']`/`width` updates.
  - `internal/wsdashboard/frontend-idle.test.js#L380` regex-extracts `function setConsentBannerHidden(...)` up to `\n  }` into `{ root, consentBanner, consentResize: null }` (no `wsWritePhase`, `doc`, or `shHidden`) and asserts synchronous `data-account-banner` toggling.
  - `internal/wsdashboard/exec-hud-strip.test.js` and `internal/wsdashboard/exec-hud-filter.test.js` run directly via `node --test` (their Go wrappers in `exec_hud_model_browser_test.go` carry `//go:build browser` and are not listed in `frontend/test-node-suites.mjs`).
  - Per `(7183)`, do NOT add production immediate-execution fallbacks for absent `wsReadPhase`/`wsWritePhase`; instead inject the scheduler (`testdata/scheduler-source.cjs` + `wsLayoutFlush()`, or deterministic `wsReadPhase`/`wsWritePhase` stubs matching `agents-island.test.cjs#L664-L691`) into the affected standalone VM test harnesses (`agents-island.test.cjs#L291-L298`, `frontend-idle.test.js#L380`, `exec-hud-strip.test.js`, `exec-hud-filter.test.js`) while preserving synchronous `data-account-banner` toggling and clean guards for missing `ResizeObserverEntry` geometry or `shHidden`.
- **Initial banner geometry readiness:** Keep `--dash-banner-height` non-zero on initial banner display without breaking `internal/wsdashboard/testdata/frontend-recovery.browser.cjs#L105-L108` (`parseFloat(--dash-banner-height) > 0`), `internal/wsdashboard/daemon_reload_browser_test.go#L342-L432` (non-overlap geometry), or `internal/wsdashboard/testdata/daemon-control.browser.cjs#L211-L225` (consent banner height `> 10` and non-overlap).
- **No new `allowlist.tsv` debt:** Never add rows to `internal/frontendcontract/testdata/allowlist.tsv`; remove the 3 `dashboard-composer-status.js` rows (`#L141` `agMeasure`, `#L153` `agApplyCompact`, `#L154` `agMeasure`) if the phased rewrite eliminates them cleanly.
- **Wave 2 coordination boundary & merge-size headroom:** Keep changes surgical within the 3 asset files, their direct tests, and `allowlist.tsv` (only if shrinking). Do not split files in this ticket. Note that `dashboard-exec-hud.js` (`39,039 B`) is near the `40,960 B` merge-size soft guard (`internal/mcp/git_merge_size.go#L26`) and `dashboard-composer-status.js` (`46,360 B`) already exceeds it; keep additions compact and document any soft-guard advisory since Wave 2 splits are deferred behind `(7182)=a`.
- **Out of scope:** Secondary `ResizeObserver` sites (`dashboard-conversation-frames.js`, `dashboard-composer-input.js`, `dashboard-compact-composer.js`, `dashboard-hud.js`, `frontend/src/ext-chat/*`, and error-recovery-only `frontend/src/frontend-recovery/banner.ts:417-426` which mounts only on display-error recovery), Wave 2 mechanical file splits, and backend daemon hot-path optimizations (`261224-bug-daemon-hotpath-stat-and-alloc-churn`).

## Prior Decisions

- 261224-refactor-split-dashboard-composer-core-wave2 (2026-12-24, Decisions): "dashboard-composer-status.js (46,360 B) -> dashboard-composer-status.js (L1..451, 23,297 B) + dashboard-composer-status-actions.js (L452..958, 23,063 B): Keeps all 3 allowlist.tsv rows (:141,:153,:154) untouched." — bearing: constrains
- 4aed32d8e4b0 (2026-12-24, commit): "Verbatim split of dashboard-conversation.js, dashboard-stream.js, and dashboard-conv-motion.js into 11 classic-JS fragments (< 35,840 B each, LF endings, zero new IIFE wrappers)." — bearing: constrains
- a43ebfa25cab (2026-12-16, commit): "Drop finishing uses the existing wsReadPhase/wsWritePhase pair keyed by an owner token, with a synchronous fallback when the scheduler is absent so existing harness tests keep their behavior." — bearing: constrains (rejected for these 3 files by (7183))
- 3369373c9382 (2026-12-15, commit): "Chose synchronous deterministic callbacks on win.wsReadPhase/wsWritePhase in gallery-unheld-asks mock; rejected adding production fallbacks per frontend-authoring.md scheduler contract." — bearing: constrains
- 6bf7426f0455 (2026-12-13, commit): "Phase A removed immediate-execution fallbacks around wsReadPhase/wsWritePhase; VM harnesses that concatenated sources without the scheduler install the production scheduler." — bearing: constrains
- 0e293eb6fe6c (2026-12-04, commit): "Show a visible top #dash-banner on daemon swap (T0 pure client-side HTML/CSS/JS behavior) with non-overlap spacing via --dash-banner-height." — bearing: constrains
- 44d2c736251e (2026-11-25, commit): "Replaced document-root/high-ancestor :has() rules with explicit SSR+JS data-* attributes (such as data-account-banner) and skipped exec-HUD tick layout." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js, dashboard-exec-hud.js, dashboard-stream.js, optional internal/frontendcontract/testdata/allowlist.tsv, and direct Node/Go test files |
| scope.surface | internal | Classic intra-IIFE dashboardScriptFiles fragments in internal/wsdashboard/assets/; zero Go, TS, HTTP, SSE, MCP, or persisted contract changes |
| scope.new_public_symbol | no | Internal observer coalescing, deduplication, and visibility guards inside existing classic IIFE fragments; no new global or exported symbols |
| scope.new_type_contract | no | Zero HTTP, SSE, MCP, persisted store, or config manifest type contract changes |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/agents-island.test.cjs, session-switch-stale-hud.test.cjs, frontend-idle.test.js, exec-hud-strip.test.js, exec-hud-filter.test.js, frontend-recovery.browser.cjs, daemon-control.browser.cjs, daemon_reload_browser_test.go |
| complexity.reuse_points | confirmed | Reuses wsReadPhase/wsWritePhase/wsLayoutPhaseAssert in internal/wswhiteboard/assets/layout-phase.js and shHidden/ws-page-visibility in dashboard.js#L70,#L115-L128 |
| complexity.side_effect_risk | moderate | Alters ResizeObserver scheduling across conversation status island, exec HUD badge strip, and top consent/daemon banners; must preserve focus restoration, initial banner geometry, and external xhRo registrations |
| risk.correctness | moderate | Separating Write-Read-Write inside xhLayoutNow without wsLayoutPhaseAssert violations or broken overflow/focus behavior, and ensuring visibility-restore resync and initial --dash-banner-height readiness |
| risk.fit | low | Follows established wsReadPhase/wsWritePhase and ws-page-visibility patterns within the 3 target classic-JS files while staying disjoint from Wave 2 mechanical splits |
| risk.test | moderate | VM harnesses extract verbatim slices without scheduler injection (agents-island.test.cjs#L292-L296, exec-hud-filter.test.js#L24, frontend-idle.test.js#L380) and Go browser wrappers carry //go:build browser |
| risk.security_or_contract | moderate | Must satisfy internal/frontendcontract static checks with zero new allowlist.tsv rows and preserve composite-budget.json ceilings and external xhRo badge observers |

## Phases

### Phase 1: Coalesce and guard the 3 conversation-tab ResizeObserver loops

Eliminate synchronous `ResizeObserver` feedback loops and redundant layout/style churn across the 3 conversation-tab sites while preserving exact visual layout and interaction contracts:

1. **`dashboard-composer-status.js` (`agRO` / `agObserved` / `agMeasure` / `agApplyCompact` / `agReset`):**
   - Coalesce `agObserved` callbacks through `wsReadPhase` -> `wsWritePhase` (no production immediate-execution fallback per `(7183)`; update `agents-island.test.cjs#L291-L298` to inject the scheduler and flush via `wsLayoutFlush()` / deterministic stubs), keyed for single-flight per-frame execution so burst callbacks never run synchronous layout loops.
   - Deduplicate observed size changes using `ResizeObserverEntry.borderBoxSize`/`contentRect` rounded/epsilon comparison so unchanged or sub-pixel-noise notifications trigger zero DOM reads/writes; when a synthetic entry lacks both `borderBoxSize` and `contentRect` (as in `agents-island.test.cjs#L292-L296`), treat the entry as changed and schedule the read pass rather than throwing or silently dropping it.
   - Eliminate synchronous forced reflow (`void agisland.offsetWidth;` at `#L371`) from all `ResizeObserver`-triggered `agMeasure` paths, keeping idle and compact modes phase-pure (and removing the 3 `allowlist.tsv` debt rows if fully cleared). Non-observer `agSize` callers that previously used `#L371` solely to restart a CSS transition either route through the phased boot/idle transition path (`#L267-L283`, `#L354-L361`) or never execute inside `ResizeObserver` callbacks.
   - Skip `ResizeObserver` work while `shHidden` or `document.hidden` is true, marking dirty to resync once visible again.
   - Prune or unobserve disconnected/stale nodes from `agWatched` on `agReset` and re-observation so replaced `.hud-canvas`/`.hud-tree-scroll` nodes cannot leak or fire stale callbacks.

2. **`dashboard-exec-hud.js` (`xhRo` / `xhLayout` / `xhLayoutNow` / `xhUnmount`):**
   - Guard `xhRo` with per-target rounded-integer dimension tracking from `ResizeObserverEntry.borderBoxSize`/`contentRect` (treating entries without size metadata as changed) so no-op or sub-pixel-jitter notifications return immediately with zero DOM mutations and zero `xhAgg` rebuilds.
   - Coalesce valid size-change triggers into one frame-scheduled layout pass (no production immediate-execution fallback per `(7183)`; inject scheduler + flush in `exec-hud-strip.test.js` / `exec-hud-filter.test.js` where observer paths run; read/compute/write separated cleanly with zero `wsLayoutPhaseAssert` violations) **without oscillating the observed `.cbadges` container across frames**: either measure slot/badge widths without unhiding/mutating the live observed strip (offscreen/cloned measurement probes per `frontend-authoring.md` §3, or cached/measured widths) OR suppress self-caused `ResizeObserver` notifications by recording expected post-layout dimensions / layout generation after Write 2 — and never leave a painted frame with all overflow slots unhidden. Suppress observer work while hidden (`shHidden` / `document.hidden`) and replay once on visibility restore.
   - In `xhUnmount` (`#L676-L686`), keep `xhRo` connected (because `xhGroup` and observed badge nodes persist across session swaps and external modules `dashboard-composer-exec.js:859`, `dashboard-composer-ucmd.js:412`, `dashboard-cron.js:98` register on `xhRo` once at creation), while cancelling any pending scheduled `xhLayout` phase job (`cancelOwner` / generation bump) and resetting cached observer dimension/dirty state so swapped-out sessions never run stale layouts.
   - Preserve focus restoration (`held` element), external badge observation (`dashboard-composer-exec.js`, `dashboard-composer-ucmd.js`, `dashboard-cron.js`), and the `function xhLayoutNow()` slice extracted by `exec-hud-filter.test.js#L24`.

3. **`dashboard-stream.js` (`consentResize` / `dashBannerResize`):**
   - Coalesce both banner `ResizeObserver` callbacks onto `wsWritePhase` (no production immediate-execution fallback per `(7183)`; update `frontend-idle.test.js#L380` harness to inject `wsWritePhase` + flush while preserving synchronous `data-account-banner` toggling), suppress work while hidden with dirty-on-show replay, and round consistently (`Math.ceil`) with previous-value deduplication so identical `--account-banner-height` / `--dash-banner-height` values are never rewritten.
   - Guard missing `entry`/`entry.borderBoxSize[0]` cleanly while preserving `disconnect()` on hide and initial banner spacing readiness.

4. **Verification:**
   - Add regression tests covering all 3 sites:
     - (a) rapid burst and identical/sub-pixel `ResizeObserver` callbacks coalesce to at most 1 layout pass per frame and emit zero redundant style/DOM writes;
     - (b) **quiescence & no-flash check** on `dashboard-exec-hud.js`: a single external resize produces a bounded number of layout passes followed by **zero** further observer-driven passes, and no painted frame exposes all overflow slots unhidden;
     - (c) `wsLayoutPhaseAssert` (`"throw"`/`"record"`) reports zero read/write phase violations on observer-driven paths;
     - (d) hidden-tab notifications perform zero work and replay once on show;
     - (e) `agReset` prunes stale observed elements and `xhUnmount` cancels pending layout jobs without dropping external `xhRo` registrations.
   - Run fast frontend verification gates:
     - `node frontend/build.mjs --install`
     - `npm run --prefix frontend verify`
     - `python3 scripts/generate-package-assets.py`
     - `go test ./internal/frontendcontract/...`
     - Direct pure-Node suites: `node --test internal/wsdashboard/testdata/agents-island.test.cjs internal/wsdashboard/testdata/session-switch-stale-hud.test.cjs internal/wsdashboard/exec-hud-strip.test.js internal/wsdashboard/exec-hud-filter.test.js internal/wsdashboard/frontend-idle.test.js`
     - Targeted untagged Go suite: `go test ./internal/wsdashboard/...`
   - Run targeted `-tags browser` banner, budget, and `ResizeObserver loop completed` suppression checks when Playwright browser harness is available (never run unfiltered `-tags browser`; record explicit omission in `### Result` if unavailable):
     - `go test -tags browser -count=1 -run '^(TestFrontendRecoveryBrowser|TestDaemonControlBrowser|TestDaemonReloadShellBannerAndSkewGuardBrowser|TestCompositeAccumulationBudgetBrowser)$' ./internal/wsdashboard` (verifying `composite-budget.json` `#convo` ceilings `schedulerReadPassFlush <= 1` / `convoScrollForced == 0` and banner geometry), plus an explicit `window` `"error"` listener installed before page scripts run (e.g., via `addInitScript`, since Playwright `pageerror` alone may not surface browser-generated ResizeObserver loop window errors) asserting `0` `ResizeObserver loop completed` errors during conversation-tab interaction.

### Result (9477ae02d3) - 2026-12-24

- **Landed (`1ef77e4405`, `9477ae02d3`):**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js`: coalesced `agObserved` onto `wsReadPhase`/`wsWritePhase` (no immediate-execution fallback per `(7183)`), added `borderBoxSize`/`contentRect` deduplication with `>= 0.5px` hysteresis (treating synthetic geometry-less entries as changed), removed synchronous forced reflow (`void agisland.offsetWidth;`), suppressed hidden-tab work with `ws-page-visibility` replay, and pruned disconnected/stale `agWatched` entries in `agWatch`/`agReset`.
  - `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` & `agents-plugin-tool/internal/frontendcontract/allowlist.go`: retired all 3 cleared `dashboard-composer-status.js` debt rows (`#L141` `agMeasure`, `#L153` `agApplyCompact`, `#L154` `agMeasure`) and lowered `DebtCeiling` `243 -> 240` as required by `frontendcontract.Validate`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud.js`: guarded `xhRo` (`xhObserved`) with per-target `borderBoxSize`/`contentRect` deduplication (`>= 0.5px` hysteresis) and hidden-tab suppression with `ws-page-visibility` replay; made `xhLayoutNow` phase-pure via `wsReadPhase`/`wsWritePhase` using tracked out-of-flow `visibility:hidden` probes (`xhProbed` / `xhClearProbes`) only for hidden width-cache misses (starting newly built slots hidden so overflow chips never flash); made `xhShowTip` geometry measurement/positioning phase-pure via `wsReadPhase`/`wsWritePhase` under `xhTipPhaseOwner`/`xhTipGen`; removed the stale synchronous focus fallback in `xhRender` while preserving `xhPendingHeld`/`xhPendingHeldFrom` focus restoration; kept `xhRo` connected across `xhUnmount` for external badge modules while cancelling pending layout/tooltip jobs and resetting caches.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js`: coalesced `consentResize` and `dashBannerResize` onto `wsWritePhase`/`wsReadPhase` with `Math.ceil` rounding, sibling pending-height deduplication (`consentBannerPending`/`dashBannerPending`) covering same-frame `A -> B -> A` reverts, missing-`entry`/`borderBoxSize[0]` guards, and hidden-tab suppression with `ws-page-visibility` replay while preserving synchronous `data-account-banner`/`data-dash-banner` toggling and initial `--dash-banner-height` readiness.
  - Standalone/VM tests & harnesses: updated and expanded `testdata/agents-island.test.cjs`, `exec-hud-strip.test.js`, `exec-hud-filter.test.js`, `frontend-idle.test.js`, and `testdata/composer-bang.test.cjs` to inject `testdata/scheduler-source.cjs` and cover coalescing, deduplication, no-flash probe, Element-instrumented phase purity (including open-tooltip follow), rebuilt-chip focus restoration, hidden-tab replay, and `agReset`/`xhUnmount` cleanup.
- **Verification:**
  - `node frontend/build.mjs --install && npm run --prefix frontend typecheck && npm run --prefix frontend test` (5266 pass, 0 fail, 3 skipped) && `npm run --prefix frontend contract` — PASS.
  - `python3 scripts/generate-package-assets.py` && `go test -count=1 ./internal/frontendcontract/...` — PASS.
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser -count=1 -run '^(TestExecHUDModelFilterNode|TestExecHUDModelReuseNode|TestExecHUDModelAdaptersNode|TestExecHUDModelStripNode|TestExecHUDModelIdleNode)$' ./internal/wsdashboard` — PASS (all 5 wrappers).
  - Direct pure-Node suites (`agents-island.test.cjs`, `session-switch-stale-hud.test.cjs`, `exec-hud-strip.test.js`, `exec-hud-filter.test.js`: 27/27 pass; `frontend-idle.test.js` filtered to JS/HUD/banner/clock/motion suites: 7/7 pass) — PASS.
  - `go test -count=1 -short -timeout 5m ./internal/wsdashboard/...` — PASS (`293.3s`).
  - Targeted `-tags browser` runs: `TestFrontendRecoveryBrowser` + `TestDaemonReloadShellBannerAndSkewGuardBrowser` PASS on `1ef77e4405` and `9477ae02d3`; `TestDaemonControlBrowser` PASS on `1ef77e4405` (on `9477ae02d3` passed all banner assertions `#L211-L225` and hit an unrelated pre-existing settings-iframe hydration race at `daemon-control.browser.cjs:492`); `TestCompositeAccumulationBudgetBrowser` PASS on `1ef77e4405` (`423 checks`, `convoScrollForced: 0`, `ambientRefitFlush: 0`, `flushErrors: []`).
- **Omissions & pre-existing failures (disjoint from diff):**
  - `npm run --prefix frontend test:node` passed 2491/2492 (`testdata/session-swap-voice-ticketmap-overlays.test.cjs` fails pre-existing on `HEAD` from `5b9057b13c`: `Cannot find module './testdata/asset-source.cjs'`).
  - Three pre-existing CSS assertions in `frontend-idle.test.js` (`:83`, `:146`, `:271`) fail on untouched CSS assets (`drop-shadow(`, `ws-led-blink`, `:has()`).
  - `TestCompositeAccumulationBudgetBrowser` (`~14m`) was not re-run after R2's 6-file repair diff (which touched only `dashboard-exec-hud.js` tooltip/focus and `dashboard-stream.js` variable rename), and a dedicated standalone `addInitScript` `window` `"error"` browser test was not added; note that during `TestFrontendRecoveryBrowser`, the live session iframe still logged `ResizeObserver loop completed with undelivered notifications.` when `#ws-recovery-banner` mounted in the outer shell, originating from out-of-scope secondary ResizeObserver sites (`dashboard-hud.js:695`, `dashboard-composer-input.js:86`, etc.).
- **Decisions & advisories:**
  - Lowered `DebtCeiling` `243 -> 240` in `internal/frontendcontract/allowlist.go` (required by `Validate` equality check when retiring the 3 `allowlist.tsv` rows).
  - Soft-guard advisory: `dashboard-composer-status.js` (`50,054 B`) and `dashboard-exec-hud.js` (`46,593 B`) exceed the `40,960 B` merge-size soft guard because Wave 2 mechanical splits are explicitly deferred behind `(7182)=a`.
  - Round 2 full 4-lens `:large` review (`fcccae6233c7dc3b4ae0451d311b95e19063c015..9477ae02d3168fd14be8de94162ae44a33559126`): `fit`, `test`, and `performance` clean; 1 remaining Important finding from `correctness` R2 (`dashboard-exec-hud.js:333`: coalesced second changed render before scheduled layout restores focus clears `xhPendingHeld`) reported to lead under `unresolved:`.


## Resolution (2026-12-24)

Phase 1 implemented and verified across all 3 conversation-tab ResizeObserver hotspots (1ef77e4405, 9477ae02d3) with full 4-lens uncapped large review over fcccae6233c7dc3b4ae0451d311b95e19063c015..9477ae02d3168fd14be8de94162ae44a33559126 (fit/test/performance clean; 1 remaining Important coalesced-focus finding reported under unresolved).
