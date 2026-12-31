---
title: "대시보드 이미지 다량 세션 전환 지연 해소: 비동기 이미지 릴레이 즉시 취소·동시성 격리 및 서버 전환 패스트패스"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 531e5695e96897c1
sage-review-completeness-reviewed: 531e5695e96897c1
promoted: 2026-12-31
completed: 2026-12-31
---

# Dashboard Image-Heavy Session Switch Latency: Async Image Relay Cancellation, Concurrency Isolation, and Server Switch Fast-Path

## Background

Clicking into or switching away from image-heavy Art sessions on the Werkschaft dashboard produced severe user-perceived response delays even though image pixels are served asynchronously via `/s/<rid>/image?path=...&v=...` and `/s/<rid>/attachment/<name>`.

Three progressive empirical probes (live read-only Probe #1 and Probe #2 across all 3 live Art sessions plus baseline, and isolated headless Chromium 159 Probe #3 across 12 real-rail-click scenarios) separated the true bottlenecks from non-causes:

1. **Un-aborted, unbounded old-session image relays saturate HTTP/1.1's 6-connection origin pool (primary multi-second multiplier):**
   - In Probe #3 (`C3`, 250 ms server `/fragment` + 30 ms image I/O, switching mid-burst between image-heavy sessions), 20 old-session image fetches were already in flight at click and **105 additional old-session image fetches started after the click**, peaking at 125 outstanding image requests across 5 active image connections. The new session's `/fragment` stalled **855.54 ms in browser pre-send Queueing+Stall** (vs. **0.30 ms** idle in `C1`, a 2,850× jump) before reaching the Go server (`253.59 ms` TTFB), pushing switch acknowledgement to **1,234.3 ms**, stub settlement to **2,091.7 ms**, and mounted-image decode to **2,232.4 ms**.
   - Even with 0 ms artificial server/image delay (`A4`), 116 old-session image fetches started after click and stalled `/fragment` by **118.65 ms** (vs. **0.25 ms** idle in `A1`/`A3`).
   - Source root cause: `relayImage` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js` issues un-signaled, unqueued `fetch()` calls with per-`(frame, id)` dedup only; `sessionAbort()` registers scoped cancellation that `resetSession()` disposes, while the existing image relay never registers it. In `dashboard-session-swap.js`, draft-saving precedes reset and has a 1,500 ms rejection timeout leading to fallback.

2. **Server-side switch fast-path waste compounds browser wait:**
   - **Cold double-MISS:** Live Probe #2 measured `238–286 ms` cold `/fragment` renders (`board=186–230 ms`) followed immediately by a **second forced board cache MISS** (`210 ms -> 86 ms -> 2.3 ms` on `unpaidunknownmutatehandlebar`, `186 ms -> 131 ms -> 0.9 ms` on `awhilepythonpreppyfrying`) because `dashboard_page.go` initializes cold board memos with `stampOK=false` (and `stream_render.go` also has a page-level cold publication stamp).
   - **Late `kind` mismatch 409:** Live session `awhilepythonpreppyfrying` carried a different `kind` hash (`ef91212f51671408` vs. `d3fd2edeca0b58b6`). `fragment_route.go` builds the full session page (~250–286 ms) *before* checking `kind` and returning HTTP 409, forcing `location.replace` full-frame reboot (`B3`: `564.9 ms` reboot-ready = `254.74 ms` 409 pre-render + `115.66 ms` double-MISS frame load).
   - **`/board/topics` 250 ms SSE cadence delay:** Live Probe #2 hit `cadence=241.58 ms` on `/board/topics`, and Probe #3 `B1` stretched stub settlement from `455.8 ms` (`A1`) to `1,283.2 ms` across 3 sequential stub batches because `stream_render.go` throttles non-current refreshes by `sseMinInterval=250 ms` (for a previously rendered, non-current page, `minInterval=0` falls back to `sseMinInterval`; cold reads and current hits do not necessarily wait).

3. **Ruled-out hypotheses (explicitly avoided):**
   - Main-thread JS/DOM/`img.decode()` stalls were **not** multi-second: `A3` (125 unique 1.23 MB PNGs = 153.8 MB transferred, 100 mounted & decoded) achieved `163.1 ms` ack with **0 LongTasks** and max LoAF `97.1 ms`. The 4,000 ms silent-swap fallback fired **0/12 times**.
   - Source inspection refuted the initial suspicion that `whiteboard_open=5` indicated a 5-board total cap: `whiteboard_residency.go` enforces **8 idle slots** with active leases exempt and 30-minute idle timer eviction (`full=3` counts fully materialized history boards, not pool saturation), and `StampWatched` already has a 1-second coalesced directory-listing/stat cache protecting required invalidation semantics.

## Decisions

- **Unified two-phase T0 ticket packaging (`(10825)=a`):** Implement both browser async image relay isolation/cancellation (Phase 1) and server switch fast-path optimizations (Phase 2) in one unified actionable `feat` ticket (`261231-feat-dashboard-session-switch-relay-and-fastpath`, standalone, targeting `ready/` promotion) rather than splitting Phase 1 standalone or gating on another live probe.
  - *Rejected:* Shipping Phase 1 browser-only with Phase 2 deferred to a separate ticket; running an additional live `/api/self/latency-log` probe before drafting.
- **Compatibility Tier — T0 transparent (`(10828)=ok`):** All changes are internal browser JS relay scheduling and internal Go rendering/caching/routing. Existing HTTP/JSON response envelopes (`/s/<rid>/fragment`, `/s/<rid>/board/topics`, `/s/<rid>/image`), `kind` SHA-256 hash inputs and format, `doc-frame.js` `{wbDoc:"img"}` message contract, front-door auth/access/404/503 precedence (refined by `(10831)` below), and durable store formats remain unchanged. No MCP tool, `/mcp` hello, config/rsrc manifest, or on-disk store schema changes are introduced.
- **Exclude whiteboard residency cap and offscreen `StampWatched` pruning from Phase 2 (`(10826)=ok`):** Keep `whiteboard_residency.go`'s 8-idle-slot cap (active leases exempt; 30-minute idle expiry explains observed `evictions=36`, and `full=3` counts full-history boards rather than pool exhaustion) and keep `image_dependencies.go` / `StampWatched` 1-second coalesced invalidation watches intact.
  - *Rejected:* Blindly raising the residency handle cap or removing offscreen image watches without profiling evidence of capacity-eviction churn or stat hotspots (would risk ungrounded FD/RAM growth under `performance.md` and stale-image invalidation bugs when offscreen topics enter the viewport).
- **Phase 1 switch-start relay cancellation hook and concurrency cap = 3 (`(10827)=ok`):** Author the relay manager inside existing classic asset `dashboard-frames-nav.js` (per `frontend-authoring.md`) with a synchronous switch-start invalidate/pause hook invoked at accepted `swapSession` start in `dashboard-session-swap.js` (without advancing global `sessionEpoch` early so draft-saving stays bound to the outgoing `rid`), capping concurrent host image relay fetches at 3 held through Blob body completion with aborted old fetches counted until settlement, URL-keyed per-generation in-flight deduplication (with independent per-frame allowlist validation), and `wbRelayAsked` retry reset for surviving active frames.
  - *Rejected:* Tying cancellation only to `resetSession`/`sessionAbort()` (runs up to 1,500 ms later after draft-saving); adding a cross-frame synchronous shell click DOM poke (shell click dispatches via async `postMessage`, making `swapSession` delivery the clean frame boundary).
- **Phase 2 server switch fast-path mechanisms (`(10828)=ok`):** Implement (2a) pre-render dependency discovery + pre-render watch stamping with watch-set equivalence check for cold double-MISS elimination (plus page-level cold stamp audit in `stream_render.go`), (2b) shared lightweight metadata extraction (admitted registration, snapshot adapter + freshness clock, saved-conversation ring/observed-model-history presence, request/asset flags) for early `kind` 409 check with post-render final `kind` drift recheck, and (2c) explicit on-demand no-cadence refresh mode for HTTP `/board/topics` stub hydration while keeping per-page singleflight, broker pre-read watermark, last-good fallback, and SSE push `sseMinInterval=250 ms` intact.
  - *Rejected:* Post-render stamping on cold board renders (TOCTOU race binding stale HTML to a newer stamp); registration-only `kind` shortcuts (ignores adapter freshness clock and saved-history presence); passing `minInterval=0` to `refreshPage` (falls back to `sseMinInterval=250 ms`).

- **Canonical watch-set equivalence (`(10832)`, autonomous design clarification):** Sort and compact both discovered and actual board watch paths before taking stamps and comparing equivalence, rather than comparing a deduplicated discovered list against render-order paths with duplicates. Rejected: raw ordered-slice equality for a logical watch set. Evidence: `agents-plugin-tool/internal/mcp/dashboard_page.go#L409-L423`; `agents-plugin-tool/internal/wsdashboard/stream_cache.go#L305-L330`.
- **Skip unused early-kind extraction (`(10833)`, autonomous design clarification):** Invoke the new early metadata extraction only when the request carries a nonempty `kind` guard, rather than duplicating admission/fresh-snapshot work for unguarded requests. Existing full-render behavior remains the unguarded path.
- **Bounded relay retry and diagnostics (`(10834)`, autonomous design clarification):** Declare a named finite queue-entry bound, clear `wbRelayAsked[id]` for every non-terminal overflow/paused-state rejection on a surviving frame, and expose queue-drop/abort/active counts through existing frontend diagnostics. Rejected: silent non-terminal suppression that leaves surviving images unable to retry. Preserve the existing host-size retry mechanism and diagnostic delivery contract.

- **Outer cold-page audit only (`(10830)=A`, confirmed by lead under whiteboard audit e12617):** Limit `internal/wsdashboard/stream_render.go`'s cold-publication work to an audit. Preserve outer cold `stampOK=false` and accept one outer refresh that reuses the repaired cold board memo in `internal/mcp/dashboard_page.go`. This refines `(10828)`'s page-level audit boundary; outer cold stamp validity is not a delivery requirement.
  - *Rejected:* Adding pre-render `refreshInputs` discovery and cold snapshot priming on `pageSource`; this would expand the cross-layer contract while the inner board memo fix already avoids the expensive cold board re-render.
- **Early-409 error boundary refinement (`(10831)=A`, confirmed by lead under whiteboard audit e12617):** Explicitly refine `(10828)`'s error-precedence boundary: guarded early HTTP 409 runs after existing front-door validation, auth/access, admission/pending hydration, session lookup/read-error and asset checks. Absence or errors discoverable only inside `ReadPage` are deferred to the browser's full-frame reload triggered by 409. Preserve `regions=tree` diversion, front-door 404/503/admission/access/asset precedence, post-render kind drift recheck, kind hash inputs, wire envelopes and T0 compatibility.
  - *Rejected:* Adding a new non-rendering `ReadPage` validity/error-read contract or weakening the no-render early-409 guarantee.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- No CSS or visual redesign is intended.
- **T0 compatibility boundary:** Preserve existing `/fragment`, `/board/topics`, `/image`, and `/attachment/` wire formats, `kind` SHA-256 hash inputs, `doc-frame.js` `{wbDoc:"img"}` protocol, and front-door `404`/`503`/admission/access/asset error precedence. Per `(10831)`, a guarded early 409 defers absence/errors found only inside `ReadPage` to the browser's full-frame reload; no new non-rendering `ReadPage` validity contract is required.
- **Frontend authoring invariants (`frontend-authoring.md`):** Generation/cancellation guards on all async relay work, bounded O(1) accounting, strict entry and byte caps on any retained dedup cache (no unbounded Blob retention or strong references to detached DOM), and zero background work for hidden/disposed frames. Preserve classic script assembly (`pages.go` concatenating `dashboard-frames-nav.js` and `dashboard-session-swap.js`).
- **Testing invariants (`testing.md`):** Deterministic Go and Playwright synchronization via causal barriers (`wstestutil.Wait*`, held HTTP handlers); zero raw sleeps, timers, or wall-clock `<1 ms` correctness assertions. Targeted browser regression test is opt-in (`//go:build browser`, `frontend-authoring.md`).
- **Performance invariants (`performance.md`):** Lazy cold access and bounded working sets; never add unmeasured residency cap increases or drop required invalidation watches.

## Grounded Facts

- Probe #1/#2/#3 figures in Background are historical empirical observations from the lead investigation (whiteboard panels p856/p857/p858), not promotion-time measurements. Probe #3 raw JSON was retained only in volatile session scratch storage; no ephemeral cache path is an implementation prerequisite or a tracked evidence reference (lead confirmation, 2026-12-31).
- Current relay implementation: `relayImage` validates `relayHref`, sets per-frame `wbRelayAsked[id]`, calls `fetch` without an abort signal, reads an image Blob, and replies via `postDoc`; there is no relay queue or page-wide relay concurrency counter in that function. Evidence: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js#L236-L262`.
- Switch and teardown entry points: `swapSession` increments `swapGen` before draft saving; frame teardown uses `disposeDocFrames` and `unmountFrame`, including deletion from `frameWins`. Evidence: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js#L98-L192`; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js#L388-L432`; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js#L489-L524`.
- Cold board memo publication uses `stampOK: had && slices.Equal(prev.board.watch, board.watch)` after taking the previous watch list's stamp. Asset-snapshot identity is checked before storing the memo. Evidence: `agents-plugin-tool/internal/mcp/dashboard_page.go#L223-L299`.
- The fragment route currently calls `switchPageFor` before its `kind` comparison; `regions=tree` diverts earlier, and read/asset failures precede the 409 response. `frameKindFor` includes adapter, saved-conversation, capability/request flags, language and captured frame script/CSS; it returns the hexadecimal first eight bytes of SHA-256. Evidence: `agents-plugin-tool/internal/wsdashboard/fragment_route.go#L52-L95`; `agents-plugin-tool/internal/wsdashboard/fragment_route.go#L316-L333`.
- HTTP topics hydration calls `cache.get` before `boardTopicsHistory`. `refreshPage` falls back to `sseMinInterval` for nonpositive intervals when its cadence branch applies; `stampPage` returns an invalid stamp when no previous page was rendered. Evidence: `agents-plugin-tool/internal/wsdashboard/board_topics_route.go#L42-L47`; `agents-plugin-tool/internal/wsdashboard/stream_render.go#L146-L188`.
- Existing verification reuse: `startPageFixtureAt` in `agents-plugin-tool/internal/wsdashboard/pages_test.go#L165`; `runPageBrowser` in `agents-plugin-tool/internal/wsdashboard/warm_switch_reads_browser_test.go#L137`; kind/error cases in `agents-plugin-tool/internal/wsdashboard/fragment_route_test.go#L114-L143`; render-flight/cadence/watermark tests in `agents-plugin-tool/internal/wsdashboard/stream_render_test.go#L33-L407`; board memo/watch cases in `agents-plugin-tool/internal/mcp/dashboard_page_test.go#L675-L946`. Frontend Node-suite commands are declared in `agents-plugin-tool/frontend/package.json#L6-L13`.
- Relation scan: all 124 active tickets were queried in pages of 100 and 24 on 2026-12-31. The title-overlapping `261227-bug-gallery-pinned-topic-loses-reading-position-on-session-switch` remains in todo and targets `cards-view-state.js`; it declares no prerequisite for this ticket. This ticket has no frontmatter parent, related, or blocked-by edges. Phase 2's prerequisite remains this ticket's Phase 1 Result.

- Lifecycle qualification: `sessionAbort` registers an abort controller with `sessionScoped`; it is not itself a reset event. The existing image relay does not call it. Fragment controllers are separately aborted on supersede/fallback. The draft-save timeout rejects into fallback rather than forcing a reset at 1,500 ms. Evidence: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-scope.js#L58-L64`; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js#L93-L160`.
- Cache qualification: the cadence fallback applies only with a previously rendered page and a non-current publication or positive explicit interval. Cold pages and current ordinary cache hits do not necessarily wait. Cold outer publication has no valid stamp, but an immediate ordinary `get` can return through the current-hit path without a second full render. Evidence: `agents-plugin-tool/internal/wsdashboard/stream_render.go#L66-L76`; `agents-plugin-tool/internal/wsdashboard/stream_render.go#L146-L175`; `agents-plugin-tool/internal/wsdashboard/stream_render.go#L309-L354`.
- JSON parity fact: `agents-plugin-tool/internal/mcp/dashboard_board_json.go#L185` has the same cold `stampOK: had && slices.Equal(...)` pattern in `renderBoardJSONTiming`; this is a related implementation anchor, not an expansion of the confirmed switch-route scope.
- Dependency discovery reuse is partial: `servedImagePaths`/`FileImagePaths` enumerate image inputs; actual board/ticket/panel watches also come from ticket resolution and render providers. A complete pre-render watch enumerator is a planned addition, not an existing helper. Evidence: `agents-plugin-tool/internal/mcp/dashboard_history_images.go#L12-L34`; `agents-plugin-tool/internal/wswhiteboard/image_dependencies.go#L16-L56`; `agents-plugin-tool/internal/mcp/dashboard_page.go#L399-L450`; `agents-plugin-tool/internal/mcp/whiteboard_panels.go#L88-L103`.
- Existing verification affected by the planned behavior change: `TestTopicBodyImageRelayStaysNarrow` pins direct-fetch source shape (`agents-plugin-tool/internal/wsdashboard/relay_test.go#L21-L100`); server-timing and memo tests explicitly settle miss/miss/hit (`agents-plugin-tool/internal/mcp/dashboard_server_timing_test.go#L12-L39`; `agents-plugin-tool/internal/mcp/dashboard_page_test.go#L675-L697`; `agents-plugin-tool/internal/mcp/dashboard_snapshot_memo_test.go#L24-L60`). Update obsolete cold-cache expectations and replace affected relay implementation-shape pins with behavior coverage while preserving their security checks.
- Existing browser shell helper uses a created anchor click, not a real rail-row locator (`agents-plugin-tool/internal/wsdashboard/testdata/session-swap.browser.cjs#L412-L432`). The new real-rail regression must observe both click delivery and accepted `swapSession` invalidation; zero outgoing relay starts is measured from that accepted-delivery boundary. Surviving-frame retries are triggered by host size messages; host resume/wake sends these requests (`agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js#L162-L171`; `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js#L358-L362`; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js#L470-L480`).

## Prior Decisions

- 1bf9e7b4a8af (2026-12-25, commit): "The three dashboard frame fragments concatenate byte for byte to the pre-merge router version." — bearing: constrains
- 261224-refactor-split-dashboard-frames-convo-viewb-wave2 (2026-12-24, commit): "dashboard-frames.js is now a 3-way split (L1..551 frames / L552..1031 frames-nav / L1032..1115 frames-remount)" — bearing: supports
- 72ea45c32c46 (2026-12-17, commit): "Explicit archived copies bypass hot demand and shared publication. Non-fragment readers keep their original synchronous hydration semantics. No wire or persistent state changes (T0)." — bearing: constrains
- 261216-bug-session-switch-fresh-read-hydration-503 (2026-12-17, Result): "Full switches and tree misses now share a cancellable wait for one index-owned read per pending reply ID before reserving a render flight." — bearing: constrains
- 5a0c506216ab (2026-12-08, commit): "Publish immutable content revisions with Gen advances so existing entry-cache partitions and stream Changed channels invalidate automatically." — bearing: constrains
- 261115-feat-ws-dashboard-board-topic-transport (2026-11-15, commit): "Keep the memo in MCP, where the complete render inputs and external watches are known; folder metadata identity and board sequence alone must not invalidate unrelated topics." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard-frames-nav.js, dashboard-session-swap.js and dashboard-frames.js; Phase 2 names dashboard_page.go, fragment_route.go, pageview_session.go, page_reader.go, board_topics_route.go and stream_render.go. |
| scope.surface | cross-module | Phase 1 browser relay lifecycle and Phase 2 internal/mcp board memo plus internal/wsdashboard routes/cache; existing HTTP and doc-frame contracts are preserved by Decisions. |
| scope.new_public_symbol | no | Phase requirements introduce internal relay state and refresh mode; Decisions prohibit new MCP/config/store or HTTP response contracts. |
| scope.new_type_contract | yes | Phase 1 adds relay generation/queue/subscriber ownership; Phase 2 adds a shared metadata construction contract and explicit on-demand refresh option. These are internal contracts. |
| scope.test_surface | new-files | Phase 1 requires a targeted browser regression and relay state tests; existing fixture reuse is anchored in Grounded Facts. |
| complexity.reuse_points | confirmed | relayHref/postDoc and frameWins; disposeDocFrames/unmountFrame; pageCache.getSince/refreshPage; startPageFixtureAt/runPageBrowser; see Grounded Facts anchors. |
| complexity.side_effect_risk | moderate | Phase 1 touches abort/finalizer accounting and frame teardown; Phase 2 changes shared cache publication/cadence with singleflight and last-good preservation requirements. |
| risk.correctness | high | Phase 2 explicitly covers watched-file mutation during render, cold stamp validity, metadata drift and concurrent wakes; Phase 1 covers old-generation finalizer isolation. |
| risk.fit | moderate | Both phases touch existing shared lifecycle and render-cache entry points; Decisions retain classic script assembly, fresh-read admission and archive behavior. |
| risk.test | moderate | Verification spans Node relay state, causal held-request browser fixtures, and targeted Go concurrency tests across internal/mcp and internal/wsdashboard. |
| risk.security_or_contract | moderate | relayHref/image MIME/redirect/per-frame authorization checks and front-door fragment admission/access/error precedence must remain intact; ReadPage-only failures follow the confirmed early-409 reload boundary; no new wire/store envelope. |

## Phases

### Phase 1: Browser Async Image Relay Cancellation, Concurrency Cap, and Regression Guard

#### Goals

Prevent outgoing or bursty `<ws:view>` / panel image relay fetches from starving session-switch control requests (`/fragment`, `/board/topics`, `/history`, `/agents`) on HTTP/1.1's 6-connection origin pool, and eliminate post-click zombie fetches from superseded sessions.

#### Intended Behavior & Technical Requirements

1. **Switch-start synchronous invalidation & pause (`dashboard-frames-nav.js`, `dashboard-session-swap.js`, `dashboard-frames.js`):**
   - Introduce a relay manager alongside `relayImage` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js` owning an independent relay generation counter, an `accepting` / `paused` gate, a per-generation `AbortController`, and a FIFO/bounded dispatch queue.
   - Invoke a synchronous invalidate/pause hook immediately upon accepted `swapSession` entry in `dashboard-session-swap.js` (when `swapGen` increments, *before* the up-to-1,500 ms draft-save step and before `resetSession()`), and also invoke cleanup on swap cancel/fallback, `resetSession`/bulk frame disposal, and individual frame eviction/unmount (`dashboard-frames.js`).
   - **Do not** advance global `sessionEpoch` at `swapSession` start: draft-saving must remain bound to the outgoing `rid`.
   - Accept boundary qualification: rail clicks cross shell-to-frame via async `postMessage` (`dashboard-shell-host.js`), so cancellation takes effect synchronously at `swapSession` message delivery rather than via a cross-frame DOM poke.
   - Re-open the relay generation after incoming session identity binds (`dashboard-session-swap.js`), and hold/pause new relay dispatches while the active `/fragment` swap fetch/application gate is in flight so control fetches run uncontested.

2. **Immediate abort, late-message drop, and bounded concurrency:**
   - On generation invalidation, call `abort()` on the outgoing generation's `AbortController` and synchronously drop/reject any queued or late `{wbDoc:"img"}` messages from outgoing, disconnected, or evicted frames without starting new `fetch()` calls.
   - Check generation, frame connectivity, and current window ownership (`frameWins` / `docKey`) at enqueue, dispatch, and `postMessage` reply time. Guard outgoing finalizers so settled/aborted old requests can never mutate the new generation's queue or active count.
   - Cap page-wide concurrent host image relay fetches at **3** (held through `response.blob()` body completion, not just response headers). Keep aborted old requests counted against the page-wide concurrency bound until their fetch/body promise settles so rapid back-to-back switches cannot transiently exceed the cap. (Qualification: this caps relay socket usage rather than guaranteeing 3 globally free origin sockets when unrelated tabs/direct loads are active.)

3. **Safe cross-frame URL deduplication and surviving-frame retry:**
   - Deduplicate in-flight relay fetches within the same generation by normalized URL, fanning out the resolved `Blob` to subscribed `(frame, id)` listeners **only after validating each subscriber's own frame allowlist, image route, MIME, and redirect rules independently**.
   - Use a named finite queue-entry bound. On overflow or paused-state rejection, start no fetch and clear `wbRelayAsked[id]` for surviving frames so a later host size message can retry. Expose queue-drop, abort, and active counts through existing frontend dump/jank diagnostics without changing their delivery contract.
   - Remove evicted/unmounted frames from subscriber lists immediately; do not retain strong references to detached DOM nodes or cache completed Blobs unboundedly (if short-lived remount reuse is added, enforce both entry and byte caps).
   - Terminal teardown drops require no `doc-frame.js` wire protocol change. If an active **surviving** frame's request is aborted/cancelled (e.g., on a cancelled or same-session retry path), clear its host-side `wbRelayAsked[id]` suppression entry so `doc-frame.js`'s retry on host size messages (also requested by host resume/wake) can succeed cleanly.

#### Verification Boundary

- Frontend unit/node tests covering relay manager state transitions (generation invalidation, abort accounting until settlement, concurrency cap = 3 through Blob completion, per-frame allowlist enforcement on shared URL dedup, old-finalizer isolation, detached-frame cleanup, surviving-frame `wbRelayAsked` reset on cancellation, overflow and paused-state rejection, and diagnostic counts).
- Targeted `//go:build browser` headless Chromium regression test (using isolated `startPageFixtureAt` / `runPageBrowser` + real rail clicks + real valid decodable PNGs + causal HTTP hold barriers on `/image`, zero sleeps):
  1. Causally hold outgoing session's `/image` responses in flight; trigger rail click to a new session; inject late `{wbDoc:"img"}` messages from outgoing/evicted frames and assert **0** old-session `/image` fetches start after the accepted `swapSession` message-delivery invalidation boundary. Record the real rail click and delivery separately; the shell dispatch is asynchronous.
  2. Verify aborted old requests settle cleanly and incoming session's `/fragment` completes without waiting behind held old image requests.
  3. On an image-heavy incoming session with duplicate URLs across multiple mounted frames, assert concurrent in-flight `/image` fetches never exceed **3**, duplicate URLs coalesce to a single network fetch, stale-generation completions are ignored, and a surviving frame's cancelled request can retry.

### Result (dff4ce25a5) - 2026-12-31

The browser pauses image admission when the frame accepts a swap, before saving the outgoing draft. Three page-wide slots cover each fetch through body settlement. Outstanding URLs share work only within one generation and each frame must authorize the URL. Unmount removes subscribers, and visibility changes let connected frames retry. The frontend dump reports queue, drop, abort and active counts. The page allows at most 256 queued URLs and 512 subscribers. Each frame retains up to 512 completed numeric IDs. T0 preserves the document protocol and session epoch during draft writes.

The isolated browser proxy forwards fixture credentials and holds successful PNG responses after eight bytes. A real rail click produced three aborted body reads, zero new outgoing requests after acceptance and HTTP 200 in the same document while the old gate remained closed. Seven incoming images decoded from six requests at a peak of three. The same frame retried after visibility resumed and ignored the stale completion.

Review found that direct row and board frame removal bypassed explicit teardown. The frame cap now starts its existing observer on first mount and after swaps. This also enables its insertion scans and reclaim scheduling before the first swap. The browser reproduced the missed initial cleanup and now confirms that direct removal cancels two unshared requests while the panel decodes the shared response.

All 60 focused Node tests and five targeted Go/browser checks passed. The two changed checks also passed ten runs under the race detector. The frontend build, tracked diff, package assets and frontend verification passed with three skips. The additional diagnostic `TestSessionSwapBrowser` failed at `session-swap.browser.cjs:335` with the same counts (105, 107, 107) on both a54477a175 and d8655e93e9. The lead confirmed that existing failure is tracked by `261227-research-browser-red-leftovers` and the allow-list remains unchanged. The four independent reviewers cleared the repair in round two.

---

### Phase 2: Server Switch Fast-Path — Cold Double-MISS Fix, Early Kind 409 Check, and On-Demand Topics Hydration

*Depends on Phase 1's landed Result so browser-side connection queueing no longer masks or confounds server-side `/fragment`, `409`, and `/board/topics` latencies during end-to-end verification.*

#### Goals

Eliminate unnecessary server-side cold re-renders, full-page builds wasted before HTTP 409 `kind` mismatches, and 250 ms SSE push cadence stalls during on-demand `/board/topics` stub hydration, while preserving all cache freshness invariants and front-door access/error precedence, with the `(10831)` refinement for `ReadPage`-only failures.

#### Intended Behavior & Technical Requirements

1. **Eliminate cold board cache double-MISS (`internal/mcp/dashboard_page.go`, `internal/wsdashboard/stream_render.go`):**
   - Replace the first-render `stampOK=false` pattern in `dashboard_page.go` with race-safe **pre-render dependency discovery**:
     1. Derive the complete watch dependency set from immutable board/ticket/panel/image inputs *before* reading dependent files; sort and compact the paths into canonical order.
     2. Compute the watch stamp *before* rendering.
     3. Render the board and record the actual watched paths touched during render; sort and compact that list with the same canonicalization before comparing it.
     4. Set `stampOK=true` with the **pre-render** stamp only when the actual watched set matches the pre-render watch set; retain `stampOK=false` if any newly discovered or changed path appeared.
   - **Never** bind rendered HTML to a post-render stamp (would mask files modified mid-render and serve stale HTML indefinitely).
   - Preserve the asset-snapshot publication fence, revision/instance/held/stamped/mockup fingerprints, and agent stamp.
   - Audit the page-level cold publication stamp in `internal/wsdashboard/stream_render.go` only; preserve outer cold `stampOK=false`. Accept one outer refresh that reuses the repaired inner board memo, rather than adding pre-render `refreshInputs` discovery or cold snapshot priming on `pageSource` (`(10830)`). Ordinary current cache hits can already return without stamp validation.

2. **Early `kind` mismatch HTTP 409 check (`internal/wsdashboard/fragment_route.go`, `internal/wsdashboard/pageview_session.go`, `internal/wsdashboard/page_reader.go`):**
   - Extract shared lightweight session/request metadata construction prior to whiteboard/conversation HTML rendering, using the exact same admitted registration, snapshot adapter + freshness clock, metadata/child/whiteboard-capability fallbacks, saved-conversation ring and observed-model-history presence checks, archive-copy overrides, and captured frame assets (`FrameScriptFile`, `FrameCSSFile`).
   - Run early metadata extraction only for a nonempty query `kind`; unguarded requests retain the existing full-render path without an extra metadata pass.
   - Compare the computed `kind` against the query `kind` before building whiteboard/conversation HTML so mismatches return HTTP 409 without paying ~200–286 ms of wasted board rendering.
   - Keep `regions=tree` route diversion and existing front-door validation/auth/access/admission/asset/session error precedence intact: `ValidReplyID`, auth/access, admission and pending hydration, `sessionFor`/`readError`, asset loading and `writeLiveAssetError` must precede early 409. As confirmed in `(10831)`, absence or errors discoverable only inside `ReadPage` are deferred to the browser's 409-triggered `location.replace` full-frame reload. Do not introduce a new non-rendering `ReadPage` validity/error-read contract.
   - Retain a final post-render `kind` check after full page rendering as defense against metadata changes occurring mid-read.

3. **On-demand no-cadence refresh mode for `/board/topics` stub hydration (`internal/wsdashboard/board_topics_route.go`, `internal/wsdashboard/stream_render.go`):**
   - Add an explicit on-demand no-cadence refresh option in `stream_render.go` used by HTTP `/board/topics` stub hydration (note: passing `minInterval=0` does not bypass cadence for previously rendered non-current pages because `refreshPage` then falls back to `sseMinInterval=250 ms`).
   - Preserve per-page singleflight coalescing (waiters share the elected flight), current/registration validation, broker pre-read watermark re-evaluation (concurrent wakes stay pending), last-good fallback, and `renderFresh` own-full-read semantics.
   - Keep SSE push throttling (`sseMinInterval=250 ms`) strictly separate and unchanged, and keep `/board/topics` history hydration after cache read unchanged.

4. **Explicitly untouched / deferred scope (`(10826)=ok`):**
   - Do not modify `internal/mcp/whiteboard_residency.go`'s 8-idle-slot cap or `internal/wswhiteboard/image_dependencies.go` / `internal/wsdashboard/stream_cache.go` offscreen image watch semantics.

#### Verification Boundary

- Deterministic Go unit and `-race` tests using causal barriers (`wstestutil`, no sleeps, no `<1 ms` wall-clock assertions):
  1. **Cold double-MISS & TOCTOU race:** Verify a cold render followed by an immediate read with unchanged dependencies hits the cached board without invoking a second board render, including duplicate watch paths discovered in different orders, AND verify via a causal barrier mutating a watched file mid-render that the next read detects the stale pre-render stamp and re-renders fresh content. Confirm outer cold publication remains `stampOK=false`; the permitted next outer refresh must reuse the unchanged inner board memo.
  2. **Early `kind` 409:** Verify a mismatched `kind` query returns HTTP 409 with target `kind` without invoking whiteboard/conversation HTML rendering, while skipping early extraction for an absent `kind` guard and preserving `regions=tree`, front-door `404`/`503`/admission/access/asset checks, adapter-freshness/saved-history accuracy, and post-render drift recheck. Cover the confirmed boundary explicitly: a guarded mismatch returns 409 without calling `ReadPage`, while a subsequent full-frame reload reports absence/errors injected only inside `ReadPage`.
  3. **On-demand `/board/topics` cadence:** Verify an on-demand `/board/topics` refresh right after a prior render does not wait on `sseMinInterval=250 ms`, coalesces concurrent callers via singleflight, and leaves SSE push cadence throttling unchanged.
- Re-run Phase 1's `//go:build browser` switch regression suite and targeted `./internal/wsdashboard` + `./internal/mcp` `-race` suites to verify end-to-end cleanliness.

### Result (1c45608d8031) - 2026-12-31

The classic board memo takes canonical stamps for images alone and for images with ticket directories before rendering. The second candidate covers waiting-only references that the projected metadata omits. The memo reuses board and topic output only when the observed paths match the selected candidate. The outer page keeps its invalid cold stamp. Its next refresh can reuse the inner board, including watches for offscreen images.

The first full MCP run exposed stale badges immediately after a ticket move. Authoritative session refreshes now detach the project's cached ticket directory metadata. The next ticket read checks directory stats before reuse, without enumerating tickets or resetting the shared image watch cache. Tests cover moves after a warm hit and during rendering, including concurrent invalidation.

Guarded fragment requests compare shared frame metadata after admission and access checks. A mismatch returns 409 before rendering. Errors visible only to `ReadPage` surface on the full reload per (10831). Matching requests retain the final drift check. HTTP topic hydration skips the push interval only when it starts the shared refresh. SSE keeps its 250 ms cadence. These changes are T0.

Under the race detector, 50 dashboard and 24 MCP tests passed. All 60 focused Node checks, five browser checks and ten repeated browser race checks passed. The build, asset check, frontend verification and five static checks passed with three frontend skips. The full dashboard suite passed 4,898 tests and skipped eight. The full MCP suite passed 4,093 tests, including the ticket-move regression, skipped 16 and failed three. All three failures reproduced on a54477a175 and the lead accepted them as existing issues. The two catalog checks disagree with the opt-in `fs.pipe` inventory and alias, and the stale-turn fixture times out awaiting a foreign holder's status.

Four independent reviewers checked the integrated range `a54477a175..1c45608d8031` and recorded clean receipts. Fit review noted unused switch reader wrappers, directory stats outside the file I/O counters, and the relay's dependency on the bundled swap script. No Critical or Important findings remain.
