---
title: "세션 전환 시 동기 fresh-read·hydration 직렬화 및 4초 폴백·503 해소"
related:
  261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks: prior work on 4s shell swap timeout and duplicate fragment fetches
  261212-bug-session-switch-responsiveness-and-deferred-hydration: prior work on deferred hydration and fragment reuse
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: coordination (shares freshSnapshots and fragment_switch_read.go)
  261216-bug-scenery-main-thread-webgl-init-and-tier-stall: sibling ticket split from companion-tick-and-503 investigation
---

# Resolve Session-Switch Synchronous Fresh-Read/Hydration Serialization and 4s Fallback / HTTP 503

## Background

Even after `261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks` and `261212-bug-session-switch-responsiveness-and-deferred-hydration`, switching sessions in the dashboard can still hit the 4-second warm-swap timeout (`shLoadIn()` hard fallback) or receive HTTP 503 on fragment/tree endpoints when switch reads trigger synchronous pending hydration across live stores behind serialized render locks.

Verified code anchors on `develop` (`dc561d43`):

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js:247-294`: `SH_SWAP_MS = 4000`; timeout invokes `shLoadIn()` after warm swap fails.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js:62-79, 128-135, 142-165`: draft preparation is gated with a `1500ms` save timer; non-2xx fragment responses throw into `fail()`, triggering full `location.replace()` navigation.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-scope.js:84-145` (called by `dashboard-bg-exec-monitor.js:484-486`): defers auxiliary reads through `sessionAfterPaint()` / idle scheduling.
- `agents-plugin-tool/internal/wsdashboard/stream_render.go:24-80`: `sharedPage.mu` serializes page publication; `p.flight` and `waitRenderFlight()` serialize concurrent refreshes behind one render flight.
- `agents-plugin-tool/internal/wsdashboard/fragment_switch_read.go:17-43, 129-168`: switch reads force `freshSnapshots = true` via `readSessionWithContext(..., true, true)` and reject snapshot reuse whenever opaque/lazy state is present.
- `agents-plugin-tool/internal/wsdashboard/page_reader.go:195-228, 318-329`: page reads synchronously call `index.hydratePending()` and propagate hydration/read errors.
- `agents-plugin-tool/internal/wsdashboard/index_hydration.go:244-266` (`AllLiveStores` in `agent_sessions.go:720-724`): pending hydration executes `readLaneLocked(..., AllLiveStores, ...)` and fails if hydration remains unresolved.
- `agents-plugin-tool/internal/wsdashboard/fragment_route.go:131-163, 199-211, 273-277`: both the session fragment route and the independent tree fragment route map render/hydration errors directly to HTTP 503.

## Decisions

- Split session-switch fresh-read/hydration 503 latency (this ticket) and companion scenery WebGL main-thread stalls (`261216-bug-scenery-main-thread-webgl-init-and-tier-stall`) into two independent `todo/` tickets (`(5301)=a`, `(5375)=a`).
- Scope this ticket explicitly as a post-`261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks` follow-up targeting the remaining serialized fresh-read/hydration-to-503 chain rather than duplicating prior swap-timeout work.

## Constraints

- Implementation conventions and manuals required before editing:
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Coordinate with `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` (`ready/`), which shares `freshSnapshots` and `fragment_switch_read.go`; re-verify anchors and landing order before `ready/` promotion.
- Follow `ai-docs/manuals/performance.md`: hot interactive session-switch reads must stay free of redundant whole-store/cold I/O and avoid returning transient HTTP 503 when cached/warm session state is already servable.
- Specific architectural choices (for example, how switch reads reuse cached snapshots with opaque/lazy state while refreshing incrementally, how `index.hydratePending()` avoids blocking or failing unrelated session fragment/tree requests with 503, and whether client swap timeout/retry handling needs any adjustment) remain open to settle before `ready/` promotion.

## Phases

### Phase 1: Decouple Session-Switch Fragment/Tree Reads from Serialized Pending Hydration and Transient 503s

Reproduce and profile the remaining session-switch latency and HTTP 503 failure path under concurrent refreshes and pending hydration, then eliminate synchronous full-store hydration blocking and spurious HTTP 503 fallbacks on warm session switches while preserving correctness and freshness guarantees.

Verification expectations:

- Add deterministic Go tests covering session-switch fragment and tree reads under concurrent render flights and pending/slow hydration, verifying non-blocking warm reads, zero spurious HTTP 503 responses, and bounded I/O per `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md`.
- Add client swap tests (if client swap behavior changes) verifying warm swap succeeds without falling back to `shLoadIn()` / `location.replace()`.
- Measure before/after switch latency and file-operation counts on the affected routes.
