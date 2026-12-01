---
title: "메인 화이트보드 단일 스크롤 컨트롤러(BoardScroll) 통합 및 업데이트 경계 안정화"
---

# Main board single scroll controller and update-boundary stability

## Background

Owner decision **(2039)=b** retains the bounded free-canvas board and unifies
outer scroll ownership in `BoardScroll`, modeled on `ConvoScroll`. Preserve
the 100,000px runway, designated-Y layout, variable heights, body eviction,
height cache and navigation.

Grounding is against `develop` **674d927a234bdd31baae2d9c2662419595686731**.
Source aliases:

- **D** = `agents-plugin-tool/internal/wsdashboard/assets/`.
- **W** = `agents-plugin-tool/internal/wswhiteboard/assets/`.
- **T** = `agents-plugin-tool/internal/wsdashboard/testdata/`.
- **P** = `agents-plugin-tool/internal/wsdashboard/`.

Confirmed causes:

- `D/dashboard-board-anchor.js:351-365` calls
  `freeLayout({jump:false, forceFull:true})` during mutation settlement.
  `D/dashboard-board-free-canvas.js:566-585` guards the top rebase on
  `scrollTick && boardGestureActive()`, so this update path can write during
  wheel momentum. Changing only the scroll-event path leaves the bypass.
- `D/dashboard-board.js:108-119,155-187,229-236` captures history, morphs the
  board, then calls `kept.h.apply()` before `anchorSettle(anchored)`.
  Although `boardKeep()` calls itself inner-only
  (`D/dashboard-board-staging.js:211-236`), its resolved scroller can be
  `#bcol`: `W/stream-view.js:133-186,394-440` fast-paths the outer owner
  and writes its scrollTop. This is the actual ordering inversion;
  generic `restoreScroll()` already excludes owned panes
  (`D/dashboard.js:469-496`).
- Height reports arrive in later batches
  (`D/dashboard-frames.js:530-543,545-619,626-637`), and card RO applies
  another geometry/compensation path
  (`D/dashboard-board-scroll.js:2-95`). A pin expires after 1.5s or
  immediately on a replaced node
  (`D/dashboard-board-virtual.js:23`,
  `D/dashboard-board-free-canvas.js:331-365`).

## Decisions

### 1. Retain layout; evolve the existing owner

Extend the existing classic-script `D/dashboard-board-gesture.js` into
`createBoardScroll()` / one session-bound `BoardScroll` instance, exposed
as `window.WsBoardScroll` for whiteboard integration. Keep its filename and
ordered bundle slot; keep old gesture helpers as thin delegating adapters
while callers are converted. No parallel gesture state, expected-write state,
pin owner, or compensation timer may remain in those adapters.

The existing-fragment exception in `ai-docs/manuals/frontend-typescript.md`
applies; independent new modules must use its TypeScript pipeline.
Keep the classic load order (`P/pages.go:39-61`); the factory must be
available before boot. Bind geometry-neutrally to the live `#bcol` **before
the first `wbForm()`** on cold boot and warm session swap:
`D/dashboard-lifecycle.js:29-45` calls it at 34, before
`boardRestoreReload()` at 44 reaches `anchorInit()`. History synchronously
calls `kit.keep()` in `W/stream-navigation.js:281-294`; binding only in
`D/dashboard-board-anchor.js:448-524` is too late. Anchor init subsequently
measures/settles the already-bound owner; reset rebinds before history init.

Adoption is idempotent for an already-existing viewKit outer owner
(`W/stream-view.js:296-348`): atomically install the controller facade,
invalidate old handles by owner/session epoch, cancel legacy sessions,
transaction/pin timers, observers and queued follow work, then detach its
input listeners and owner-map entry. Any required native smooth cancellation
uses `BoardScroll.set`. Add an adoption-specific teardown rather than calling
the current `off()` unchanged: its lines 341-342 delete `wbScrollOwner` and
restore native anchoring. Preserve `wbScrollOwner=true` and free-canvas
`overflow-anchor:none` throughout adoption; stale apply/off callbacks become
inert. Repeated binding must leave exactly one owner and listener set.

`ConvoScroll` remains a reference: reuse its single writer and clamped ledger
(`D/dashboard-convo-scroll.js:42-65`), explicit modes and gesture cancellation
(`:2-20,296-320,525-572`), reference fallback (`:180-249`), and quiet recovery
(`:101-117`). Its phased writes (`:449-511`) must not be copied as extra
board writers.

### 2. One outer write funnel, including aliases

`BoardScroll.set(top, why, options?)` is the sole low-level owner of
`#bcol.scrollTop`, `scrollTo`, smooth-scroll cancellation, and any
navigation that would otherwise move `#bcol` through `scrollIntoView`.
`why` identifies runway-shift, jump, landing-recheck, geometry, history,
reveal, or cancel. `options.behavior` selects instant/smooth navigation;
automatic compensation is instant.

The seven required logical paths are:

| Path | Current source and actual write | Required destination |
| --- | --- | --- |
| Canvas/runway shift | `D/dashboard-board-free-canvas.js:315-323`, assignment at 319 | Controller geometry plan -> `set` |
| Jump landing | same file `:370-395`, scrollTo/assignment at 377-380 | Controller `jump` -> `set` |
| Landing recheck | same file `:339-365`, scrollTo at 358 | Controller landing correction -> `set` |
| Deferred pin compensation | same file `:405-423`, assignment at 421 | Controller settle -> `set` |
| Immediate pin compensation | same file `:425-437`, assignment at 435 | Controller pre-paint geometry commit -> `set` |
| Non-free anchor alignment | `D/dashboard-board-anchor.js:132-153`, scrollTo/assignment at 150-151 | If scroller is `#bcol`, controller `jump/set`; document scroller remains separate |
| History reading restoration | `W/stream-view.js:394-449`, assignment at 439 | Delegate outer keep transaction to `BoardScroll`; keep inner restore independent |

Also route the already-observed tail navigation
(`D/dashboard-board-anchor.js:238-247`), in-flight cancellation
(`D/dashboard-board-scroll.js:387-397`), history pin
(`W/stream-view.js:362-386`), and history place/jump fallback
(`:455-605`) whenever the resolved scroller is `#bcol`.
Replace outer-moving `scrollIntoView` fallback in
`D/dashboard-frames.js:403-418` with controller navigation. Audit aliases
(`col`, `sc`, `scroller`, `p.col`) and indirect calls, not just literal
`bcol.scrollTop`. The complete inventory also includes these live families:

| Path | Source | Controller ownership |
| --- | --- | --- |
| Maximize restoration | `D/cards-toolbar.js:729-768`, write at 758 | Restore through geometry transaction/set; file is oversized |
| Sheet ancestor restoration | `D/cards-sheet.js:251-258`, ancestor writes at 257 | Route any resolved `#bcol`; preserve other ancestor offsets |
| Drag-edge autoscroll | `D/cards-drag.js:136-158`, write at 158 | Explicit user drag intent -> set, including during GESTURING |
| Non-free title navigation | `D/cards-mount.js:156-170` | Outer scrollTo/fallback -> jump/set |
| Find navigation, host and iframe | `W/card-find.js:345-385`, scrollIntoView at 362 and assignment at 380 | Resolve outer vs inner and navigate only that owner |
| History smooth cancellation | `W/stream-view.js:306-312`, scrollTo at 311 | cancel -> set, never legacy direct cancellation |

For inner navigation, remove the ancestor-moving `scrollIntoView` fallback
at `W/stream-view.js:585-588`: measure the target against the resolved inner
scroller and scroll that scroller explicitly. Apply the same rule to find's
host fallback. Inner navigation must leave ancestor `#bcol.scrollTop`
unchanged; only explicit outer navigation may move it. Instrument the actual
outer setter and scroll methods in integration tests.

For instant writes, skip unchanged values (epsilon 0.5px), clamp to known
bounds, record the settled offset, reason, time and session/intent epoch.
Use the existing sampled top/known bounds; boot's final write records the
projected clamped offset without a forced-layout readback (Decision 4).
Reconcile actual clamping on the next sampled event/resize; attribution must
remain valid across clamping for the same write epoch without intervening
input. Use a bounded ledger (eight records, 800ms lifetime,
1px event-match tolerance, as in ConvoScroll). A matching native event
consumes the coalesced write attribution and never increments user intent,
cancels a pin, or replays a transaction. Input does not erase pending own
event attribution. Genuine input always takes ownership even if its offset
happens to match an expected value. Unattributed movement (focus/native
navigation included) invalidates stale target intent and establishes a new
reading baseline. Expiry cannot absorb later user movement.

Smooth navigation records a jump epoch, projected destination and deadline;
intermediate native animation samples belong to that jump only until input,
unattributed takeover, completion, or timeout. The cancellation write itself
uses the funnel. All attribution uses the shared frame's sampled top;
native scroll listeners add no synchronous geometry reads.

### 3. Explicit state machine and one gesture guard

Store state, intent epoch, held input, latest sampled top, anchor references,
pending geometry and expected writes in the controller. Geometry transaction
depth is orthogonal to navigation state; use these states:

| State | Enter / exit | Permitted automatic action |
| --- | --- | --- |
| IDLE | No usable board, hidden/suspended layout or disposal; reveal/init -> READING once measured | No geometry compensation while unmeasured/hidden; explicit Overview navigation still enters JUMPING through the funnel using its normal-flow geometry |
| READING | Init/reveal, user settle, or expired jump pin | Retain a keyed viewport anchor; compensate actual content drift, never recenter merely because a timer ran |
| GESTURING | Eligible wheel, touch contact/move, pointer/scrollbar press or scroll key; unattributed native movement also takes over | Mount/hydrate/position the active window from cached coordinates; defer outer correction, top rebase and runway shrink |
| JUMPING | Explicit navigation (including rail, deep link, home, tail); input -> GESTURING; landing -> PINNED, or READING when pin:false | Native smooth travel only; geometry becomes dirty for landing, with no competing correction |
| PINNED | An explicit landing with pin enabled; user input -> GESTURING; 1.5s landing assistance expires -> READING | Anchor-preserving geometry compensation through the same commit; retain the reading anchor when landing assistance ends |

User-driven drag-edge autoscroll is permitted through `set` in GESTURING,
authorized only by the current held pointer/drag epoch and live edge intent
(`D/cards-drag.js:136-158`). Bound it to one step per frame, advance the user
displacement baseline, and cancel on drag end/lost capture. This exception
does not authorize automatic geometry compensation during a drag.

No FOLLOW-to-bottom behavior is added to the board. `WsBoardAnchor.restore()`
remains non-pinning. The 1.5s limit bounds explicit landing assistance, not
the lifetime of reading stability.

Track wheel/touch momentum, pointer-held scrollbar drag, pointerup/cancel,
touchend/cancel, key repeat/release, and blur/recovery. Scroll keys cover
arrows, PageUp/Down, Home/End, Space/Shift+Space; ignore editable targets,
prevented keys, another pane's focus, horizontal-only/zoom wheel, and inner
scrollers that consume the gesture. Use window capture for body-focused
board keys with last active pane/focus filtering, following
`D/dashboard-convo-scroll.js:385-395,538-572`. Include the existing iframe
wheel relay `D/dashboard-frames.js:683-693` in the same intent path,
without adding a postMessage field.

Keep the existing **280ms** momentum-safe quiet interval
(`D/dashboard-board-gesture.js:6-24`). Only unmatched/user scroll activity
extends it. An outer scrollend settles immediately when no pointer/touch/key
is held; it cannot flush during a held drag or finish a newer jump. Quiet
recovery covers missing scrollend, edge gestures with no offset change, lost
pointer release, and blur. Stop all scheduling once clean.

The guard applies at the controller's final write/geometry boundary,
regardless of `scrollTick`, `forceFull`, mutation, RO, inset change or
history source. Defer both signs of top rebase, recenter, runway shrink and
automatic pin/history correction during GESTURING. Continue admitting keyed
content and window slides with the current coordinate origin and cached
heights; never drop a board update or leave a visible card unpositioned.
Pending work stores dirty source/card keys and latest absolute height by
node/revision, not stale closure deltas. On scrollend/quiet settle, preserve
the reader's accumulated user displacement, resolve the latest live order
and anchor, perform one correction, then shrink the runway and evict
hysteresis bodies. This replaces the split queues at
`D/dashboard-board-scroll.js:155-247` and
`D/dashboard-board-free-canvas.js:566-594`. An explicit newer jump supersedes
old navigation intent; all admitted content geometry still participates.

### 4. One update transaction and one anchor-preserving settle

Expose `beginUpdate(reason)`, `applyGeometryDelta(source, deltaOrAnchor)`
and `commitUpdate(token)`. Tokens carry session/intent epoch and nesting;
begin captures before the first DOM mutation; nested begins reuse that
capture. Boot uses retained pre-mutation geometry without another forced layout. `commitUpdate(token)` closes that handle/depth synchronously, but
depth zero only makes the batch eligible: it does not immediately measure or
settle each call. Sequential non-nested updates before the scheduled frame
join the same dirty batch and first pre-mutation anchor. One scheduled read/
write pair settles that batch once after all balanced handles close.
Handles apply/end at most once; use try/finally for errors/early returns.
Reset/disposal invalidates tokens and callbacks; an intent change rebases
against actual user displacement rather than applying stale destinations.

`applyGeometryDelta` marks affected cards or supplies an absolute measured
height/anchor candidate with node/revision identity. Raw deltas require a
known previous measurement; frame height plus RO for the same change must
not count twice. A commit measures final drift rather than summing multiple
observations of one movement.

For `swap("board", ...)`, history admission, hydration, frame graft/reveal,
dock/undock, maximize/filter and reveal settlement, order is:

1. Capture the outer reading anchor, sampled scroll position, card order and
   intent epoch before mutation. Capture each actual inner scroller separately.
2. Apply keyed morph/history/disclosures/known frame-height DOM writes.
   Keep frame reuse and staged-content admission unchanged.
3. Resolve the live anchor and rebuild order once if structural changes
   require it. Compute free-canvas coordinates and runway bounds from the
   shared cache/probe snapshot. `anchorSettle()` becomes a layout participant,
   not an independent scroll-and-pin pass.
4. In the read phase, measure the live content/anchor once and project its
   final viewport position from the planned canvas Y, runway bounds and
   insets. Include planned inner restoration in this projection; inner
   offsets cannot independently supply an outer correction.
5. In the final write phase, apply canvas positions/inner restoration,
   revalidate epoch/state and compose runway-origin movement plus projected
   residual reading drift into one destination; call `set` at most once.
   Preserve sufficient old runway until landing/correction, then shrink
   (`D/dashboard-board-free-canvas.js:592-637`). Do not add the rebase delta
   again when the measured anchor drift already includes it.
6. Publish selection/rail/pending state and the new baseline. A repeated
   notification for identical geometry is a no-op. GESTURING and JUMPING
   defer the corrective part with dirty work retained for their settle.

Boot uses the real `D/dashboard-layout-phase.js:1-8,19-48` scheduler:
it drains reads before final writes; work queued by a write waits another
frame even under explicit flush. Therefore after synchronous DOM mutation,
all boot probes run in its read phase, and final writes use measured drift
plus projected controller geometry. No geometry read/readback, reentrant
flush or second mandatory read/settle may occur inside that write callback.
A later actual native/RO delivery may reconcile residual/clamping against
the retained baseline, rather than scheduling a second boot layout.
Preserve the single forced-layout flush and contiguous-read contract in
`T/session-swap-layout.test.cjs:75-109` (assertion at 99).
One batch means one resolved plan/correction, with no per-region layout,
mandatory extra frame or idle rAF loop.

For late work, `applyFrameHeights()` begins a controller transaction before
its batch writes and commits after all heights and inner restorations.
`freeOnCardResize()` feeds absolute card heights into the same plan.
RO is a distinct synchronous path: layout has already completed, so use the
retained before-change anchor and actual measured drift, not a newly captured
post-change anchor or boot's deferred projection. Once balanced, a delivery
that needs correction settles synchronously before paint; its queued rAF
sees the completed generation and does nothing.
Do not defer that correction an extra painted frame or create an RO loop;
defer shallower stage minHeight updates as existing
`D/dashboard-board-scroll.js:73-94` does. A later independent resize opens
a new finite batch against the retained baseline.

### 5. History bridge, resilient anchors and late growth

When `scrollerOf(node)` or `opt.scroller` resolves to the controller's
`#bcol`, `viewKit` delegates keep/pin/place/jump to `BoardScroll`.
`keep(capture:false)` stays read-only and returns exposure/scroller
information. Its capture/commit handles join an existing outer transaction;
they never apply an outer delta before layout. `owner()`, `own()`,
`idle()` and `keeping()` reflect the controller rather than attaching a
second `#bcol` input ledger. Sweeping transient history owners must never
delete `bcol.wbScrollOwner` or restore its native anchoring. Ordinary inner
topic/card bodies, gallery panes and standalone whiteboard/document pages
keep the existing viewKit ownership when no matching BoardScroll exists.
This choice preserves shared whiteboard use without a dashboard dependency
(`W/stream-view.js:107-186,296-348,607-651`).

Capture fallback references and each one's own pre-mutation viewport offset:

1. Exact live laid-out inner node, excluding sticky/fixed/absolute UI chrome.
2. Replacement by stable element id, then scoped entry/panel/doc key
   (`id`, `data-entry`, `data-key`, `data-doc-key`) within the same topic.
3. Stable topic/card key (`anchorId`) plus the captured reading point's
   relative offset inside that card.
4. Next surviving card in pre-update order, else previous; retain that
   neighbor's captured offset. Resolve neighbors by key, not node identity.
   If no captured eligible reference survives, release the stale pin and
   deterministically land once on the first eligible post-update topic at
   the normal top/rail inset. This also applies when distant, uncaptured
   **old evicted cards survive**: their freePos/freeLaidH were deleted
   (`D/dashboard-board-free-canvas.js:263-264`), so do not invent offsets
   or project from them. Reconstruct only its bounded window from caches;
   defer this fresh landing during gestures. Preserve normal selection
   publication. An empty board becomes IDLE without a detached pin.

Use the keyed order cache
(`D/dashboard-board-anchor.js:31-111,252-258`) and existing panel keys
(`D/dashboard-board-staging.js:282-286`). Reject filtered, parked, hidden,
maximized or foreign-session candidates; do not hydrate the whole board to
resolve an anchor. Reference lists stay bounded to active-window candidates
and adjacent surviving keys; structural-order walks happen only on updates.
`morphBoard()` can replace a topic, rebuild its inner chain, or graft a frame
(`D/dashboard-board.js:334-398,442-468`,
`D/dashboard-board-staging.js:144-208`), so disconnected exact identity is
not grounds to discard the whole anchor.

Maintain the READING baseline until user displacement recaptures it, a newer
explicit navigation replaces it, or the board/session is disposed. Late
Mermaid completion, iframe/doc/mockup postMessage height growth and lazy image
load/decode above or inside the reading anchor must preserve that baseline
even **after 1500ms**, with no long-lived polling. Height changes below the
reading point produce no outer write. Frame messages already have source and
document-key checks (`D/dashboard-frames.js:626-637`); retain them.
Card RO alone cannot detect all internal rearrangements with unchanged card
height: use targeted load/known render-completion notifications and
mutation-triggered dirtying for the mounted anchor subtree, coalesced with
the same geometry pass. Use stored pre-change reference geometry for RO or
async notifications that arrive after the DOM already changed; capturing a
fresh anchor then would lose the displacement.

Input cancels target pin intent immediately. During a gesture, adjust the
saved desired reading offset by known user scroll displacement and accumulate
only residual content drift; on settle compensate that residual once.
Never snap back to a pre-gesture pixel offset. Hide/Overview suspends free
geometry work, reveal revalidates it, and session reset clears timers,
observers, pending geometry, references and ledger
(`D/dashboard-board-virtual.js:758-779`,
`D/dashboard-board-mount.js:353-369`). Preserve the existing public
`WsBoardAnchor` facade used by cards/rail/history
(`D/dashboard-board-anchor.js:526-558`).

### 6. Compatibility Tier: T0 transparent

This is a dashboard JavaScript asset-only behavior change, including the
shared `W/stream-view.js` / `W/card-find.js` integrations and tests.
No protocol, MCP
tool/argument, store, schema, config/manifest, tracker-event, route or
postMessage shape changes. Old binaries serve their original embedded assets
(`P/pages.go:32-61,782-824`); old pages keep their existing calls and data
formats. The unchanged stream envelope remains `{event,data}`
(`D/dashboard-stream.js:252-313`), and the existing asset-skew reload path
(`:824-843`) refreshes a kept-open page. The new page still consumes the
same board inputs and frame height messages
(`D/dashboard-board.js:479-507`,
`D/dashboard-frames.js:626-637`). Downgrade/reopen needs no recovery because
no new persisted scroll data exists; keep `ANCHOR_STORE` and height-cache
key/value semantics (`D/dashboard-board-virtual.js:10,30-31`,
`D/dashboard-board-anchor.js:113-117`) unchanged.
Tier evidence follows `ai-docs/manuals/release-compatibility.md`.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Dashboard board gesture, virtual, free-canvas, scroll, anchor, staging, mount, frames, cards-toolbar/sheet/drag/mount and update fragments; agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js and card-find.js; Node and Go tests. |
| scope.surface | cross-module | Dashboard controller integrates with shared whiteboard viewKit through window.WsBoardScroll; standalone whiteboard ownership must remain functional. |
| scope.new_public_symbol | yes | Decisions 1 and 5 introduce window.WsBoardScroll as the dashboard-to-whiteboard integration facade. |
| scope.new_type_contract | yes | Decisions 2 and 4 define set(top, why, options?), beginUpdate(reason), applyGeometryDelta(source, deltaOrAnchor), and balanced commitUpdate(token) with session/intent epochs. |
| scope.test_surface | new-files | Both phases require bounded sibling controller/integration tests registered in Go wrappers; Phase 2 adds TestBoardScrollUpdateBoundaryBrowser and its fixture alongside existing stability tests. |
| complexity.reuse_points | confirmed | Existing gesture owner read in agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js; ConvoScroll writer/ledger read in dashboard-convo-scroll.js#L42-L65; shared keep transaction read in agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js#L394-L449. |
| complexity.side_effect_risk | high | Replacing outer scroll ownership changes navigation, history restoration, resize compensation, gesture arbitration and lifecycle cleanup across shared clients. |
| risk.correctness | high | Concurrent user movement, nested updates, duplicate resize reports and replaced anchors require epoch validation and exactly one composed correction per batch. |
| risk.fit | moderate | Existing ordered classic-script fragments support the chosen extension, but the shared whiteboard bridge must preserve standalone behavior and existing ownership facades. |
| risk.test | high | Existing VM contracts cannot establish native momentum, pre-paint ResizeObserver correction or layout ordering; both phases require executed Chromium acceptance and new integration coverage. |
| risk.security_or_contract | moderate | New cross-module controller and transaction contracts must preserve frame source/document-key checks and standalone viewKit semantics; Decisions 5–6 prohibit protocol, storage and message-shape changes. |

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow Frontend Minimal Updates in the performance manual. Evolve legacy
  JS in place; independent new frontend modules follow
  `ai-docs/manuals/frontend-typescript.md`. Keep diagnostics project-neutral.
- Preserve the 100,000px nominal runway with existing boundary shrink,
  `FREE_BASE_WINDOW=3`, `FREE_MAX_WINDOW=8` **per side** (7-17 cards maximum
  including the anchor, clipped at edges), coverage 1.5 viewports,
  eviction hysteresis margin 4, caches and exemptions
  (`D/dashboard-board-virtual.js:12-42`,
  `D/dashboard-board-free-canvas.js:161-202,220-280,460-553`).
  “3-8 card window” means those existing radii, not an eight-card total cap.
  Keep active edit/selection, PTY, maximized, docked and Overview exemptions,
  keyed frame reuse, staged visible-topic updates, and reload/reveal behavior.
- Preserve all behavioral/cost contracts of
  `T/board-scroll-stability.test.cjs` and
  `P/frontend-perf-switch-scroll.test.js`; adapt fixture wiring when controller
  dependencies change, never weaken assertions or budgets. Required:
  zero scrollTop/layout reads in active native event listeners, at most one
  sampled outer top and zero synchronous card offsetHeight reads per ordinary
  scroll rAF, cached heights, read-before-write off-window collapse, zero cold
  collapse scrollTop reads, rAF scrollend, hysteresis/idle notification,
  bounded delta navigation, hidden->shown-only restore, zero-size report
  rejection and no idle frame loop. Source:
  `P/frontend-perf-switch-scroll.test.js:216-291,298-435,524-590,955-1142`,
  `T/board-scroll-stability.test.cjs:162-342`.
- Keep `bcol.wbScrollOwner = true`
  (`D/dashboard.js:449-450`, `D/dashboard-board-anchor.js:520`), preserving
  generic snapshot exclusion and pane reveal semantics. Keep
  `overflow-anchor:none` in free mode and absolute-Y/sticky geometry
  (`D/dashboard-board.css:490-518`), and separate inner-scroll semantics in
  `D/dashboard-layout.css:14-26,38-51,109-118`.
  Add **zero `:has(` CSS selectors**; existing occurrences are baseline only.
- All new/modified files use LF only. Every new/modified file stays
  **<40,960 B**; a pre-existing oversized file may remain oversized only with
  **<=0 B net growth** against the implementation base. Put comprehensive new
  tests in bounded sibling files, especially because the perf suite is already
  oversized. Record bytes for every touched JS and other source/test file at
  phase start and finish. Do not enlarge a near-limit fragment to hide helpers.
- Controller state stays in memory; no persistence migration. Tickets are
  Type 5 Git-tracked files. Scroll/controller actions add **zero file I/O
  and zero process spawns**. Compare DOM writes, geometry reads, layout
  batches, frames and timers per update/scroll action. Reuse one probe
  snapshot, keyed patches, observer data and frame batching; no whole-board
  scan per scroll/height event.

### Grounded byte-size audit

Baseline: 674d927a2; all rows have zero CR bytes. Implementation touchpoints
and read-only references are listed; only this ticket changes now.

| File | Bytes | Implementation budget |
| --- | ---: | --- |
| D/dashboard-board-gesture.js | 2,284 | <40,960 |
| D/dashboard-board-virtual.js | 37,216 | <40,960 |
| D/dashboard-board-free-canvas.js | 28,161 | <40,960 |
| D/dashboard-board-anchor.js | 28,631 | <40,960 |
| D/dashboard-board-scroll.js | 21,303 | <40,960 |
| D/dashboard-board-staging.js | 29,580 | <40,960 |
| D/dashboard-board-mount.js | 26,225 | <40,960 if touched |
| D/dashboard-board.js | 28,790 | <40,960 |
| D/dashboard-frames.js | 38,988 | <40,960 |
| W/stream-view.js | 35,955 | <40,960 |
| W/stream-navigation.js | 21,816 | <40,960 if touched; boot reference |
| W/card-find.js | 21,249 | <40,960 |
| D/dashboard-lifecycle.js | 16,056 | <40,960 |
| D/dashboard-layout-phase.js | 3,719 | <40,960 if touched; scheduler reference |
| D/cards-toolbar.js | 41,298 | **<=41,298; <=0 B net growth** |
| D/cards-sheet.js | 13,253 | <40,960 |
| D/cards-drag.js | 19,168 | <40,960 |
| D/cards-mount.js | 22,999 | <40,960 |
| T/session-swap-layout.test.cjs | 30,487 | <40,960 |
| D/dashboard-stream.js | 44,985 | <=44,985 if touched; integration reference |
| D/dashboard.js | 48,139 | <=48,139 if touched; ownership reference |
| D/dashboard-convo-scroll.js | 28,575 | Reference; <40,960 if touched |
| D/dashboard-board.css | 57,152 | <=57,152 if touched; style reference |
| D/dashboard-layout.css | 40,778 | <40,960 if touched; style reference |
| T/board-scroll-stability.test.cjs | 17,874 | <40,960 |
| P/frontend-perf-switch-scroll.test.js | 51,765 | <=51,765 if touched |
| T/board-scroll-stability.browser.cjs | 8,291 | <40,960 |
| P/board_snap_deck_test.go | 2,062 | <40,960 |
| P/board_snap_deck_browser_test.go | 2,275 | <40,960 |
| T/asset-source.cjs | 1,691 | <40,960 if touched |

## Phases

### Phase 1: Single controller, write funnel and gesture safety

Implement Decisions 1-3 and the ownership bridge portion of Decision 5.
Evolve `dashboard-board-gesture.js`, bind through lifecycle **before wbForm**,
and adopt/rebind idempotently on reset as Decision 1 specifies. Route both
writer tables plus navigation, cancellation and history aliases through
`BoardScroll`. Retain `WsBoardAnchor` and gesture helper callers as adapters; replace their
duplicate ownership state. Give history handles a balanced basic controller
begin/commit contract now, so there is no second outer writer while Phase 2
expands transaction orchestration.

Unify own-write attribution and explicit states. Fix the mutation-driven
`forceFull` gesture bypass at the common geometry/write guard. Keep window
hydration/coordinates current while corrections and shrink wait. Flush once
on scrollend/280ms quiet, including zero-motion gestures and held-pointer
recovery. Preserve immediate synchronous pin compensation outside gestures.
Scope: gesture/virtual/free-canvas/scroll/anchor, lifecycle, whiteboard
bridge, cards-toolbar/sheet/drag/mount, card-find and frames navigation.
Extract toolbar ownership work into the controller to keep it <=41,298 B.

Verification and exit criteria:

- Add bounded sibling controller tests using shipped source, manual timers,
  input events and native scroll delivery. Exercise every mapped writer,
  clamped and no-op writes, coalesced/delayed own events interleaved with
  genuine input, expiry, smooth cancellation, body-focused keyboard,
  inner-scroll isolation, scrollbar holds/lost release and session reset.
  Assert native handlers read geometry zero times; the ordinary scroll rAF
  retains the single-top-read budget.
- Execute real `dashboard-lifecycle.js` cold boot and warm session-swap
  order with history initialization from `stream-navigation.js`. Assert
  controller binding before the first keep, exactly one owner/listener set,
  safe adoption of a pre-existing owner, no stale handles/writes, and
  uninterrupted wbScrollOwner/native-anchor exclusion. Use the real layout
  scheduler and preserve the one-flush boot/warm layout-count contract.
- Instrument every writer in both tables (including aliases/scrollIntoView).
  Verify user drag autoscroll advances through the funnel while geometry
  remains deferred; inner find/history navigation leaves outer top unchanged.
- Register all new Phase 1 sibling Node suites in
  `P/board_snap_deck_test.go` or a bounded sibling Go runner as
  `TestBoardScrollControllerContracts` **in this phase**. CI executes Go
  shards (`.github/workflows/ws-mcp-ci.yml:183-187`), so direct Node commands
  alone are insufficient registration.
- Add a failing-before regression for `anchorSettle()` +
  `freeLayout(forceFull:true)` during wheel momentum near card 0, both signs
  of rebase, intervals >150ms and <280ms, with and without scrollend. Assert
  zero automatic outer writes while active, no premature runway clamp,
  every visible/new card positioned, latest update retained, and exactly one
  residual correction after settle. Verify identical calm geometry settles
  immediately and a repeated idle notification does nothing.
- Run BOTH suites from `agents-plugin-tool/`:
  `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/*.test.js`
  and
  `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/testdata/*.test.cjs`.
  Run targeted Go tests without short-mode skips:
  `env -u WS_PLAYWRIGHT_MODULE go test ./internal/wsdashboard -run 'TestBoard(Anchor|ScrollStability|FreeCanvas|Virtualize|DialAndPreview)Contracts|TestBoardScrollControllerContracts' -count=1`.
  Run `GOOS=windows go vet ./...`.
- Run real headless Chromium using installed Playwright:
  `WS_PLAYWRIGHT_MODULE=<absolute-playwright-module> go test ./internal/wsdashboard -run '^TestBoardScrollStabilityBrowser$' -count=1`.
  Extend the existing browser fixture to load the actual controller; include
  the mutation-during-momentum case, measuring setter and scrollTo calls.
  Exercise mobile and actual production multi-column layout (the current
  `T/board-scroll-stability.browser.cjs:31` forces one column), dock/undock,
  maximize/restore, Overview entry/exit, drag edge and inner navigation with
  unchanged outer top. Cover cold boot/warm swap ownership. Add assertions
  to this required runner/fixture in Phase 1; none may skip.
  Browser entry point is `P/board_snap_deck_browser_test.go:12-31,74-79`;
  current wheel fixture is `T/board-scroll-stability.browser.cjs:101-136`.
  The browser suite is applicable and required, not satisfied by VM tests or
  a skipped Go run. Record module/browser versions, command and assertions.
- Report per-action DOM/layout/frame counts, zero added file operations,
  touched-file byte deltas, LF audit and zero added `:has(` selectors.
  Existing contracts must pass before this phase has a Result.

### Phase 2: Update transactions, resilient reading anchors and late resizing

Depends on Phase 1. Implement Decisions 4-5 in board/staging/scroll/anchor/
free-canvas/virtual/frames and W/stream-view, plus required mount/reveal
callbacks. Preserve dashboard-stream receive/hold behavior and its size cap.

Bracket DOM mutation before anchor capture is lost, bring nested history,
hydration and frame replacement into the shared update, and remove
pre-layout outer `kept.h.apply()`. Restore inner scrollers independently,
then compose the projected canvas/anchor correction once. Coalesce frame
reports and card RO by absolute measured state, keeping synchronous pre-paint
compensation for actual RO drift and skipping duplicate follow-up rAF work.
Use keyed replacement/neighbor fallback, retain a normal reading anchor
beyond the old pin TTL, and cancel/rebase correctly on user takeover.
Suspend/reset/dispose must leave no stale epoch work or observer retention.

Verification and exit criteria:

- Add bounded integration tests that execute real `swap("board")`,
  `morphBoard`, `anchorSettle`, viewKit/history and frame/RO code together,
  rather than stubbing away the ordering. Instrument capture, DOM writes,
  layout/measure and actual outer writes. Verify capture-before-morph,
  layout-before-outer-restore, independent inner restoration and <=1 outer
  corrective write per batch, including nested history, sequential non-nested
  commits in one frame and multiple region messages. Test real
  `dashboard-layout-phase.js` with boot/warm lifecycle, preserving
  `session-swap-layout.test.cjs`'s one-flush/contiguous-read layout count;
  assert no final-write geometry reads or extra boot flush. Distinguish
  depth-close from batch-settle and RO synchronous completion.
  Duplicate notifications have zero additional correction.
- Exercise full and keyed board updates during wheel momentum at the first
  card boundary; accepted content/hashes and visible cards must survive
  deferral. Repeat with user movement between begin and commit, resize during
  smooth jump, explicit replacement navigation and session reset. Old tokens
  must never restore old pixels or another session's anchor.
- Test growth above the anchor, within the anchor card before the inner
  reading node, and below the reading point, using iframe/doc/mockup height
  batches, Mermaid completion and lazy image decode. Deliver them both before
  and >1500ms after landing, across multiple frames, and duplicate one frame
  measurement via card RO. Assert <=1px reading-offset error when compensation
  is allowed, no corrective write during gestures, correct residual once
  settled, no double delta, no RO loop and no painted uncorrected pinned
  frame. A RO-only correction must happen before its callback returns, and
  its rAF settle must be a no-op.
- Replace the exact node, then remove its id but keep a scoped entry/doc key,
  rebuild the whole topic with its topic key, then remove that topic and use
  a surviving next/previous key. Assert each fallback uses its captured
  offset, rejects hidden/foreign candidates, and does not silently drop
  compensation. Remove the entire captured eligible neighborhood while only
  distant uncaptured evicted old cards survive; assert deterministic first
  eligible fresh landing, bounded hydration, no undefined/stale geometry or
  repeated correction, and gesture-safe deferral. Also cover all-old-cards-
  removed and empty-board behavior, plus docked/inner scroll restoration.
- Re-run BOTH complete Node globs with `env -u WS_PLAYWRIGHT_MODULE` using
  Phase 1's exact commands; all existing stability/perf contracts remain.
  Run
  `env -u WS_PLAYWRIGHT_MODULE go test ./internal/wsdashboard -run 'TestBoard|TestAssembleDashboardScripts|TestGeneratedAsset' -count=1`
  and `GOOS=windows go vet ./...`.
  Register new integration suites in P's Go wrappers (retain Phase 1's
  `TestBoardScrollControllerContracts` registration) so CI executes them.
- Run
  `WS_PLAYWRIGHT_MODULE=<absolute-playwright-module> go test ./internal/wsdashboard -run '^TestBoardScrollStabilityBrowser$' -count=1`
  plus a new `TestBoardScrollUpdateBoundaryBrowser` runner/fixture. Use
  headless Chromium with actual shipped board/history/frame sources,
  production CSS and frame messages; perform real wheel input and late
  rendering, inspect visible anchor position, inner offsets, setter/scrollTo
  logs, missing/duplicate cards and page/RO errors. Cover replaced anchors,
  history-order inversion, post-TTL Mermaid/iframe growth, no-scrollend
  momentum, hide/show and reset. Repeat the Phase 1 mobile/multi-column,
  dock/undock, maximize/restore, Overview and inner-isolation matrix with
  transactions/late resizing enabled. Browser assertions must execute
  without skips; record results separately for each viewport/layout.
- Compare before/after DOM-operation/forced-layout counts for one board update,
  one batched frame resize and one ordinary scroll tick; keep idle frames at
  zero and the existing scroll read budgets. Record LF/byte-size/CSS audits
  for every touched file and prove T0 by confirming no protocol/store/schema
  diff. Document actual commands/results and any blocker precisely in the
  phase Result; no success claim from skipped or unrun acceptance checks.
