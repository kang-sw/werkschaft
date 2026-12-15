---
title: 입력창 멘션 동기화(syncHostMention) DOM 순회·강제 레이아웃 최적화
---

# Optimize syncHostMention DOM Traversal and Forced Layout

## Background

The composer selection-mention path re-evaluates the host selection on ordinary selection changes and positions the floating mention action. The current path walks selected DOM content, checks computed styles and client rects, creates clipped fragments, and then reads frame geometry before writing the button position. On large composer/whiteboard documents or rapid caret and input activity, this can produce unnecessary full-DOM traversal and interleaved layout work.

This is the second of the two confirmed real-impact frontend performance todo tickets. It addresses the unclosed `syncHostMention` DOM traversal gap previously noted under `(3587)` while deferring speculative refactors until post-v0.55.9 metrics.

## Verified Source Evidence

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:34-57` resolves selection containers and reads `Range.getClientRects()`/ `getBoundingClientRect()` for the final mention anchor.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:63-132` implements `selectionMentions`: it filters entries with `Range.intersectsNode`, recursively copies selected nodes, reads computed style visibility/display, clones nodes, inserts line-break text, and walks text nodes while reading client rects.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:134-149` implements `hostMention`, obtains the live `window.getSelection()`, rejects invalid/field selections, invokes the range traversal, and computes the final anchor rectangle.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:351-375` implements `hideMention` and `placeMention`; placement reads the selected iframe's `getBoundingClientRect()` before updating the button coordinates.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:464-470` defines `syncHostMention`, clears the queued frame token, exits for a locked mention, calls `hostMention`, and either places or hides the mention action.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:577-597` schedules `syncHostMention` from document `selectionchange` via `requestAnimationFrame`; scroll and resize listeners call `hostMention`/placement again through the `follow` function.
- A repo-wide search found only the definition and these local event paths for `syncHostMention`; no separate caller module or existing dedicated `syncHostMention` performance test was found.
- Existing related coverage includes `agents-plugin-tool/internal/wsdashboard/testdata/selection-capture.browser.cjs:7-85` for selection capture and iframe selection-change behavior, `composer-note-chips.test.cjs:1-5,50-80` for composer/chip synchronization, and the board popup/selection and composer test families listed by the test inventory. These do not currently assert large-document traversal bounds or forced-layout read/write ordering.

## Decisions

- `(4703)=a` (Owner confirmed): Register focused real-impact frontend tickets for whiteboard `morphBoard` selection loss, dead `wbHoldSelection` cleanup, and composer `syncHostMention` DOM traversal; defer speculative items (VRM worker migration, file splits, and single-large-row split) until post-v0.55.9 real metrics.
- This is the second of the two confirmed real-impact frontend performance todo tickets, addressing the unclosed `syncHostMention` traversal gap under `(3587)`; speculative refactors remain deferred until post-v0.55.9 metrics.
- `(4769)=ok` (Owner confirmed): Use a fast-path early exit, bounded/incremental anchor inspection, and batched read-before-write scheduling in `syncHostMention`, eliminating full-DOM re-traversal and interleaved forced synchronous layout reads on ordinary typing/caret moves while preserving exact mention-chip and selection semantics. Rejected: rewriting the entire composer editor architecture.
- `(4770)=ok` (Owner confirmed): Add dedicated unit/DOM regression and layout-thrash guard tests for `syncHostMention` covering large composer documents, rapid caret/input events, mention insert/edit/remove, and zero behavior regressions under unified wait criteria. Rejected: relying only on broad existing composer coverage.
- `(4771)=ok` (Owner confirmed): Place this ticket at `todo/261215-perf-composer-synchostmention-dom-traversal.md`, retain the pure-T0 compatibility and stop-and-re-grade rule, preserve post-v0.55.9 backlog ordering, matching frontend/testing/performance manuals, compatibility governance, and host-neutral verification.
- Compatibility verdict: pure T0. The intended change preserves the existing local selection/mention contract and makes no daemon/MCP/store/config schema change. If implementation requires any cross-version wire, store, or config-schema break, stop implementation and re-grade compatibility before proceeding.

## Constraints

- The `agents-plugin-tool/` path is a shipped surface; follow `ai-docs/manuals/shipped-surface-boundary.md` and keep downstream-facing text host-neutral.
- The `agents-plugin-tool/` implementation is bound to `ai-docs/manuals/performance.md`; decide by measurement, avoid repeated full-collection sweeps on hot interaction paths, and report before/after latency, layout-read, and traversal-cost evidence for representative large documents.
- Desktop/assets and any new or modified Go/support tests under `agents-plugin-tool/` follow `ai-docs/manuals/testing.md`; Go correctness waits use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline`, with `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- The dashboard asset paths are governed by `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md`; preserve classic-script boundaries, canonical UI tokens, live-source workflow, and generated-asset parity if generated assets are touched.
- The internal dashboard assets also fall under `ai-docs/manuals/release-compatibility.md`; preserve the pure-T0 verdict and stop-and-re-grade rule.
- Unified wait criteria are mandatory: no fixed `page.waitForTimeout` sleeps, no per-test timeout literals, and condition-based waits only in JS/TS/Playwright; Go tests use the shared `wstestutil.Wait*` primitives, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`.
- Follow fast-verification-first FE policy `(3807)=a`: run the frontend build and verify, generated-asset parity when applicable, the static frontend contract gate, focused composer tests, and a live visual check for mention placement/caret behavior.
- Before heavy verification, inspect local `exec.lock_profiles` through `ws/config.get` or `local-machine-context.local.md`. If none is configured, use local `ws/exec.locked` with `profile` omitted; do not encode a machine-specific profile name in this ticket.

## Phases

### Phase 1: Optimize host-mention synchronization

Optimize `syncHostMention` while preserving exact mention-chip, selection, popup-placement, and caret semantics. Add the dedicated unit/DOM regression and layout-thrash guard coverage specified by the confirmed test decision, including large documents, rapid selection/input events, and mention insert/edit/remove. Keep speculative editor architecture refactors out of scope.

Verification must include focused composer test files/filters, frontend build and `npm run --prefix agents-plugin-tool/frontend verify`, generated-asset parity when generated assets are touched, the `internal/frontendcontract` static gate, applicable focused Go tests, and a live visual check of mention placement and caret behavior. Report measured before/after traversal and layout evidence and separate pre-existing baseline failures from regressions.
