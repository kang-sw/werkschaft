---
title: 화이트보드 보드 업데이트 배지 무반응·요약 카드 네비 먹통 구조 결함 보강 및 진단 기록
---

# Harden Whiteboard Update Badge Clicks, Summary-Card Navigation, Overview Exit Cleanup, and Failure Diagnostics

## Background

During live use, clicking the whiteboard "Board updates" badge had no effect and failed to clear the badge, while live conversation topic-update summary cards continued appearing normally in chat, clicking those cards navigated nowhere, and `Ctrl+Shift+R` restored normal behavior. Because no frontend dump was captured before reloading, the exact one-off trigger could not be proven; however, static code analysis of the shared click-navigation pipeline (`wswhiteboard/assets/pill-ui.js`, `wsdashboard/assets/dashboard-board-staging.js`, `dashboard-board-swap.js`, `overview.js`, `dashboard-conv-navigation-history.js`, `dashboard-board-json-apply.js`) identified three confirmed structural defects that explain all four symptoms simultaneously, plus a diagnostic blind spot on click-path exceptions and silent no-ops:

1. **Asymmetric exception handling & half-committed staging state on user clicks:** Live stream patching (`flushRegionApplies` -> `applyRegions`) wraps per-region `prepare/apply/dispose` in `try/catch`, so chat summary cards keep updating. By contrast, synchronous user click paths—`.oq-updates`/`.oq-arr` ("Board updates" badge) calling `boardHome` -> `boardBeforeNavigate` -> `boardFlushViewed(true)` -> `swap("board", ...)`, `.oq-pull` calling `boardApplyPending`, `.wbupdate-topic` calling `effectJumpClick` -> `effectJump` -> `boardBeforeNavigate` (after `preventDefault()`), and conversation chips/refs calling `conversationBoardActivate`—do not isolate `swap("board")` errors. Worse, `boardStageSnap` resets `boardPending = {}` and mutates `boardRendered` before `morphBoard` runs, while `data-h`, `boardRecordPending`, and `boardPendingBadge` run only after `morphBoard` succeeds—so a single throw leaves `boardRendered` desynced from DOM, `boardPending` empty (causing subsequent clicks to skip flushing), and the badge stuck indefinitely.
2. **Overview exit missing `try/finally` and wedged waiting job:** `overview.js` installs a permanent document capture `click` listener gated by `on`, and `exit()` runs `agentsCtrl.exit`, `unbindPreviewCancel`, `teardownPreview`, and `unmountOverlay` before setting `on = false` with no `try/finally`. A throw leaves `on === true` swallowing clicks across the document; a throw after `on = false` (`save`/`changed`/`notifyDone`) drops `done`, leaving `boardAfterApply.overviewNav` permanently set so subsequent `boardBeforeNavigate` calls return `false` until full reload.
3. **Stale-snapshot silent no-op race & broad text-selection click suppression:** `boardJsonPrepare` silently returns a no-op when `input !== boardJsonInput` (recording only `slowReasons.coalesced`), which can cause explicit manual flushes replaying `boardLatest.html` to drop without clearing the badge; `boardApplyPending` also returns success while `"read"` holds remain; and `effectJumpClick` / `conversationBoardActivate` suppress clicks on ANY non-collapsed document selection rather than only selections intersecting the clicked card.

## Decisions

- **Preemptive structural hardening + diagnostic state recording (`(10374)=a`):** Proactively harden all three confirmed structural defects in the shared whiteboard badge/card-navigation path AND add diagnostic state capture to existing client logging/frontend-dump surfaces so any future recurrence immediately exposes the exact trigger.
  - *Rejected:* Diagnostics-only instrumentation without fixing the three known structural defects (`(10374)=b`); deferring all changes with no ticket until a future recurrence captures a dump (`(10374)=c`).

- **Exact recovery, `try/finally` cleanup, stale-snapshot/selection handling, and diagnostic dump mechanisms (`(10388)=ok`):**
  - *Defect 1 (click-path apply isolation & state recovery):* Wrap synchronous click-driven `swap("board")` / `boardFlushViewed` / `boardApplyPending` / `boardBeforeNavigate` paths (and audit sibling unwrapped `swap("board")` callers in `dashboard-board-json-apply.js`, `dashboard-board-mount.js`, `dashboard-composer-selections.js`, `dashboard-layout-answers.js`) so a morph/apply failure rolls back or invalidates half-committed `boardRendered`/`boardPending` state, triggers a safe resync from `boardLatest` + badge redraw, logs a fixed-prefix `console.error`, and lets user navigation proceed cleanly.
  - *Defect 2 (Overview exit & waiting-job cleanup):* Wrap `overview.exit` teardown (`agentsCtrl.exit`, `unbindPreviewCancel`, `teardownPreview`, `unmountOverlay`) AND post-exit callbacks (`save`/`changed`/`notifyDone`) in `try/finally` so `on = false`, `root[data-overview]`, `o.place`, and `boardAfterApply.overviewNav` (plus lifecycle `boardAfterApply[0]` guard) always clear even on exception.
  - *Defect 3 (stale-snapshot no-op & selection guard):* Verify the `boardJsonInput` assignment window in `dashboard-board-json.js` and ensure explicit manual flush re-prepares/resyncs against the current `boardJsonInput` instead of silently no-oping while leaving the badge stale; align `"read"` hold handling in `boardApplyPending`; narrow card/chip text-selection click suppression in `dashboard-conv-navigation-history.js` to selections intersecting the clicked card/element rather than any non-collapsed document selection; emit explicit diagnostic log lines for silent no-op returns (coalesced input, scroll-generation mismatch, drag/selection/read holds).
  - *Diagnostics integration:* Log caught apply/exit errors with a fixed-prefix `console.error` (captured in `window.WsFrontendLog` ring and `ringErrors`) and add a compact `board` section to `dashboard-frontend-dump` `docSnapshot` beside `stream` (recording rendered/latest hashes, pending topic keys & hold reasons, pill count, Overview `on`, active `boardAfterApply` keys, `hostSelectionHeld`, and `window.__wsBoardJsonStats` — strictly no topic/entry body text).
  - *Rejected:* Bare `try/catch` without rollback/resync (leaves `boardRendered` desynced and the badge stuck); leaving the Overview document capture click interceptor or register-once waiting job permanently wedged on exception; ad-hoc new diagnostic globals.
- **Ticket placement, stem, and compatibility tier (`(10389)=ok`, `(10390)=a`):** Standalone `bug` ticket `261229-bug-wb-update-badge-nav-resilience` on branch `impl/develop/ticket-wb-badge-resilience`; T0 compatibility tier (`ai-docs/manuals/release-compatibility.md`); approved for Sage verification, `ready/` promotion, and immediate execution handoff to Home Mac.
## Constraints

- **Implementation Conventions (binding manuals):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Classic asset ownership:** Target files (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js`, `dashboard-board-swap.js`, `dashboard-board-json-apply.js`, `overview.js`, `dashboard-conv-navigation-history.js`, `dashboard-frontend-dump*.js`, and `agents-plugin-tool/internal/wswhiteboard/assets/pill-ui.js`) are hand-edited classic JS fragments concatenated per `internal/wsdashboard/pages.go` and `internal/wswhiteboard/render_assets.go`. Preserve bundle ordering and fragment invariants (`asset_source_test.go`, `script_bundles_test.go`, `jank_sourcemap_test.go`, `frontend-loaf-phase1.test.js`).
- **Diagnostics hygiene & privacy:** Hook into existing `window.WsFrontendLog` (`dashboard-frontend-capture.js`) and `dashboard-frontend-dump` (`docSnapshot`, `/api/frontend-dump`); do not invent ad-hoc global dump stores and never include whiteboard topic or entry body text in diagnostic snapshots.
- **Compatibility tier:** T0 (transparent client-side resilience and additive diagnostic snapshot fields; no MCP tool, `/mcp` hello, durable store, tracker event, or manifest breaking changes).

## Phases

### Phase 1: Harden click-path board apply, Overview exit cleanup, stale-snapshot no-ops, and frontend-dump diagnostics

Implement the three structural hardenings and diagnostic recording across the classic dashboard/whiteboard JS assets once `(10388)` and `(10389)` are acknowledged:

- Isolate click-driven `swap("board")` failures in `dashboard-board-staging.js` / `dashboard-board-swap.js` (and sibling unwrapped callers) with rollback/invalidation of half-committed `boardRendered`/`boardPending`, safe resync from `boardLatest`, badge redraw, fixed-prefix `console.error`, and non-blocking navigation completion.
- Guard `overview.exit` teardown and post-exit callback dispatch in `overview.js` and `boardAfterApply.overviewNav` / `boardAfterApply[0]` in `dashboard-board-staging.js` with `try/finally` so neither the document capture click listener nor waiting-job gates can wedge permanently.
- Resolve the `boardJsonPrepare` stale-input silent no-op during manual flush, align `"read"` hold handling in `boardApplyPending`, narrow card-body text-selection click suppression in `dashboard-conv-navigation-history.js`, and emit explicit diagnostic logs on silent no-op paths.
- Add the compact `board` diagnostic section (no topic body text) beside `stream` in `dashboard-frontend-dump` `docSnapshot`.

**Verification:**
- Add deterministic unit/VM regression tests covering:
  1. Injected throw inside `morphBoard` during badge click (`boardHome` / `boardApplyPending`) and summary-card click (`effectJumpClick`): verify `boardRendered`/`boardPending` recovery, badge redraw, fixed-prefix `console.error`, and navigation succeeding.
  2. Injected throws in `overview.exit` both before and after `on = false`: verify `on === false`, `data-overview` cleared, click capture unblocked, and `boardAfterApply.overviewNav` cleared.
  3. Stale `boardJsonInput` during explicit manual flush: verify resync instead of silent no-op leaving badge stale.
  4. Non-collapsed text selection outside a `.wbupdate-topic` card: verify card navigation still succeeds while selection inside the card remains protected.
  5. `dashboard-frontend-dump` snapshot test: verify `docSnapshot.board` fields are populated and contain zero topic/entry body prose.
- Run fast quantitative gates: `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, `go test ./internal/frontendcontract/...`, targeted untagged Go tests across `./internal/wsdashboard` and `./internal/wswhiteboard` (`TestConversationNavigation`, `TestOverview`, `TestBoardKeep`, `TestSelectionComposer`, `TestFrontendDump`, `TestPill`, `TestAssetSource`, `TestScriptBundles`, `TestJankSourceMap`), and existing JS unit suites (`frontend-card-ctrl-r.test.js`, `frontend-stream-message.test.js`, `frontend-loaf-phase1.test.js`). Run targeted `-tags browser -run "TestBoardHoldPill|TestOverview"` only if browser verification of a specific interaction is needed; never run unfiltered browser suites, and record omitted broad suites in `### Result`.
