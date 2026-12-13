---
title: "프론트엔드 장시간 누적·복합 시나리오 브라우저 예산 게이트"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
  261213-feat-frontend-dom-residency-ledger-and-rolling-eviction: prerequisite
  261213-feat-frontend-visibility-lifecycle-and-companion-decoupling: prerequisite
---

# Frontend Composite Long-Lived Accumulation and Budget Browser Gate

## Background

Prior frontend performance work failed to prevent relapses partly because automated browser verification checked narrow isolated scenarios:
- `agents-plugin-tool/internal/wsdashboard/testdata/swap-layouts.browser.cjs:1-17` only tests session-switch forced layouts in the session document (limit 5), explicitly excludes other documents, skips when `WS_PLAYWRIGHT_MODULE` is absent (`warm_switch_reads_browser_test.go:117-120,139-145`), and never exercises steady scrolling, long-lived history traversal, companion + scenery composition, or DOM node growth.
- Fresh-load measurements saw only ~18.8k connected nodes (~22k with detached cache), masking the ~9–10x long-lived accumulation (188.7k nodes) observed in the owner's active tab (`Trace-20261213T105627.json.gz`).
- Historical long-task and timing checks were report-only rather than failing gates.

## Decisions

- **Composite long-lived acceptance gate (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Add one end-to-end Playwright budget gate exercising rich history traversal, bidirectional scrolling, live updates, companion (both opted-out/hidden and opted-in/visible modes per `(3741)=b` & `(3742)=b`), scenery, docked panel, active edits/selection/asks (`(3744)=a`), and A -> B -> A session switching, enforcing hard ceilings rather than report-only logging.
- **Baseline-calibrated shared constants:** Calibrate exact numeric DOM, byte, and duration thresholds once against the representative composite fixture on `w5090` and freeze them in shared test constants (never dynamically derived per run).
- **Compatibility tier: T0 (transparent).** Test harness, fixture, and diagnostic-hook additions only; zero breaking changes to production HTTP/MCP/storage contracts.

## Constraints

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisites: `261213-feat-frontend-single-scheduler-and-static-contract-gate`, `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction`, and `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling`.
- Keep existing `swap-layouts.browser.cjs` / `warm_switch_reads_browser_test.go` intact while adding the composite gate across ALL same-origin documents (shell + session frame + embedded doc frames).
- The designated browser-gate CI/verification command must fail loudly when Playwright prerequisites are missing (no silent pass-by-skip in release/full-suite browser verification), while preserving non-browser `go test ./...` compatibility without Node.
- Run Playwright and Go browser tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.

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
   - **Detached & template retention:** Settled detached historical body DOM equals 0; any transition cache and `<template>` / `DocumentFragment` / iframe residency stay within explicit frozen ceilings.
   - **Data cache ceiling:** Residency ledger data-cache bytes and entry counts stay bounded with observable eviction.
   - **Forced synchronous layouts:** **0** script-forced layouts during steady pure-scroll frames across all same-origin documents; at most one scheduled read pass flush on initial trigger; explicit separate budgets for navigation/rehydration transitions.
   - **Layout duration & idle quiescence:** Absolute layout-duration ceiling on pinned `w5090` hardware; **0** recurring scheduler/relay/scenery/VRM callbacks after bounded settle in hidden or opted-out states; bounded frame budget when opted-in VRM is visible.
   - **Interaction preservation:** Input/speech wakes by the next eligible frame; drafts, IME, text selection, open asks, and reading anchors survive eviction, hide/reveal, and A -> B -> A switches.

3. **Deployed-identity metadata & failure diagnostics:**
   - Stamp daemon commit / live-source revision and served bundle/asset hash metadata into browser budget failure reports and diagnostic captures so trace locations always resolve unambiguously to exact source lines.
   - Wire fail-closed prerequisite checking for the browser-gate invocation and document the exact command in `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` if needed.

4. **Verification:**
   - Calibrate and freeze constants on `w5090`, run the full composite Playwright gate cleanly (confirming it fails when a deliberate forced-layout or DOM-leak mutation is injected and passes on clean code), and run the existing swap browser test + static contract gate + Go tests on `w5090`.
   - Capture one final live Chrome trace on the owner's real desktop session (via `/api/dev/live-source` or reloaded daemon) confirming steady-state pure-scroll forced layouts dropped to ~0 and long-lived DOM stays bounded.
