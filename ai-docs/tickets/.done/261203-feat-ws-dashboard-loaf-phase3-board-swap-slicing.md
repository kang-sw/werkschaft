---
title: "대시보드 LoAF Phase 3: 동기 board 리전 스왑 시간 분할과 비-리전 WS 강제 플러시 차단"
related:
  261202-feat-ws-dashboard-loaf-swap-stream-perf: preceding Phase 1+2 ticket (done); exposed the remaining pure-JS board apply bottleneck
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 97c9a20dfe5dc6ea
sage-review-completeness-reviewed: 97c9a20dfe5dc6ea
completed: 2026-12-04
---

# Dashboard LoAF Phase 3: time-slice synchronous board region swaps and block unnecessary non-region WS flushes

## Background

Following the landing of `261202-feat-ws-dashboard-loaf-swap-stream-perf` Phase 1 and Phase 2 (with board resize cascades superseded by `BoardViewport Option B`, `582fba9e1`, and stream-history progressive fill merged in `f7ebceb88`), a Decision 7 live capture (`wsdashboard.jank.v1`, 2026-12-03 07:41:13–07:42:43 KST, 90.1s retained span, bundle `4da43569721ed5941eafadfa`; historical summary corroborated by the predecessor ticket's Resolution, with Phase 1 taking a fresh post-`cbcdcf6af` sub-span profile) confirmed forced layout on major LoAFs dropped to **3.3%** of script time (`86.3 ms / 2,636.7 ms`, max `23.8 ms`), with zero P0 session swap, P3 resize/layout-flush, or P4 compositor (`blockingMs: 0`) signatures.

Subsequently, commit `cbcdcf6af` on `develop` eliminated the separate 4.86–6.2s `watchDeferred` O(D^3) freeze on large lazy-history sessions (and retained unchanged lazy templates across `morphBoard` swaps, lowered `STUB_BATCH` from 512 to 64, and narrowed synchronous `ws.onmessage` `flushRegionApplies()` to DOM-reading events `conv-reveal`, `account-changed`, `openai-consent`, and `wb-items`, leaving `execjobs` coalesced). This Phase 3 ticket focuses on the remaining ~500ms pure-JS `applyRegions` bottleneck and secondary `Response.json.then` forced-layout hotspot while preserving both `cbcdcf6af` and `582fba9e1` (`BoardViewport`) invariants.

However, the capture exposed a remaining pure-JS bottleneck in synchronous `board` region swaps:

- **Primary hotspot (5 overlapping LoAF/span pairs, 10 records):** `497.6–548.0 ms` duration (`blockingMs 456.8–514.8 ms`, script `501.4–554.5 ms`), with forced layout accounting for only `86.3 / 2,636.7 ms` (3.3%, max `23.8 ms`).
  - **4 pairs (`8vp9jr-13, -14, -16, -17`)** trace from `sessionRaf` (`dashboard-session-scope.js:41`) -> `flushRegionApplies` (`dashboard-stream.js:502, 511`) -> `applyRegions` (`dashboard-board.js:165, 170, 213, 288`).
  - **1 pair (`8vp9jr-15` / `6rmrd8-14`)** traces to a 39-byte `execjobs` WS message hitting `ws.onmessage` (`dashboard-stream.js:288, 302`), which unconditionally calls `flushRegionApplies()` before dispatching non-region events, synchronously inheriting a `522.6 ms` board swap inside the `execjobs` handler.
- **Secondary candidates:**
  - 5 `Response.json.then` minor frames (`968.4 ms` total, max `381.0 ms` / `208.9 ms` forced layout).
  - 1 `BUTTON#tmviewc.onclick` minor frame (`120.0 ms` / `9.9 ms` forced layout, `dashboard-ticketmap.js:455, 459`, low priority).

## Decisions

- **Post-v0.55-canary scheduling (owner `(63)=a`, 2026-12-03):** Capture as a post-v0.55-canary follow-up ticket rather than modifying core board morphing before the 08:30 KST handoff and canary.
- **Post-`cbcdcf6af` scope boundary (owner `(2056)=a`, 2026-12-03):** `cbcdcf6af` already fixed the 5–6s `watchDeferred` O(D^3) freeze and landed selective non-region `ws.onmessage` flush narrowing on `develop`. Phase 3 therefore focuses on profiling and time-slicing/optimizing the remaining ~500ms pure-JS `applyRegions` bottleneck (plus `Response.json.then` forced layouts) while preserving `cbcdcf6af`'s non-region WS flush narrowing and `582fba9e1` `BoardViewport` invariants.
- **Compatibility tier `T0`:** Client-side dashboard JS and jank observability only (`ai-docs/manuals/release-compatibility.md`); no server, MCP, route, payload, or store protocol changes.

## Constraints

- Preserve `BoardViewport` single-scroll-writer invariants (`261202-refactor-ws-dashboard-board-viewport-controller` / `582fba9e1`): `MEASURE -> COMPUTE -> APPLY -> PUBLISH` geometry ordering and no unauthorized outer scroll writes.
- Preserve per-region arrival ordering, `mode` flush, session-reset drop, hide/show hand-off, and pre-`connect()` flush semantics established in `261202-feat-ws-dashboard-loaf-swap-stream-perf`.
- **Paint invariant for time-sliced applies:** Any time-slicing chosen in Phase 2 must guarantee no intermediate browser paint of a half-morphed/partially applied board region (or use visually equivalent staging) before yielding, and must cancel cleanly on session reset.
- **Rebase coordination:** `prepareSwap` currently touches `boardOverviewHeld` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js#L65`), which ready ticket `261203-refactor-ws-dashboard-board-overview-translucent-overlay` retires; whichever lands second rebases cleanly without reintroducing `boardOverviewHeld`.
- Follow `ai-docs/manuals/performance.md` (`## Frontend Minimal Updates`), `ai-docs/manuals/testing.md` (event-driven synchronization, deterministic counting tests), and `ai-docs/manuals/dashboard-style.md` (no unintended visual changes).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- cbcdcf6af (2026-12-03, commit): "narrows synchronous ws.onmessage flushRegionApplies() to DOM-reading events in dashboard-stream.js" — bearing: constrains
- 38c39af19 (2026-12-03, commit): "Template-only history init resolves only itself; non-template sibling re-arm remains necessary after incremental section insertion. Pass-local host caching avoids stale host identities across morphs." — bearing: constrains
- 261202-feat-ws-dashboard-loaf-swap-stream-perf (2026-12-02, commit): "Keep client compatibility T0: canonical event baselines and per-event attention/companion observation remain synchronous; only DOM applies coalesce. No server or payload edits." — bearing: constrains
- ca48ea5c6 (2026-12-01, commit): "Reuse source and clone identities, carry live clones across swaps, restore source order with a cursor, and probe only the final two visible rows." — bearing: constrains
- afc11b7de (2026-11-27, commit): "added wbUpdateBeginBatch/wbUpdateEndBatch on syncWbUpdateItems._batch and wrapped swap() board/convlive updates in try/finally" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js, agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js and Node/browser regression tests |
| scope.surface | cross-module | board apply, stream queue, session scope and BoardViewport/history integration share the dashboard classic-script scope |
| scope.new_public_symbol | no | no new public symbol specified; existing applyRegions and WsJank instrumentation |
| scope.new_type_contract | no | client-only scheduling and instrumentation; Decisions exclude route/payload/store protocol changes |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js, agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2.test.js, agents-plugin-tool/internal/wsdashboard/testdata/swap-layouts.browser.cjs |
| complexity.reuse_points | confirmed | prepareSwap/applyRegions read in dashboard-board.js#L55-L309; pending queue/sessionRaf/reset in dashboard-stream.js#L487-L527 |
| complexity.side_effect_risk | high | yielding during board restoration can expose partial DOM and outlive a session reset |
| risk.correctness | high | preserve ordering, history/form restoration and BoardViewport scroll transactions across slices |
| risk.fit | moderate | cbcdcf6af already optimized deferred scans and selective flushing; the remaining hotspot needs a fresh sub-span profile |
| risk.test | high | deterministic Node counts cannot establish live LoAF elimination or browser layout behavior alone |
| risk.security_or_contract | moderate | T0 scope preserves event baselines, mode flush and session cancellation contracts |

## Phases

### Phase 1: Board-apply sub-span profiling and pinning `cbcdcf6af` selective non-region WS flushing

Add lightweight sub-span instrumentation inside `applyRegions` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js`) covering its distinct stages — morph, history init/restore, disclosure restore, frame mount, answer restore, and decoration — so `wsdashboard.jank.v1` captures pinpoint which sub-step consumes the ~500ms pure-JS cost (and capture/locate the call site(s) behind the secondary `Response.json.then` forced-layout frames for Phase 2).

Selective `ws.onmessage` flushing in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js` has already landed in `cbcdcf6af`: only `conv-reveal`, `account-changed`, `openai-consent`, and `wb-items` flush before non-region dispatch; `execjobs` leaves pending board swaps queued, and `mode` still flushes in `onRegion` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js#L300-L305, agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js#L738-L743; existing regression: agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2.test.js#L1599-L1618). Do not re-implement this narrowing; preserve and pin it while adding profiling.

Verification:

- Confirm the existing `cbcdcf6af` Node regression (`frontend-loaf-phase2.test.js#L1599-L1618`) continues to pass without regression (non-region events that do not read board DOM, including `execjobs`, leave pending board swaps coalesced while `mode` and DOM-reading events still flush first).
- Node regression tests confirming `applyRegions` sub-span breadcrumbs emit stage attribution without adding forced layouts or mutating existing swap semantics.

### Result (87e87c11f) - 2026-12-04

- Landed `WsJank.stage(kind, meta, startPerf, durMs)` and `WsJank.now()` in `dashboard-jank.js`: one accumulated, sanitized breadcrumb per call, never a span stall (the enclosing `board` swap span keeps stall ownership). The board apply in `prepareSwap`/`applyRegions` (`dashboard-board.js`) emits one `kind:"board", op:"apply", region:"board"` crumb per stage — `capture`, `morph`, `history`, `disclosure`, `frames`, `answers`, `decoration`, `post`, `settle` — with per-node stages accumulated across inserted nodes (`count`). No call reordered, no geometry read added, no timing calls when `WsJank` is absent.
- `cbcdcf6af` pinned: the exact selective-flush set (`conv-reveal|account-changed|openai-consent|wb-items`) is asserted, `execjobs` stays coalesced, `mode` still flushes in `onRegion`. `frontend-loaf-phase1.test.js` is now registered in `frontend_node_suites_test.go`.
- Measurement harness (274583842, afb808af7): `TestBoardSwapStageProfileBrowser` + `testdata/board-swap-profile.browser.cjs` — 80 topics × (24 markdown/table/code blocks + 96 history entries), 11,030,741 B initial HTML, 8 changed topics × 8 HTTP-acknowledged swaps, real host iframe + `shown` message + WebSocket (a direct `?frame=1` load redirects to the shell, `dashboard.js:70-71`).
- Pre-fix profile on w5090 (median/max ms): capture 28.7/50.0, morph 9.7/24.2, history 24.3/46.9, settle 21.1/25.0, post 5.5/6.4, others ≤1.1 median; swap 63.3/98.5; LoAF 168.4/294.4, forced 60.5/240.5. The historical ~500 ms pure-JS swap was **not reproduced**; the large LoAFs were deferred `IntersectionObserverCallback` history fills (`stream-view.js:35` → fill/progressBatch → `readyHeight`/keeper `offsetOf`), not `Response.json.then`.
- `Response.json.then` call-site audit (dashboard assets): rail admission toast (`dashboard-rail.js`), workspace admission toast, companion unread animation restart (intentional), Exec HUD single flush (intentional), daemon-confirm placement, lead-menu placement; plus the live lazy history chain `wbHistoryFetch` (`dashboard-board.js`) → `stream.js`/`stream-navigation.js` hydrate continuations.
- Verification (w5090): phase1 21/21, phase2 26/26, jank recorder 23/23 (×2), `go vet` and `GOOS=windows go vet` for `./internal/wsdashboard` pass.
- Decision: the new `WsJank.stage`/`now` helpers make the Route Facts' "no new public symbol" stale; they are internal dashboard recorder API (T0). `boardOverviewHeld` stays retired.

### Phase 2: Time-slice or reduce dominant board-apply JS cost and audit Response.json.then layout

Using the Phase 1 sub-span profile, bound, time-slice, or optimize the measured pure-JS bottleneck inside `applyRegions` while preserving region update ordering, `BoardViewport` invariants, the no-partial-paint invariant, and session cancellation on reset.

Using the call site(s) located in Phase 1, profile and fix the remaining `Response.json.then` (`208.9 ms` forced layout, 5 minor frames / `968.4 ms` total in the pre-`cbcdcf6af` capture) hotspot so async JSON response handlers do not interleave DOM writes and synchronous geometry reads.

Verification:

- Deterministic Node counting tests proving the identified `applyRegions` hotspot is bounded/sliced and `Response.json.then` paths perform no read-after-write forced layouts.
- Playwright browser regression suite and a controlled 15-minute `wsdashboard.jank.v1` live capture confirming elimination of the ~500ms `board` swap LoAF pairs.

### Result (85e7a92f1) - 2026-12-04

- **Decision — reduce, not time-slice:** `applyRegions` stays synchronous. The measured swap (63/99 ms median/max) is far below the 400 ms stall threshold, and slicing would add partial-paint and reset-cancellation risk for no measured gain.
- **History geometry handoff (wswhiteboard `stream.js`, `stream-navigation.js`):** history init queues fills for a later frame (never the swap's own frame); IntersectionObserver reveals join the shared `resume()` rAF round (one admission read phase across all revealed histories); lazy reveal, target navigation, owner load and rehydrate `restore`/`keep` continuations of the `wbHistoryFetch` → `r.json()` chain only write and hand geometry to epoch-cancelled rAF work (owner loads: next rAF, not idle). Paused/hidden work resumes on visibility; session reset settles queued navigation promises.
- **Swap-span reductions:** history `restore` builds history/template indexes once per changed subtree (including histories materialized during the pass); capture reuses its row enumeration.
- **Dashboard JSON handlers:** rail and workspace admission toasts now read anchor geometry before toast writes; the companion `offsetWidth` animation restart and the Exec HUD's designed single flush are intentionally unchanged; daemon-confirm and lead-menu placement remain unmeasured candidates.
- **Tests:** VM counting tests prove hydration promise tasks perform zero geometry reads, the scheduled frame performs the reads, cancellation performs none, shared IO fill has one admission read phase, swap init admits no history in its own frame, and restore scans are bounded (two history scans + one deferred-template scan over 80 unmatched snapshots). Existing whole-row `WINDOW_PX`, chronological order, anchor, frame readiness and `BoardViewport` tests pass. Review fix b72af56e9 keeps the browser profile's LoAF attribution diagnostic (logged, not asserted) so the browser test is not timing-dependent.
- **After profile on w5090 (median/max ms):** swap 48.5/81.8, 61.7/84.9, 61.6/77.5, 57.2/73.6 over four runs; LoAF 104.9/143.0, 103.5/176.6, 110.9/173.9, 106.6/151.7 (baseline 168.4/294.4); LoAF forced 41.5/60.8, 43.6/69.3, 44.2/60.1, 41.6/59.5 (baseline 60.5/240.5). Former IO-callback forced layout (144.8–240.5 ms) now lands in the scheduled `stream.js` frame at ~37–69 ms.
- **Verification (w5090):** `TestBoardSwapStageProfileBrowser` (×4), phase1/phase2 (40)/recorder Node suites, history/history-cache/stream-message Node (11/11), board wiring (`TestBoardFramesMountAtEveryInsert`, `TestBoardKeepWiring`), update-boundary/stability/P3/anchor browser suites, wswhiteboard history script/ready-height/lazy-target/image-refresh/initial-window/load-anchor/auto-fold suites pass; `go vet` and `GOOS=windows go vet` for `./internal/wsdashboard ./internal/wswhiteboard` pass. Pre-existing on base 97b99d4f5 (identical failures on base and branch, untouched): `TestBoardSnapDeck0512Browser` (7 subtests), `TestBoardSnapDeckP4Browser` freePin, dashboard `loaf-hotfix` `sec.hasAttribute` stub.
- **Limits:** the synthetic fixture uses inline history payloads, so it does not exercise the lazy JSON route (covered by the VM tests only); the live ~500 ms swap was not reproduced.
- **Owner check after reload:** the controlled 15-minute live desktop `wsdashboard.jank.v1` capture could not be run by a worker; it remains an explicit post-reload owner check to confirm elimination of the ~500 ms `board` swap LoAF pairs on the real board.
