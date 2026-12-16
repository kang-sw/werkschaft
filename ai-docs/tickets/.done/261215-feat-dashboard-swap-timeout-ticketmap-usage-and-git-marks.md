---
title: "대시보드 4대 병목 지연 및 버벅임 완화"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9f2d55e8f95a92cd
sage-review-completeness-reviewed: 9f2d55e8f95a92cd
completed: 2026-12-16
---

# Dashboard swap timeout, Ticket Map, usage, and git-marks latency

## Background

The 2026-12-15 18:37 KST `wsdashboard.jank.v1` trace found four newly diagnosed
dashboard latency/jank bottlenecks that remain after v0.55.9. This ticket is the
post-v0.55.9 priority performance work for those four paths, with P0/P1/P2
priority preserved from the trace:

- P0 session swap: a 774.6 ms LoAF accompanied by 7.46 s `/fragment` and 3.58
  s `/s/{session}` latency. The 4.0 s shell swap timeout starts a full iframe
  fallback while the `/fragment` request can still be in flight, producing
  duplicate work including classic-bundle evaluation (458 ms + 87.9 ms) and
  280.2 ms forced layout.
- P1 Ticket Map View C: a 356–381 ms synchronous swap stall from deriving and
  rendering the graph, including force layout, SVG construction, and repeated
  geometry reads.
- P1 `GET /rail/usage`: 11,011 ms server latency from a cold Codex usage probe
  running synchronously in the HTTP handler.
- P2 `GET /s/{session}/fs/git-marks`: 4,324 ms server latency from Windows Git
  subprocess work, followed by 738.7 ms / 400.9 ms hidden-tab reveal UI bursts.

The implementation must preserve drafts, selection, scroll/read anchors, region
ordering, authorization, and existing response/event contracts while implementing
the settled technical decisions below. The ticket does not absorb Sweep 17's board
virtual residency/panel-freeze work or Sweep 18's GPU compositing/conv-motion
work; those surfaces remain explicitly out of scope.

## Verified Source Evidence

The following line references were rechecked against promotion HEAD `420f0b9e21acfdef80af79ac6e1ee134f0bfc41f`. They are claim evidence, not edit targets.

1. **Session swap and `/fragment`:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js:247` defines
   `SH_SWAP_MS = 4000`; `:284-286` invokes `shSwapFallback` and `shLoadIn` on
   timeout; `:289-314` performs the fallback navigation. The fragment route
   wraps requests in `beginServerTiming` at `agents-plugin-tool/internal/wsdashboard/fragment_route.go:53-55`, records
   composition timing at `:104-105`, and calls
   `sessionSwitchReadSource` for cold/switch reads at `:167,220,226`.
   `agents-plugin-tool/internal/wsdashboard/fragment_switch_read.go:10-12` defines that source, while
   `agents-plugin-tool/internal/wsdashboard/stream_render.go:27-34,55-58` measures and waits on a render flight.
   `agents-plugin-tool/internal/wsdashboard/server_timing.go:141-160` emits the `Server-Timing` header that must remain
   useful for the investigation.
2. **Ticket Map View C:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js:86-135` defines `tmDerive`;
   `:851-877` fetches and delivers data (`fetchGraph`); `:878-915` (`loaded`) calls `tmDerive` and then
   synchronous `v.render`; `:988-1009` performs dock activation and fetch (`dockSync`).
   `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-geom.js:33,40-104` defines the 420-iteration
   layout path and invokes settling. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-graph.js:221-227`
   performs synchronous settle/build work; `:248,280,302,319` build nodes,
   soup, edges, and similarity SVG; `:510,527,534,568,594-605` reads viewport/style
   geometry during resize/draw/labels.
3. **Plan usage:** `agents-plugin-tool/internal/wsdashboard/plan_usage.go:1118-1132` calls `d.planUsage.refresh` from
   the HTTP handler before encoding the payload. `agents-plugin-tool/internal/wsdashboard/plan_usage_probe.go:36-40`
   documents the intended background behavior, but `:60-63` calls `s.query`
   inline for an empty GPT cache; the query has a 10-second context at
   `:148-150`.
4. **Git marks and reveal:** `agents-plugin-tool/internal/wsdashboard/fs_git_marks_cache.go:10-14` declares bounded
   entries/bytes and short positive/negative TTLs; `:76-130` shows that a
   stale/missing entry purges expired state and waits for its synchronous loader (with singleflight coalescing at `:85-94`). The route calls that
   loader at `agents-plugin-tool/internal/wsdashboard/fs_git_marks.go:43-89`, which reaches `listDirEntries(full, read,
   true)` at `:68-75`; `agents-plugin-tool/internal/wsdashboard/fs_routes.go:269-296,360-375,392-399,440-445` runs the
   Git ignore/status subprocess paths. Region application is prepared and
   applied by `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:66-352,357-374`; hidden regions are drained
   synchronously by `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js:4-20`; the stream fold path uses
   `MEASURE_BUDGET = 64` and `measureGrant` at `agents-plugin-tool/internal/wswhiteboard/assets/stream.js:451-456`, opens and
   measures folds at `:464-481`, and admits rows using the grant at `:592-611`.

## Decisions

- **(4690)=a — Owner-confirmed priority:** Treat this as the post-v0.55.9
  priority performance ticket for all four bottlenecks above, with the stated
  P0/P1/P2 ordering and the Sweep 17/Sweep 18 non-overlap boundary.
- **Compatibility verdict: pure T0 (transparent, patch-allowed).** The planned
  scope is bounded latency/scheduling/cache behavior over the existing
  `/fragment`, `/rail/usage`, `/fs/git-marks`, session-region, and whiteboard
  surfaces. The cited source preserves existing route payload/event use and
  currently emits diagnostic timing without a new persisted schema or protocol
  field. The implementation must keep old calls, JSON/event shapes, and store
  behavior usable; if a chosen design needs a wire, config, or stored-shape
  change, stop and re-grade rather than silently changing this verdict. This
  follows the release-compatibility rule that a transparent behavior-preserving
  patch with legacy calls working is T0.

- **(4691)=ok — Shell timeout, cancellation, and fallback:** On
  `SH_SWAP_MS` timeout, immediately abort/cancel any in-flight `/fragment`
  request and discard late responses before falling back to a single full-frame
  load path, eliminating overlapping duplicate full-frame loads while preserving
  drafts and scroll anchors. (Rejected: overlapping `/fragment` and full-frame
  fallback.)
- **(4692)=ok — Ticket Map lazy activation and async/cached layout:** Lazy-activate
  Ticket Map View C only when visible/open, cache derived graph and settled
  layout by payload hash, and run initial layout off-hot-path/chunked with batched
  geometry reads, preserving deterministic layout, selection, and view
  transitions. (Rejected: eager synchronous derive/layout on every swap.)
- **(4693)=ok — Cold `/rail/usage` probe response:** Cold GET `/rail/usage`
  returns an immediate cached/pending response and refreshes asynchronously in
  the background rather than blocking the HTTP handler on a ~11s cold Codex
  probe; preserve existing response shape compatibility. (Rejected: synchronous
  cold probe in HTTP handler.)
- **(4694)=ok — `/fs/git-marks` bounded cache and invalidation:** GET
  `/s/{session}/fs/git-marks` enforces path/session authorization before cache
  lookup, uses a bounded short-TTL in-memory cache with singleflight
  deduplication, stale/background refresh, and immediate invalidation on file
  writes / Git mutations, avoiding repeated Windows Git subprocess latency and
  hot-path disk I/O. (Rejected: uncached per-request Git subprocesses.)
- **(4695)=ok — Hidden-region reveal and frame budgeting:** Insert a yield
  boundary between board and entries swaps in `showRegions` and apply a
  per-rAF time budget to `stream.js` fold measurement on hidden-tab reveal,
  preserving ordering, read/scroll anchors, and hidden-tab semantics. (Rejected:
  single-frame bulk swap and unbounded synchronous fold measurement.)

- **(4716) — Request-scoped fragment cancellation (technical, auto-confirmed from populator gap):** Make flight waiting select on the request context and propagate cancellation through switch-source reads. The existing 4 s shell timeout remains the viewer deadline; introduce no independent server timer or new 503 contract. A cancelled waiter returns through existing error handling without publishing a partial render or cancelling a shared producer needed by other viewers. Rejected: a second numeric server deadline, uncached duplicate render, or cancelling all shared consumers; these add competing work or change shared-flight behavior. Record remaining non-cancellable work in timing evidence.
- **(4717) — Usage pending and completion (technical, auto-confirmed from populator gap):** Ordinary and forced cold GETs use the existing Pending field while a single store-lifetime background probe runs. Keep existing polling/completion delivery; add no push event or wire field. Clear Pending on success/error, retain slot-generation guards and existing retry cadence, and cancel/join background work at store shutdown. Update TestPlanUsageCancelledViewerStoresSuccess to wait on an injected probe completion barrier after the handler returns, proving viewer cancellation cannot poison the shared result. Rejected: viewer-owned inline probes and new push protocol; existing Pending and polling satisfy (4693) with T0 compatibility.
- **(4718) — Preserve git-marks freshness ceiling (technical, auto-confirmed from populator gap):** Retain 64 entries / 4 MiB and the existing maximum result age of 3 s for repositories, 1 s for negative results. Refresh eligible repository results after 1 s in the background, serving the retained value only until age 3 s; at the hard horizon or on cold miss, join one per-key/per-generation load with request cancellation. Negative results retain their 1 s TTL without a stale extension. Tool-owned file/Git mutations invalidate immediately with generation fencing; external mutations are discovered by TTL refresh, with no new filesystem watcher. Within one key/generation, coalesce directory enumeration and Git work into one load, preserving existing subprocess behavior inside that load. Rejected: extending external-mutation staleness beyond today's ceiling or adding a watcher; this preserves freshness and bounds while implementing (4694). Cold/hard-expired loads may still wait; report them distinctly from warm/stale latency.
- **(4719) — Ticket Map scheduler and cache (technical, auto-confirmed from populator gap):** Activate when the existing selected Ticket Map surface is actually visible, including dockShown with the default ticketmap selection; do not require a new click. Use cancellable main-thread chunks with deterministic iteration order and batched geometry reads, preserving the pure VM-testable geometry functions. Keep one current payload-hash derive/layout entry per mounted map; replace on payload change and release on disposal, fencing obsolete completions. Rejected: a new Worker interface and a multi-payload retained cache; main-thread chunks and one-entry replacement meet (4692) without another loading/protocol or residency surface.
- **(4720) — Reveal queue and measurement budget (technical, auto-confirmed from populator gap):** Keep the existing arrival order while yielding between board and entries. Serialize reveal and live SSE region admission through the same ordered queue so arrivals during the yield cannot overtake or be overwritten by older held work; superseding session generations discard queued stale work, and a rehidden page reholds unapplied work. For automatic reveal measurement, apply a 4 ms per-rAF elapsed-time budget in addition to the existing 64-measurement cap, yielding before the next measurement once either cap is exhausted; never begin automatic DOM measurement while hidden. Preserve explicit owner-load settlement as specified in (4723). Rejected: separate reveal/live queues or count-only budgeting; one ordered queue preserves (4695) semantics and an elapsed-time cap bounds variable-cost measurement work (one indivisible measurement may exceed it).

- **(4721) — Usage regression and persistence safeguards (technical, auto-confirmed from autonomous design finding):** Keep Pending response-only; do not persist temporary probe state in raw GPT data (`plan_usage.go:623`), and ensure `currentUsage` does not convert an in-flight pending answer to unavailable. Replace `TestPlanUsageNoValueBlocksOnProbe` (`plan_usage_probe_test.go:245`), which expects synchronous success, with a blocked-transport test proving immediate Pending followed by completion visible on the next poll, using barriers and unified waits. Rejected: retaining synchronous assertions or persisting transient Pending; both contradict (4693)/(4717) and the unchanged T0 store contract.
- **(4722) — Git stale-refresh test contract (technical, auto-confirmed from autonomous design finding):** Adapt `TestFSGitMarksCacheExpiryAndBounds` (`fs_git_marks_test.go:190`), whose old assertions prohibit refresh at age 2 s, to (4718)'s 1 s refresh / 3 s hard horizon. Synchronize loader counters and prove singleflight, stale/hard-expired boundaries, bounds and invalidation with a fake clock and completion barriers. Rejected: leaving the old no-refresh assertion or racing counter reads; neither verifies the selected cache contract.
- **(4723) — Automatic versus explicit stream measurement (technical, auto-confirmed from autonomous design finding):** Apply (4720)'s rAF cap to automatic reveal measurement, preserving existing explicit paused/starved owner-load completion without rAF as tested in `wswhiteboard/testdata/stream-hydrate.test.cjs:32-46`. Keep hidden automatic measurement suspended and preserve ordering/anchors. Rejected: putting every explicit owner load behind rAF; hidden or paused owners could otherwise never settle.

- **(4724) — Shared automatic hydration budget (technical, auto-confirmed from autonomous design finding):** Apply (4720)/(4723)'s elapsed/count budget jointly to `wswhiteboard/assets/stream-hydrate.js:29-61` fillBatch and `stream.js` progressBatch, with a fake-clock test invoking both paths in one frame. Rejected: separate per-path budgets; their sum could exceed the selected frame cap. Explicit owner-load settlement remains exempt as in (4723).
- **(4725) — Reuse existing region admission and barriers (technical, auto-confirmed from autonomous design finding):** Implement the ordered reveal/live-SSE path through `dashboard-stream.js:540-583` pendingRegions, retaining latest-per-name coalescing and ordering between admitted region names rather than adding a second queue. Preserve mode/reconnect barriers and existing single-region synchronous behavior covered by `board_topics_client_test.go:110`, `entry_rows_client_test.go:33,54`, and `board_keep_test.go:61`; only multi-region reveal needs the board/entries yield. Rejected: parallel admission queues or making all region updates asynchronous; these bypass existing ordering/barriers and regress current single-region contracts.
- **(4726) — Completed-layout publication (technical, auto-confirmed from autonomous design finding):** Gate Ticket Map focus/show/filter/fit/Refresh publication on the current completed layout generation under the existing document scheduler. Stale or partial chunk results must not drive geometry or user actions; retain pending action intent for the current generation. Rejected: independently scheduling these consumers against partial layouts; that would undermine deterministic selection and view transitions required by (4692)/(4719).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Sweep 17/18 and parallel branch boundary context (non-blocking):** Keep Sweep 17 (`261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze`, `261215-bug-sweep17-r2-virtual-residency-and-freeze-hardening`, `261215-bug-sweep17-r3-filtered-admission-subtree-budget-and-pin-guard`) board virtual residency/panel-freeze contracts and Sweep 18 (`261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity`) GPU compositing/conv-motion contracts untouched; coordinate by rebase with `261210-feat-electron-ctrl-r-card-routing` (`dashboard-shell-host.js`) and `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` (`fragment_switch_read.go:17`) if those land concurrently.

## Prior Decisions

- 261212-bug-session-switch-responsiveness-and-deferred-hydration (2026-12-13, Result): "Commit `2df2264598`. The contract fixtures were locked together with their implementations: `86e19f338d` covers `?marks=0` and `/fs/git-marks`, and `955f409eb6` covers switch-read and envelope parity." — bearing: constrains
- df9674b758 (2026-12-13, commit): "T0 compatibility: frontend-only runtime changes preserve existing daemon APIs and persisted data; additive swapped.reason is ignored by older shells and new shells accept its absence." — bearing: constrains
- 86e19f338d (2026-12-12, commit): "Contract 1 is T0 additive: marks=0 skips both Git admission and all Git commands; omitted/nonzero marks retain byte-identical listing JSON." — bearing: constrains
- 0e293eb6fe (2026-12-04, commit): "Owner directive (2292)=a: on daemon swap (ev.id !== mine OR restarted bootId change), force page reload automatically while reusing dirty-input deferral, showing a visible top #dash-banner" — bearing: constrains
- 261202-feat-ws-dashboard-loaf-swap-stream-perf (2026-12-02, commit): "261202-feat-ws-dashboard-loaf-swap-stream-perf: owner decision2014=a limits this cycle to Phase1 P0/P1; Phase2 topic hydration and resize cascades remain open." — bearing: supports
- 261128-feat-ws-dashboard-always-open-gallery-and-ticketmap (2026-11-28, commit): "Implemented Phase 1 of 261128-feat-ws-dashboard-always-open-gallery-and-ticketmap (T0 transparent): always-open #bgal docking gallery (4-column >=1600px !tabs, narrow overlay <1600px or tabs)" — bearing: constrains
- 261120-feat-ws-dashboard-ticket-map-view (2026-11-20, Result): "**Landed** (`5169291c6..4db08f3f0`): - `dashboard-ticketmap-geom.js` (`ticketMap.geom`): the pure part. It holds mulberry32, the layout and iteration scaling, the hull, `inPoly`" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/{fragment_route.go,fragment_switch_read.go,stream_render.go,server_timing.go,plan_usage.go,plan_usage_probe.go,fs_git_marks_cache.go,fs_git_marks.go,fs_routes.go}`, `agents-plugin-tool/internal/wsdashboard/assets/{dashboard-shell-host.js,dashboard-ticketmap.js,dashboard-ticketmap-geom.js,dashboard-ticketmap-graph.js,dashboard-board.js,dashboard-session-swap.js}`, `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` |
| scope.surface | cross-module | Coordinates Go HTTP routes (`/fragment`, `/rail/usage`, `/s/{session}/fs/git-marks`), dashboard shell/ticketmap/board/session-swap assets, and `wswhiteboard/assets/stream.js` while preserving existing JSON/event contracts |
| scope.new_public_symbol | no | Modifies internal handlers, caches, classic JS helpers, and `Server-Timing` diagnostics without introducing new public Go/TS/window APIs |
| scope.new_type_contract | no | Preserves existing JSON, SSE, `planUsageEntry`, `fsGitMarksAnswer`, and `/fragment` wire shapes per T0 verdict |
| scope.test_surface | existing | Extends existing `fragment_route_test.go`, `fragment_switch_read_test.go`, `plan_usage_probe_test.go`, `fs_git_marks_test.go`, `fs_git_marks_invalidation_test.go`, `session_swap_cancel_fallback_test.go`, `testdata/session-swap-cancel-fallback.test.cjs`, `testdata/ticketmap-graph.test.cjs`, `testdata/ticketmap-state.test.cjs`, `wswhiteboard/stream_script_test.go`, `wswhiteboard/testdata/stream-hydrate.test.cjs`, and targeted browser tests |
| complexity.reuse_points | confirmed | Reuses `sessionAbort` (`dashboard-session-scope.js`), `wsPrepareCancelLeave` (`dashboard-session-swap.js`), `beginServerTiming`/`ServerTiming` (`server_timing.go`), `planUsageEntry.Pending` (`plan_usage.go:45`), `fsGitMarksCache` (`fs_git_marks_cache.go`), and `MEASURE_BUDGET`/`measureGrant` (`wswhiteboard/assets/stream.js`) |
| complexity.side_effect_risk | high | Changes session-swap cancellation/fallback races, background probe concurrency on `/rail/usage`, git-marks cache invalidation/staleness, async Ticket Map layout, and yielded hidden-tab reveal ordering |
| risk.correctness | high | Aborted `/fragment` vs full-frame fallback races, cold-start usage state transitions, git-marks auth-before-cache/write-invalidation parity, Ticket Map deterministic layout/selection, and interleaved SSE ordering across `showRegions` yield |
| risk.fit | moderate | Must preserve `wsdashboard` asset size limits, `internal/frontendcontract` `DebtCeiling`, Sweep 17 board residency/panel-freeze boundaries, and Sweep 18 GPU/conv-motion boundaries |
| risk.test | moderate | Requires fast Go unit/cache/route tests, `npm run --prefix frontend verify`, pure-Node VM tests, and targeted latency/LoAF trace evidence without unfiltered `-tags browser` sweeps |
| risk.security_or_contract | moderate | Must keep auth-before-cache in `handleFSGitMarks`, viewer/origin checks on `/rail/usage`, `Server-Timing` diagnostic accuracy, and strict T0 wire/store preservation |

## Phases

### Phase 1: Backend latency

Capture the same-workload pre-edit baseline for all four paths before implementation. Bound server-side interactive work through cancellation, cache reuse, and background probes; preserve diagnostics:

- `/fragment`: implement request-scoped flight-wait and switch-source cancellation per (4716), retiring the unconditional waiter block in `wsdashboard/stream_render.go:waitRenderFlight`. Preserve shared producers for other viewers, existing error handling, and timing for lock, flight, source, render, and envelope work. No independent server deadline, new 503, or uncached duplicate render. The existing 4 s shell timeout and client cancellation/fallback coupling (4691) belong to Phase 2; Phase 1 implements only server cancellation.
- `/rail/usage`: implement (4693)/(4717) for ordinary and forced cold GETs, removing the inline cold `s.query(ctx, force)` branch in `plan_usage_probe.go:refresh`. Use the existing Pending field and polling delivery, one store-lifetime background probe, shutdown cancellation/join, slot-generation guards, and the updated completion-barrier tests. Apply (4721): Pending stays response-only, currentUsage retains pending semantics, and TestPlanUsageNoValueBlocksOnProbe becomes a blocked-transport immediate-Pending/next-poll completion test.
- `/fs/git-marks`: implement (4694)/(4718) by replacing expiry-only purge/synchronous stale loading in `fs_git_marks_cache.go:get/purge` with bounded stale-while-revalidate. Preserve 64 entries/4 MiB, authorization before lookup, generation-fenced write/Git invalidation, 1 s refresh eligibility / 3 s repository hard age / 1 s negative TTL. Cold or hard-expired requests may join a cancellable single per-key/per-generation load; coalesce directory and subprocess work inside that load. External mutations remain TTL-discovered. Report cold/hard-expired latency separately from warm/stale responses. Apply (4722) to the cache expiry/bounds test using a fake clock and synchronized loader counters.

Deferred to Phase 2: browser swap scheduling, Ticket Map activation/layout, and
hidden-tab reveal scheduling. Do not alter Sweep 17's board residency/panel
freeze contracts or Sweep 18's GPU compositing/conv-motion contracts.

Verification boundary: add focused route/cache tests for cold, warm, stale,
cancelled, invalidated, and pending states. New or modified Go tests use
`wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline` for positive
waits; use fake clocks or `ShortTimeoutContext`/`ShortTimeoutTimer` (at most 2 s)
for timeout-error paths, and a causal barrier or an adjacent
`// testwait:allow-negative <reason>` only for irreducible negative checks. Do
not add raw sleeps/timers, arbitrary positive `WaitFor`/`Deadline`, or baseline
rows. Run focused tests first, then the applicable fast untagged Go checks.

### Result (e4f342562f) - 2026-12-16

- Fragment waiters now leave on request cancellation. Switch reads check cancellation between stages and before publication. Shared producers continue for other viewers. Mutex acquisition, individual source reads, template execution, encoding and compression still finish their current operation.
- Ordinary and forced cold usage polls return response-only Pending while one store-owned probe runs. Shutdown cancels and joins probes. Slot revision and credential checks guard publication. No wire or store change (T0).
- Git marks retain the 64-entry, 4 MiB limits and 1/3 s refresh/hard ages (negative TTL 1 s). Authorized callers coalesce enumeration and Git by key and generation. Writes fence publication on entry and release. Both single-pass reviews identified detached worker lifetime. Repair b93ac9fa6d limits the daemon to four workers across generations, cancels Git and drains on shutdown. Cold callers wait cancellably at capacity. Stale callers return immediately. Filesystem calls may run until the shutdown deadline. The minor concern about a missing lifetime context applies only to hand-built usage stores outside production constructors.
- Verification on darwin/arm64, Go 1.23.12, passed 114 focused dashboard tests, four wait/Windows guards, 11 targeted race tests and five race repetitions of all six Git cache tests. d65dac643b makes cancelled file search supply its own cancelled context. The initially failing companion SSE case passed three isolated runs. Untagged packages passed with 3,625 dashboard and 1,032 whiteboard top-level passes, 8 and 6 fixture/opt-in skips respectively, zero warnings. The dashboard rerun used a 25-minute package timeout after reaching the default 10-minute limit.
- Same-workload TestDashboardLatencyTrace (e77d19606a baseline, d65dac643b result, SHA-256 32 MiB hold). Warm live fragment handler 19.352 to 0.111 ms, cancel-to-return 19.279 to 0.028 ms, two renders to one, existing 503 path before release. Cold usage 42.304 to 33.159 ms, one fake probe, Pending false to true before release, then 41% on completion.
- Local Git Trace2, fake clock 0/0/2/5 s (cold/warm/eligible/hard). Handler ms 33.456/0.438/0.336/34.505 to 35.751/0.354/0.310/39.162. Processes 3/0/0/3 to 3/0/3/3. Stale refresh settled at 36.657 ms. Bytes 267/267/267/289 to 267/267/289/289, one entry, zero evictions. Native Windows measurements remain unrun because this host has no configured Windows profile.
- Chromium 159, 1440×960, reduced motion. TestDashboardLatencyBrowser (c78b9148ef baseline, d65dac643b result), graph 333ded9e6bb226a5, 179 nodes. Cold dock, same-hash Refresh and reveal (16 topics × 48 updates, 40 messages) respectively had max frame ms 154.9/146.5/163.2 to 148.8/154.1/168, one LoAF each at 174.9/150.1/139 to 184.5/158.7/141.5 ms, forced layouts 9/6/20 to 8/6/20. Board and entries both applied in frame 0. TestSessionSwapLoafBrowser (36 topics, 90 history) had 11 to 8 LoAFs, max 227.1 to 231.1 ms and 325 to 317 forced layouts, with anchors retained. Timings are diagnostic samples.

### Phase 2: Frontend jank

Remove synchronous swap/reveal stalls without changing visible behavior:

- Shell session swap: implement (4691)/(4716) on the client, retiring competing fragment/full-frame timeout paths in `dashboard-shell-host.js` and `dashboard-session-swap.js`. Cancel the in-flight request at the existing 4 s timeout, discard late generations, and admit only one fallback load while preserving drafts/anchors.
- Ticket Map View C: implement (4692)/(4719), replacing eager synchronous `loaded -> tmDerive -> v.render -> settle` work with visible/open activation (including the default-selected dock), deterministic cancellable main-thread chunks, batched geometry reads, and one payload-hash derive/layout cache entry per mounted map. No new Worker; fence obsolete completions and dispose retained data with the mount. Apply (4726) to focus/show/filter/fit/Refresh so only the current completed layout is published through the existing document scheduler.
- Hidden-tab reveal: implement (4695)/(4720), replacing synchronous bulk `showRegions` draining through the existing pendingRegions latest-per-name admission queue per (4725), preserving mode/reconnect barriers and single-region synchronous contracts and a yield between board and entries. Discard stale session generations, rehold unapplied work if hidden again, and replace count-only fold measurement admission with a 4 ms per-rAF plus 64-measurement cap; do not start automatic measurement while hidden. Apply (4723): retain explicit paused/starved owner-load completion without rAF and its stream-hydrate regression coverage. Apply (4724) across stream.js progressBatch and stream-hydrate.js fillBatch with one elapsed/count budget and a same-frame fake-clock test.

Deferred: new visual features, changes to event/JSON contracts, broad board
residency policy, panel freeze behavior, GPU compositing, and conversation
motion policy owned by Sweeps 17 and 18.

Verification boundary: run the frontend build and `npm run --prefix frontend
verify`, generated package-asset parity, the static frontend source contract,
and focused VM/browser-contract tests for the changed assets. Use inherited
shared JS/TS wait helpers (`waitUntil`, `waitBudgetMs`, `suiteBudgetMs`, and
`shortTimeoutMs`) rather than fixed per-test timeouts or sleeps. Run only
targeted browser tests when they explicitly verify this latency/frame-budget
contract; do not run unfiltered dashboard/whiteboard browser sweeps.

### Result (af418a7f45) - 2026-12-16

- Session swap keeps the 4 s deadline. The shell invalidates the frame generation and aborts the active fragment including JSON parsing before waiting for drafts. A claimed frame fallback suppresses a duplicate navigation. No wire changes.
- Ticket Map activates only for an open modal or visible selected dock, including the default selection. One payload hash retains one derived graph and immutable settled layout per mount. Resumable deterministic geometry, batched viewport reads and detached SVG staging fence partial or obsolete publication. Five direct animation-frame allowances retired. Chromium caught early modal expansion during dock entry and stale Ego Ring centering during inspector resize. b21e4ec3a5 and 68c0cc6905 fixed both with VM coverage.
- Multi-region reveals use the existing ordered live queue, one name per frame. Repeated visibility events cannot flush remaining work. Single reveals and explicit barriers remain synchronous. Automatic history reads share 4 ms and 64 reads per frame. One indivisible read may overrun. Explicit loads keep their watchdog. Restored membership alone grants no exemption. No changes to board residency or motion policy.
- Timing on darwin/arm64, Go 1.23.12, same workloads as Phase 1. Fragment handler 0.120 ms, cancel-to-return 0.033 ms before release, one render. Usage 28.003 ms, one pending probe then 41%. Git cold/warm/eligible/hard handler ms 34.134/0.361/0.360/34.125, background settlement 32.026 ms. Processes 3/0/3/3, bytes 267/267/289/289, one entry and zero evictions. No Windows execution profile available.
- TestSessionSwapLoafBrowser intermittently sampled five startup Mermaid blocks before their heights grew by 160 px and jumped topics while five nearby bodies awaited mounting. The same failures reproduced in 3/4 runs with all nine pre-Phase 2 assets embedded via Go overlay. af418a7f45 synchronizes on render and mount completion, retaining all thresholds. Three runs per version then passed. Board offset remained 319 px, history shifted 0.47 px, retained topics 20 to 18. Baseline LoAF count/max ms/forced layouts for three runs were 8/233.4/333, 11/236.4/326, 9/237.4/323 and current 8/235/315, 9/229.4/309, 8/225.3/292.
- Chromium 159 on the same 179-node graph and reveal fixture, baseline c78b9148ef to af418a7f45 (exec_buddhism-graded-curled). Cold/Refresh/reveal wall ms 199.9/146.5/163.2 to 242.7/74.2/427.6, max frame ms 154.9/146.5/163.2 to 39.4/23.9/113.8. LoAF counts 1/1/1 to 1/0/2, max ms 174.9/150.1/139 to 52.8/0/87.1, forced layouts 9/6/20 to 9/1/75. Board and entries moved from frame 0 together to frames 0 and 1 with no held work left. Cold and reveal took longer to finish. A stack trace attributed 15 layouts to row reads and 45 to board and viewport work across the extra frames. A temporary eight-row speculative cap still took 15 frames and forced 77 layouts twice, so it was discarded. These single-host figures are diagnostic. TestTicketMapGraphBrowser passed the 170/300-ticket interaction and layout checks in both themes.
- Verification included 82 frontend bundles and package parity, 316 tests in 19 Node suites and 31 focused dashboard and whiteboard Go tests. Frontend verify passed TypeScript, 4,270 JS tests and contract checks. All 23 frontendcontract tests and four Go wait/Windows guards passed. No skips or warnings in these runs.
- Single-pass independent correctness and performance reviews of aedd6ba228..af418a7f45 found no actionable defects. The initial diagnostic run mounted 30 folds while the final comparison and baseline each mounted 15. The longer reveal time and extra layouts remain a measured tradeoff. No live daemon mutations or unrestricted browser or backend race sweeps.

## Verification Plan

The timestamped trace figures above are owner-supplied diagnostic evidence, not independently reproduced checkout measurements. The v0.55.9 cut is a queue-placement reference, not the current manifest version; this work does not block that cut. Capture the reproducible same-workload baseline before Phase 1 edits and the result after each phase; preserve workload and cache-state labels for comparison.

Acceptance evidence must include before/after trace measurements for the four
named paths, including server latency, LoAF/frame duration, forced-layout count,
and the relevant cache/probe state. Report cache bytes/entries/evictions and
Git subprocess counts for representative Windows cold/warm/stale cases, and
show that existing drafts, selections, anchors, hidden-tab ordering, and
authorization remain intact.

Verification commands must remain host-neutral: use local `ws/exec.locked`
without a machine-specific profile, or discover a configured profile through
`ws/config.get(key: "exec.lock_profiles")`; never hardcode a machine-specific
profile name in this ticket or its commands. The final implementation should record
unrun broad or opt-in gates under `omitted:` rather than claiming them passed.

Concrete fast verification commands (from `agents-plugin-tool/` unless noted; run heavy work through the host-neutral locked runner above):

- Phase 1 focused routes/probes/cache: `go test ./internal/wsdashboard -run 'Test(Fragment|SessionSwitch|PlanUsage|FSGitMarks)' -count=1`, then `go test ./internal/wsdashboard ./internal/wswhiteboard` (untagged).
- Phase 2 build and frontend checks: `node frontend/build.mjs --install`; `npm run --prefix frontend verify`; `go test ./internal/frontendcontract`.
- Both phases' wait/static guards: `go test ./internal/wstestutil -run 'Test(TestwaitRatchet|WindowsTestStaticGuards)' -count=1`.
- Generated package parity from repository root: `python agents-plugin-tool/scripts/generate-package-assets.py --check` (use the host's configured Python executable).
- Run the relevant pure-Node files named in Route Facts directly with `node <testdata-file>` when frontend verify does not cover them; run opt-in browser tests only with an explicit selected test name and record trace/capture artifacts and before/after measurements.
