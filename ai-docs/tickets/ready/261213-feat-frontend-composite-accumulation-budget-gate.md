---
title: "프론트엔드 장시간 누적·복합 시나리오 브라우저 예산 게이트"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
blocked-by:
  - 261213-feat-frontend-single-scheduler-and-static-contract-gate
  - 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction
  - 261213-feat-frontend-visibility-lifecycle-and-companion-decoupling
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
  261213-feat-frontend-dom-residency-ledger-and-rolling-eviction: prerequisite
  261213-feat-frontend-visibility-lifecycle-and-companion-decoupling: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cee4480d4507f300
sage-review-completeness-reviewed: cee4480d4507f300
---

# Frontend Composite Long-Lived Accumulation and Budget Browser Gate

## Background

Prior frontend performance work failed to prevent relapses partly because automated browser verification checked narrow isolated scenarios:
- `agents-plugin-tool/internal/wsdashboard/testdata/swap-layouts.browser.cjs:1-17` only tests session-switch forced layouts in the session document (limit 5), explicitly excludes other documents, skips when `WS_PLAYWRIGHT_MODULE` is absent (`warm_switch_reads_browser_test.go:117-120,139-145`), and never exercises steady scrolling, long-lived history traversal, companion + scenery composition, or DOM node growth.
- Fresh-load measurements saw only ~18.8k connected nodes (~22k with detached cache), masking the ~9–10x long-lived accumulation (188.7k nodes) observed in the owner's active tab (`Trace-20261213T105627.json.gz`).
- Historical wall-clock timing in `agents-plugin-tool/internal/wsdashboard/testdata/reentry-profile.browser.cjs#L122-L134` is report-only; that script does enforce count-based budgets.

## Decisions

- **Composite long-lived acceptance gate (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Add one end-to-end Playwright budget gate exercising rich history traversal, bidirectional scrolling, live updates, companion (both opted-out/hidden and opted-in/visible modes per `(3741)=b` & `(3742)=b`), scenery, docked panel, active edits/selection/asks (`(3744)=a`), and A -> B -> A session switching, enforcing hard ceilings rather than report-only logging.
- **Baseline-calibrated shared constants:** Calibrate exact numeric DOM, byte, and duration thresholds once against the representative composite fixture on `w5090` and freeze them in shared test constants (never dynamically derived per run).
- **Measurement protocol (3754, technical):** Record fixture sizes, settle interval, traversal-cycle count, numeric caps, and observed values in the shared frozen constants and failure report (`frontend-authoring.md` section 7). Plateau rule: at least 3 full bidirectional history/chat traversal cycles. Each cycle's peak aggregate connected DOM (shell plus all same-origin frames) must stay at or below the first cycle's peak × (1 + frozen tolerance), and every cycle must stay under the frozen ceiling. Chosen over a regression-slope test, which is noisier and harder to explain on failure. Uncertainty: the tolerance value comes from w5090 calibration.
- **Fail-closed invocation (3755, technical):** The composite gate test sits behind `//go:build browser`, like the existing browser tests, so untagged `go test ./...` never compiles it. The designated command sets `WS_REQUIRE_BROWSER_GATE=1`, which turns a missing `WS_PLAYWRIGHT_MODULE` (or missing browser) into a test failure instead of a skip. This mirrors the existing `WS_REQUIRE_FRONTEND_BUILD=1` precedent. The exact command goes in `ai-docs/manuals/testing.md` and `frontend-authoring.md` section 7. Rejected: making every `browser`-tagged test fail closed (changes unrelated suites).
- **Diagnostic inputs and deployed identity (3756, technical):** Consume the read-only per-document diagnostic snapshots exposed by `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction` (ledger counters/leases) and `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling` (active callback counts per lease owner) through Playwright page evaluation. Compute identity metadata test-side: checkout `HEAD`, the live-source revision when used, and sha256 of each served asset/bundle as fetched by the test. No new HTTP endpoint is added (T0).
- **Ledger-independent detached-DOM check (3761, technical):** The ledger only counts owners that register with it, so it cannot be the sole source for "settled detached DOM = 0". Also measure renderer-wide DOM node counts via CDP `Memory.getDOMCounters` after `HeapProfiler.collectGarbage`, and compare them against aggregate connected counts across all frames. Unexplained excess beyond the ledger-reported transition/template residency fails the gate. Test-only and T0.
- **Leftover offenders fixed here (3762, technical):** If calibration finds a pure-scroll forced-layout or residency offender not covered by the sibling tickets, fix it in this ticket under `frontend-authoring.md` (T0, no visible UX change) and record it in the Result before freezing constants. This follows the owner framing to close every bypass. Rejected: relaxing the hard 0, or freezing constants around a known offender.
- **No visible UX change (owner framing, epic):** Apart from leftover-offender fixes under 3762, which must not change visible behavior, the gate adds test harness and read-only diagnostics only. Its interaction-preservation checks also assert that normal-view traversal never surfaces the `(3744)=a` manual-load affordance. They also assert that eviction stays invisible (3776): after scrolling settles, no un-restored eviction placeholder overlaps the viewport, and no loading state appears during bidirectional traversal.
- **Compatibility tier: T0 (transparent).** Test harness, fixture, and diagnostic-hook additions only; zero breaking changes to production HTTP/MCP/storage contracts.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisites: `261213-feat-frontend-single-scheduler-and-static-contract-gate`, `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction`, and `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling`.
- Keep existing `swap-layouts.browser.cjs` / `warm_switch_reads_browser_test.go` intact while adding the composite gate across ALL same-origin documents (shell + session frame + embedded doc frames).
- The designated browser-gate CI/verification command must fail loudly when Playwright prerequisites are missing (no silent pass-by-skip in release/full-suite browser verification), while preserving non-browser `go test ./...` compatibility without Node.
- Run Playwright and Go browser tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.

## Prior Decisions

- 029a5fa679 (2026-12-13, commit): "Owner (3740)=a directed unifying the frontend authoring manual and binding all frontend paths so future workers and tickets automatically inherit one authoritative contract." — bearing: constrains
- 6ade36e2c8 (2026-12-13, commit): "Documentation only: preserve native performance rules and visual/live-source procedures; specify required regression gates without claiming runtime implementation." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | New browser fixture and wrapper under agents-plugin-tool/internal/wsdashboard/ plus manual command updates. |
| scope.surface | internal | Test harness and diagnostic hooks; existing HTTP/MCP/storage contracts preserved. |
| scope.new_public_symbol | no | No new public API specified. |
| scope.new_type_contract | unknown | Sibling diagnostic inspection interface and metadata shape unspecified. |
| scope.test_surface | new-files | Phase 1 adds composite browser fixture alongside testdata/swap-layouts.browser.cjs. |
| complexity.reuse_points | confirmed | warm_switch_reads_browser_test.go runPageBrowser; swap-layouts.browser.cjs trace/forced helpers. |
| complexity.side_effect_risk | moderate | Diagnostic hooks and fail-closed CI prerequisites affect browser verification environments. |
| risk.correctness | moderate | Distinguish script-forced Layout across frames while preserving interaction state. |
| risk.fit | moderate | Three unfinished sibling contracts; frontend-authoring.md sections 3–7 govern agents-plugin-tool/internal/wsdashboard/assets/ and agents-plugin-tool/internal/wswhiteboard/assets/. |
| risk.test | high | Hardware thresholds, detached retention, hidden callbacks, and IME require calibrated observability. |
| risk.security_or_contract | moderate | T0 diagnostic hooks must preserve endpoints, relay payloads, and no-Node delivery. |

## Phases

### Phase 1: Composite Fixture, Multi-Metric Budget Enforcement, and Deployed-Identity Trace Capture

1. **Composite Playwright scenario (`shell + ?frame=1 + embedded doc-frames`):**
   - Build a deterministic composite browser test fixture in `agents-plugin-tool/internal/wsdashboard/` exercising:
     - Rich multi-topic whiteboard history (repeated bidirectional scroll and history expansion) + unpinned conversation scrolling.
     - Live streaming updates, docked panel, open ask, active draft/IME/selection survival, closed tracker drawer, and scenery portal.
     - Visibility hide/reveal cycle and A -> B -> A session switching.
     - Two explicit companion profiles: (a) **opted-out / hidden** (asserting 0 idle callbacks) and (b) **opted-in / visible** (asserting visible animation stays active per `(3741)=b`/`(3742)=b` with 0 forced synchronous layouts and bounded frame work).

2. **Enforce independent hard acceptance gates (frozen shared constants):**
   - **Connected DOM plateau:** Aggregate connected DOM nodes across shell and all same-origin frames remain under the frozen ceiling and plateau across repeated history/chat traversal (no monotonic climb).
   - **Detached & template retention:** Settled detached historical body DOM equals 0; any transition cache and `<template>` / `DocumentFragment` / iframe residency stay within explicit frozen ceilings. Cross-check the ledger against the renderer-wide CDP `Memory.getDOMCounters` count taken after `HeapProfiler.collectGarbage` (3761).
   - **Data cache ceiling (3778):** For caches that may drop items (the board topic data cache), residency ledger bytes and entry counts stay under the frozen ceiling with observable eviction. The never-dropped history-row HTML string cache (residency 3764) is instead asserted bounded by the fixture's history size and flat across repeated traversal cycles; the gate must not require it to evict (pending 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction).
   - **Forced synchronous layouts:** **0** script-forced layouts during steady pure-scroll frames across all same-origin documents; at most one scheduled read pass flush on initial trigger; explicit separate budgets for navigation/rehydration transitions.
   - **Layout duration & idle quiescence:** Absolute layout-duration ceiling on pinned `w5090` hardware; **0** recurring scheduler/relay/scenery/VRM callbacks after bounded settle in hidden or opted-out states; bounded frame budget when opted-in VRM is visible.
   - **Interaction preservation:** Input/speech wakes by the next eligible frame; drafts, IME, text selection, open asks, and reading anchors survive eviction, hide/reveal, and A -> B -> A switches.
   - **Invisible eviction (3776):** No un-restored eviction placeholder overlaps the viewport after scroll settle, no loading state appears during traversal in either direction, and the `(3744)=a` manual-load affordance never appears in normal-view traversal.

3. **Deployed-identity metadata & failure diagnostics:**
   - Stamp daemon commit / live-source revision and served bundle/asset hash metadata into browser budget failure reports and diagnostic captures so trace locations always resolve unambiguously to exact source lines.
   - Wire fail-closed prerequisite checking for the browser-gate invocation and document the exact command in `ai-docs/manuals/frontend-authoring.md` section 7 and `ai-docs/manuals/testing.md` (mandatory, 3755).

4. **Verification:**
   - Calibrate and freeze constants on `w5090` using `ws/exec.locked(profile: "w5090", exclusive: true, ...)` so duration ceilings are not measured under shared-pool noise. Fix any leftover offender first (3762). Then run the full composite Playwright gate cleanly (confirming it fails when a deliberate forced-layout or DOM-leak mutation is injected and passes on clean code), and run the existing swap browser test + static contract gate (pending 261213-feat-frontend-single-scheduler-and-static-contract-gate) + Go tests on `w5090`.
   - Hand off one final live Chrome trace on the owner's real desktop session (via `/api/dev/live-source` or a reloaded daemon) as an owner step, not a worker precondition. The worker must not touch `AppData\Local\Werkschaft`. The worker records the hand-off, with the exact capture procedure, as deferred in the Result; the owner-captured trace (steady-state pure-scroll forced layouts ~0, long-lived DOM bounded) closes the epic.
