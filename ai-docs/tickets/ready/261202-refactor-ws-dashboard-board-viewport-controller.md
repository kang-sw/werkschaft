---
title: "화이트보드 BoardViewport 단일 컨트롤러: 가상 스크롤·자유 캔버스·BoardScroll 생명주기와 DOM 지오메트리 소유권 통합"
related:
  261201-feat-ws-board-single-scroll-controller: builds on its BoardScroll write funnel, attribution ledger, gesture states and update transactions (done; 637a00b81, 65a2af0f5, cd74e0745)
  261124-feat-ws-dashboard-board-designated-y-virtual-scroll: preserves its Designated-Y algorithm, 100,000px runway and bounded window (done)
  261202-feat-ws-dashboard-loaf-swap-stream-perf: shares the swap/boot/anchor/resize files; aligns with its Decision 6 ResizeObserver read/write split and Phase 1/2 boundaries; not a prerequisite in either direction
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f08b1b639071ce41
sage-review-completeness-reviewed: f08b1b639071ce41
---

# Whiteboard BoardViewport controller: unify virtual scroll, free canvas and BoardScroll lifecycle and DOM geometry ownership

## Background

After a warm session swap the main whiteboard panel can render blank, and
after boot the restored reading position can drift. The owner rejected a
patchwork hotfix and confirmed **`(2013)=a`**: Option A, lifecycle and
source-of-truth unification under one session-bound `BoardViewport`
controller (single state owner, atomic reset, one geometry pipeline,
compatibility façades), keeping the Designated-Y algorithm, the 100,000px
runway and the existing classic-script fragments rather than a TypeScript
rewrite.

Source aliases: **D** = `agents-plugin-tool/internal/wsdashboard/assets/`,
**T** = `agents-plugin-tool/internal/wsdashboard/testdata/`,
**P** = `agents-plugin-tool/internal/wsdashboard/`,
**W** = `agents-plugin-tool/internal/wswhiteboard/assets/`.

Findings (develop `14ddb7712`):

1. **BoardScroll owns scroll writes, not the DOM geometry they depend on.**
   The board-virtual `onSessionReset` hook (search `onSessionReset` in
   `D/dashboard-board-virtual.js`) clears `freeActive`, `freePos`,
   `freeLaidH`, the virtual store and the window, but does not remove
   `#bcol[data-board-free]`, the board region's runway `style.minHeight`,
   card `style.top` or off-window markers. That teardown exists only in
   `freeSuspend()` (`D/dashboard-board-free-canvas.js`). `resetSession()`
   (`D/dashboard-session-reset.js`) leaves regions in place until
   `applySwapContent` (`D/dashboard-session-swap.js`) writes each region's
   `innerHTML`; `#bcol` survives the swap with free-mode CSS, runway height
   and the old `scrollTop`. Boot then measures that mixed state.
2. **Split ownership.** Board viewport state is spread across
   `dashboard-board-virtual.js` (window, coordinate maps, body store),
   `dashboard-board-free-canvas.js` (free layout, pins, jump landing,
   runway), `dashboard-board-gesture.js` (`createBoardScroll`, states,
   ledger), `dashboard-board-anchor.js` (reading capture, boot settle,
   persisted anchor), `dashboard-board-scroll.js` (card RO, rebase,
   shrink), plus `dashboard-board-reveal.js`, `dashboard-board-mount.js`,
   `dashboard-session-reset.js`, `dashboard-session-swap.js`,
   `dashboard-session-view.js`, `dashboard-lifecycle.js` and
   `dashboard-layout-phase.js`. There are two window planners
   (`freeComputeWindow` and the virtual near/exempt set), selection, reading,
   navigation and pin state are held in several places, and the `anchorBoot*`
   globals (`anchorBootScrollTop`, `anchorBootBoardOffset`,
   `anchorBootTopPad`, `anchorBootMoreHeight`, `anchorBootMax`,
   `anchorBootAlign`, `anchorBootReading`) are reused by ordinary
   transactions through `anchorPhased` branches in free-canvas, gesture and
   anchor code.
3. **Coordinate-origin bug.** `boardReadingCapture` stores
   `getBoundingClientRect().top` (viewport coordinates) as `offset` and
   `cardOffset`. Boot seeding calls
   `BoardScroll.seedReading(anchorBootReading, bootY + anchorBootBoardOffset - BoardScroll.sampledTop - anchorBootReadingTop)`,
   where `anchorBootBoardOffset` is scrollport-relative: the scrollport's
   viewport origin (`#bcol` rect top plus `clientTop`) is missing.
   `seedReading()` then shifts every captured reference in place by that
   one blanket delta, whatever each reference's own coordinate change was.
   `T/board-scroll-update-harness.cjs` fixes `#bcol`'s rect top at 0, so the
   existing harness cannot observe the error.

## Decisions

1. **One session-bound `BoardViewport`.** A single controller owns board
   viewport state for the current session: generation, lifecycle phase,
   presentation (`flow` | `free`), measured viewport, selection, reading
   reference, interaction state and the pending transaction. Its parts:

   | Part | Owns | Never |
   |---|---|---|
   | `BoardViewport` | generation, lifecycle, presentation, measured viewport (`scrollportOriginY`, height, insets), selection, reading reference, interaction, pending transaction | writes DOM directly |
   | Geometry model | active window (one planner), designated coordinates, measured heights, runway bounds, deferred rebase | reads DOM |
   | DOM adapter | `#bcol[data-board-free]`, off-window markers, owned `inert`, card `style.top`, runway height, native scroll writes (the 261201 `set` funnel and its attribution ledger) | is read back as state |
   | Body store | detached/stashed bodies and their history, form and frame state; consumes the geometry model's window actions | chooses the window |
   | Session cache adapter | persisted anchor key/offset (`ANCHOR_STORE` format) and the shell-held height cache (`boardHeightCache`) | binds after mounting starts |

   DOM attributes and inline styles are outputs of the DOM adapter only;
   no code path reads them back as an alternate authority (for example
   `hasAttribute("data-board-free")` or `parseFloat(board.style.minHeight)`
   as state).
   Rejected: patching `onSessionReset` to also run `freeSuspend()` — owner
   rejected the hotfix (`(2013)=a`); it leaves the split ownership that
   produced the bug.
2. **Lifecycle state machine.**
   `DETACHED -> RESET -> MOUNTING -> READY(flow | free) <-> SUSPENDED(hidden | overview)`;
   any phase -> `RESET` atomically. `SUSPENDED` (page hidden, Overview) keeps
   the session's reading reference, caches and body store and resumes into
   `READY` through the geometry pipeline; it is distinct from a session
   `RESET`, which discards them. Interaction state is orthogonal and valid
   only in `READY`: `READING | GESTURING | JUMPING | PINNED`, with 261201
   Decision 3's entry/exit rules, the 280ms quiet interval and the 1.5s
   landing assistance unchanged. 261201's `IDLE` maps to "not `READY`".
3. **Atomic `reset()`.** One synchronous operation with no yield point,
   called by `resetSession()` after `resetBoardCards()` (so the cards
   framework's unmount still sees its nodes) for warm swap, and on
   disposal: advance the generation -> cancel plans, jumps, pins, timers,
   rAFs, observers and listeners -> through the DOM adapter remove
   `#bcol[data-board-free]`, clear the runway height, card tops, off-window
   markers and owned `inert`, and drop the board region's stale children
   (Decision 14) -> reset native scroll to 0, the reading
   reference, the window and the body store, invalidating every outstanding
   handle/token -> neutral unmeasured state (`RESET`). It runs behind the
   existing session-transition hold (`resetBoardCards` calls `WsCards.unmount`,
   which sets `data-session-hold` on `#bgal` and `inert` on the board region
   and `#bgal`, `D/cards-mount.js#L236-L237`; the CSS hides only `#bgal`'s
   children, `D/dashboard-gallery.css#L48`; the hold is set after
   `sessionRun(sessionResetHooks)` inside the same synchronous `resetSession()`,
   `D/dashboard-session-reset.js#L27-L30`, and is released by
   `WsCards.mount`, `D/cards-mount.js#L299`, at the start of `bootSession`,
   or by `WsCards.releaseSessionHold`) so the outer
   shell and gallery layout stay retained during the fetch gap; `#bcol`
   and the board region element keep their boxes. Calls from a
   stale generation are no-ops. Repeated `reset()` is idempotent.
   Rejected: deferring the DOM teardown to the start of mounting — it splits
   the reset across the fetch gap (owner contract `(2013)=a` item 3 requires
   one indivisible operation).
4. **Mounting order.** `MOUNTING` binds the session cache adapter (the new
   page's `ANCHOR_STORE` key and `boardHeightCache()`) and binds the
   controller to `#bcol` geometry-neutrally before the first `wbForm()` /
   history `kit.keep()` (bind-before-history, 261201 Decision 1), then
   measures the viewport once and runs the geometry pipeline to `READY`.
   Today `ANCHOR_STORE` and `freeHeightCache` rebind in an `onSessionBoot`
   hook, which `applySwapContent` runs after `bootSession`. The readers found
   so far defer to `wsReadPhase` and see the new key, but nothing prevents a
   synchronous reader or an `anchorStore()` write during `bootSession` from
   using the old one; the rebinding moves into `MOUNTING`'s first step so
   the ordering holds by construction.
5. **One geometry pipeline: `PREPARE -> MEASURE -> COMPUTE -> APPLY -> PUBLISH`.**
   Boot, board updates, card resize, viewport resize, toolbar inset
   mutation, anchor restore, reveal and Overview resume all run it.
   `PREPARE` snapshots the transaction-local reading references and marks
   dirty keys; `MEASURE` takes every DOM read the pass needs in one read
   phase (entry box sizes, the reading references' rects, scrollport
   origin and top); `COMPUTE` is pure (window, coordinates, runway bounds,
   one composed scroll destination); `APPLY` writes once through the DOM
   adapter (`set` at most once); `PUBLISH` updates selection, rail, pending
   state and the reading baseline (repeat publications of identical geometry
   are no-ops). It follows `D/dashboard-layout-phase.js`: reads precede
   final writes, work generated by final writes waits for the next frame,
   and no write->read cycle occurs inside `MEASURE`.
   ResizeObserver deliveries keep pre-paint correction: the RO callback
   collects entry heights and the required reading geometry, computes the
   batch and applies once before returning; its rAF follow-up for the same
   generation is a no-op. Blanket deferral of RO correction to rAF is
   rejected (paints an uncorrected frame; 261201 Decision 4). This is the
   same split as 261202-feat-ws-dashboard-loaf-swap-stream-perf Decision 6:
   sizes from entry box sizes, remaining reads before writes, anchor and
   free-card observers may merge into one delivery.
6. **No boot offset bridge.** `anchorBoot*`, `anchorPhased` branches and
   `seedReading()` are removed. Each transaction holds its own snapshot.
   All reading geometry uses one origin, the scrollport's viewport top
   (`scrollportOriginY` = `#bcol` rect top + `clientTop`), with explicit
   conversion `viewportY = scrollportOriginY + boardOriginY + cardY - scrollTop`
   (`boardOriginY`: board region top within the scroll content). Each
   reference projects its own coordinate change (its card's `cardY` delta
   plus its in-card offset), never a single blanket shift; snapshots are
   immutable once captured.
7. **Compatibility façades.** `window.WsBoardScroll`, `WsBoardAnchor` and
   `WsBoardVirtual` keep their current method names and semantics and
   delegate to `BoardViewport`; they hold no state of their own after
   Phase 3. External callers (`W/stream-view.js`, `W/card-find.js`,
   `D/cards-*.js`, `D/dashboard-frames.js`, rail and history) keep calling
   the façades. Removing the façade globals is out of scope. This
   supersedes `e5fd50a6` / 261201 Decision 1's "single BoardScroll owner":
   the owner's `(2013)=a` moved state ownership to `BoardViewport`, while
   261201's write funnel, ledger and gesture rules move intact into the DOM
   adapter and interaction state.
8. **Classic-script placement.** `BoardViewport`, the geometry model and the
   DOM adapter are new classic-script fragments in `D/`, registered in the
   `pages.go` script list before their consumers. The board fragments share
   one concatenated scope and the controller must bind synchronously before
   history initialization, which an asynchronously loaded generated ESM
   module cannot do. `ai-docs/manuals/frontend-typescript.md`'s existing
   fragment exception applies (as in 261201 Decision 1); the owner chose no
   TypeScript rewrite (`(2013)=a`).
   Rejected: a TypeScript module under `agents-plugin-tool/frontend/src/` —
   loads after the synchronous boot path and outside the shared scope.
9. **Preserved invariants.** 100,000px nominal runway with boundary shrink;
   natural variable heights; bounded active window (`FREE_BASE_WINDOW=3`,
   `FREE_MAX_WINDOW=8` per side, 1.5-viewport coverage, hysteresis margin
   4); parked and `inert` exemptions (edit/selection, PTY, maximized,
   docked, Overview); tail reachability; the inclusive 0.5px tolerance
   (`cd74e0745`); 120px restore visibility; persisted anchor formats
   (`ANCHOR_STORE`, height cache key/value); bind-before-history;
   synchronous target navigation; pre-paint RO correction;
   `bcol.wbScrollOwner = true` and free-mode `overflow-anchor:none`.
10. **Alignment with 261202-feat-ws-dashboard-loaf-swap-stream-perf.** Neither
    ticket blocks the other. Whichever lands second rebases onto the first:
    its counting tests, the swap budget `MAX_FORCED` in
    `T/swap-layouts.browser.cjs` at its value on the implementation base, and
    the one-flush contract of `T/session-swap-layout.test.cjs` stay passing.
    That ticket's Decision 6 targets (`anchorSize`, `freeOnCardResize`,
    `freePinSync`, `BoardScroll.syncGeometry` / `applyGeometryDelta`) map to
    this ticket's `MEASURE`/`APPLY` split. If that ticket's Phase 1 has
    landed on the implementation base, its `boardReadingCapture` changes
    (probe memo, window start at the reading line) are kept and rebased onto
    Decision 6's coordinates; if not, this ticket leaves that capture's
    candidate window and memo as they are. If that ticket's Phase 2 landed
    first, its counting tests are migrated onto the pipeline, never deleted.
    If this ticket lands first, its Phase 3 Result lists every renamed or
    deleted symbol the LoAF ticket's unimplemented phases name
    (`freePinSync`, `freePinLayout`, `freeOnCardResize`, `anchorSize`,
    `BoardScroll.syncGeometry` / `applyGeometryDelta`) with its replacement
    (pipeline step or façade method), so the lead can revise those phases.
11. **Phasing.** Each phase lands its regressions failing-first inside the
    phase (each new test fails on the phase's base and passes at its end).
    Rejected: a separate tests-only first phase — registering failing tests
    in the Go wrappers breaks CI, and skip markers would hide them.
12. **Compatibility tier T0.** Client-side dashboard assets and tests only:
    no MCP tool or argument, `/mcp` hello, route, fragment payload,
    postMessage, store, persisted-key or event-type change
    (`ai-docs/manuals/release-compatibility.md`). `ANCHOR_STORE` and
    height-cache formats are unchanged, so downgrade needs no recovery. A
    worker that finds a server, payload or persisted-format change necessary
    stops and reports.
13. **Byte headroom.** `dashboard-board-virtual.js` (37,565 B),
    `dashboard-board-anchor.js` (37,331 B) and `pages.go` (37,203 B) leave
    about 3.4-3.7 KB under the 40,960 B limit. New controller code goes into
    the new fragments (Decision 8); existing board fragments only gain
    delegation calls. If a phase would push an existing file to the limit,
    that phase moves the code it replaces out of that file into the
    controller fragments; it never minifies or packs lines. At the end of
    Phase 3 the existing board fragments (virtual, anchor, gesture,
    free-canvas, scroll) are each no larger than at the develop base.
    Rejected: allowing growth up to the limit per phase — Phase 1 alone
    adds façade delegation and would leave Phase 2 no room.
14. **Stale board drop, no board hold.** The old session's board DOM stays
    in the region until `applySwapContent` replaces it, and once free-mode
    geometry is cleared it would reflow in flow mode (off-window cards are
    `display:none` and laid-out cards absolute only under
    `[data-board-free]`). So `reset()` removes the board region's session
    content (the region element and `#bcol` stay, keeping their boxes), on
    pages with and without a card board. Nodes the cards framework keeps
    across sessions stay in place: its toolbar (held in `cards-mount.js`
    and reinserted as the region's first child on every mount) stays
    attached, so its ResizeObserver never sees it detached and no extra
    fit pass runs. The fetch gap shows the empty board
    surface inside the retained shell. No paint can show an unsettled new
    board: `applySwapContent` writes the regions, runs `MOUNTING` through
    its first `APPLY` and `wsLayoutFlush(true)` in one task. Readers during
    the gap (for example `holdsDraft` -> `boardAnswers()`) see an empty
    board, matching the already-reset session; the swap saved the old
    session's draft before `resetSession()`. The gallery hold
    (`data-session-hold` on `#bgal`) and its release in `WsCards.mount`
    stay unchanged. A fetch or boot error ends in `fail()`'s replacement
    navigation; a cancel (`wsPrepareCancelLeave`, or an empty-rid swap after
    a reset) ends in `location.reload`; a superseded swap (the `!live()` branch of `swapSession`)
    is followed by the newer swap's region writes and mount.
    Rejected: a `visibility: hidden` board hold released after the first
    `APPLY` — `visibility` inherits, so `boardReadingEligible`
    (`D/dashboard-board-anchor.js`) and viewKit's rendered probe
    (`checkVisibility({visibilityProperty:true})`, `W/stream-view.js`)
    would reject every node during the first `MEASURE` and history
    `kit.keep()`, and the hidden stale board would still be laid out once
    in flow mode during the gap (a 1,000-topic layout no budget measures).
    Rejected: moving `WsCards.mount`'s release to after `APPLY` — the cards
    mount runs before `wbForm` and owns the gallery's retained layout
    (`7608646b`).
15. **One pin source.** `PINNED` and its target (card key, node, landing
    offset, expiry) are fields of `BoardViewport`'s interaction state.
    `freePin` / `freeJump` in free-canvas stop being authorities: Phase 2
    reads them from the controller, Phase 3 deletes them. `state()` on the
    `WsBoardScroll` façade reports the controller's interaction state.
    Rejected: deriving `PINNED` from `freePin` — keeps two pin sources
    (today `state()` reports `READING` whenever `freePin` is null,
    `D/dashboard-board-gesture.js#L559`).

## Constraints

- **Frontend language.** Edits stay in classic-script fragments
  (Decision 8); existing fragments are not converted to TypeScript.
- **File size and line endings.** Every new or modified file is LF-only and
  stays below 40,960 B; a pre-existing oversized file may stay oversized
  only with zero net growth against the implementation base (261201
  precedent). Record touched-file bytes at phase start and end.
- **Performance.** Follow `ai-docs/manuals/performance.md`
  `## Frontend Minimal Updates`: zero geometry reads in native scroll
  listeners, at most one sampled outer top per ordinary scroll rAF, zero
  synchronous card `offsetHeight` reads per scroll rAF, no idle frame loop,
  one probe snapshot per pass, zero added file I/O and process spawns.
  Existing budgets in `T/board-scroll-stability.test.cjs`,
  `P/frontend-perf-switch-scroll.test.js`, `T/session-swap-layout.test.cjs`
  and `T/swap-layouts.browser.cjs` are never weakened.
- **No new `:has(` CSS selectors.**
- **Tests.** Follow `ai-docs/manuals/testing.md`. Never run `go test`
  locally on Windows; Go and Chromium suites run remotely on w5090.
- **Shipped surface.** `ai-docs/manuals/shipped-surface-boundary.md`
  applies to every string an agent reads.
- **Out of scope.** Removing the façade globals; changing Designated-Y
  coordinates, window radii or runway size; whiteboard standalone pages
  and inner topic/card scrollers (viewKit keeps them); server-side fragment
  or payload changes; the LoAF ticket's stream coalescing and progressive
  fill.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/)

## Prior Art

- 261201 (done): `createBoardScroll` single writer `set(top, why, options)`,
  bounded attribution ledger, `beginUpdate` / `applyGeometryDelta` /
  `commitUpdate`, resilient reading anchors and `TestBoardScrollUpdateBoundaryBrowser`.
- 261124 (done): Designated-Y virtual scroll and 100,000px runway.
- `freeSuspend()` in `D/dashboard-board-free-canvas.js`: the complete
  free-mode DOM teardown the reset must perform.
- `ConvoScroll` (`D/dashboard-convo-scroll.js`): explicit modes and reset.

## Prior Decisions

- 261201-feat-ws-board-single-scroll-controller (2026-12-02, commit 0a70c87d): "single-write BoardScroll controller, explicit state machine, outer-write migration, Go/HTML asset registration" — bearing: constrains
- e5fd50a6 (2026-12-01, commit): "Retain the existing bounded free-canvas architecture and evolve dashboard-board-gesture.js into a single BoardScroll owner, avoiding an unnecessary module migration." — bearing: contradiction-candidate
- 7608646b (2026-12-01, commit): "The shell already survives swaps; retaining its outer layout state avoids a reset/fetch/boot expansion without placeholders, geometry snapshots or changes to the always-open gallery policy." — bearing: constrains
- 6d6a0fc1 (2026-11-30, commit): "Disposal must preserve the outgoing session's exact saved cards and terminal tabs. Reusing user-close paths would erase persistence or terminate remote resources." — bearing: constrains
- 26280e08 (2026-11-28, commit): "Preserves free-canvas Y coordinates (freePos) and laid-out height (freeLaidH/freeHeightCache) across topic/card/panel maximize and restore ... preventing anchorSettle from falling back to FREE_RUNWAY_MID (50000)" — bearing: constrains
- 3c28a968 (2026-11-29, commit): "Split dashboard-board-anchor.js (103.0 KiB) into four cohesive single-IIFE fragments under 40 KiB each ... Wave 1 Batch B" — bearing: constrains
- 261124-feat-ws-dashboard-board-designated-y-virtual-scroll (2026-11-24, commit 496eb4e3): "variable-height Designated-Y anchor-relative free-canvas virtual scrolling in #bcol (T0 client-only CSS/JS change)" — bearing: supports
- 312755d1 (2026-11-30, commit): "Batch boot/swap preparation before one geometry-read/apply pass, defer iterative toolbar probes and nonfree virtualization to later session frames" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | D/dashboard-board-virtual.js, dashboard-board-free-canvas.js, dashboard-board-gesture.js, dashboard-board-anchor.js, dashboard-board-scroll.js, dashboard-session-reset.js, dashboard-session-swap.js, cards-mount.js, pages.go, new D/ fragments |
| scope.surface | cross-module | window.WsBoardScroll, WsBoardAnchor, WsBoardVirtual façades shared with W/stream-view.js, W/card-find.js, D/cards-*.js, dashboard-frames.js, dashboard-rail.js |
| scope.new_public_symbol | yes | new BoardViewport controller and window-level façade delegation; no exported Go symbol |
| scope.new_type_contract | yes | BoardViewport lifecycle phases, reset() generation contract, per-transaction reading snapshot replacing anchorBoot* |
| scope.test_surface | new-files | existing T/board-scroll-*.test.cjs, T/session-swap.browser.cjs, T/swap-layouts.browser.cjs; new Node suites plus Go wrapper required (Phase 1 verification) |
| complexity.reuse_points | confirmed | freeSuspend teardown (D/dashboard-board-free-canvas.js#L118-L154), BoardScroll set funnel and ledger (D/dashboard-board-gesture.js), session hooks (D/dashboard-session-scope.js#L64-L65), layout phases (D/dashboard-layout-phase.js) all read |
| complexity.side_effect_risk | high | state spread over ten fragments and reset/boot ordering shared with swap; globals anchorBoot*/anchorPhased read in free-canvas, gesture, anchor and virtual code |
| risk.correctness | high | atomic reset, coordinate-origin fix and two window planners changed together; warm swap blank-board regression class |
| risk.fit | high | touched files at 37,565 B (virtual), 37,331 B (anchor), 37,203 B (pages.go) leave 3.4-3.7 KB under the 40,960 B limit for added controller code; concurrent 261202-feat-ws-dashboard-loaf-swap-stream-perf edits the same files |
| risk.test | high | existing harness fixes #bcol rect top at 0 (T/board-scroll-update-harness.cjs#L109); Chromium A to B to A at 1/280/1000 topics needs w5090 |
| risk.security_or_contract | low | T0 client-only assets; no MCP, route, payload or persisted-key change (Decision 12) |

## Phases

### Phase 1: BoardViewport lifecycle, atomic reset/mount and coordinate snapshots

Introduce `BoardViewport` with the lifecycle state machine (Decision 2), the
session cache adapter, the DOM adapter's reset/teardown and scroll funnel,
and the `WsBoardScroll` / `WsBoardAnchor` / `WsBoardVirtual` façades
delegating lifecycle and reset to it (Decision 7). Implement atomic
`reset()` behind the session hold (Decision 3) and the mounting order
(Decision 4). Replace `anchorBoot*` and `seedReading()` with
transaction-local snapshots and the single scrollport origin (Decision 6).
The two window planners and the geometry writes outside boot may remain as
they are, called through `BoardViewport`, until Phase 2.

Verification (new tests fail on the develop base):

- Node: after an A(free, scrolled) -> reset, `#bcol` has no
  `data-board-free`, the runway height and card tops are cleared, the board
  region holds no session content (the cards unmount ran first, saved
  cards are intact, and the persistent cards toolbar stays attached),
  scroll is 0, no timer/rAF/observer of generation A fires, and a stale handle is a
  no-op; repeated reset is idempotent; `MOUNTING` binds `ANCHOR_STORE` and
  the height cache before the first `kit.keep()`.
- Extend `T/board-scroll-update-harness.cjs` with a configurable nonzero
  `#bcol` rect top (scrollport origin) and nonzero board origin; boot
  restore lands the persisted reading reference within 0.5px at both
  origins, each reference projected by its own delta.
- Chromium: `TestSessionSwapBrowser` gains an A -> B -> A warm swap with 1,
  280 and 1,000 topics where A is in free mode and scrolled: the board is
  never blank after mount, B starts from its own stored anchor, returning to
  A restores A's anchor within 0.5px, and the shell/gallery layout does not
  shift during the fetch gap; during the gap the board region holds no
  session content (Decision 14), no frame paints the stale board reflowed in flow mode, and
  the gap's frame cost at 1,000 topics is recorded in the Phase 1 Result
  for information only (no wall-clock assertion; the gating check is that
  the region holds no stale node from the reset until the region write). The first boot pass
  after the swap captures a reading reference and the history `kit.keep()`
  captures its anchor (no eligibility probe rejects the new board). Hidden
  cold boot and hidden warm boot reveal correctly. A superseded swap ends
  with the newest session's board mounted, and a failed fetch navigates
  (Node or Chromium).
- Before any Phase 1 change, record the develop-base per-action counts
  (DOM writes, forced layouts, frames) for one board update, one RO batch
  and one scroll tick in the Phase 1 Result; Phase 3 compares against
  them.
- Existing suites pass with no new failures against the develop base:
  `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/*.test.js`,
  `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/testdata/*.test.cjs`,
  `npm run --prefix agents-plugin-tool/frontend verify`,
  `GOOS=windows go vet ./...`, and on w5090
  `go test ./internal/wsdashboard -run 'TestBoard|TestSessionSwap|TestSwapLayoutPhase|TestAssembleDashboardScripts|TestGeneratedAsset' -count=1`
  (`TestSwapLayoutPhaseContracts`, which runs
  `T/session-swap-layout.test.cjs`, is not matched by the former
  `TestSessionSwap` prefix: `P/swap_layout_phase_test.go#L8`)
  plus `WS_PLAYWRIGHT_MODULE=<module>` runs of
  `TestBoardScrollStabilityBrowser`, `TestBoardScrollUpdateBoundaryBrowser`,
  `TestBoardRevealBrowser`, `TestSessionSwapBrowser`,
  `TestSwapForcedLayoutsBrowser` (`T/swap-layouts.browser.cjs`, `MAX_FORCED`;
  `P/warm_switch_reads_browser_test.go#L71`) and
  `TestBoardSnapDeckFeelBrowser`, none skipped. New Node suites are
  registered in a Go wrapper so CI runs them.

### Phase 2: unified geometry pipeline and observer migration

Depends on Phase 1. Implement the geometry model with one window planner
(retire the second), and route boot, updates, card RO, viewport resize,
toolbar inset mutation, restore, reveal and Overview resume through
`PREPARE -> MEASURE -> COMPUTE -> APPLY -> PUBLISH` (Decision 5). The DOM
adapter becomes the only writer of free-mode attribute, off-window markers,
owned `inert`, card tops, runway height and native scroll; remove reads of
those outputs as state. The body store consumes window actions. `SUSPENDED`
(hidden, Overview) suspends and resumes through the pipeline.

Verification (new tests fail on the develop base):

- Node counting tests with a fake layout engine (read after write = one
  forced layout): one RO delivery with anchor and card entries applies once
  before the callback returns, forces no layout after a write, and its rAF
  follow-up is a no-op; viewport resize, inset mutation, restore and reveal
  each run one `MEASURE` and at most one `set`; one window planner decides
  every window change; no code reads `data-board-free` or runway
  `minHeight` as state (source check).
- Overview enter/exit and hide/show preserve the reading reference within
  0.5px and never pass through `RESET`.
- The Phase 1 suites and browser runners, plus wheel and momentum, RO
  growth above/below the reading point, Overview and dock/undock cases in
  `TestBoardScrollStabilityBrowser` / `TestBoardScrollUpdateBoundaryBrowser`
  at a nonzero column origin (the fixtures set a nonzero `#bcol` rect top,
  for example a leading header above the column, if they have none today);
  snap-deck feel unchanged.

### Phase 3: dead state removal and acceptance

Depends on Phase 2. Delete the state and branches the controller replaced
(`anchorPhased`, duplicated `freeActive`/`freeSuspended` flags, per-fragment
pin and jump state, unused reset code), leave the façades stateless
(Decision 7), migrate in-dashboard callers inside the touched fragments,
and record the byte audit.

Verification:

- Source checks: no `anchorBoot*`, `seedReading` or second window planner
  remains; façade objects hold no state.
- Full Node matrix and every browser runner listed in Phase 1 pass on
  w5090, none skipped, at mobile (390x844) and production split (1440x900)
  layouts, with a nonzero column origin; A -> B -> A at 1/280/1000 topics;
  hidden cold/warm boot; wheel/momentum/RO/Overview/docking.
- Per-action DOM-write, forced-layout and frame counts for one board update,
  one RO batch and one scroll tick are no worse than the develop-base
  counts recorded in the Phase 1 Result;
  zero added file operations; touched-file bytes, LF and `:has(` audits.
- LOOK: warm swaps between large boards never show a blank or shifted
  panel; restore lands on the same reading line. The Phase 3 Result
  records the counts, the audits and the LOOK observation.

## Execution Checkpoint (823747d43) - 2026-12-02

Incomplete Phase 1 implementation is preserved in commit
`823747d43ad9e774fe71b5dc6743331160d5dddc` on
`impl/develop/herbs-elude-power`, based on
`dac036c769da3a0bb4ac068364e93f77bd8a12c3`. No phase has passed its
acceptance contract; Phases 2 and 3 have not started. The retained worktree is
`D:\Workspace\Repos\.ws-worktrees\devenv\flyaway-fifteen-judgingly`.

The run stopped under the worker non-convergence rule after the known
`testdata/session-reentry-burst.test.cjs:319` failure (expected 1, got 0)
was accidentally reproduced in a broad local command after the pre-edit
remote baseline had already failed there. The lead plans to grant a baseline
exception on retry; that exception was not granted during this run.

Checkpoint: lifecycle/reset, early cache binding, immutable coordinate
snapshots, three registered controller/geometry/DOM fragments, six new Node
contracts and unexecuted real-session browser scenarios. The existing planners,
`anchorPhased` and ordinary geometry ownership remain for later phases.
The commit records the 42-file checkpoint and implementation rationale.

Verification evidence and gaps:

- The implementer verified all six new contracts red against the starting
  assets through a read-only git-blob overlay and green against the checkpoint.
  Its last local broad Node command passed 2,278 tests, failed zero and skipped
  30 of 2,308, including the exact known baseline failure and existing opt-ins:
  `node --test --test-skip-pattern '^dashboard-whiteboard-only deduplicates merge\+observer, skips non-fold mutations, and keeps unchanged turns$' agents-plugin-tool/internal/wsdashboard/*.test.js agents-plugin-tool/internal/wsdashboard/testdata/*.test.cjs`.
- Remote checkpoint batch `exec_engorge-tableware-broadways` exited 2 after
  frontend bundle build and `python3 scripts/generate-package-assets.py`.
  `gofmt -d internal/wsdashboard/warm_switch_reads_browser_test.go internal/wsdashboard/board_viewport_contract_test.go`
  found an introduced unterminated quoted string at
  `warm_switch_reads_browser_test.go:75–77`: the `strings.Repeat` argument
  contains literal newlines. Correct it to an escaped newline sequence first.
  Subsequent remote Node, frontend verify, vet, Go and Chromium commands were
  never reached. No phase acceptance or LOOK observation is claimed.
- Pre-edit remote baseline `exec_playroom-tissue-spoiled` exited 1:
  `python` was unavailable, preventing preparation and the first JS glob.
  CJS recorded 1,404 pass, one failure and 18 skips of 1,423. The Go selector
  also found existing `TestBoardTopicsClientHiddenAndRecovery` (URL fixture
  omits `itemstates=1`) and `TestBoardOverviewShortcutTargets` (extracted
  fixture lacks `window`) failures. Frontend verify recorded 256 pass;
  Windows vet exited zero. No baseline repairs were included.
- Pre-edit local measurement on the unchanged 24-card update harness:
  select index 3, place its paragraph at 20px, settle wheel quiet for 281ms,
  remember the paragraph and reset counters. A keyed t0 revision update used
  33 DOM writes, zero native writes, three modeled layout flushes and one
  rAF round. One RO delivery growing card 2 by 100px used five DOM writes,
  one native write, two flushes and one rAF round; correction was synchronous
  and its follow-up added no writes/flushes. A native +20px scroll tick used
  zero writes, one flush and one rAF round, with one outer-top read and zero
  card-height reads. Each action used a fresh world. Compare the same fixture
  in Phase 3; these are fake-layout counts, including the harness's initially
  dirty flush, not Chromium trace counts.
- Starting bytes: virtual 37,565; anchor 37,331; gesture 33,547; free-canvas
  31,385; scroll 22,485; pages.go 37,203. Checkpoint counterparts: 37,322;
  35,431; 32,887; 31,492; 22,492; 37,294. The implementer audited all 42
  touched files as LF, new files below 40,960 bytes, existing oversized
  fixtures with no net growth, and no added `:has(`. Phase 3 must still meet
  the existing-fragment no-growth requirement.
- No local Go build/test/vet, merge, push or worktree release occurred.
  Independent lite review, phase Results and closure were omitted because
  the run stopped before acceptance.

Runner update authorized by the lead: use
`bash D:/sys_lock.sh remote w5090 parallel-run board-viewport 20 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\flyaway-fifteen-judgingly' -- '<batch>'`
for subsequent remote runs, with `python3`. Keep the worktree frozen for the
entire pending/running sync job and await completion notifications without
polling loops. Set remote PATH to
`$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH`; Chromium requires
`WS_PLAYWRIGHT_MODULE=/tmp/shellredesign-pw/node_modules/playwright` and
`PLAYWRIGHT_BROWSERS_PATH=/home/sw.kang-libhbs/.cache/ms-playwright`
because the browser wrapper replaces HOME.

Resume after the lead's retry authorization: repair the Go string, complete
Phase 1 remote acceptance and allocated review, record its Result, then execute
Phases 2 and 3 and close only after their contracts pass.

### Resumed retry checkpoint (194541cdd) - 2026-12-02

This supersedes the pending baseline-exception and Go parse-defect status
above. The lead explicitly resumed the worker: the exact session-reentry
Node title may be skipped, along with pre-existing Go tests
`TestBoardTopicsClientHiddenAndRecovery`, `TestEntryRowsClientRecovery`,
`TestPanelRowsClientRecovery` and
`TestDocFrameDesktopModifiedClickGoesToHost`. Neither targeted remote run
included these excluded tests. The Go string was repaired in `2003f7fa1`;
the Overview extraction fixture now supplies `window` and passes.

Incomplete Phase 1 corrections are committed in
`194541cdd7ab729f1f91b6bfa788bc6650765828`: bounded boot preparation before
history, measured boot heights, unchanged-RO fast path, no-op document restore,
hidden zero-height suspension and source-backed browser fixture repairs.
The previous broad Node matrix predates these corrections. Current affected
Node evidence is 88/88, lifecycle/coordinate/boundary 64/64, cache 4/4.
New boot-height, unchanged-RO and no-op restore regressions failed first.

Resumed remote run 2, `exec_gondola-neglector-spoiled`, exited 1 after
8m6.6s; its full 79,861-byte output was read by the implementer. Generation
and gofmt succeeded. Sixteen targeted Go tests passed in 3.508s, including
ten new lifecycle/coordinate contracts and cold/warm one-flush checks.
Chromium boundary tests passed 28/28 at both required sizes.
`TestSwapForcedLayoutsBrowser` passed: A/B/A counts 5/5/5, limit 6.
Required reset teardown followed by native scroll zero was preserved.

The resumed audit stopped for non-convergence: Reveal's wheel-input root
failed a second time. No further fixes or runs followed. Browser failures:

- `testdata/board-reveal.browser.cjs:100`: timeout waiting for
  `userScroll > 0 && bcol.scrollTop > 0`.
- `board-snap-deck-feel.browser.cjs:278,405,474`: selected neighbor topic
  3 instead of 4; post-smooth correction false; Overview topic 5 instead of 6.
  Three of six cases passed, including the tail/runway/reversal case.
- `board-scroll-stability.browser.cjs:263`: inner navigation expected
  outer top 0, actual 47204 at both sizes. Four of six cases passed; these
  two production cases passed resumed run 1, so this regression remains open.
- `session-swap.browser.cjs:496`: first hidden reveal never reaches
  free/READY. The new 1/280/1000 A/B/A, origin, gap, own-anchor restore and
  superseded-swap matrix was not reached; the older A/B/A resource logs
  do not establish that acceptance.

Retry the six browser selectors from Phase 1 using the existing
`parallel-run`/sync/freeze rules after diagnosing these failures. No
screenshots were captured. No independent review, phase Result or closure
is claimed; Phases 2 and 3 remain untouched. The clean retained branch was
confirmed at `194541cdd`. Runtime files remain below 40,960 bytes and LF;
free-canvas and scroll still need Phase 3's no-growth audit. A transient
ws read-command holder-start timeout was bypassed with the Git Bash read
tool; it is outside this ticket's implementation scope.
