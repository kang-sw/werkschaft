---
title: "화이트보드 실시간 인플레이스 갱신과 읽기 위치 보존 및 도착 모션"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
blocked-by:
  - 261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak
  - 261215-refactor-board-rail-scroll-scheduler-migration
related:
  261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag: superseded and absorbed here per (5250)=a
  261213-feat-frontend-composite-accumulation-budget-gate: owns calibrated composite acceptance budgets
  261216-bug-board-palette-hydration-and-ime-typing-jank: preserve narrowed Track 1 fixes; coordinate overlapping integration files
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7b0b71e32f6b566a
sage-review-completeness-reviewed: 7b0b71e32f6b566a
---

# Whiteboard Realtime In-Place Updates, Reading Anchors, and Arrival Motion

## Background

Extend the existing JSON delta and keyed DOM patcher so unrelated arrivals appear immediately while the user reads, selects text, or edits one item. Whole-topic pending holds currently prevent safe sibling updates; several explicit slow-path gates also route otherwise incremental changes through legacy replacement. Preserve drafts, Korean IME, text selection, interactive views, bounded residency, and restored history while reducing those fallbacks.

This is the owner-approved visible interaction extension to the structural-performance epic, not authority to relax that epic's residency, invisible restoration, scheduler, or hidden-work contracts. The superseded selection ticket's settled decisions and regression obligations are absorbed here; the owner-confirmed decisions below are part of this ticket's implementation contract.

## Verified Source Evidence

Evidence baseline: commit `b8a5e518f01e664811780d2ae2f5e3051395ab36`. Paths below are repository-relative; line references are evidence, not prescribed edit locations. Recheck them after prerequisite landings.

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:66-87` selects the JSON apply path in `prepareSwap`; `:204` calls `morphBoard` in the legacy path. `:22-37` exposes history fetch/range reads on the existing topic endpoint.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js:96-109` receives snapshots/deltas and marks order/removal changes slow; `:145-153` implements topic-wide editor/note checks. `:176-188` gates panel-version changes, `:197-211` applies read guards and falls back for changed virtual topics, and `:215-263` handles history/projection failures, canonical displayed baselines, and legacy swap. `:8` exposes existing patch/fallback/slow-reason counters suitable for before/after evidence.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js:463` defines `boardReadGuards`, and `:483` defines `boardStageSnap`. Coordinate these with the narrowed hydration/IME ticket: retain `wbUpdateSyncSteps` slice-scoped indexing with finally cleanup, scoped `boardJsonRetry` plus direct conflict-dismissal retry, descriptor-preserving staging with independent override properties, and single-pass `applySent(true)` across all four item classes.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:234` defines `virtualEvict`, `:930` defines `virtualHydrate`, and `:529` reads `wbHoldSelection`. Other readers remain at `dashboard-frames.js:335-339` and `dashboard-frame-cap.js:248` in the same asset directory. The older selection ticket's line numbers have drifted; audit production readers, writers, existence/truthiness checks, and test fixtures before retiring the flag.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js:309-332` contains `flush`/`frame` and scroll sampling; `agents-plugin-tool/internal/wswhiteboard/assets/rail.js:66-96` reads viewport/scroll geometry. The existing scheduler ticket explicitly owns these paths together with `dashboard-board-scroll.js`; a second independent scroll restoration mechanism would risk conflicting ownership.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js:970` dispatches existing `board-json-snapshot` / `board-json-delta` events. `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:111-139` owns range flights/currentness; `stream-hydrate.js:179` captures a scroll hold via `kit.keep`, and `stream-view.js:77-88` already splits reads/writes for scroll ownership. Preserve the dedicated D1/D2 repair across stream, stream-lazy, stream-navigation, stream-hold, and related lifecycle fragments rather than duplicating it.
- Existing regression surfaces include `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs`, `board-virtualize.test.cjs:30,276-290` (protection/selection), `selection-capture.browser.cjs:85-101` (actual frame selection reports), `board-json-live.browser.cjs:579-592` (delta arrival and interactive state), and `wbupdate-virtualstore-perf.test.cjs:1048-1051` (unchanged selection writes). These are starting points, not evidence that the new contracts already pass.
- Extend the existing typed patcher under `agents-plugin-tool/frontend/src/board-json/`, including `protect.ts`, rather than introducing a parallel renderer. Relevant visual surfaces include `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css` and `page-stream.css`; `stream-view.js` is viewport/history infrastructure and must not be mistaken for the complete interactive `<ws:view>` state owner.

- Baseline relation status: parent epic is todo; both hard blockers are todo; the composite budget gate and narrowed hydration/IME fix are done; the absorbed selection ticket is dropped. The epic's Cross-Child Decisions retain invisible restoration (3776), protected-residency exhaustion (3744), and optional classic delivery (3751/3753). Its no-visible-UX-change rule and four-child inventory have not yet been updated to describe this owner-approved extension.
- Landed composite gate: `agents-plugin-tool/internal/wsdashboard/composite_budget_browser_test.go` defines `TestCompositeAccumulationBudgetBrowser` and `TestCompositeClassifierCases`. Frozen input is `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json`; assertions are in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs`, with phase/stack attribution in `agents-plugin-tool/internal/wsdashboard/testdata/composite-classify.cjs`. In `composite-budget.browser.cjs:171-206`, nested gesture-loop layouts count against board/rail work. Scheduler writes and unknown phases get no read-pass allowance. Deferred-file, gesture and site-specific classification still applies before unmatched layouts reach the hard-zero check. No new forced layouts are allowed.
- Baseline ceilings (exact JSON keys; `*Bytes` in bytes, `plateauTolerance` as a ratio, layout/frame durations in ms, remaining values in counts): `connectedPeak` = 22000, `plateauTolerance` = 0.03, `templateNodes` = 0, `unexplainedNodes` = 70000, `unexplainedGrowth` = 10000, `docFrames` = 2, `boardCacheBytes` = 950000, `boardCacheEntries` = 11, `conversationCacheBytes` = 620000, `conversationCacheEntries` = 270, `nonDroppableBytes` = 128000, `retraversalLoading` = 8, `schedulerReadPassFlush` = 1, `bcolSchedulerFlush` = 32, `ambientRefitFlush` = 2, `boardRailForced` = 26, `bcolNonDeferredForced` = 12, `convoScrollForced` = 14, `maxLayoutMs` = 5, `scrollLayoutMs` = 60, `hiddenTimers` = 0, `wakeFrames` = 5, `optedInMinRaf` = 60, `optedInMaxFrameMs` = 50, `optedInFrameMsPerWindow` = 300, `idleTimers` = 14, `idleRaf` = 1, `switchForced` = 135. These are landed baseline allowances, not permission to relax them after prerequisite burn-down.
- Baseline ratchet ownership: `bcolSchedulerFlush`, `boardRailForced`, `bcolNonDeferredForced`, and `ambientRefitFlush` belong to the board/rail scheduler prerequisite; `convoScrollForced` belongs to `261216-refactor-convo-scroll-read-write-phase-split` (todo, related budget owner). D1/D2 owns `retraversalLoading` and the (5270)=a interim `unexplainedNodes` / `unexplainedGrowth` caps, whose recorded targets are 12200 / 650, respectively. The D1/D2 prerequisite owns final acceptance under (5429). Use its landed limits and focused leak checks when implementing this ticket.
- Assertion boundaries: the driver checks every measured cycle against cycle 0's connected peak plus 3%, positive renderer coverage, zero template and transition nodes after settle, cache bounds, and loading states. Node-growth assertions subtract consecutive settled unexplained-node counts; listener counts and redundant history requests are diagnostics, not standalone zero/flat assertions. D1/D2's stronger product guarantees require focused verification. Hidden windows require zero rAF/timer callbacks; opted-out visible cosmetic leases require zero work, with only the attributed bottom-bar refit allowance. The visible opted-in companion budget does not exempt arrival motion.

## Decisions

- (5428) Apply the parent epic’s no-visible-change restriction to its four structural children. This later extension has explicit visible behavior in (5027), (5252), (5253) and (5254). Retain the epic’s scheduler, protected residency, invisible restoration, hidden-work and T0 contracts. No change to the epic’s closure criteria.

- **(5026)=a — Owner confirmed:** Extend the existing JSON delta + keyed patcher as a pure-frontend **T0** integrated plan, cooperating with overlapping todo tickets. No backend wire-protocol rewrite here. Evaluate finer backend delta granularity later only if post-landing measurements prove topic-payload transport remains a bottleneck. Rejected: preemptively replacing the backend transport.
- **(5027)=a — Owner confirmed:** While reading older history, hold viewport drift to **<= 1px**, show an unread count pill, and never steal scroll. Smooth-follow new arrivals only when already at the live tail. New entries get a one-shot approximately **0.2s** fade/subtle slide; modified cards get approximately **0.5s** tonal highlighting. Animate **opacity/transform only**, with zero forced layout and zero persistent RAF/animation loops. Single-arrival micro-particles use **3-5 dots** and are automatically suppressed under reduced motion, bulk restore, and reconnect.
- **Absorbed settled decisions from `261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag` per (5250)=a:** `(4701)=a` pairs selection/scroll diagnosis with already-landed whitescreen recovery; `(4703)=a` limits work to measured real-impact fixes and defers speculative VRM migration/file splits/giant-row splits; `(4766)=ok` permits bounded coalescing or selection-safe patching and requires dead-flag resolution, rejecting unguarded morphs and indefinite suppression; `(4767)=ok` requires unit/browser live WebSocket selection and release regressions under unified waits; `(4768)=ok` preserves pure T0, stop-and-re-grade, post-v0.55.9 ordering, manuals, and host-neutral verification. All of their regression obligations are carried into this ticket's phases and verification.
- **Verified prerequisite:** `(4940)=a` assigns D1 range-refetch loss and D2 detached DOM/listener leaks to `261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak`. Keep it as a hard `blocked-by:`; this ticket preserves its guarantees once landed (pending 261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak).
- (5429)=A Inherit the D1/D2 prerequisite’s combined acceptance. Keep `unexplainedNodes <= 12200` and `unexplainedGrowth <= 650` alongside zero growth of retained affected roots and listeners after GC, zero redundant within-budget requests and zero re-traversal loading states. Rejected: requiring zero aggregate renderer growth would conflict with (5270)=a and introduce unrelated renderer noise.
- **(5250)=a — Owner confirmed:** Absorb `261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag`'s settled decisions `(4701)=a`, `(4703)=a`, `(4766)=ok`, `(4767)=ok`, and `(4768)=ok`, together with all regression obligations, into this ticket and drop it with a supersession link. Rejected: keeping the selection ticket as a separate sequenced item.
- **(5251)=a — Owner confirmed:** Make `261215-refactor-board-rail-scroll-scheduler-migration` a hard `blocked-by:` prerequisite so scroll measurement and anchor ownership are unified before Phase 3. Rejected: retaining it as `related:` only.
- **(5252)=a — Owner confirmed:** When an agent closes or supersedes an item the user is actively editing, preserve the user's draft with a copyable conflict notice and require explicit user copy/discard action before applying the remote closure to that item; never silently overwrite or auto-submit. Rejected: applying remote closure immediately with a separate detached recovery banner.
- **(5253)=a — Owner confirmed:** Across live `<ws:view>` updates, preserve valid keyed interactive state including tabs, toggles, and diagram selections; reset only targets removed or invalidated by content/view-kind changes and show a brief notice. Rejected: retaining an old-content snapshot until manual dismissal.
- **(5254)=a — Owner confirmed:** Ship single-arrival micro-particles (3-5 dots) enabled by default, with automatic suppression under `prefers-reduced-motion`, bulk restore, and reconnect, and no new persistent setting toggle. Rejected: adding a new settings toggle or leaving particles disabled by default until a later opt-in.
- **Directional compatibility verdict: T0 transparent.** Existing event readers are `dashboard-stream.js:970` and `dashboard-board-json.js:96-109`; existing optional-module/legacy fallback selection is `dashboard-board-json.js:41-80` and `dashboard-board.js:85-87`. New assets consume the same snapshots/deltas and endpoints and write only browser-local projection/interaction state; daemon writers and persisted formats remain unchanged. Old assets against the unchanged daemon continue their current rendering; new assets against the same protocol use existing inputs and retain module-unavailable legacy delivery. Old/new binaries read and write identical durable records; reopening new assets reconstructs from those same canonical inputs, with no migration or unknown durable fields to recover. Revalidate directionally against implementation before landing; any need for wire/store/config changes stops work for compatibility re-grading per `ai-docs/manuals/release-compatibility.md`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Keep repository-specific policy out of shipped strings.
- Preserve T0 as above: no backend endpoints, MCP/protocol fields, store migration, new persistent preference schema, or runtime Node dependency. New independent pure logic belongs in TypeScript; keep established classic integration and optional generated-module/no-Node delivery.
- Use one per-document scheduler with Read -> Compute -> Write; share geometry snapshots, bound work, reject stale generations, and cancel by owner on teardown. Do not add raw scroll geometry reads, unbounded sweeps, persistent animation loops, or exemptions to the static/composite gates.
- Preserve D1: within-budget history restore has zero redundant topic refetches and no loading placeholders. Preserve D2: zero growth of retained affected roots and listeners after GC under (5429); do not retain removed view/card DOM to save state. Respect cache ceilings and protection leases.
- Match borderless Material tonal surfaces and canonical tokens; tonal highlights use a static wash whose opacity changes, not animated background/shadow/filter/geometry.
- Unified waits per testing/frontend manuals: condition-based waits and inherited helper budgets only; no `page.waitForTimeout`, fixed per-test timeout literals, `node:test { timeout }` literals, or `time.Sleep`. Modified tests run independently. Go support tests use `wstestutil.Wait*` and applicable static guards; no new baseline exceptions.
- Host-neutral verification under `(3909)=a`: inspect `exec.lock_profiles` via `ws/config.get`; use the configured offload profile when appropriate, or local `ws/exec.locked` with profile omitted when none exists. Do not encode machine-specific profiles.
- Do not absorb scheduler migration, D1/D2 repairs, palette search cancellation, or daemon search API work. Rebase the implementation plan on their actual landed behavior through the normal integration workflow; this drafting task authorizes no rebase/merge.

## Prior Decisions

- b8a5e518f0 (2026-12-17, commit): "batch-promote 3 realtime-inplace tickets to ready/." — bearing: supports
- 261216-bug-board-palette-hydration-and-ime-typing-jank (2026-12-16, commit): "Staging copies topic descriptors and defines overrides as own data properties" — bearing: constrains
- 261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag (2026-12-16, Resolution): "Superseded and absorbed by 261216-feat-whiteboard-realtime-inplace-update-and-motion per Owner decision (5250)=a" — bearing: supports
- 21342c2653 (2026-12-17, commit): "pageSettle returns a write closure (or null)" — bearing: constrains
- 39411b4650 (2026-12-15, commit): "Keep cold filter overflow separate from explicit navigation and manual demand." — bearing: constrains
- 7bfac5282e (2026-12-12, commit): "Owner-confirmed requirements (3650)-(3652)=a: open topics only" — bearing: constrains
- 19bbaa86e8 (2026-12-11, commit): "Validated incoming snapshots, deltas, and content_dict fragments" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | board-json TypeScript, dashboard integration, whiteboard CSS and tests |
| scope.surface | cross-module | Dashboard patching and whiteboard history/frame ownership |
| scope.new_public_symbol | no | Existing JSON events and endpoints retained |
| scope.new_type_contract | unknown | Partial held revisions and keyed view state have no settled signature |
| scope.test_surface | existing | Existing board-json-live, selection-capture and composite fixtures |
| complexity.reuse_points | confirmed | Existing keyed patcher, protect.ts and wsLayoutScheduler |
| complexity.side_effect_risk | high | Partial updates interact with drafts, selection and eviction |
| risk.correctness | high | Stale tail intent or partial revision bookkeeping can lose input or position |
| risk.fit | moderate | Visible interaction changes must preserve the structural contracts in (5428) |
| risk.test | high | Real IME, frame selections, GC and motion require browser evidence |
| risk.security_or_contract | moderate | T0 requires unchanged wire/store and preserved frame lifecycle |

## Phases

### Phase 1: Minimal interaction protection and draft conflicts

Replace whole-topic holds behind the pending pill with protection of only affected card/editor nodes owning active focus, Korean IME composition, non-collapsed drag selection (including frame selection), open note, or draft input. Safe siblings continue applying immediately. If remote edits or closure touch that exact item, retain user input, expose a copyable conflict notice, and require the user to explicitly copy or discard the draft before applying the remote closure; never silently overwrite or auto-submit it.

Preserve bounded coalescing and guaranteed release on selection collapse, composition end, focus/note completion, and owner disposal; an unsaved draft remains protected rather than being discarded by a time limit. Resolve all dead `wbHoldSelection` readers/fixtures against real protection ownership without weakening residency/frame-cap rules. Preserve every absorbed selection regression obligation.

Verify isolated unit and focused browser cases for live WebSocket topic/panel updates during selections, same-item versus sibling edits, IME, note/draft conflicts, collapse/release, latest-revision flush, and no-selection behavior. Assert node identity, exact draft/selection text and no unbounded pending growth. Do not add motion in this phase.

### Result (149d97be85) - 2026-12-17

The keyed patcher retains the affected interaction and coalesces its latest revision. Frame and host selections, composition, open notes and drafts share protection with eviction and frame-cap checks. A changed or settled draft requires explicit Copy or Discard. The item anchor stays unique until settlement. Metadata no longer rebinds hydrated history.

- Verification from `agents-plugin-tool/` exited 0. `npm run --prefix frontend typecheck` and `node --test frontend/src/board-json/*.test.ts internal/wsdashboard/testdata/{board-home-ack,board-anchor,board-stub,board-scroll-update-boundary,frame-cap,session-reset-retention,board-virtualize,wbupdate-virtualstore-perf}.test.cjs` passed with 262 tests, zero skips and zero warnings. `node frontend/build.mjs --install` built 88 bundles with one existing remote-chat.mjs size warning.
- `go test -v -tags browser -count=1 -timeout 25m -run '^(TestBoardJSONRichBrowser|TestBoardJSONLiveBrowser|TestBoardJSONPatcherBrowser|TestSelectionCaptureBrowser)$' ./internal/wsdashboard` passed with no skips or warnings on the isolated dashboard at 149d97be85. Rich logged 54 fixture HTTP errors across ancillary routes and one topic request, no page error. Host and panel selections survived five updates with one pending topic and one release. Both transports showed one composition commit retry, no submissions and zero held/release reads. The deep-link fixture waits for quiet navigation including IDLE, then asserts zero metadata layout reads. Panel version baseline was one counted fallback.
- Visual evidence in `/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/wb-realtime-kugjkhr0/board-{host-selection,panel-selection,korean-ime,conflict,copy-denied,copy-applied}.png`. The test server uses worktree assets without a shared daemon swap.
- omitted: Integrated package parity, static checks, composite gate and independent review run after all four phases.

### Phase 2: Immediate keyed updates and reduced legacy replacement

Depends on Phase 1's landed protection contract. Apply non-protected logs, replies, items, answers, and headers on arrival through the existing keyed patcher, without waiting for the pending pill. Extend existing panel-version transitions, topic reorder, and virtual topic-header updates in place; maintain canonical/displayed revisions correctly when only some nodes are held. Preserve connected frame lifecycle, loaded ranges, and detached-flight disposal from the D1/D2 prerequisite.

Use existing reason counters to compare the same fixture before/after. Require zero legacy full-topic replacements for the three newly supported cases when their projections are valid; retain validated fallback for genuinely unsupported/malformed projections and prove it does not reapply already-patched topics. Verify stale/duplicate deltas, mixed protected/safe updates, restore, reordered topics, panel history, and virtual header updates with DOM-operation counts and D1/D2 checks. Transport optimization remains deferred.

### Result (c7671aa38e) - 2026-12-17

Keyed panel versions retain the connected sheet and historical links through frame promotion. Topic permutations move connected nodes around docked slots. Virtual headers advance the matching cached revision while retaining loaded ranges. Older optional modules missing the new transition hooks use legacy delivery. A mixed fallback leaves already patched topics alone.

- The same two-topic adapter fixture against da99229269 and the current code measured one slow call and one corresponding reason each for panelVersion, order and virtual before, zero each after. Keyed mutations were 4, 0 and 1 respectively, with one placement plan. The held panel and updated sibling converged on one retry. Three cached rows, disclosure and range returned without a stub request.
- Phase 1's typecheck, build and Node selectors exited 0, 268 tests, zero skips, one existing remote-chat.mjs build size warning. Targeted `go test -v -tags browser -count=1 -timeout 25m -run` filters in `./internal/wsdashboard` passed for `TestBoardJSONLiveBrowser|TestBoardJSONPatcherBrowser|TestSelectionCaptureBrowser|TestBoardPanelFrameReuseBrowser|TestCompositeRetentionBrowser`, `TestBoardJSONRichBrowser|TestBoardHistoryGapRewriteBrowser` and `TestBoardFrameBands|TestBoardTopicResizeKeepsTheView|TestBoardEntryFrameBridgeStaysNarrow|TestBoardEntryFrameHeightsAreIndependent|TestBoardKeepsUnchangedEntryFrames|TestBoardJSONClientTranslationSubset`, with no warnings or skips. The frame fixture now supplies the closed-topic navigation map. The isolated dashboard retained e5 with 20 mutations, one patch and no reloads, fallback or pending work. Reorder moved one topic. Only the malformed topic fell back. Rich logged 60 HTTP diagnostics (59 ancillary, one topic) and zero page errors. The retention microfixture passed clean and deliberately retained root/listener cases.
- omitted: The integrated composite D1/D2 gate, parity, broad frontend verification and review follow Phase 4.

### Phase 3: Shared anchor transaction and interactive view state

Depends on Phases 1-2 and the hard `blocked-by:` prerequisite `261215-refactor-board-rail-scroll-scheduler-migration`; the scheduler migration must unify scroll measurement and anchor ownership before this phase. Share one scroll-anchor transaction across keyed and fallback paths, cooperating with `wsLayoutScheduler` and existing board/rail ownership rather than applying duplicate scroll corrections. Capture reading/tail intent before mutation; restore at <= 1px drift while reading history and show an unread count pill without forced navigation. Only pre-update live-tail readers smooth-follow arrivals. Preserve valid keyed `<ws:view>` tabs, toggles, and diagram selections through stable identities; reset only targets removed or invalidated by content/view-kind changes and show a brief notice.

Verify keyed, fallback, mixed, virtual restore, reorder, panel resize, and arrival-during-wheel/drag paths. Include multiple arrivals and user movement during a scheduled update so stale tail intent cannot steal scroll. Assert drift numerically, unread behavior, smooth-tail eligibility, and view state on real browser surfaces; use bounded scalar state with teardown, not detached DOM caches.

### Phase 4: Budget-compliant arrival motion

Depends on Phase 3's stable placement and anchor ownership. Implement (5027) one-shot entry fade/subtle slide and modified-card tonal highlight with opacity/transform only. Single-arrival micro-particles are enabled by default and capped at 3-5 dots; suppress them automatically for `prefers-reduced-motion`, bulk restore, and reconnect, without adding a persistent setting toggle. Reduced-motion presentation remains usable without arrival movement.

Verify no new forced layout, no persistent RAF/animation loops, no leaked compositor layers or effect DOM/listeners after completion/cancellation, and zero cosmetic work after hiding/eviction/disposal. Exercise burst arrivals, reconnect, bulk restoration, theme variants, reduced motion, and session A -> B -> A. Pass the post-prerequisite budgets and focused (5429) checks without weakening ceilings or borrowing the VRM exemption.

## Verification and Completion

Implementation verification (not performed by this drafting task):

- From `agents-plugin-tool/`, run `node frontend/build.mjs --install` and `npm run --prefix frontend verify` (typecheck, unit, standalone Node suites and static frontend contract), then `python3 scripts/generate-package-assets.py` and `python3 scripts/generate-package-assets.py --check` for package parity. Generated bundles stay ignored.
- Run focused changed-module unit/VM tests, including the existing board-scroll, virtualizer, keyed patcher, and wbupdate fixtures above. Run applicable Go support/static guards if their surface changes; avoid duplicating static checks already run by verify.
- This ticket explicitly opts into targeted browser repro/quantitative gates for selection survival, <= 1px drift, view-state retention, fallback counts and composite motion/lifecycle budgets. Resolve exact Go test filters from the landed wrappers at implementation time; use `go test -tags browser -run '<specific-test>'` for the affected package only. Never run unfiltered browser package sweeps.
- For the composite gate specifically, use the host-neutral command from the module root: `WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE="<resolved module directory>" go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard`, through `ws/exec.locked` with `exclusive: true`; discover any calibration profile through `exec.lock_profiles`. Calibration mode cannot substitute for acceptance.
- Follow FE-first live-source build/verification in `ai-docs/manuals/live-ui-workflow.md`; obtain its required approval before triggering a source swap. Capture live visual evidence for Korean IME, text selection, conflict copying, history anchoring/unread pill, tail following, and motion. Record daemon/asset identities, fixture size, counter deltas, observed drift, layers and post-GC lifecycle evidence.
- Each phase Result records commands, exit status, warnings, observed metrics, deviations, and unrun gates under `omitted:`. Independent review checks correctness and performance. Completion requires all four phase contracts and ODQ resolutions; do not claim an unrun browser/live gate passed.
