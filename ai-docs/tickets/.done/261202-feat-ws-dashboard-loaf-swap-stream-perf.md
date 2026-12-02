---
title: 대시보드 LoAF 성능: 세션 스왑·스트림 강제 리플로우 제거와 점진적 비동기 채움
related:
  261123-bug-ws-dashboard-webview-idle-cpu: follow-up to its Phase 2 stream-handler work and pending owner trace bar (1412); not a prerequisite
  261113-feat-ws-whiteboard-board-frontend-performance: prior art (lazy frame placeholders, paced mounts, keyed frame reuse, shared visibility observer, scripts/board-perf.mjs)
  261201-feat-ws-board-single-scroll-controller: constrains Decision 6 (BoardScroll is the single scroll writer); done
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a43d312a527adf71
sage-review-completeness-reviewed: a43d312a527adf71
completed: 2026-12-03
---

# Dashboard LoAF performance: remove session-swap and stream forced reflows, then fill progressively

## Background

An owner jank capture (`wsdashboard.jank.v1`, `thresholdMs: 400`, a 15m21s
window) recorded 10 major stalls and 263 minor Long Animation Frames. The owner
confirmed `(2007)=b` on 2026-12-02: fix the hotspots below in two phases.
Priority 1 is removing unnecessary computation and synchronous forced
reflows. Priority 2 is progressive rendering: a placeholder with a spinner
first, then a time-sliced asynchronous fill, including a fill on reaching
the bottom or on viewport reveal. The owner explicitly welcomes Priority 2.

Hotspots, attributed by the capture (script and forced style/layout are the
recorder's per-frame splits; `file:line` here is evidence from the capture's
source map, not an edit target):

- **P0 — session swap.** `dashboard-session-swap.js` `applySwapContent`,
  through `boardSeed` (`dashboard-board.js`), `bootSession`
  (`dashboard-lifecycle.js`) and `boardReadingCapture`
  (`dashboard-board-anchor.js`). Three major stalls (`kg5qqx-26`, `-25`,
  `-22`): 1,900.6 ms script and 1,583.3 ms forced style/layout. The worst
  single stall: 938.7 ms script, 822.2 ms forced style, 951.2 ms
  `blockingMs`.
- **P1 — WebSocket stream.** `dashboard-stream.js` `ws.onmessage` into
  `swap` (`dashboard-board.js`). 107 of 263 minor frames (40.7%), 17,484.1 ms
  in total, max 375.7 ms, max forced style 230.6 ms. 14 hits (291.1 ms) fall
  inside 4 major stalls. One 329 KB rail region swap took 54.9 ms.
- **P2 — topic history hydration.** `window.wbHistoryFetch`
  (`dashboard-board.js`) into the whiteboard history stream
  (`wswhiteboard/assets/stream.js` `progressBatch`, `hydrateWith`).
  `kg5qqx-23`: 305.8 ms, 254.2 ms forced style. The shared
  `Response.json.then` invoker pool: 60 frames, 12,812.7 ms, max forced
  style 244.9 ms.
- **P3 — initial load and resize cascades.** Initial boot `kg5qqx-24`:
  348.5 ms, 244.1 ms forced style. `anchorSize` + `freeOnCardResize`
  (`dashboard-board-scroll.js`) with `freePinSync` / `freeOffset`
  (`dashboard-board-free-canvas.js`): 181.7 ms, 157.7 ms forced style.
  `wsLayoutFlush` (`dashboard-layout-phase.js`): 18 minor LoAFs, 2,464.9 ms.
- **P4 — compositor/background (non-goal).** Five stalls `kg5qqx-17`..`-21`
  with `blockingMs: 0`; no script cause.

Source verification (2026-12-02, develop `074669fb9`) refined the capture:

- In the swap, `applySwapContent` writes each region's `innerHTML`, then
  `bindSession` ends with `boardSeed()`. `boardSeed` serializes the board's
  live `innerHTML` (just written from `a.regions.board.html`) and re-parses it
  through `boardInputFull` → `frag`. That is one serialization and one extra
  parse of the largest region per swap. `bootSession` then runs `bootBoard`
  (`restoreOpen`, `boardGestureInit`, `wbForm`, `bandBoard`,
  `mountFramesPaced`, `mountBoardOverview`, `boardRestoreReload`),
  `bootComposer`, `bootFormat` (`fmtTimes`, `mermaid`) and `bootScroll`. Then
  about 18 `onSessionBoot` hooks run (19 `onSessionBoot(` matches in 17
  `assets/dashboard-*.js` files, plus the definition in
  `dashboard-session-scope.js`; for example `auBootRows`, board-virtual,
  ticketmap, gitpage, workpanel, exec-hud, conv-motion), then
  `wbHistory.sweep`, then `wsLayoutFlush(true)`.
- `boardReadingCapture` reads `getBoundingClientRect` across a window of up
  to 17 cards (`first` through `first + 16` outside the free canvas, else
  `freeWinStart`..`freeWinEnd`; `dashboard-board-anchor.js#L22-L25`). Its fallback runs a broad `querySelectorAll` with one rect per
  hit plus `elementsFromPoint`. `boardReadingEligible` calls
  `getComputedStyle` per ancestor, with no memo across the cards of one pass.
- In `swap`, the only synchronous rail geometry read is `railScrollTop()`
  (`#rlist.scrollTop`); `railScrollTo` is already rAF-deferred. `apScan` is a
  DOM query cost (attributes, `textContent`, `closest`), not a geometry read,
  and returns early on framed pages. The `frag(WsRail.rowInputHTML(...))`
  re-parse in `receiveRegion` runs only on the baseline (no `fastRailRows`)
  or for a companion rail observer. `swap`'s own `rowInputHTML` runs only
  when `WsRail.mergeRows` declines.
- Every `*-rows` event applies its region to the DOM synchronously in
  `receiveRegion` → `swap`. Only the hidden-page path keeps the newest update
  per region (`hiddenRegions`) and applies it on show (`showRegions`).
- `progressBatch` already batches reads across topics per round. It still
  inserts rows speculatively for every active topic (offscreen ones
  included), forces one layout per round, and undoes the surplus.
- `anchorSize` already takes `contentBoxSize`/`borderBoxSize`. Its remaining
  cost is `getComputedStyle(col)` plus the `scrollTop`/`scrollHeight` reads
  after other observers' writes. `anchorRO` and `freeCardRO` are separate
  ResizeObservers, so one's writes can force the other's reads.
  `freePinSync` reads `scrollTop` and `freeOffset` (two
  `getBoundingClientRect`s), then writes `scrollTop` synchronously.

## Decisions

1. **Phasing.** Phase 1 = P0 + P1; Phase 2 = P2 + P3, per `(2007)=b`. Within
   each phase the Priority-1 fixes land and are counted first; the
   Priority-2 progressive fill comes second. Phase 2 is measured on top of
   Phase 1. One boundary adjustment from source: page load and swap share
   `bootSession`, so Phase 1 delivers the after-first-paint deferral of
   `mountBoardOverview`, `auBootRows` and offscreen `mermaid` for both paths
   (a P3 item); Phase 2 does not rebuild it.
2. **One board parse per swap.** A swap parses the incoming board HTML at
   most once and never serializes the live board's `innerHTML` for the seed.
   The canonical board input stays an immutable incoming snapshot, never the
   live DOM (commit `d67107d5`). On page load the seed may run lazily, before
   the first board event needs it.
3. **Coalesced region applies.** Input baselines (`railInput`, `boardInput`,
   `entryInput`, `treeInput`, `panelInput` patches) still advance
   synchronously per event, and per-event observers stay per event
   (`railAttention.observe`, the baseline `apScan`, the companion relay).
   Only the DOM apply (`swap`) is coalesced: the newest update per region,
   applied in arrival order in one session-scoped rAF, with the
   `hiddenRegions` semantics. A `mode` event and every non-region event that
   reads region DOM flush the pending applies first. Session reset drops
   pending applies. The hidden-page path is unchanged, and the two queues
   never reorder updates: when the page hides, pending applies move into
   `hiddenRegions` (a newer held update replaces a pending one), so
   `showRegions` and no stale rAF apply the region after the show. Before
   `connect()` rebuilds its baselines (`hiddenRegions.board || boardLatest`)
   and advertises applied hashes, pending applies flush, so `held()` and the
   new baselines see them.
   Rejected: per-message apply with internal read/write phasing only — it
   leaves one layout per message under bursts.
4. **Progressive fill.** Deferred work is session-scoped (`sessionRaf` /
   `sessionTimeout`, or `requestIdleCallback` with a timeout, after first
   paint) and stops on session reset. A placeholder reuses the existing
   `.spin` spinner and the history `data-loading` state, and reserves the
   last-known height so reveal causes no scroll jump. Viewport reveal reuses
   the shared visibility observer, `viewKit.watch` in
   `wswhiteboard/assets/stream-view.js#L6-L17` (the history stream in
   `stream.js` consumes it; viewport mount/unmount per 261113); no second
   observer and no scroll-position detector. "Reveal" is the existing
   `fillLater` band (`stream-navigation.js`: `kit.watch` within 800px →
   `hydrateTopic` → fill), which Phase 2 extends rather than replaces.
   "Bottom reach" is the same band reaching the board's trailing lazy
   placeholders: deferred or capped topic templates and closed pages enter
   the band as the reader scrolls down. Within a topic, history keeps
   filling bottom-up over the newest `WINDOW_PX` (`fill`, direction `up`);
   this ticket only time-slices that fill. Older rows beyond `WINDOW_PX`
   still load only on the owner's load above/below, and auto-fold still
   returns them; automatic older-history loading is not part of this ticket.
   A deferred `template[data-history-topic][data-lazy]` renders no box, so
   the band watches its rendered host (the closed page or summary, or a
   sized placeholder inserted for it), never the template itself. A topic never filled
   has no last-known height; its placeholder keeps the served height, and
   any residual change is compensated through `kit.keep` / BoardScroll
   (261201).
5. **One probe snapshot per pass.** `boardReadingCapture` memoizes ancestor
   computed style and visibility within one capture pass
   (`ai-docs/manuals/performance.md` rule 4).
6. **Resize cascades.** Within one ResizeObserver delivery no geometry read
   follows a layout-affecting write: sizes come from the entry's box sizes,
   and the remaining reads run in a read phase before the writes. The anchor
   and free-canvas card observers may merge into one delivery. `freePinSync`
   reads before it writes. BoardScroll stays the single scroll writer
   (261201): while it holds a reading, `freePinSync` and `freePinLayout`
   delegate to it (`BoardScroll.syncGeometry` /
   `BoardScroll.applyGeometryDelta`), so the read-before-write split lands in
   that geometry path; the no-reading fallback in `freePinSync` /
   `freePinLayout` follows the same split and still writes through
   `BoardScroll.set` when BoardScroll owns the column. `wsLayoutFlush` steps
   stay attributable through WsJank per-step names.
7. **Acceptance.** The gate is deterministic Node counting tests modeled on
   `wsdashboard/frontend-stream-message.test.js` (a fake layout engine that
   counts forced layouts per read-after-write), each new test failing on the
   develop base; the browser swap budget `MAX_FORCED` in
   `wsdashboard/testdata/swap-layouts.browser.cjs`; and no new failures in
   the existing frontend suites compared with the develop base (261123
   recorded failures already present at base; the Result lists the base and
   post counts). The swap budget: `MAX_FORCED` drops strictly below 6 and is
   set to the measured count, target at most 2; a count above 2 is explained
   in the Result. The recorded post-landing owner capture target, modeled on
   `(1412)` of 261123: the swap and `ws.onmessage` invoker totals at least
   50% lower than this ticket's capture, with no major stall from P0–P3. The
   capture is owner-run and does not gate the merge. This ticket does not
   wait for 261123's pending trace; a capture taken after this ticket's
   Phase 1 lands may be reported against both bars, naming both tickets'
   landed commits, since 261123's bar is a threshold, not an attribution.
8. **Compatibility T0.** Client-only asset changes: no MCP tool, `/mcp`
   hello, route, fragment payload, store or event-type change
   (`ai-docs/manuals/release-compatibility.md`). A worker that finds a server
   or payload change necessary stops and reports.

## Constraints

- **Performance rules.** Follow `ai-docs/manuals/performance.md`
  `## Frontend Minimal Updates`: idle screens stay frame-free, invalidation
  stays contained, invisible motion pauses, DOM writes batch before layout
  reads with one probe snapshot per pass, patches stay keyed, and update
  costs are counted in regression tests.
- **Frontend language.** Follow `ai-docs/manuals/frontend-typescript.md`.
  Edits stay in the existing classic-script fragments under
  `agents-plugin-tool/internal/wsdashboard/assets/` and
  `agents-plugin-tool/internal/wswhiteboard/assets/`; they are not converted
  to TypeScript as a side effect. A new independent module is TypeScript
  under `agents-plugin-tool/frontend/src/`. A new dashboard script fragment
  is registered in the script list of `pages.go` (where
  `dashboard-session-swap.js`, `dashboard-board-anchor.js` and
  `dashboard-layout-phase.js` are listed at `pages.go#L43`, `#L61`, `#L112`);
  `jank_sourcemap_test.go` lists only the whiteboard frame scripts
  (`#L178-L187`) and needs an entry for a new `wswhiteboard/assets/` script.
- **Visual style.** Placeholder and spinner states follow
  `ai-docs/manuals/dashboard-style.md` tonal surfaces and reuse existing
  tokens and classes (`.spin`, `.dskel`, `data-loading`); they honor
  `:root[data-animation-paused]` and reduced motion. No other visual change.
- **Tests.** Follow `ai-docs/manuals/testing.md`: event-driven
  synchronization, no wall-clock assertions in correctness tests; timing
  measurements only behind the `timing` build tag. Never run `go test`
  locally on Windows; Go tests run remotely on w5090.
- **Shipped surface.** Assets under `agents-plugin-tool/` ship;
  `ai-docs/manuals/shipped-surface-boundary.md` applies to any string an
  agent reads.
- **Out of scope.** P4 compositor/background stalls (`kg5qqx-17`..`-21`),
  beyond checking that new rAF and idle work stops when the page is hidden
  or `data-animation-paused` applies. Daemon-side CPU. The 261123 idle
  animation work.
- **Shared files with other ready tickets.** 261202-ws-view-readable-articles-and-math
  (frame viewport relay in `dashboard-frames.js` / board mount and staging,
  KaTeX hydration beside `mermaid`), 261202-companion-3d-scene-views-and-scroll
  (`#rlist` scroll reads) and 261202-daemon-control-timed-approval (a new
  non-region stream event) touch the same files without conflicting. Keep
  the read/write split in shared code; if math hydration lands first, defer
  offscreen math like offscreen `mermaid`; a new non-region event that reads
  region DOM flushes pending applies (Decision 3).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)

## Prior Art

- 261123 Phase 2 Result (`9589e6261`): memoized the stream-view snapshot,
  made `boardKeep` two-phase, and added
  `wsdashboard/frontend-stream-message.test.js`. It names batching
  `boardRead`/`boardSpots`/`captureBoardHistory` in `swap` as the next step.
- `538818b2` (`(1835)=a`): flight-recorder precision and session-swap /
  initial-boot forced-layout elimination through one read/write phase
  across swap, boot, scroll, board, toolbar, composer and navigation.
- `0fe2f453`: one persistent session iframe with SSR fragment swap
  (`(1743)=a`); the lead accepted `MAX_FORCED=6` forced layouts per swap,
  leaving a target of at most 2 as a follow-up.
- 261113 (done): lazy frame placeholders, `mountFramesPaced` 8 ms slices,
  batched heights, `data-th` topic hashes, keyed frame reuse, the shared
  visibility observer, and the Playwright + CDP harness
  `scripts/board-perf.mjs`.
- `dashboard-session-swap.js` defers the tree (`treeIdle`, 2 s plus
  `requestIdleCallback`): prior art for after-paint deferral.

## Prior Decisions

- 0fe2f453 (2026-11-30, commit): "Lead explicitly accepts MAX_FORCED=6 forced layouts per swap (reduced from 8) for this cycle ... initial <=2 target stays a future follow-up." — bearing: supports
- 538818b2 (2026-11-30, commit): "Decision (1835)=a: P0 flight recorder precision ... P1 session-swap & initial-boot forced-layout elimination" — bearing: supports
- b77933c1 (2026-11-30, commit): "B now loads its own older-history page after a swap ... nearTop is deferred to the read phase, and swap-layouts holds /history answers" — bearing: constrains
- 261201-feat-ws-board-single-scroll-controller (2026-12-02, commit 0a70c87d): "single-write BoardScroll controller, explicit state machine, outer-write migration" (touches dashboard-board-anchor.js) — bearing: constrains
- 261123-bug-ws-dashboard-webview-idle-cpu (2026-11-23, Result 9589e6261): "Test wsdashboard/frontend-stream-message.test.js (fake layout engine: a DOM write dirties it, a read while dirty is one forced layout)." — bearing: supports
- 4ccb25cc (2026-11-17, commit): "Owner (1274)=a after trace 1 (scroll on ~81k-node board): fix localized forced layouts now; content-visibility containment and history/frame-height admission stay a separate ticket." — bearing: constrains
- 19f8e848 (2026-11-15, commit): "Restart the reused 3px nudge asynchronously to avoid forced whole-board layout during synchronous stream admission" — bearing: supports
- 77978d4f (2026-11-30, commit): "Fixes Batch 0 warm session-swap regressions ... ConvoScroll forced-layout read, and wswhiteboard stream-view.js viewKit.owner leak." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-session-swap.js, dashboard-board.js, dashboard-stream.js, dashboard-lifecycle.js, dashboard-board-anchor.js, dashboard-board-scroll.js, dashboard-board-free-canvas.js, wswhiteboard/assets/stream.js |
| scope.surface | internal | client-only classic-script assets; no exported Go symbol or payload change (Decision 8) |
| scope.new_public_symbol | unknown | the ticket allows a new script fragment or TypeScript module but names none |
| scope.new_type_contract | no | no signature or type change named; coalesced-apply queue is module-private |
| scope.test_surface | new-files | new Node counting tests beside existing frontend-stream-message.test.js and testdata/swap-layouts.browser.cjs |
| complexity.reuse_points | confirmed | sessionRaf/sessionTimeout (dashboard-session-scope.js), hiddenRegions, wsReadPhase (dashboard-layout-phase.js), viewKit.watch (stream-view.js), .spin and data-loading all read in the tree |
| complexity.side_effect_risk | high | reorders swap, stream apply and scroll-anchor reads/writes across about 18 boot hooks and the BoardScroll controller |
| risk.correctness | high | coalesced applies must preserve per-region order, mode flush, session-reset drop, hide/show hand-off and pre-connect flush semantics |
| risk.fit | moderate | freePinSync and freePinLayout delegate to the BoardScroll controller when it holds a reading (dashboard-board-free-canvas.js#L418-L420, #L446); Decision 6 places the read/write split there and in the fallback |
| risk.test | moderate | fake layout engine exists, but forced-layout budgets and owner jank capture need a real browser |
| risk.security_or_contract | low | client-only T0 assets; no MCP, route, payload or store change (Decision 8) |

## Phases

### Phase 1: session swap and stream apply (P0 + P1)

Priority 1 first:

- Seed the board record from one parse of the incoming board HTML per swap
  (Decision 2); drop the `innerHTML` serialization in `boardSeed`'s swap
  path.
- Audit `bootSession` and the `onSessionBoot` hooks for reads that follow
  writes before `wsLayoutFlush(true)`; move each such read into the layout
  read phase (`wsReadPhase`) or a deferred step. Lower the swap's
  forced-layout budget `MAX_FORCED` (now 6, asserted in
  `wsdashboard/testdata/swap-layouts.browser.cjs#L17`) per Decision 7:
  strictly below 6, set to the measured count, target at most 2.
- Memoize the probe snapshot in `boardReadingCapture` and
  `boardReadingEligible` (Decision 5). The `querySelectorAll` fallback
  already runs inside the one picked card; limit its per-node rects to
  nodes near the reading line, stopping at the first eligible hit below it.
  Outside the free canvas the candidate window is cards 0..16 from the top
  of the list (`anchorCards()` returns every unhidden card), not from the
  scroll position; start it at the card nearest the reading line. This
  also corrects which card is picked on a board scrolled past card 17, so
  locate the start without a forced read after a write (`viewKit.seen`, or
  a read-phase binary search over card offsets; the implementer picks by
  measuring, and either meets the selection test).
- Coalesce region DOM applies per rAF (Decision 3), including the hide/show
  hand-off and the pre-`connect()` flush. In `swap`, take `railScrollTop()`
  in the read phase with the board captures; avoid the rail `rowInputHTML`
  re-parse where the parsed fragment already exists.

Priority 2:

- Defer boot work for regions outside the viewport (`mountBoardOverview`,
  `auBootRows`, offscreen `mermaid`) until after first paint, in
  session-scoped time slices (Decision 4). `bootSession` is shared, so this
  covers both the swap and the initial page load (Decision 1).

Verification:

- New Node counting tests, each failing on the develop base: one swap of a
  recorded-size fragment performs at most one board parse and no live-board
  `innerHTML` serialization; N `*-rows` messages in one frame produce at most
  one DOM apply per region and one forced layout for the batch; a `mode`
  event flushes pending applies before it reads; a session reset drops
  pending applies; a pending apply across a hide/show, and across a
  reconnect, never lands an older update after a newer one; with a fake
  scheduler, `mountBoardOverview`, `auBootRows` and offscreen `mermaid` have
  not run when `bootSession` returns, run after the first-paint frame and
  idle slice, and never run after a session reset that precedes them;
  `boardReadingCapture` on a board scrolled past card 17 picks the card at
  the reading line with no forced layout after a write.
- Browser budget: `swap-layouts.browser.cjs` passes with the lowered
  `MAX_FORCED` where Playwright Chromium is available (w5090).
- No new failures compared with the develop base (counts in the Result):
  `npm run --prefix agents-plugin-tool/frontend verify`, the
  `wsdashboard/frontend-*.test.js` and `testdata/*.test.cjs` Node tests,
  `GOOS=windows go vet`, and the Go tests on w5090 (including
  `jank_sourcemap_test.go`).
- LOOK: a session swap and a burst of rail/board updates render the same
  content as before; deferred regions show the spinner placeholder briefly
  and then their content, without layout shift of the visible board.

### Checkpoint (7a5be1ce0) - 2026-12-02

Phase 1 remains incomplete. The worker stopped under the non-convergence
rule after the correction run still failed the forced-layout acceptance
budget. No Phase 1 Result is recorded; Phase 2 remains unresolved and was
not implemented, following owner decision (2014)=a.

Implemented checkpoints:

- `c5562529c`: canonical incoming board parsing, phased region preparation
  and frame-coalesced DOM applies, read snapshot reuse, and session-scoped
  after-paint overview/audit/Mermaid work for initial load and swaps.
- `52a9c8245`: fixed both Important findings from the independent lite
  review: invalid anchor search pivots and exception isolation between
  batched regions. Added regression coverage for both.
- `7a5be1ce0`: phased whiteboard pill/rail initialization and conversation
  jump-button updates; adapted isolated Go extraction fixtures.

Verification evidence:

- Baseline `71d5da3ce`: frontend verification passed 256 tests; dashboard
  Node suite had 2,129 tests (2,110 passed, one failed, 18 skipped). The
  unchanged-turn whiteboard fold assertion in `session-reentry-burst.test.cjs`
  was already failing. Baseline Go had ten dashboard failures, plus
  `wsholdergo` descendant cleanup and generated-package catalog failures.
  Running `python3 scripts/generate-package-assets.py` remotely resolved
  the package/catalog failures without source changes. Windows vet passed.
- Correction run `exec_evident-vastly-phony` on w5090: combined dashboard
  and whiteboard Node suites had 2,169 tests (2,149 passed, the same one
  failed, 19 skipped). `go test ./internal/wsdashboard ./internal/wswhiteboard`
  passed whiteboard; dashboard retained its ten baseline failures and one
  new fixture failure: `TestBoardHistoryHooksSurroundSSESwap` throws
  `ReferenceError: prepareSwap is not defined`. The fixture's executable
  source assembly still needs correction; changing only its initial static
  extraction was insufficient. `GOOS=windows go vet ./...` passed.
- Current browser results: `TestJankRecorderContracts` passed all 23
  contracts; `TestWarmSwitchReadsBrowser` passed with seven region messages
  sharing one scroll read phase; `TestSessionSwapBrowser` passed its
  repeated swaps, shell frame identity, and late-answer checks. The earlier
  shell identity failure did not recur on either current or base assets.
- `TestSwapForcedLayoutsBrowser` failed twice: initially 7/7/7 forced
  layouts, then 7/6/6 after the boot correction, against provisional
  `MAX_FORCED = 5`. A same-snapshot comparison using base JavaScript assets
  measured 7/8/7 against its original limit of 6. The current implementation
  improves some swaps but does not meet Decision 7's strictly-below-6 gate.
  The limit remains provisional; it was not raised to hide the failure.
- Remaining current trace sites include editor focus/reconciliation,
  board-note editor attachment/render, the shared whiteboard read step,
  session scroll placement, shell bridge posting, iframe sizing, and the
  explicitly deferred `freeOnCardResize` path. Do not implement Phase 2
  resize changes as part of this retry without a new owner direction.
- The independent lite review artifact is
  `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@5ed38275/review-paths/ba8885d2-01-findings.md`.
  Both Important findings were fixed once; no re-review was run, per the
  allocated lite policy. Minor follow-ups include conservative flushes
  before every non-region event, no explicit paired entries/convlive test,
  retained Mermaid placeholder height and loader retry behavior, and a
  possible initial ResizeObserver height mismatch. None was promoted to a
  Critical finding.

Retry context:

- Stop reason: second failure of the forced-layout budget after a correction,
  and repeated missing-dependency failure in the isolated history fixture.
  The next worker must retry at the lead-selected higher tier.
- Reproduce remotely with
  `bash D:/sys_lock.sh remote w5090 parallel-run loaf-retry 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && python3 scripts/generate-package-assets.py && WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=/home/sw.kang-libhbs/.cache/ms-playwright go test ./internal/wsdashboard -run "^(TestSwapForcedLayoutsBrowser|TestBoardHistoryHooksSurroundSSESwap)$" -count=1 -v'`.
- No local Go tests/builds were run. Remote baseline diagnostic helpers were
  removed from the worktree after completion. No approved visual reference
  was linked; the full deferred-region LOOK acceptance remains unverified.
- Dogfood surprise outside this ticket's scope: one `exec.shell` launch
  failed to obtain its holder descriptor within 20 seconds, and Bash-based
  Node checks hung while direct `node.exe` execution worked. The lead was
  notified for disposition; no unrelated tooling fix was included.

### Checkpoint (be1757c1c) - 2026-12-02

The higher-tier Phase 1 retry remains incomplete. No Phase 1 Result is
recorded. Phase 2 is still deferred by owner decision (2014)=a; this retry
did not change `freeOnCardResize`, card resize callbacks, the browser budget,
the trace interval, or its document filter. The remaining layouts have not
been established as structurally unavoidable.

Landed checkpoints:

- `ce0d56ddc`: added `prepareSwap` to the **executable** source assembly in
  `TestBoardHistoryHooksSurroundSSESwap`; its ordering, focus and scroll
  assertions are unchanged. The separate static extraction already had it.
- `be1757c1c`: initializes capsule contents before mounting/hiding their
  backing field, skips disconnected markdown editors' scheduled work,
  captures initial whiteboard owner scroll positions before publishing owner
  styles, and skips unchanged numeric session scroll assignments using the
  shared read snapshot. Added four regression tests in
  `frontend-loaf-phase1.test.js` and `testdata/composer-md-render.test.cjs`.
  The public layout phase/reset contract and server/payload surfaces are
  unchanged (T0).

Verification, all on w5090 with sync inside `parallel-run`:

- Initial diagnostic `exec_wrench-outrage-matted`: asset generation succeeded;
  history fixture PASS; browser FAIL, **7/7/7** against `MAX_FORCED = 5`.
- Correction `exec_sighing-savor-equivocal`: asset generation succeeded;
  focused Node **19 tests, 19 pass, 0 fail, 0 skipped**; history fixture PASS
  (0.05 s); browser FAIL (8.79 s), **7/7/7** against the same limit of 5.
  The leaf read its full 9,835-byte command output. No further correction or
  browser retry followed the repeated budget failure.
- Comparison: the previous checkpoint measured current 7/6/6 and base
  JavaScript 7/8/7. This retry's immediate before/after is **7/7/7 -> 7/7/7**;
  individual attachment/unchanged-scroll stacks disappeared, but the total
  did not improve. The historical base numbers were not rerun here.
- Correction command, from the worktree root:

  ```bash
  bash D:/sys_lock.sh remote w5090 parallel-run loaf-phase1-retry 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/atlantic-refurbish-envoy' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && python3 scripts/generate-package-assets.py && node --test internal/wsdashboard/frontend-loaf-phase1.test.js internal/wsdashboard/testdata/composer-md-render.test.cjs && WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=/home/sw.kang-libhbs/.cache/ms-playwright go test ./internal/wsdashboard -run "^(TestSwapForcedLayoutsBrowser|TestBoardHistoryHooksSurroundSSESwap)$" -count=1 -v'
  ```

Exact correction trace stacks below use `W` for
`dashboard-9d7b9fbef28781e5f036c282.js` and `M` for
`dashboard-e7e362427b2e525a4dd052d4.js`; line numbers are Chromium's emitted
bundle coordinates. Each row is one counted layout, not a deduplicated cause.

| ID | Exact stack (bundle aliases above) |
|---|---|
| A | `isEditorFocused@W:19218 < reconcile@W:19515 < (anon)@W:19549` |
| B | `readSelectionOffsets@W:19224 < captureSnapshot@W:19272 < attach@W:19658 < attachMarkdown@W:20051` |
| C | `(anon)@W:30018 < step@M:1165 < lpRun@M:1126 < wsLayoutFlush@M:1140` |
| D | `post@M:53307 < phasePost@M:53333 < lpRun@M:1126 < wsLayoutFlush@M:1140` |
| E | `hostMention@M:17035 < syncHostMention@M:17199` |
| F | `freeOnCardResize@M:8203` |
| G | `size@about:srcdoc:2326 < (anon)@about:srcdoc:2546 < (anon)@about:srcdoc:2733` |
| H | `set@M:7282 < writeBatch@M:7052 < syncGeometry@M:7103 < freeOnCardResize@M:8290` |

The first swap to livepeer counted **A/B/C/D/F/G/H**; the swap back to
livesession and the next swap to livepeer each counted **B/C/D/E/F/G/H**.

Source diagnosis (paths below are under `agents-plugin-tool/internal/`):

- `wsdashboard/assets/md-editor.js:232,239,288,676`: disconnected guards
  cannot eliminate the initial mounted editor's undo snapshot, which still
  reads selection through `captureSnapshot` -> `readSelectionOffsets`.
  `WsInput.attachMarkdown` runs after capsule mounting. The first focus
  reconciliation remains; its connected-editor cause is not fully proven.
- `wswhiteboard/assets/stream-view.js:79-95`: watcher exposure and initial
  scroll reads now precede owner style publication. Its first dirty read
  after boot remains expected; which other callbacks dirty layout before
  shell posting is not fully attributed by these four-frame stacks.
- `wsdashboard/assets/dashboard-shell-bridge.js:373,423,539` and
  `dashboard-session-swap.js:132,183`: shell resync queues fresh header
  geometry after the synchronous boot flush. This remains a separate
  measurement pass; it was investigated but not changed in this checkpoint.
- `wsdashboard/assets/dashboard-composer-selections.js:92,315`: selection
  reconciliation still uses an independent frame and probes editability and
  selection. The exact native trigger for E needs further attribution.
- `wswhiteboard/assets/doc-frame.js:66,251,287`: child startup `size` reads
  its body rectangle; explicit requests can mutate maximization then read.
  The harness filters by **layout document frame ID**, so an `about:srcdoc`
  stack can pull a counted parent layout; this is not grounds to exclude G.
- F/H are the explicitly deferred resize/geometry path. No claim is made
  that the Phase 1 causes B/C/D/E/G require Phase 2 changes.

Stop reason: the first correction repeated this run's forced-layout budget
failure, triggering the worker non-convergence rule (`blocked`, `next: retry`).
The branch retains both checkpoints. There were no local Go tests/builds,
merges, pushes, or release actions. Full Node/TypeScript suites, whiteboard
Go, Windows vet, Jank, WarmSwitchReads, SessionSwapBrowser, new-test failures
on base, fresh review of this retry delta, and deferred-region LOOK were not
rerun after the stop. Earlier checkpoint evidence remains historical; it is
not fresh integrated acceptance for the changed inputs. No approved visual
reference is linked.

### Result (47b953ca9) - 2026-12-02

Phase 1 is complete. Owner approval (2035)=a authorized the continuation
across concrete Phase 1 ordering fixes after the checkpoints above. Phase 2
remains deferred by (2014)=a; this ticket stays in `ready/`.

Landed:

- The original Phase 1 changes retain one incoming board parse, immutable
  incoming snapshots, per-frame region coalescing, all-input observations,
  read-before-write preparation, reading-line probe reuse, and session-scoped
  after-paint work. Both earlier Important findings remain fixed.
- `ce0d56ddc` adds `prepareSwap` to the executable history fixture's source
  assembly without changing its assertions.
- `be1757c1c` initializes capsule content while detached, avoids disconnected
  editor work, reads all initial shared scroll-owner positions before their
  style writes, and skips unchanged numeric scroll restoration.
- `021e41772` seeds markdown undo selection only for a newly created capsule,
  preserves reattachment selection, skips an empty reconciliation that cannot
  replace content, joins shell resynchronization to the final boot read pass,
  and batches hosted pill/rail measurements and publication through shared
  phases with cancellation and standalone fallbacks.
- `ec757b86b` fixes the fresh review's Important finding: session reset clears
  a jump-button read flag whose queued callback was discarded. Its regression
  reproduced the failure before the fix and exercises the real layout queues,
  rescheduling and stale-write cancellation.
- `46187c308` updates the obsolete pill scheduling wiring assertions to check
  shared phases, coalescing, standalone fallback and teardown.

Measured browser budget:

| Assets / run | Forced layouts per swap | Result |
| --- | --- | --- |
| Develop-base JavaScript, same recorded snapshot | 7 / 8 / 7 | Exceeds old 6 |
| Retry checkpoint `be1757c1c` | 7 / 7 / 7 | Exceeds 5 |
| Continuation `021e41772` | 3 / 4 / 3 | PASS |
| Integrated `-race` run on `021e41772` | 4 / 5 / 4 | PASS |
| Final `-race` run on `46187c308` | 3 / 5 / 4 | PASS |

`MAX_FORCED = 5`, the measurement interval and frame filter are unchanged
through this retry. The measured maximum fixes the Phase 1 gate strictly
below six. The target of two is not reached: the final trace still includes
the shared whiteboard watcher read, optional selection/mention measurement,
parent layout pulled by child `size`, and `freeOnCardResize`. Earlier runs
also include shell `post` and deferred BoardScroll geometry. These are
retained costs, not excluded events; no claim is made that all are
structurally unavoidable. Phase 2 resize callbacks and geometry are untouched.

Final remote verification on w5090 (`exec_affiliate-slather-astute`,
source `46187c308`, exit 0; complete 7,854-byte output read):

- `python3 scripts/generate-package-assets.py`,
  `node frontend/build.mjs --install`: PASS.
- Frontend `npm run typecheck` plus real Node CLI
  `node --test 'src/**/*.test.ts'`: 256/256 PASS, zero skips.
- Real Node CLI over `internal/wsdashboard/frontend-*.test.js`,
  `internal/wsdashboard/testdata/*.test.cjs` and
  `internal/wswhiteboard/testdata/*.test.cjs`: 2,180 tests,
  2,178 passed, one skipped, one approved baseline failure, zero unexpected
  failures. The CLI exits 1 for the known failure; a separate exact-signature
  guard permits only the unchanged-turn assertion in
  `session-reentry-burst.test.cjs:320` (actual 0, expected 1).
  The recorded develop base had 2,129 dashboard tests: 2,110 passed,
  one failed and 18 skipped. The earlier combined dashboard/whiteboard run
  had 2,169 tests: 2,149 passed, the same failure and 19 skipped.
  Earlier programmatic Node summaries that inherited `-e` were invalid
  and are not evidence; this final run uses the CLI directly.
- Targeted `go test -race ./internal/wsdashboard -run ... -count=1`:
  PASS (51.490s). Selected contracts cover board keep/reading, overview,
  panel lifecycle, asset reload, history hooks, WarmSwitchReads,
  SessionSwapBrowser, all Jank recorder contracts and source-map metadata.
  `TestBoardHistoryHooksSurroundSSESwap` passes with its original assertions.
  WarmSwitchReads also passed the explicit earlier diagnostic with seven
  messages sharing one read phase; SessionSwapBrowser covers repeated swaps,
  draft/pin state, shell frame identity, late answers and stable reserved slots.
- `go test -race ./internal/wsdashboard -run
  '^TestSwapForcedLayoutsBrowser$' -count=1 -v`: PASS (3/5/4; 12.03s).
- `go test -race ./internal/wswhiteboard -run
  '^TestPillRedrawsTypingOnceAFrame$' -count=1`: PASS (1.051s).
- `GOOS=windows go vet ./...`: PASS.
- The 16 Phase 1 counting contracts all fail against source
  `71d5da3ce` (`WS_LOAF_BASE=71d5da3ce node --test
  internal/wsdashboard/frontend-loaf-phase1.test.js`): 0 passed / 16 failed;
  all are included in the passing current suite.

Approved dashboard Go baseline failures are not Phase 1 regressions:
`TestPanelRowsClientRecovery` and `TestPageStreamsRideWebSocket` still
expect URLs without the existing `itemstates=1` query parameter in the
earlier broader run. The other develop failures documented above, including
desktop modified-click host routing, remain outside this scope. No blanket
claim of a green full dashboard Go suite is made.

Independent review: fresh `code-review-lite` report
`C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@5ed38275/review-paths/6e4a70a3-01-findings.md` (0 Critical, 1 Important) was read in full.
The Important reset/cancellation finding is fixed by `ec757b86b`; lite
policy requires no re-review. Three Minor observations remain recorded:
initial undo caret semantics, FIFO deferred-work latency, and mutable shared
rail-fragment ownership. No server, payload, protocol or persistence contract
changed (T0).

Additional whiteboard verification: the browser-enabled full
`go test -race ./internal/wswhiteboard -count=1` run completed (431.867s)
with only `TestPillGrowBrowser` failing its post-teardown expectation.
Both base `71d5da3ce` and current `pill.off()` remove the two wrappers and
clear held geometry; expecting two live pills after teardown was stale.
`daf9b6923` retains the two original element handles, asserts zero live
pills/measurement copies, and checks both detached originals release width,
overflow and measurement state. All growth/first-paint/supersession
assertions remain intact. Its targeted `-race` recheck passes (2.76s;
package 3.814s), and Windows vet passes again in
`exec_till-subsonic-happiest`. Other tests in the full run had no failures.

The final forced-layout stacks are retained in the trace (not filtered out):
`(anon)@dashboard-2de0ed1be678bafb3cdb103b.js:30069` through the shared
layout step; `hostMention@dashboard-a5f333a6e1d7b33eede5003e.js:17041`
through `syncHostMention:17205`;
`freeOnCardResize@dashboard-a5f333a6e1d7b33eede5003e.js:8203`; and
`size@about:srcdoc:2326` (twice in the five-layout swap).
The shared anonymous location is consistent with the watcher snapshot;
the trace alone does not assign it an exact source offset.

LOOK: `go test -race ./internal/wsdashboard -run
'^TestPhase1ProgressiveLookBrowser$' -count=1 -v` passes on
`47b953ca9` in `exec_halt-drum-mockup` (5.48s; package 6.650s;
exit 0; complete 730-byte output read). The actual swapped session frame
receives eight board updates and retains revision 7; the actual shell
receives eight rail updates and retains revision 7. The real Mermaid script
response is held to observe a visible spinner, then released to produce
actual SVG content. Across 13 frame samples the served 320px diagram box,
visible sibling marker and board scroll remain within 1px of their loading
positions. The fixture uses canonical served snapshots and acknowledges a
staged revision through the real update control. No production scheduler,
renderer or visibility observer is replaced.

This LOOK covers one known-height diagram and desktop viewport; it does not
claim arbitrary unknown-height compensation or a visual review of audit and
overview placeholders. Their after-paint ordering, hidden/pause behavior and
reset cancellation are covered by the deterministic contracts. No approved
visual reference is linked, so no reference comparison applies. The owner-run
post-landing capture remains non-gating under Decision 7.

The supplementary fixture corrections were test-only: full swap versus lazy
fragment routing, frame versus shell rail ownership, canonical payloads and
staged-update UI. The lost `exec_stool-reshuffle-smoked` run had no output
or exit status and is excluded from the evidence.

Final integration: `git -c merge.directoryRenames=false merge-tree
--write-tree 52bc3d1f4 HEAD` at `47b953ca9` exits 0 (tree
`c8ba9ebb96ecf2d998ac7adf4dace6f42b0cc42c`). Temporary verification
helpers are removed. The branch and worktree are retained for the lead;
no merge, push, release, Phase 2 implementation or ticket closure was performed.

#### Edition (210336cbf) - 2026-12-02

The lead requested branch-side integration with develop
`314f6195133352f2403a75f2ea0c54a344ec8a39`. Regular merge
`5364bfc54` preserves both histories, with first parent `de91511b7`.
The board conflict retains `prepareSwap`'s read snapshot, apply closure,
cleanup and failure isolation, with develop's `math(ins)` immediately after
`mermaid(ins)` inside apply. The six automatic overlaps retain math/sticky
viewport support, same-topic card coalescing, audit/approval events, archive
controls and Phase 1 cancellation. An apply-only math regression and the
required source-extraction fixture dependencies cover the composed path.

The first remote integration check on `5364bfc54`
(`exec_sandpaper-backache-crummiest`, complete 7,825-byte output read)
passed package generation, frontend build/typecheck, stream routing, history,
article/math/sticky-host acceptance and LOOK (15 stable frames).
The forced-layout gate failed at 8/6/5. Two new audit-toolbar observer/mount
measurements and an independent frame-viewport relay crossed the shared
layout phases; this was an integration regression, not acceptance.

`210336cbf` routes late audit/observer toolbar invalidations through the
existing phased cache check before preparing fitting modes. Viewport relay
geometry joins the shared read pass, with cache updates and messages in the
write pass. Pause epochs and session guards reject stale reads/writes without
clearing a successor's pending flag. Existing fitting modes, focus/popover
behavior, clipping, maximized-frame behavior and standalone fallbacks remain
covered. `resetSessionDoc` calls `pauseDocFrames(true)`, so resetting the
internal layout queue also clears the relay's pending state.

Focused direct Node CLI on the correction:

```text
node.exe --test wsdashboard/frontend-loaf-phase1.test.js wsdashboard/frontend-perf-1642.test.js wsdashboard/testdata/session-swap-layout.test.cjs wsdashboard/testdata/board-scroll-update-boundary.test.cjs
```

From `agents-plugin-tool/internal`: 107/107 PASS, zero failures, cancellations
or skips (1,540.9162ms; complete 11,673-byte output read). Five new regressions
cover post-boot invalidation coalescing/cache reuse, teardown, viewport read
ordering/filtering/cache, stale callback rejection and standalone fallback.
Both changed JavaScript files pass `node --check`; `git diff --check` passes.
Earlier merge checks exposed an imported failure in
`rail-worktree-toggle.test.cjs:14` (expects CSS `order:1`, target has
`opacity:.7`). Both test and stylesheet match the assigned target bytes;
they remain unchanged. No full-suite pass is claimed for that baseline.

Final remote integration on `210336cbf`:
`exec_stardust-affront-retaining`, exit 0, complete 6,399-byte output read.

- `python3 scripts/generate-package-assets.py`, frontend build with
  `--install`, and frontend `npm run typecheck`: PASS. Generated modules are
  rebuilt on w5090 and remain ignored build outputs.
- Targeted `go test -race ./internal/wsdashboard -run ... -count=1 -v`:
  all six selected tests PASS (package 22.967s):
  `TestArticleMathAndStickyHostsBrowser` (8.65s),
  `TestPageStreamsRideWebSocket` (0.22s),
  `TestPageReloadsOnOtherAssets` (0.13s),
  `TestPhase1ProgressiveLookBrowser` (3.86s),
  `TestSwapForcedLayoutsBrowser` (8.80s), and
  `TestBoardHistoryHooksSurroundSSESwap` (0.13s).
- Forced layouts are **4/4/5**, within the unchanged limit of five. The new
  toolbar and viewport stacks no longer appear in this trace. Shared watcher,
  selection/mention, child-size and deferred resize/BoardScroll costs remain.
- LOOK retains both final burst revisions and real spinner-to-SVG rendering,
  with the reserved box, visible marker and board scroll stable over 14 frames.
  Math/sticky acceptance also covers board/chat/Companion hosts and maximized
  native sticky behavior.
- `GOOS=windows go vet ./...`: PASS.

The planner against observed develop
`a87deb6134b00d36feb65d53573c8bb472a0e5c7` reports this implementation branch
in `clean_wave`, with merge base `314f61951` and no conflicts or overlaps.
Develop advanced beyond the assigned snapshot; no additional target merge
was needed. Phase 2 remains deferred. `MAX_FORCED = 5`, the trace interval
and frame filter are unchanged. The ticket stays in `ready/`; the branch and
worktree are retained for the lead, with no merge into develop, push or release.

### Phase 2: topic history and resize cascades (P2 + P3)

Priority 1 first:

- In `progressBatch`, stop speculative row insertion for offscreen topics;
  only revealed topics take rows, and one round forces at most one layout.
- Separate reads from writes in `anchorSize`, `freeOnCardResize`,
  `freePinSync` and BoardScroll's geometry path (Decision 6); use box sizes
  from the entries instead of post-write reads.

Priority 2:

- Extend `fillLater` (`stream-navigation.js`) rather than adding a path: a
  topic's history fills on reveal or on bottom reach as Decision 4 defines
  them, with a spinner placeholder at the reserved height. Spread
  `hydrateWith` (one full-topic template parse per topic) and the
  `progressBatch` rounds over session-scoped time slices, at most one
  topic's parse per slice.

Verification:

- New Node counting tests, each failing on the develop base:
  `progressBatch` with offscreen topics inserts no rows for them and forces
  one layout per round; one ResizeObserver delivery with anchor and
  free-canvas entries forces no layout after a write; `freePinSync` and
  BoardScroll's geometry path read before they write; several topics
  revealed in one frame parse their `hydrateWith` templates in separate
  slices, not in one task; a trailing lazy topic placeholder hydrates only
  when its rendered host enters the band as the reader scrolls down, and
  once, triggered by the band and not by an existing path such as the
  closed-page toggle; a topic's
  `WINDOW_PX` fill spreads its rounds over slices without loading rows
  beyond `WINDOW_PX`.
- No new failures compared with the develop base, as in Phase 1;
  `scripts/board-perf.mjs` scenarios a–e show no regression against
  develop.
- LOOK: topic history placeholders show the spinner at the reserved height
  and fill without a scroll jump; regression recheck of Phase 1's deferral:
  the initial load still paints the board before the overview and audit
  rows.
- Recorded owner target (Decision 7): a post-landing jank capture, compared
  against this ticket's numbers.

### Result (d41a4a338) - 2026-12-03

Implemented the remaining Phase 2 stream-history items on top of `develop` at
`582fba9e1fd3aa4011d37c38018b6c9dd29f28b0` (branch
`impl/develop/loaf-phase2-stream-history`, ticket kept in `ready/` for morning
owner LOOK and w5090 capture).

**Scope & `BoardViewport Option B` (`582fba9e1`) supersession:**

- Board-side P3 resize cascades (`anchorSize`, `freeOnCardResize`,
  `freePinSync`, and `BoardScroll`'s geometry path) were already superseded on
  `develop` by `BoardViewport Option B` (`582fba9e1`), which replaced them with
  a single-owner `MEASURE -> COMPUTE -> APPLY -> PUBLISH` controller and thin
  read-only `ResizeObserver` adapters (`vpCardRO`/`vpColRO` reading
  `borderBoxSize`/`contentRect` via `vpBox` with zero DOM writes in RO
  callbacks). None of the `BoardViewport` implementation files
  (`dashboard-board-scroll.js`, `dashboard-board-free-canvas.js`,
  `dashboard-board-gesture.js`, `dashboard-board-virtual.js`) were modified.
- Guardrails from the reverted prior Phase 2 attempt (`b2e233c3a` ->
  `255c7bafa`) are enforced strictly: zero sibling `div.wb-topic-placeholder` or
  other non-`section.topic[data-topic]` direct children are ever inserted under
  `#r-board`. Reserved-height spinner placeholders mount strictly inside
  `section.topic[data-topic] > .wb-history` and clear only after real history
  rows replace them in the live DOM inside a single `kit.keep` transaction
  (never while inert inside `<template>`).

**Implemented changes (client-only T0 assets — no server, payload, route, MCP,
or store changes):**

- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` (37,187 B):
  - `progressBatch`: skips offscreen topics (`!op.loaded && !topicVisible(h,
    snap)`) with zero speculative row insertion and defers them via
    `fillLater(h)`; batches `kit.own(scrollers)` before `kit.keep`; limits
    revealed batches to at most one layout per round; spreads `!op.loaded`
    `WINDOW_PX` rounds across session-scoped time slices via `scheduleSlice`
    while keeping explicit user loads (`op.loaded`) synchronous; clears
    inside-topic placeholders inside the active `kit.keep` transaction once
    real rows land.
  - Shared topic-parse queue (`enqueueHydrate` / `runHydrateSlice` /
    `hydrateOne` / `topicNeedsHydrate`): spreads `hydrateWith` full-topic
    `<template>` parses across session-scoped slices with at most 1 topic parse
    per slice across concurrent `hydrateTopic`, `hydrateSections`,
    `hydrateAll`, `hydrateTarget`, `hydrateDetached`, `rehydrate`, and
    bottom-reach deferred hydrations; holds `data-loading` / reserved-height
    placeholder until each section's own slice lands and atomically wraps
    `rehydrate` restore + placeholder removal inside one `kit.keep`.
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js`
  (33,959 B):
  - `fill(h)` skips offscreen topics into `fillLater(h)` without offscreen
    geometry reads; `fillLater(h)` extends the shared `800px` `kit.watch` band,
    ignores blocked/virtual/offwindow/parked/collapsed topics, and hydrates on
    reveal with an inside-topic reserved-height spinner placeholder backed by
    `lastHeights` (preserving last-known height across lazy refresh shells).
  - `watchDeferred(root)` / `deferredHost(tpl)`: watches only existing rendered
    hosts (`details:not([open]) > summary`, preceding rendered sibling such as
    `button.closed-more` / `.closed-page` / trailing `section.topic`, or parent
    element) via the `800px` `kit.watch` band—never inserting sibling nodes into
    `#r-board`—and hydrates trailing `template[data-history-topic][data-lazy]`
    once in place through `enqueueHydrate` (<= 1 topic parse per slice).
  - Session-scoped `scheduleSlice` (`requestIdleCallback` -> `MessageChannel` ->
    `requestAnimationFrame` -> `setTimeout` -> microtask, pausing on
    `document.hidden` or `:root[data-animation-paused]` and resuming on
    `visibilitychange`), tracked `activeWatches` (including `arm`), and
    `resetHistory()`.
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js`:
  exported `reset: resetHistory` on `window.wbHistory`.
- `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css`:
  scoped `.wb-history { position: relative; }`, `.wb-history-placeholder` +
  `.wb-history-placeholder > .spin` strictly inside `.wb-history`, hidden under
  `.topic[data-wb-offwindow]` and `.topic[data-wb-virtual]`, paused under
  `:root[data-animation-paused]` and `.topic[data-wb-offwindow]`, disabled under
  `@media (prefers-reduced-motion: reduce)`, with zero new `:has()` selectors.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-reset.js`:
  wired `window.wbHistory.reset()` in `resetSessionDoc()`.
- Tests:
  - Added `agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2.test.js`
    (7 deterministic counting & `data-board-free` / `BoardViewport` regression
    tests: **7/7 FAIL on develop base `582fba9e1`, 7/7 PASS on this branch**).
  - Updated `agents-plugin-tool/internal/wsdashboard/frontend-history.test.js`
    to drain Phase 2 sliced `WINDOW_PX` rounds (`while (frames.length) flush()`)
    while preserving the 27-topic exact 141-row bottom window, `flushes <= 7`,
    and settled-resize invariants.
  - Updated `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs`
    (`keeps >= 1`) to match `init`'s batched `kit.snapshot()` + `kit.own()` +
    `kit.keep()` path while keeping all BoardScroll owner and zero-final-read
    assertions intact.

**Verification (all run without `CI=1`):**

- `node --test agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2.test.js`:
  `tests 7, pass 7, fail 0` (against `develop` base `582fba9e1`: `tests 7, pass 0, fail 7`).
- `env -u CI node --test agents-plugin-tool/internal/wsdashboard/frontend-*.test.js`:
  `tests 788, pass 788, fail 0, skipped 0` (`3941.574708ms`).
- `env -u CI node --test agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-model.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs`:
  `tests 68, pass 68, fail 0, skipped 0` (`813.593625ms`).
- `cd agents-plugin-tool && env -u CI python3 scripts/generate-package-assets.py && env -u CI python3 scripts/generate-package-assets.py --check`:
  PASS (exit 0; generated outputs remain gitignored).
- `cd agents-plugin-tool && env -u CI npm run --prefix frontend verify && env -u CI node frontend/build.mjs --check`:
  `tests 444, pass 444, fail 0`; `frontend: checked 18 bundle(s) in 26ms`.
- `cd agents-plugin-tool && env -u CI GOOS=windows go vet ./...`:
  PASS (exit 0).
- `cd agents-plugin-tool && env -u CI go test -count=1 ./internal/wswhiteboard/...`:
  `ok github.com/kang-sw/devenv/internal/wswhiteboard 223.398s`.
- `cd agents-plugin-tool && env -u CI go test -count=1 -v -run 'Test(DashboardAssetSourceAssembly|BoardViewportLiveBlank|SessionSwap)' ./internal/wsdashboard/...`:
  `PASS ok github.com/kang-sw/devenv/internal/wsdashboard 1.472s`
  (`TestDashboardAssetSourceAssembly` PASS;
  `TestSessionSwapAuditBootstrapComposer` 22/22 PASS;
  `TestSessionSwapCancelFallback` 18/18 PASS;
  `TestSessionSwapVoiceTicketMapOverlays` 10/10 PASS;
  `TestBoardViewportLiveBlankBrowser` & `TestSessionSwapBrowser` skipped—no
  `WS_PLAYWRIGHT_MODULE` / Chromium cache locally).
- `git diff --check`: PASS (exit 0).
- `scripts/board-perf.mjs` (scenarios a–e), LOOK visual inspection, and Decision
  7 jank capture: deferred to morning owner capture on w5090 (local machine has
  no cached Playwright under `~/.npm/_npx` and `WS_PLAYWRIGHT_MODULE` is unset).

#### Edition (ee4524c24) - 2026-12-03

Polish pass addressing all 6 Important and 2 Minor findings from independent
`codex.large` review, Playwright `TestViewedPerformanceBrowser`, and a
cross-module CSS collision (`TestCSSClassesDoNotCollideAcrossModules`), while
keeping `stream.js` (38,218 B) and `stream-navigation.js` (35,722 B) strictly
under 40,960 B and leaving all four `BoardViewport` files untouched:

- **Important 1 (`stream-navigation.js`):** `pagePaused()` checks
  `:root[data-animation-paused]` and host visibility predicates
  (`window.wsTopVisible` / `window.top.wsTopVisible`); `document` listens to
  both `ws-page-visibility` and `visibilitychange` to flush parked slices.
- **Important 2 (`stream-navigation.js`, `stream.js`):** `capture()` preserves
  the reserved or last hydrated height while lazy or hydration is pending (never
  overwriting 420px with a short lazy shell on consecutive refreshes);
  `rehydrate()` bails cleanly if its `liveH` was superseded by a newer refresh.
- **Important 3 (`stream.js`, `stream-navigation.js`):** `resume()` tracks
  `resumeRafId` and returns immediately on epoch mismatch without clearing
  current-epoch `resumeFrame`/`resumeHistories`; `resetHistory()` cancels any
  pending `resumeRafId`.
- **Important 4 (`stream.js`, `stream-navigation.js`):** Added root-self-aware
  `deferredTemplates()` across discovery (`watchDeferred`) and hydration
  (`topicNeedsHydrate`, `hydrateOne`, `hydrateAll`, `materialize`, `restore`);
  `watchDeferred` rearms sibling trailing lazy templates in the surviving
  `parentElement` container after `morphBoard`-style incremental node inserts.
- **Important 5 (`stream.js`, `stream-navigation.js`):** Document `toggle`
  handler hydrates deferred templates inside newly opened `<details>` via shared
  `hydrateDeferredTpls` when the summary/details host was already visible,
  without requiring another IntersectionObserver report.
- **Important 6 (`stream-navigation.js`, `stream-panels.js`):** Added
  `sweepHistory()` pruning disconnected handles from `activeWatches` alongside
  `kit.sweep`, exported as `window.wbHistory.sweep`.
- **CSS module collision (`page-stream.css`, `stream-navigation.js`):** Renamed
  `.wb-history-placeholder > .spin` to `.wb-history-placeholder > .wb-history-spin`
  so whiteboard does not collide with dashboard's `.spin` rule.
- **Minor 1 & 2 (`frontend-loaf-phase2.test.js`):** Upgraded `scrollJumps`
  detection to flag any height collapse (`afterH < beforeH`), added
  deterministic tests for Important 1–6 and consecutive double refreshes, and
  replaced the static `vpBox` source regex with a real `BoardViewport` Option B
  controller integration test (`14/14 PASS`).
- **Playwright `TestViewedPerformanceBrowser` (`viewed-performance.cjs`):**
  Updated the instrumentation matcher to regex matching current
  `function viewport(scroller, read, bare) {` and `function reading(scroller, scope) {`
  (while retaining historical single-arg compatibility for `--source` negative
  controls) and moved `LATE_TOPIC` from offscreen topic `50` to revealed topic
  `0` because LoAF Phase 2 intentionally keeps offscreen topics deferred in gap
  templates.
- **Diagnosis of `TestSessionSwapBrowser/board-restore-280` (`topic 88 !== topic 87`):**
  Frame-by-frame trace confirmed zero LoAF Phase 2 involvement
  (`sessionBoardOf(280)` renders 280 body-only topics with zero `.wb-history`
  and zero `<template>`). The intermittent failure is a pre-existing
  `BoardViewport` Option B (`582fba9e1`) interaction inside the restricted
  `BoardViewport` files: `boardReadingCapture` (`dashboard-board-anchor.js:31`)
  includes `anchorSized.padTop` (2px) while `m.readingIndex`
  (`dashboard-board-scroll.js:50`) omits `m.viewPad`, so a 2px boundary scroll
  in `a1` saves `topic 87` at `offset = 74 > railInset (56) + gap (16)`; on
  swap back (`a2` Frame 0) `readingIndex` flips `reading` to `topic 86`
  (`rOff = -51`), and on Frame 1 `skipsMeasure` (`dashboard-board-gesture.js:37`)
  measures mounted `data-wb-stub` cards as `32px` (overwriting cached `109px` /
  `142px`), pushing both `bot86` and `bot87` above `t + inset` and permanently
  flipping `reading` to `topic 88`. Left the four `BoardViewport` files
  untouched per phase constraints and reported the exact trace to the lead for
  disposition.

**Verification (all run without `CI=1`, `env -u CI -u WS_MCP_NAMESPACE`):**

- `node --test agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2.test.js`:
  `tests 14, pass 14, fail 0, skipped 0`.
- `node --test agents-plugin-tool/internal/wsdashboard/frontend-*.test.js agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-model.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs`:
  `tests 863, pass 863, fail 0, skipped 0`.
- `cd agents-plugin-tool && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`:
  PASS (exit 0).
- `cd agents-plugin-tool && npm run --prefix frontend verify && node frontend/build.mjs --check`:
  `tests 444, pass 444, fail 0`; `frontend: checked 18 bundle(s) in 59ms`.
- `cd agents-plugin-tool && GOOS=windows go vet ./...`: PASS (exit 0).
- `cd agents-plugin-tool && go test -count=1 -v -run 'TestCSSClassesDoNotCollideAcrossModules' ./internal/wsdashboard`:
  `PASS ok github.com/kang-sw/devenv/internal/wsdashboard 1.022s`.
- `cd agents-plugin-tool && go test -count=1 -short ./internal/wswhiteboard/...`:
  `ok github.com/kang-sw/devenv/internal/wswhiteboard 241.415s`.
- Local Playwright Chromium (`WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`,
  `WS_VIEWED_PERF_PLAYWRIGHT`, `WS_VIEWED_PERF_CHROMIUM`, 0 skips):
  - `go test -count=1 -v -timeout 6m -run 'Browser' ./internal/wswhiteboard`:
    `PASS ok github.com/kang-sw/devenv/internal/wswhiteboard 188.301s` (all
    browser tests PASS, 0 skips; post-CSS-rename recheck of
    `TestHistoryItemTextWidthBrowser|TestViewedPerformanceBrowser`:
    `PASS ok 2.964s`, `violations: []`).
  - `go test -count=1 -v -timeout 6m -run 'Test(BoardViewportLiveBlankBrowser|BoardScrollUpdateBoundaryBrowser|SessionSwapBrowser)' ./internal/wsdashboard`:
    `TestBoardScrollUpdateBoundaryBrowser` 28/28 PASS (30.70s),
    `TestBoardViewportLiveBlankBrowser` 2/2 PASS (1.05s),
    `TestSessionSwapBrowser` main swap PASS, `board-restore-1` PASS,
    `board-restore-1000` PASS, `board-restore-280` pre-existing
    `BoardViewport` stub-measure/`viewPad` flake as diagnosed above.

#### Edition (bfce3dc77) - 2026-12-03

Resolved the two remaining `codex.large` delta-review Important findings on
`impl/develop/loaf-phase2-stream-history`:

- **Delta Important 1 (`stream-navigation.js`):** Updated `pagePaused()` to
  match `dashboard.js` `docHidden()` precedence — keep `:root[data-animation-paused]`
  first, then when framed (`window.top && window.top !== window`, in `try/catch`),
  consult `window.top.wsTopVisible` before local `window.wsTopVisible` so stale
  WKWebView `document.hidden` / local predicates do not block `ws-page-visibility`
  slice resumption.
- **Delta Important 2 (`stream.js`):** Retained `rehydrate()`'s `unfilled`
  snapshot across queued `enqueueHydrate` until `hydrate + restore` finishes or
  terminally fails/cancels via an identity guard (`unfilled.get(saved.key) === saved`),
  and scoped `enqueueHydrate` to the target `section.topic` / deferred `<template>`
  node so a superseded refresh's queued parse job cannot strip `data-lazy` from a
  newer refresh's DOM shell.
- **Regression tests (`frontend-loaf-phase2.test.js`):** Added deterministic
  coverage for conflicting framed `window.top.wsTopVisible` vs local
  `window.wsTopVisible` predicates (both directions + explicit gate) and for the
  response-resolved-but-parse-queued `unfilled` interleave + stale completion
  identity guard.
- **Asset sizes & boundaries:** `stream.js` = `38,596 B` (< `40,960 B`),
  `stream-navigation.js` = `35,722 B` (< `40,960 B`); all four `BoardViewport`
  files remain untouched.

**Verification (all run without `CI=1`, `env -u CI -u WS_MCP_NAMESPACE`):**

- `node --test agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2.test.js`:
  `tests 16, pass 16, fail 0, skipped 0` (`197.7ms`).
- `node --test agents-plugin-tool/internal/wsdashboard/frontend-*.test.js agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-model.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs`:
  `tests 865, pass 865, fail 0, skipped 0` (`7247.5ms`).
- `cd agents-plugin-tool && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check && npm run --prefix frontend verify && node frontend/build.mjs --check`:
  `tests 444, pass 444, fail 0`; `frontend: checked 18 bundle(s) in 62ms`.
- `cd agents-plugin-tool && GOOS=windows go vet ./...`: PASS (exit 0).
- `cd agents-plugin-tool && go test -count=1 -v -run 'TestCSSClassesDoNotCollideAcrossModules' ./internal/wsdashboard`:
  `PASS ok github.com/kang-sw/devenv/internal/wsdashboard 0.986s`.
- Local Playwright Chromium (`WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`,
  `WS_VIEWED_PERF_PLAYWRIGHT`, `WS_VIEWED_PERF_CHROMIUM`):
  `go test -count=1 -v -run 'TestHistoryItemTextWidthBrowser|TestViewedPerformanceBrowser' ./internal/wswhiteboard`:
  `TestHistoryItemTextWidthBrowser` PASS (`1.45s`, `violations: []`),
  `TestViewedPerformanceBrowser` PASS (`0.98s`, `violations: []`),
  `ok github.com/kang-sw/devenv/internal/wswhiteboard 3.029s`.


## Resolution (2026-12-03)

Both planned phases landed on `develop` and were accepted live by the owner (`(61)=ok`, `(62)=a`, 2026-12-03):

- **Phase 1 (P0 + P1):** Canonical incoming board parsing, per-frame coalesced region DOM applies, reading-line probe memoization, and after-paint boot deferral (`210336cbf`).
- **Phase 2 (P2 + P3):** Board-side P3 resize cascades superseded on `develop` by `BoardViewport Option B` (`582fba9e1`); stream-history progressive fill (`progressBatch` offscreen skip + `WINDOW_PX` slicing + deferred host reveal) merged in `f7ebceb88`.

**Decision 7 live capture (`wsdashboard.jank.v1`, 2026-12-03 07:41:13–07:42:43 KST, 90.1s retained span, bundle `4da43569721ed5941eafadfa`):**

- Forced layout on major LoAFs dropped to **3.3%** of script time (`86.3 ms` total / `23.8 ms` max vs baseline P0 worst `822.2 ms`, `-97.1%`).
- Minor LoAFs: **7** (`1,220.9 ms` total, max `381.0 ms`; `Response.json.then` 5 frames / `968.4 ms`, max `381.0 ms` / `208.9 ms` forced layout).
- P0 session swap, P3 resize/layout-flush, and P4 compositor (`blockingMs: 0`) signatures: **0** observed.
- Newly exposed pure-JS bottleneck (5 pairs of ~`497.6–548.0 ms` synchronous `board` region swaps, including 1 triggered by a 39-byte `execjobs` WS message calling `flushRegionApplies()` at `dashboard-stream.js:302`) split into follow-up ticket `261203-feat-ws-dashboard-loaf-phase3-board-swap-slicing` per owner `(63)=a`.
