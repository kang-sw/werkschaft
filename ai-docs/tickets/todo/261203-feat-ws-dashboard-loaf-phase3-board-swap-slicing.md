---
title: "대시보드 LoAF Phase 3: 동기 board 리전 스왑 시간 분할과 비-리전 WS 강제 플러시 차단"
related:
  261202-feat-ws-dashboard-loaf-swap-stream-perf: preceding Phase 1+2 ticket (done); exposed the remaining pure-JS board apply bottleneck
---

# Dashboard LoAF Phase 3: time-slice synchronous board region swaps and block unnecessary non-region WS flushes

## Background

Following the landing of `261202-feat-ws-dashboard-loaf-swap-stream-perf` Phase 1 and Phase 2 (with board resize cascades superseded by `BoardViewport Option B`, `582fba9e1`, and stream-history progressive fill merged in `f7ebceb88`), a Decision 7 live capture (`wsdashboard.jank.v1`, 2026-12-03 07:41:13–07:42:43 KST, 90.1s retained span, bundle `4da43569721ed5941eafadfa`) confirmed forced layout on major LoAFs dropped to **3.3%** of script time (`86.3 ms / 2,636.7 ms`, max `23.8 ms`), with zero P0 session swap, P3 resize/layout-flush, or P4 compositor (`blockingMs: 0`) signatures.

However, the capture exposed a remaining pure-JS bottleneck in synchronous `board` region swaps:

- **Primary hotspot (5 overlapping LoAF/span pairs, 10 records):** `497.6–548.0 ms` duration (`blockingMs 456.8–514.8 ms`, script `501.4–554.5 ms`), with forced layout accounting for only `86.3 / 2,636.7 ms` (3.3%, max `23.8 ms`).
  - **4 pairs (`8vp9jr-13, -14, -16, -17`)** trace from `sessionRaf` (`dashboard-session-scope.js:41`) -> `flushRegionApplies` (`dashboard-stream.js:502, 511`) -> `applyRegions` (`dashboard-board.js:165, 170, 213, 288`).
  - **1 pair (`8vp9jr-15` / `6rmrd8-14`)** traces to a 39-byte `execjobs` WS message hitting `ws.onmessage` (`dashboard-stream.js:288, 302`), which unconditionally calls `flushRegionApplies()` before dispatching non-region events, synchronously inheriting a `522.6 ms` board swap inside the `execjobs` handler.
- **Secondary candidates:**
  - 5 `Response.json.then` minor frames (`968.4 ms` total, max `381.0 ms` / `208.9 ms` forced layout).
  - 1 `BUTTON#tmviewc.onclick` minor frame (`120.0 ms` / `9.9 ms` forced layout, `dashboard-ticketmap.js:455, 459`, low priority).

## Decisions

- **Post-v0.55-canary scheduling (owner `(63)=a`, 2026-12-03):** Capture as a post-v0.55-canary follow-up ticket rather than modifying core board morphing before the 08:30 KST handoff and canary.
- **Compatibility tier `T0`:** Client-side dashboard JS and jank observability only (`ai-docs/manuals/release-compatibility.md`); no server, MCP, route, payload, or store protocol changes.

## Constraints

- Preserve `BoardViewport` single-scroll-writer invariants (`261202-refactor-ws-dashboard-board-viewport-controller` / `582fba9e1`): `MEASURE -> COMPUTE -> APPLY -> PUBLISH` geometry ordering and no unauthorized outer scroll writes.
- Preserve per-region arrival ordering, `mode` flush, session-reset drop, hide/show hand-off, and pre-`connect()` flush semantics established in `261202-feat-ws-dashboard-loaf-swap-stream-perf`.
- Follow `ai-docs/manuals/performance.md` (`## Frontend Minimal Updates`), `ai-docs/manuals/testing.md` (event-driven synchronization, deterministic counting tests), and `ai-docs/manuals/dashboard-style.md` (no unintended visual changes).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Phases

### Phase 1: Board-apply sub-span profiling and selective non-region WS flushing

Add lightweight sub-span instrumentation inside `applyRegions` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js`) covering its distinct stages — morph, history init/restore, disclosure restore, frame mount, answer restore, and decoration — so `wsdashboard.jank.v1` captures pinpoint which sub-step consumes the ~500ms pure-JS cost.

Narrow `ws.onmessage` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js` (`flushRegionApplies()` before non-region dispatch) so non-region WS messages that do not read board DOM (such as `execjobs`) do not synchronously flush pending board swaps, while keeping synchronous flushes for `mode` and any event that reads region DOM.

Verification:

- Deterministic Node regression tests confirming non-region events that do not read board DOM (including `execjobs`) leave pending board swaps coalesced until the scheduled `sessionRaf` / DOM-reading event, while `mode` and DOM-reading events still flush first.
- Node regression tests confirming `applyRegions` sub-span breadcrumbs emit stage attribution without adding forced layouts or mutating existing swap semantics.

### Phase 2: Time-slice or reduce dominant board-apply JS cost and audit Response.json.then layout

Using the Phase 1 sub-span profile, bound, time-slice, or optimize the measured pure-JS bottleneck inside `applyRegions` while preserving region update ordering, `BoardViewport` invariants, and session cancellation on reset.

Profile and fix the remaining `Response.json.then` (`208.9 ms` forced layout, 5 minor frames / `968.4 ms` total) hotspot so async JSON response handlers do not interleave DOM writes and synchronous geometry reads.

Verification:

- Deterministic Node counting tests proving the identified `applyRegions` hotspot is bounded/sliced and `Response.json.then` paths perform no read-after-write forced layouts.
- Playwright browser regression suite and a controlled 15-minute `wsdashboard.jank.v1` live capture confirming elimination of the ~500ms `board` swap LoAF pairs.
