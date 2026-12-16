---
title: 화이트보드 실시간 갱신 시 텍스트 선택 풀림 수정 및 미사용 hold 플래그 정리
dropped: 2026-12-16
---

# Preserve Whiteboard Text Selection Across Live Morphs and Remove the Dead Hold Flag

## Background

A live whiteboard update can replace or move the DOM around an active text selection while the user is reading or preparing a selection mention. The board morph already retains topic sections and frame grafts, but the selection-hold contract is incomplete: `wbHoldSelection` is read by frame residency/capacity code without any writer in the repository, and the board-region apply path does not yet make an explicit selection-preservation guarantee.

This is a focused post-v0.55.9 real-impact frontend ticket. It pairs diagnosis of whiteboard selection/scroll blanking with the already-landed Target #3 whitescreen crash detection and recovery, and keeps speculative VRM worker migration, file splits, and single-large-row splitting out of scope until real metrics justify them.

## Verified Source Evidence

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:64-72` documents a deferred board swap and enters `prepareSwap`; `:164-204` batches live board/conversation updates and calls `morphBoard`; `:270-306` performs board post-morph selection-related reconciliation, scroll restore, and board settling.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:357-374` builds and applies region updates independently; `:376-387` describes the unchanged-topic morph contract and its board state; `:446-448` defines `morphBoard`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:476-534` matches incoming topic nodes to live nodes, retains unchanged sections, records changed nodes, and updates `boardSeen`; `:576-610` weaves the board, grafts frames, settles the DOM, and restores retained frames.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js` contains no `wbHoldSelection` reader or writer. Repo-wide search found no assignment to `wbHoldSelection`; the existing readers are `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:220-226`, `dashboard-frames.js:333-340`, and `dashboard-frame-cap.js:240-250`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js:539-575` queues/coalesces pending region applications, and `:924-970` maps WebSocket events such as `region`, `board-topics`, and `board-json-delta` into handlers. Its region path receives updates at `:1224-1237`, where hidden pages defer application and visible pages queue the update.
- `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs:52-69` already contracts the shipped swap batch, `morphBoard` ordering, scroll preservation, and duplicate-hash no-op behavior; `:71-80` exercises multiple live updates during wheel momentum.
- Related existing coverage includes `board-virtualize.test.cjs` selection-change cases, `frame-cap.test.cjs:110` (the current test fixture manually toggles `wbHoldSelection`), `selection-capture.browser.cjs:7-85` selection capture, and board JSON/viewport browser tests. No focused regression currently proves an active cross-frame text selection survives a live WebSocket board morph and flushes on release.

## Decisions

- `(4703)=a` (Owner confirmed): Register focused real-impact frontend tickets for whiteboard `morphBoard` selection loss, dead `wbHoldSelection` cleanup, and composer `syncHostMention` DOM traversal; defer speculative items (VRM worker migration, file splits, and single-large-row split) until post-v0.55.9 real metrics.
- `(4701)=a` (Owner confirmed): Pair real-world whiteboard selection/scroll blanking diagnosis with Target #3 whitescreen crash detection (already landed) and this whiteboard text-selection preservation fix.
- `(4766)=ok` (Owner confirmed): Use bounded live-update deferral/coalescing or selection-safe patching while the user holds an active non-collapsed selection inside the whiteboard, cleanly resolving the dead `wbHoldSelection` flag. Rejected: unguarded immediate DOM morphing and infinite update suppression.
- `(4767)=ok` (Owner confirmed): Add unit and Playwright/browser regression tests covering live WebSocket topic/panel updates during active text selection and flush-on-release under unified JS/TS/Playwright wait criteria. Rejected: fixed sleeps and per-test timeout literals.
- `(4768)=ok` (Owner confirmed): Place this ticket at `todo/261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag.md`, retain the pure-T0 compatibility and stop-and-re-grade rule, preserve post-v0.55.9 backlog ordering, matching frontend/testing/performance/compatibility manuals, and host-neutral verification.
- Compatibility verdict: pure T0. The intended change is frontend behavior and local state only, with no daemon/MCP/store/config schema change. If implementation requires any cross-version wire, store, or config-schema break, stop implementation and re-grade compatibility before proceeding.

## Constraints

- The `agents-plugin-tool/` path is a shipped surface; follow `ai-docs/manuals/shipped-surface-boundary.md` and keep downstream-facing text host-neutral.
- The `agents-plugin-tool/` implementation is bound to `ai-docs/manuals/performance.md`; preserve bounded residency and scheduling, avoid repeated full-collection work on live updates, and measure UI latency/jank where the change affects it.
- Desktop/assets and any new or modified Go/support tests under `agents-plugin-tool/` follow `ai-docs/manuals/testing.md`; Go correctness waits use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline`, with `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- The dashboard asset paths are governed by `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md`; preserve classic-script boundaries, canonical UI tokens, live-source workflow, and generated-asset parity if generated assets are touched.
- The internal dashboard assets also fall under `ai-docs/manuals/release-compatibility.md`; preserve the pure-T0 verdict and stop-and-re-grade rule.
- Unified wait criteria are mandatory: no fixed `page.waitForTimeout` sleeps, no per-test timeout literals, and condition-based waits only in JS/TS/Playwright; Go tests use the shared `wstestutil.Wait*` primitives, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`.
- Follow fast-verification-first FE policy `(3807)=a`: run the frontend build and verify, generated-asset parity when applicable, the static frontend contract gate, focused whiteboard tests, and a live visual check for the selection/scroll behavior.
- Before heavy verification, inspect local `exec.lock_profiles` through `ws/config.get` or `local-machine-context.local.md`. If none is configured, use local `ws/exec.locked` with `profile` omitted; do not encode a machine-specific profile name in this ticket.

## Phases

### Phase 1: Selection-safe board updates and hold-flag cleanup [dropped]

Identify the root cause in the `morphBoard`/WebSocket region-update path and implement the bounded selection-preservation behavior. Resolve the dead `wbHoldSelection` contract according to the confirmed decision, preserving board scroll/anchor behavior and ensuring every deferred or coalesced update has a guaranteed release path. Keep VRM worker migration, file splitting, and large-row splitting out of scope.

Add isolated unit and Playwright/browser regressions for active text selection during live topic/panel updates, selection collapse/release, flush-on-release, scroll preservation, and unchanged behavior when no selection is active. Use only condition-based waits and keep tests independently runnable.

Verification must include the focused whiteboard test files/filters, frontend build and `npm run --prefix agents-plugin-tool/frontend verify`, generated-asset parity when generated assets are touched, the `internal/frontendcontract` static gate, applicable focused Go tests, and a live visual selection/scroll check. Record pre-existing baseline failures separately from regressions.


## Resolution (2026-12-16)

Superseded and absorbed by 261216-feat-whiteboard-realtime-inplace-update-and-motion per Owner decision (5250)=a (all settled decisions (4701)/(4703)/(4766)/(4767)/(4768) and regression obligations preserved there).
