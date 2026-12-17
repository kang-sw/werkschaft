---
title: "세션 전환 시 동기 fresh-read·hydration 직렬화 및 4초 폴백·503 해소"
related:
  261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks: prior work on 4s shell swap timeout and duplicate fragment fetches
  261212-bug-session-switch-responsiveness-and-deferred-hydration: prior work on deferred hydration and fragment reuse
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: coordination (shares freshSnapshots and fragment_switch_read.go)
  261216-bug-scenery-main-thread-webgl-init-and-tier-stall: sibling ticket split from companion-tick-and-503 investigation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e1b6abbc6bf7ec6a
sage-review-completeness-reviewed: e1b6abbc6bf7ec6a
---

# Resolve Session-Switch Synchronous Fresh-Read/Hydration Serialization and 4s Fallback / HTTP 503

## Background

Even after `261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks` and `261212-bug-session-switch-responsiveness-and-deferred-hydration`, switching sessions in the dashboard can still hit the 4-second warm-swap timeout (`shLoadIn()` hard fallback) or receive HTTP 503 on fragment/tree endpoints when switch reads trigger synchronous pending hydration across a session’s live-store kinds and wait behind serialized render flights. The code paths below establish this possibility; a current latency/503 reproduction remains to be captured.

Verified code anchors on local `develop` (`2e93d1fa90`, 2026-12-17; source tree matches this checkout):

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js#L247-L295`: `SH_SWAP_MS = 4000`; timeout invokes `shLoadIn()` after warm swap fails.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js#L58-L79`: draft preparation uses `SWAP_GATE_MS = 2500`; the separate in-frame save timer is `1500ms` at lines 142-165. Non-2xx fragment responses throw into `fail()` (lines 128-135, 192), which drains leave preparation before `location.replace()`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-scope.js:84-145` (called by `dashboard-bg-exec-monitor.js#L484-L487`): defers auxiliary reads through `sessionAuxiliaryReady()` and `sessionAfterPaint()` / idle scheduling.
- `agents-plugin-tool/internal/wsdashboard/stream_render.go:24-80`: `sharedPage.mu` serializes page publication; `p.flight` and `waitRenderFlight()` serialize concurrent refreshes behind one render flight; the mutex is released before flight waiting and refresh work (lines 68-80).
- `agents-plugin-tool/internal/wsdashboard/fragment_switch_read.go:17-43, 129-168`: switch reads force `freshSnapshots = true` via `readSessionWithContext(..., true, true)` and reject snapshot reuse whenever opaque/lazy state is present.
- `agents-plugin-tool/internal/wsdashboard/page_reader.go:195-228, 318-329`: page reads synchronously call `index.hydratePending()` and propagate hydration/read errors.
- `agents-plugin-tool/internal/wsdashboard/index_hydration.go:244-266` (`AllLiveStores` in `agent_sessions.go:720-724`): pending hydration holds the requested session’s row lane, executes `readLaneLocked(id, true, AllLiveStores, sweep)`, and fails if hydration remains unresolved. `AllLiveStores = LiveRing | LiveInbox | LiveObserved` covers store kinds for that session, not all sessions.
- `agents-plugin-tool/internal/wsdashboard/fragment_route.go#L131-L163, #L199-L211, #L273-L280`: session switch render errors map to HTTP 503; the independent tree route returns 503 only when `pr.err != nil && (!pr.ok || pr.regions == nil)`, after cancellation and asset-error handling.

## Decisions

- Split session-switch fresh-read/hydration 503 latency (this ticket) and companion scenery WebGL main-thread stalls (`261216-bug-scenery-main-thread-webgl-init-and-tier-stall`) into two independent `todo/` tickets (`(5301)=a`, `(5375)=a`).
- Scope this ticket explicitly as a post-`261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks` follow-up targeting the remaining serialized fresh-read/hydration-to-503 chain rather than duplicating prior swap-timeout work.

- **Freshness (announced).** Preserve the full fresh target read and reuse only eligible immutable rendered regions after complete input equality per 261212-bug-session-switch-responsiveness-and-deferred-hydration (3691, 3698). Keep `switchReadsEqual` conservative for opaque board projections, lazy references and resolvers. Render those from fresh inputs. A silent write can leave metadata unchanged. Never serve an older full fragment solely on a stamp match or hydration failure.
- **Demand isolation (technical).** Use an index-owned, bounded, per-reply-ID pending read shared by demand waiters, coordinated with the existing row lane and background hydrator. Move pending work outside the fragment's render reservation. An eligible warm read skips pending work entirely. A lightweight pending registration alone cannot satisfy a detail read. Wait cancellably for required target evidence, revalidate membership, visibility and registration generation, and retain genuine failure handling. Rejected: one goroutine per request, bypassing row ordering, or serving incomplete rows. They multiply I/O or risk cross-generation responses.
- **Client behavior (announced).** Keep the four-second deadline, cancellation, draft safeguards and single fallback from 261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks (4691, 4716). Additional retries or timeout changes would hide the server delay and risk duplicate work.
- **Landing order (technical).** Either order with 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree is valid. This work owns fragment demand and preserves target read-through. The rail ticket owns non-target invalidation and roster behavior (3854). Recheck both contracts on the later landing. Rejected: a hard prerequisite, since neither requires the other's implementation.
- **T0 transparent (announced).** Both versions serve the same v1 fragment and tree envelopes, status mappings and hashes (`fragment_route.go:16-95,131-163`) to unchanged clients (`assets/dashboard-session-swap.js:128-135,192`). Coordination is transient. Both readers retain the existing pending-row representation (`index_persistence.go:91,138`). Neither direction needs data recovery.

- **Tree admission (technical).** Use a private fragment-only gate on a cache miss between the eligible-publication checks and flight reservation in `getSince` (`stream_render.go:56-80`). Rejected: unconditional demand before cache lookup, which would stall an eligible tree hit.
- **Demand capacity (technical).** Bound demand producers separately at `maxConcurrentReads` and count them in the index shutdown barrier. Rejected: acquiring `readSem` for admission, since the lane read already acquires it (`index.go:910-914`) and nested acquisition can deadlock.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/performance.md`: hot interactive session-switch reads must stay free of redundant whole-store/cold I/O and avoid returning transient HTTP 503 when cached/warm session state is already servable.

## Prior Decisions

- d48ff2d3a2 (2026-12-16, commit): "Waiters can leave the flight immediately. An elected stream refresh stays independent for other viewers." — bearing: constrains
- 261216-bug-scenery-main-thread-webgl-init-and-tier-stall (2026-12-16, Decisions): "Split companion scenery WebGL main-thread stalls (this ticket) and session-switch fresh-read/hydration 503 latency" — bearing: supports
- 261212-bug-session-switch-responsiveness-and-deferred-hydration (3698, Decisions): "The switch-read does the full fresh read" — bearing: constrains
- 59d8484814 (2026-12-09, commit): "Explicit board peeks hydrate only the requested pending row and recheck visibility, preserving hot-row read reuse and avoiding false boardless responses (S105-I1)." — bearing: constrains
- a753311a35 (2026-12-09, commit): "Pending hydration uses a distinct memory flag plus retry." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | fragment_switch_read.go, page_reader.go, index_hydration.go, fragment_route.go, stream_render.go and index.go under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | internal | wsdashboard read scheduling only, existing clients unchanged |
| scope.new_public_symbol | no | Private index and page-reader helpers |
| scope.new_type_contract | no | Existing lane, publication and HTTP contracts remain intact |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/fragment_switch_read_test.go, fragment_route_test.go, stream_render_test.go, index_hydration_pacing_test.go, session_swap_cancel_fallback_test.go |
| complexity.reuse_points | confirmed | Existing pageCache render flights, switchReadsEqual, Index row hydration lanes and sessionAuxiliaryReady |
| complexity.side_effect_risk | high | Changes hydration and render publication coordination shared with stream refreshes |
| risk.correctness | high | Cached warm reads must preserve freshness and lazy board visibility under concurrent hydration |
| risk.fit | high | Shared page flights and index lane lifecycle have different ownership and cancellation boundaries |
| risk.test | high | Requires deterministic concurrent-flight and slow-hydration proofs plus latency and file-operation measurements |
| risk.security_or_contract | moderate | Fragment/tree error and freshness behavior is observable by existing clients under the existing v1 contract |

## Phases

### Phase 1: Decouple Session-Switch Fragment/Tree Reads from Serialized Pending Hydration and Transient 503s

1. Profile full switches and `?regions=tree` separately. Trace request cancellation, flight wait, row-lane wait, actual store reads, render and publication. Distinguish a real read error from a cancelled viewer. Establish which delay occurs before changing the shared path. Neither cross-session blocking nor multi-second latency follows from the per-row mutex alone.
2. Replace duplicate inline `hydratePending` demand in the fragment path (`page_reader.go:209,327`) with a single pending-row check and shared completion before acquiring a switch flight or starting a tree miss. Preserve an eligible tree hit without extra store I/O. On a tree miss, release the page lock before waiting, then repeat eligibility and registration identity checks before reserving the flight. Keep SSE and other page-reader defaults unchanged. Apply the separate admission bound before launching producers, register them in `inflight` and join on `Index.Close`. Recheck pending state under the lane, join an existing hydration when possible, and signal completion on every exit independently of `OnHydrated` (only one of several outcomes at `index.go:894-907`). One cancelled request must leave promptly without cancelling shared work. Keep the existing background pacing, priority, retry and completion hooks. Never hold the publication mutex or index map lock over store work.
3. Recheck identity on returning to the page read. A replaced or newly pending row cannot inherit the preceding row's data. Retain archive isolation, explicit fresh reads, stream flight ordering and trailing broker wakes. Do not bypass same-page serialization for a competing full refresh. Keep the tree route's existing last-good rule and the switch route's no-publication-on-error rule. Preserve 404 for absence, 409 for kind mismatch, existing asset errors and 503 for genuine failed reads without usable evidence. Leave non-fragment detail and write admission unchanged.

Verification expectations:

- Add deterministic Go tests covering session-switch fragment and tree reads under concurrent render flights and pending/slow hydration, verifying non-blocking warm reads, zero spurious HTTP 503 responses, and bounded I/O per `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md`.
- Gate a slow pending row A with channels. Prove warm B returns both correct 200 responses before A is released, with zero A hydration triggered by B. Concurrent A callers share a single required successful hydration and see the correct board. Assert a tree hit bypasses admission, a publication arriving during a wait is rechecked, and demand saturation cannot exhaust the disk semaphore through double acquisition. Verify cancellation before release, failure/retry, row replacement, shutdown, tree last-good and cold/archive isolation. Use unified wait helpers and causal barriers.
- Run focused `-race` tests in `./internal/wsdashboard`, including `TestSwitchRead`, `TestRenderFlight`, `TestSessionFragment`, cancellation, hydration and client fallback regressions. Assert no stale reuse after silent snapshot changes, no lost wake, no accidental fallback on warm success, and one fallback on real timeout.
- Record before/after latency and per-route file operations on identical fixtures. Require zero redundant target hydrations for warm requests, no scan of unrelated cold stores, and no extra hydration as waiter count grows. Report timings separately from deterministic pass criteria.
