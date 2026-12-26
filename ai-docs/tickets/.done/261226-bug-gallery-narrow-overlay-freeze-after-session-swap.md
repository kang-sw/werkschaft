---
title: "세션 전환 후 고정 갤러리 협폭 오버레이 좌표 고착 및 리사이즈 포인터 가드 보강"
related:
  261114-bug-ws-dashboard-history-paint-resizeobserver-loop: idea ticket with the same ResizeObserver warning text; those warnings are out of scope here
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d480bf5f53a4824b
sage-review-completeness-reviewed: d480bf5f53a4824b
promoted: 2026-12-26
completed: 2026-12-26
---

# Gallery Narrow Overlay Freeze After Session Swap

## Background

The fixed gallery's narrow overlay can keep stale coordinates across an
in-place session swap. The cause is verified in code and matches the Owner's
2026-12-26 21:33 KST frontend dump and screenshot. The missing `opt.layout`
call was also reproduced in memory with the production `cards.js` over the
`cardsDOMBase` fixture DOM: narrow, zero pages, `mount -> unmount -> mount`
calls `opt.layout` once on the base source and twice with `lay` reset in
`unmount`. No committed test covers it yet.

All paths below are under `agents-plugin-tool/internal/wsdashboard/`.

The root cause is a lifetime mismatch between the board mount closure and the
cards runtime:

- `galNarrow` is an outer closure variable
  (`assets/dashboard-board-mount.js#L224`). Only `opt.layout(s)` sets it
  (`#L369`), and `resetBoardCards` resets it to `false` (`#L499`).
  `resetSession` calls `resetBoardCards`
  (`assets/dashboard-session-reset.js#L39`).
- `bootSession` remounts the cards (`assets/dashboard-lifecycle.js#L12-L21`),
  but `unmount` (`assets/cards-mount.js#L430-L498`) resets `gal` (`#L489`) and
  not `lay` (declared at `assets/cards.js#L90`).
- On remount, `relayout` (`assets/cards-gallery-nav.js#L452-L469`) compares the
  new shape with the stale `lay` (`#L459`). When the shape is unchanged (for
  example narrow to narrow with zero pages) it skips `lay = s`,
  `paintGallery()`, `opt.layout(s)` and `notifyGalChange("layout")`
  (`#L461-L468`).
- `galNarrow` therefore stays `false`, so the guard in `queueGallery`
  (`assets/dashboard-board-mount.js#L245`) is a no-op for every caller: capture
  scroll (`#L480`), window `resize` (`#L481`), `ResizeObserver` on `#bcol`
  (`#L482`), `opt.placeNarrow` (`#L360`, called at
  `assets/cards-gallery-nav.js#L467`) and the rail layout
  (`assets/dashboard-ide-shell.js#L85`). It stays so until the layout shape
  changes.
- The retained `#bgal` keeps its pre-swap inline `--gal-left/top/width/height`,
  so the fixed overlay and its `.gal-rail` icon dock freeze over `#r-board`
  while `#bcol` moves underneath.

The Owner dump at `2026-12-26T12:33:10Z` used viewport `1645x1006` at DPR `2.5`
(125% zoom of `2056x1290`). Console `seq7` referenced a topic from the prior
session `논의` while the DOM had been swapped in place to `리서치`. `#bgal` had
`data-narrow`, `data-pages="0"` and `data-pos="-1"`, with frozen inline geometry
`--gal-left:988.99px; --gal-top:47.99px; --gal-width:864.11px;
--gal-height:1086.83px` (right `1853px`, bottom `1135px`, pre-zoom approximately
110% geometry), while live `#r-board` sat at `x=949`, clipping approximately
40px of its left edge under `.gal-rail`.

A second, separate code gap sits on the same resize surface; `.drag` was absent
in the dump, so it did not cause this instance. `grab()`
(`assets/cards-drag.js#L640-L683`), used by `.bp-edge` (`#L478`) and `.dcv-edge`
(`#L608`), ends a drag only on the handle's `pointerup` or `pointercancel`
(`#L679-L680`). It ignores `lostpointercapture`, window `blur`, a move with no
button held, and the pointer's id. A drag whose release is never delivered
keeps `edgeDragging` set, which also defers width-preference sync
(`syncWidthPrefs`, `#L455-L461`). In-repo precedents:

- the card drag's `dragMove` checks `pointerId` and ends without dropping when
  the button is already up (`assets/cards-drag.js#L298-L302`);
- the Companion Messenger resize ends without persisting on lost capture and
  window blur, with listeners scoped to the drag
  (`assets/dashboard-companion-messenger-resize.js#L117-L156`, `#L185-L193`);
- the agent panel grip handles `lostpointercapture`, but saves the width
  (`assets/dashboard-composer-status-actions.js#L88-L103`).

## Decisions

- Confirmed scope: repair the session-swap gallery layout-cache lifetime and
  harden the related pinned-column/conversation resize drag termination surface;
  keep the separate ResizeObserver warning issue out of this ticket.
- (9440) Reset `lay = null` in `WsCards.unmount`, beside `gal = null`. `null` is
  `lay`'s designed pre-mount value (`assets/cards.js#L81-L82`), and the reset
  also restores `paintGallery()` and `notifyGalChange("layout")` on same-shape
  remounts.
  - Rejected: only re-deriving `galNarrow` in `dashboard-board-mount.js` -
    leaves the stale cache and the skipped paint and notification in place.
- (9441) Bundle the `grab()` drag-termination hardening here.
  - Rejected: a second tiny ticket - both defects sit on the same gallery/board
    resize surface, with no policy trade-off.
- (9442) Compatibility tier T0: internal dashboard JavaScript only, with no MCP
  tool, wire protocol, persistent store or manifest change. No
  compatibility-table row is needed.
- (9443) The 30 `ResizeObserver loop completed with undelivered notifications`
  console warnings in the dump are a separate layout-observer issue, not the
  cause of the freeze.
  - Rejected: expanding this fix into board-scroll or anchor-observer
    refactoring.
- (9444) An abnormal end (`lostpointercapture`, window `blur`, or a `pointermove`
  with `buttons === 0`) takes the existing cancelled path of `done(cur, true)`:
  it reverts to the pre-drag width, or adopts a concurrently changed preference,
  and does not save the dragged width. Only `pointerup` saves. This matches
  `dragMove` in the same file and the Messenger resize, neither of which
  persists on an abnormal end. Window `blur` also fires when focus moves into an
  embedded iframe, so a programmatic focus change during a drag reverts that
  drag; this is accepted, as in the Messenger resize.
  - Rejected: saving the last applied width as the agent panel grip does - it
    would persist a width the user never released on.

## Constraints

- The ResizeObserver warnings of (9443) are out of scope.
- The affected implementation is hand-written JavaScript fragments in
  `assets/`, not TypeScript under `frontend/src/`. Their assembly order is
  pinned by `TestDashboardAssetSourceAssembly` (`asset_source_test.go`);
  preserve it.
- `assets/cards-mount.js` is 40382 bytes and must stay below 40960
  (`testdata/loaf-phase4-assets.test.cjs`), without budget edits or
  minification.
- Resetting `lay` must not touch the DOM in `unmount`: the retained `#bgal`
  keeps its outer slot, attributes and width through the swap
  (`testdata/cards-session.fixture.cjs`, "unmount holds the visible outer slot
  and width").
- Listener counts on `document`, `window`, the board and the gallery must be the
  same after every remount (`testdata/cards-session.fixture.cjs`, "same listener
  counts after").
- Preserve the concurrent-preference handling of a drag's release and cancel
  (`pendingSyncPrefs`, `origRaw*`; `assets/cards-drag.js#L498-L529`,
  `#L615-L633`).
- Follow bounded listener ownership and cleanup, lifecycle-safe scheduling, and
  condition-based waits from `ai-docs/manuals/frontend-authoring.md`.
- Follow the live-source and dashboard recovery workflow in
  `ai-docs/manuals/live-ui-workflow.md`.
- Preserve borderless tonal surfaces, dashboard CSS tokens, and existing
  interaction styling per `ai-docs/manuals/dashboard-style.md`.
- Follow the unified wait, OS/CI parity, and browser-test requirements in
  `ai-docs/manuals/testing.md`.
- Keep the fix on the interactive path without introducing redundant work or
  unbounded retained listeners, per `ai-docs/manuals/performance.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for
  `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for
  `agents-plugin-tool/internal/`).
- Convention: `ai-docs/manuals/performance.md` (declared for
  `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/testing.md` (declared for
  `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for
  `agents-plugin-tool/internal/wsdashboard/assets/`).
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for
  `agents-plugin-tool/internal/wsdashboard/assets/`).
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for
  `agents-plugin-tool/internal/wsdashboard/assets/`).

## Prior Decisions

- f43f9a7dc2 (2026-12-24, commit): "keep dashboard-board.js (<180B growth vs 25c7b488) and cards-mount.js under loaf-phase4-assets.test.cjs 40960B limit without minification, bundling changes, budget/allowlist edits" — bearing: constrains
- 1bdce19aa (2026-12-05, commit): "Used pendingSyncPrefs + raw preference change checks on drag start vs end instead of blindly reloading both keys on release/cancel" — bearing: constrains
- cf6f2564e (2026-12-05, commit): "Made freezeConvo() use transient convoFreeze during .bp-edge drags (reverting without storage writes on cancel or zero-move click" — bearing: supports
- 261204-feat-pinned-gallery-new-panel-and-3-section-rail (2026-12-04, Decisions): "Narrow-mode coverage via `WsGallery.layout()` (`lay.narrow`)" — bearing: supports
- 77978d4f2 (2026-11-30, commit): "Fixes Batch 0 warm session-swap regressions from d7270f2bc across WsCards gallery/opt.key, Ctrl+E WsFiles explorer" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/cards-mount.js, assets/cards-drag.js, plus tests |
| scope.surface | internal | WsCards.unmount and closure-local grab; signatures unchanged |
| scope.new_public_symbol | no | no export added to window.WsCards |
| scope.new_type_contract | no | none; plain JavaScript closure state |
| scope.test_surface | existing | testdata/cards-session.fixture.cjs, cards_contracts_2_test.go, testdata/width-global-sot.browser.cjs |
| complexity.reuse_points | confirmed | done(cur, cancelled) path in assets/cards-drag.js#L498-L511 and #L615-L626 |
| complexity.side_effect_risk | moderate | each warm swap now repaints the gallery and notifies three onGalleryChange listeners (dashboard-gitpage.js:340, dashboard-workpanel.js:399, dashboard-ticketmap-lifecycle.js:229) |
| risk.correctness | moderate | mount and drag lifecycle ordering, including lostpointercapture after every pointerup |
| risk.fit | low | null is the documented pre-mount value of lay (assets/cards.js#L81-L82) |
| risk.test | moderate | the coordinate freeze needs a real-browser swap in narrow mode |
| risk.security_or_contract | low | no protocol, store or manifest change |

## Phases

### Phase 1: Reset cards layout cache on unmount and harden resize drag termination

1. Reset `lay = null` in `unmount` (`assets/cards-mount.js`, beside
   `gal = null`), so a same-shape remount after `resetSession` ->
   `resetBoardCards` always runs `paintGallery()`, `opt.layout(s)` and
   `notifyGalChange("layout")`, re-enabling `galNarrow` and `queueGallery`.
   Every current reader of `lay` in `assets/cards*.js` is null-guarded; keep it
   so.
2. Harden `grab()` (`assets/cards-drag.js`) for both `.bp-edge` and
   `.dcv-edge`:
   - While a drag is held, ignore `pointerdown`, `pointermove`, `pointerup`,
     `pointercancel` and `lostpointercapture` from any other `pointerId`.
   - End the drag as cancelled, per (9444), on `lostpointercapture`, on window
     `blur`, and on a `pointermove` with `e.buttons === 0`, without applying
     that move. An event with no `buttons` field is a normal move.
   - `end` runs once per drag. It clears `from` before releasing any capture
     still held, so the `lostpointercapture` that follows every `pointerup` or
     release is a no-op and never turns a saved width into a cancel.
   - The window `blur` listener lives only while a drag is held: added on a
     successful `pointerdown`, removed by both `end` and the `resizeResets`
     callback. The `resizeResets` callback stays silent: no save, no `done`.
3. Verification:
   - The fake windows have no `removeEventListener`: `page.win` in
     `cards_contracts_1_test.go` (`cardsDOMBase`) and the window in
     `testdata/bgal-width.test.cjs`. Give a real one to each that a held drag
     reaches; do not guard the production call, which would hide a listener
     leak.
   - `testdata/cards-session.fixture.cjs` (run by `TestCardSessionRebind`):
     narrow, zero pages, `mount -> unmount -> remount` calls `opt.layout` again
     with `narrow: true`; it must fail on the base source. Also swap while an
     edge is held and assert that no window `blur` listener is left behind.
   - `cards_contracts_2_test.go` (`TestPinnedColumnWidth`,
     `TestConversationSplitWidth`): for each handle, `lostpointercapture`,
     `blur` and `buttons === 0` each clear `.drag`, revert the live width and
     leave storage unchanged; a foreign `pointerId` neither moves nor ends the
     drag; `pointerup` followed by `lostpointercapture` keeps the saved width.
   - `testdata/width-global-sot.browser.cjs` (run by
     `TestWidthGlobalSOTBrowser`), Scenario 4: after the rail switch to the
     second session in 3-col narrow mode, change `#bcol`'s box with a
     `.dcv-edge` drag and with a viewport resize that stays narrow, and assert
     that `#bgal`'s left and width follow `#bcol`. Today the scenario compares
     only unchanged geometry after the switch, so it passes with the bug. The new
     assertions must fail on the base source, and must first assert that the
     switch kept the same iframe document (an in-place swap). The
     concurrent two-tab drags of Scenario 3b must still pass with the new `blur`
     handling.
   - Run, with `-tags browser` and Playwright resolved as described in
     `ai-docs/manuals/testing.md` (`WS_PLAYWRIGHT_MODULE`,
     `PLAYWRIGHT_BROWSERS_PATH`): `TestCardSessionRebind`,
     `TestPinnedColumnWidth`, `TestConversationSplitWidth`,
     `TestColumnGrabsPush`, `TestWidthGlobalSOTBrowser`,
     `TestSessionSwapBrowser` and `TestSwapForcedLayoutsBrowser` (the last
     bounds forced layouts per swap, which the restored paint could raise). Run
     `TestDashboardAssetSourceAssembly` untagged, and
     `node --test testdata/loaf-phase4-assets.test.cjs
     testdata/bgal-width.test.cjs` for the byte budget and the `.bp-edge` width
     suite.
   - Do not use `testdata/cards-session.test.cjs` as evidence: this standalone
     runner already fails on the base commit, because it looks for
     `cardsDOMBase` in `cards_test.go` while the constant is in
     `cards_contracts_1_test.go`. Repairing that path is optional.

### Result (08f046b971) - 2026-12-26

Commits: bd61826bc7, 30e07c55a1, 08f046b971 over base 2e9abded6b.

**What landed**

- A swapped-in narrow session places the fixed gallery again. `opt.placeNarrow`,
  which `relayout` calls on every narrow mount, now sets `galNarrow` before it
  queues the placement (`assets/dashboard-board-mount.js`).
- `grab()` (`assets/cards-drag.js`) follows step 2: one pointer owns a drag;
  lost capture, window `blur`, `pointercancel` and a move with no button held
  revert it; only `pointerup` saves; the `blur` listener lives only while a drag
  is held.

**Decisions**

- (8500) supersedes (9440), upholding Owner decision (2768) item 1 of
  261207-refactor-pinned-gallery-cursor-and-session-switch-state. `lay` stays
  across `unmount`, so an unchanged swap still skips the paint, `opt.layout` and
  the layout notification. (9440) was drafted without knowledge of that decision,
  and resetting `lay` broke `TestGalleryCursorBrowser` (d). bd61826bc7 added the
  reset and 08f046b971 removed it; `assets/cards-mount.js` has no diff against the
  base.
- Step 1 and the "calls `opt.layout` again" check of step 3 are replaced: a
  same-shape narrow remount calls `placeNarrow`, but neither `opt.layout` nor the
  relayout's gallery paint.
- The commit message of 08f046b971 cites this ruling as (8344). The correct number
  is (8500).
- 30e07c55a1 updates two stale steps that stopped `TestWidthGlobalSOTBrowser`
  before Scenario 4 on the base. Scenario 1: a mount no longer rewrites the card
  record (d27c539b87). Scenario 2: topic header actions show only on hover
  (d11be093d3, 03725f1f62). Its message says those two commits arrived by merge
  after cf6f2564e; in fact both descend from cf6f2564e.

**Verification on 08f046b971**

- Pass, with `-tags browser`: `TestCardSessionRebind`, `TestGalleryLayoutModes`,
  `TestPinnedColumnWidth`, `TestConversationSplitWidth`, `TestColumnGrabsPush`,
  `TestGalleryCursorBrowser` (file unchanged), `TestWidthGlobalSOTBrowser` (all six
  scenarios), and nine more gallery, sheet and width tests.
- Pass: `TestDashboardAssetSourceAssembly`, `TestJSTestwaitRatchet`,
  `go vet -tags browser`, and `node --test` on the phase 4 asset, `bgal-width` and
  `wide-explorer` suites (32 of 32).
- Red first: the Scenario 4 drag and resize checks and the new drag-end checks
  failed on the base source. The `placeNarrow` check fails with the page edit
  reverted, and the fixture checks fail with the `lay` reset put back.
- A shape that changes between sessions: `testdata/cards-session.fixture.cjs`
  covers narrow to wide and wide to narrow. A one-time browser probe that resized
  the window during a held swap passed both ways; it is not committed.
- `TestSwapForcedLayoutsBrowser` (limit 5) is red on base and head. Forced layouts
  per swap: base 7-8 / 9-10 / 7 (four runs), head 6-8 / 7-8 / 7 (three runs).

**Also red on the base, not fixed here**

- `TestSessionSwapBrowser`: `A -> B -> A leaks no observed (107 -> 108)`. The
  observed count moves between 107 and 108 on base and head, so the failing
  assertion varies; the final run failed at `a second A -> B -> A cycle leaks
  nothing` with the same two values.
- `TestBand3BoardWidthDoesNotLeakBrowser`:
  `1660 drag does not persist legacy bb, got 500`.
- `TestGalleryBrowser`: `deep's pane scrolled to its end, item 1 out of its view:
  {"bottom":0,"shown":false}`.

**Review**: full. Round 1 ran four lenses at large over 2e9abded6b..30e07c55a1;
Round 2 ran correctness, fit and test at large over 30e07c55a1..08f046b971. Round 2
is clean.

**Known minor, not fixed**: if a window `blur` interrupts both handles being dragged
by two fingers at once, one width can stay applied without being saved.
