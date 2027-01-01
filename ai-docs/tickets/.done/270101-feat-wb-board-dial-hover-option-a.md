---
title: "화이트보드 우측 보드 다이얼(#bdial) 호버 전체 목록 오버레이 (Option A: Ghost Whisper Veil)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 994219f92baece5f
sage-review-completeness-reviewed: 994219f92baece5f
promoted: 2027-01-01
completed: 2027-01-01
---

# Whiteboard Right Board Dial (`#bdial`) Hover Legend Overlay (Option A: Ghost Whisper Veil)

## Background

The whiteboard right-edge board dial (`nav#bdial.d-board-dial`, created by `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js`) currently reveals only a single-item body tooltip (`role="tooltip"`) on dot hover, forcing users to scrub dots one by one to inspect topics in the active 18-item window.

During visual mockup iteration (`ai-docs/assets/mockups/270101/wb-board-dial-hover/index.html`, v2 landed at `6871216aa0aace865c7159d2ea447d1c646e21ca`), the Owner reviewed three options across Dark and Light themes and approved **Option A: Ghost Whisper Veil** (`(10913)=a`, 2027-01-01 19:42 KST), including strict right-edge hover isolation, a `pointer-events: none` / zero-scrollbar ghost legend aligned 1:1 with the visible dots, and fixing a minor Light/900px lower-fade overlap observed on the bottom footer cue.

This ticket is independent of Part 1 (`270101-feat-wb-topic-order-stable-no-auto-bump`) with zero file overlap: it touches only the dial JS, gallery-dock CSS, and scoped Node/browser tests.

## Decisions

- **Approved visual design — Option A: Ghost Whisper Veil (Owner `(10913)=a`, 2027-01-01):** Implement Option A from the approved interactive mockup `ai-docs/assets/mockups/270101/wb-board-dial-hover/index.html` (v2 @ `6871216aa0aace865c7159d2ea447d1c646e21ca`):
  - **Strict right-edge `#bdial` activation:** Open only on pointer hover over `nav#bdial`, keyboard `:has(:focus-visible)` on dial controls, or active pointer scrub; moving the pointer left off `#bdial` dismisses immediately (except while an active pointer scrub is in progress, which closes on `pointerup`/`pointercancel`). Replace all `:focus-within` bloom selectors with `:has(:focus-visible)` so mouse clicks never trap the legend open.
  - **Non-interactive, zero-scrollbar ghost veil:** Mount an `aria-hidden="true"` decorative flyout as a sibling of the dial mask (`right: 100%`, `width: min(340px, 100vw - 48px)`, `overflow: hidden`, `isolation: isolate`, entire subtree `pointer-events: none`). Use Option A's borderless right-to-left `--wb-bg` veil (`93%` at `0`, `91%` at `200px`, `68%` at `270px`, `transparent` at `100%`) with subtle ambient tint; do NOT ship Option B's spotlight card or Option C's micro-meta subtitle/badges.
  - **Exact 1:1 visible-dot alignment & single-line ellipsis preview:** Render one right-aligned tiny-text legend row (`10.5px/1.1`, weight `500`, `text-overflow: ellipsis` — single-line legend preview, not unlimited wrapped text) per visible dial dot (`count = min(18, N)`), sharing the exact same `slotY` center coordinate as each dot (`16px` open stride / clamped pitch vs `22px` resting active-centered pitch) with zero horizontal/vertical scrollbars. Active row uses elevated opacity/weight (`0.82` / `700`), hovered dot highlights its matching row (`0.97` / `700`) with a `10px` right hairline, and closed topics render in italic. While open, the dial mask drops fade clipping and displays icons for all visible dots.
  - **Dismissal and legacy tooltip suppression:** Document-level `Escape` dismisses even when only hovered (re-entry or keyboard focus clears dismissal). Suppress the legacy single-item body tooltip (`role="tooltip"`) whenever the Option A legend is open.
  - **Post-click/drag window hold & frozen drag scrub (Owner `(10938)=a`, 2027-01-01):** Keep the current 18-item window anchored under the pointer after click or drag until pointerleave, keyboard navigation, wheel, or follow clears hold (shifting minimally only if the active item moves past window bounds), AND preserve production's frozen 18-item window during active `>18` drag scrub (`dashboard-board-dial.js:386,624`, keeping `board-dial-and-preview.test.cjs:494` and `board-snap-deck-p4.browser.cjs:841` virtualization scrub stability intact).
  - **Decorative overflow & unloaded-closed cues (Owner `(10937)=ok`, 2027-01-01):** Show non-interactive `▲ <above>` and `▼ <below>` window-overflow cues (`winStart` and `N - winStart - count`) distinct from a decorative `+<closedMore>` unloaded-closed footer cue read read-only from existing `button.closed-more[data-closed-more]` (hidden when state filters hide `button.closed-more`; localized copy derived from existing `wsT` / `button.closed-more` without adding Go `wsi18n` keys so the change remains 100% assets-only). The footer is strictly decorative (`pointer-events: none`) and must never trigger Load More fetches.
  - **Explicit Light/900px lower-fade overlap fix & short-pane clamping (Owner `(10937)=ok`, 2027-01-01):** Fix the mockup's observed Light-theme 900px lower-fade overlap (where mist's opaque lower boundary ended around `h/2 + 6px` while the footer started at `h/2 + 17px`) by expanding vertical mist/fade clearance so the footer remains cleanly legible without overlapping the last row or down cue and without intercepting pointer/wheel events. Clamp extremely short panes (`< 18 * 11px`) without breaking 1:1 visible-dot alignment or the zero-scrollbar guarantee.
  - **Strict T0 assets-only scope & production contracts (Owner `(10936)=ok`, 2027-01-01):** Touch only `dashboard-board-dial.js`, `dashboard-gallery-dock.css`, and scoped Node/browser tests with zero edits to Part 1's four files (`view_build.go`, `history_view.go`, `board_db_display.go`, `cards-toolbar-swap.js`). Preserve production `anchorCards()` scoping (`region("board")` + `.closed-page`), production's default dark-theme token contract (dark default may omit `data-theme="dark"`), and `frontend-authoring.md` Read -> Compute -> Write scheduling. Deliberately update only the two pinned legacy assertions (`board-dial-and-preview.test.cjs:767` `:focus-within` -> `:has(:focus-visible)` and `board-snap-deck-p2.browser.cjs:281-303` hover tooltip -> Option A legend-open/tooltip-suppressed).
- **Compatibility tier — strict T0 transparent against `v0.57.1`:** Local dashboard UI assets and tests only; zero MCP tool, wire, store, config, or schema changes.
- (10940) **Scrub geometry (technical; autonomous design finding):** Freeze only the visible window during an active scrub. Map pointer coordinates through the current open slot geometry, including its clamped stride, rather than the fixed resting pitch or stale pointerdown centers. Refresh the mapping through Read -> Compute -> Write when opening or resizing; a touch-start scrub must not use pre-open centers. When the active item lies outside the frozen window, no visible row claims active state and the active reticle is hidden until that item is visible again.
- (10941) **Hold release signal (technical; autonomous design finding):** Treat external board-reading input as follow: observe wheel, pointerdown, or touchstart on the board pane outside the dial to release the hold, alongside the already specified pointerleave and keyboard/dial-wheel release paths. The dial's own pick and its programmatic viewport settling do not release the hold; a generic `boardDialScroll` callback alone is not a follow signal.
- (10942) **Hidden-state propagation (announced; autonomous design finding):** Apply the existing hide-state contract to an already-open legend as well as the dial; close it or prevent its open visibility rule from overriding a hidden parent in overview, gal-away, file-preview, board-max, and compact states. This follows the existing Constraints requirement to preserve all dial hide states.
- (10943) **Scoped test fixture maintenance (technical; autonomous design finding):** Preserve legacy behavioral assertions outside the two approved hover/focus replacements. Permit mechanical helper/state stubs in the already scoped Node/browser fixtures, including `board-order.test.cjs`, to accommodate dial-local refactoring without changing those behavioral assertions. Keep the bare-pointerover tooltip fixture as a legend-closed case, and cover actual legend activation and tooltip suppression separately.
- (10944) **Extreme short-pane method (announced; autonomous design finding):** Preserve the confirmed `count = min(18, N)` dot/row count. Below the mockup's 11px floor, reduce the shared open pitch further and fit row line boxes and text to that pitch after reserving cue/footer clearance; keep every dot and matching row inside the available pane with no clipped rows or scrollbars. Reducing the visible count is excluded by the existing confirmed count contract.
- (10945) **Single-frame scrub scheduling (technical; autonomous re-review finding):** Share one scheduled frame for opening/resizing geometry, resolving the latest scrub pointer position, and applying writes/selection. Do not queue an extra opening rAF: retain the existing at-most-one-queued-rAF and exactly-one-selection-after-flush assertions. If pointerup arrives before that frame runs, resolve its final position against fresh open geometry before committing, through the same ordered read/compute/write path.
- **Rejected:**
  - Option B (Spotlight Focus Card) and Option C (Micro-Meta Subtitle/Badges) from the v2 mockup — rejected by `(10913)=a` in favor of Option A's quieter ghost HUD.
  - Mockup edge-step window sliding during active drag (`(10938)=b`) — rejected in favor of keeping production's frozen scrub window during drag so `board-dial-and-preview.test.cjs:494` and `P4:841` virtualization scrub stability remain intact.
  - Adding new Go `wsi18n` dictionary wiring for the decorative unloaded-closed footer — rejected because existing `wsT` / `button.closed-more` copy keeps Part 2 strictly assets-only with no Go rebuild required.
  - Porting the mockup's synthetic all-items fixture list into production — rejected because production `anchorCards()` intentionally scopes to `region("board")` + `.closed-page` excluding hidden/state-filtered nodes and gallery/conversation-docked cards outside `r-board`.
  - Reserving permanent horizontal layout padding inside `#bcol` for the legend — rejected (breaks `TestConversationSplitHandle` dead-zone guard and shrinks board content).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js and agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)
- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Zero overlap with Part 1:** Do NOT edit `agents-plugin-tool/internal/wswhiteboard/view_build.go`, `history_view.go`, `board_db_display.go`, or `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar-swap.js` (read `cards-toolbar-swap.js` only for existing `button.closed-more` visibility semantics).
- **Frontend architecture & scheduling (`frontend-authoring.md`, `dashboard-style.md`):**
  - Do not copy raw mockup `measure()`/`slotAt()`/`endScrub()` DOM geometry reads into raw pointer/scroll/write listeners; enforce Read -> Compute -> Write scheduling, bounded row pool (`<= 18`), coalesced writes, and zero idle rAF / zero hidden-state work.
  - Keep `#bdial` obstacle hit-box geometry unchanged at rest so `companion-launcher.ts` (`TestCompanionNarrowEntryBrowser`) and `dashboard-companion-messenger-host.js` resize observers do not see an inflated obstacle rect.
  - Preserve all dial hide states (`overview`, `gal-away`, `file-preview`, `board-max`, compact mode in `dashboard-compact.css`), `prefers-reduced-motion`, click/navigation admission order gate (`wbPill.beforeNavigate` + `anchorPick`), and `usage-render-perf.test.js` backdrop-filter restrictions.
  - Adapt CSS theme selectors to production's canonical `--wb-*` light/dark contract (default dark theme may have no `data-theme` attribute).
- **Testing & visual acceptance (`testing.md`, `live-ui-workflow.md`):**
  - Use condition-based Playwright/Node waits only (zero raw sleeps/timeouts or new ratchet baselines).
  - Visual verification must include a side-by-side capture comparison against the approved mockup `ai-docs/assets/mockups/270101/wb-board-dial-hover/index.html` across Dark and Light themes (including 900px Light lower-fade verification and short-pane clamping).
  - Run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `python3 scripts/generate-package-assets.py` from `agents-plugin-tool/` (do not commit ignored generated assets). Never run unfiltered browser mega-suites.

## Prior Art

- Approved interactive mockup (v2 @ `6871216aa0aace865c7159d2ea447d1c646e21ca`): `ai-docs/assets/mockups/270101/wb-board-dial-hover/index.html` (`dial.js`, `dial.css`, `flyout.css`, `tokens.css`).
- Existing dial implementation & styles: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css`.
- Read-only production integration seams: `dashboard-board-anchor.js` (`anchorCards`), `wswhiteboard/assets/page.tmpl:4` (`button.closed-more[data-closed-more]`), `cards-toolbar-swap.js:157-162`, `dashboard-board.js:195`, `pages.go:29,87-89,417`.

## Prior Decisions

- 6871216aa0 (2027-01-01, commit): "Owner (10913) feedback on wb-topic-order-and-rail-hover-270101: non-trapping pointer-events-none ghost HUD legend aligned 1:1 with visible dial dots without scrollbars." — bearing: supports
- 270101-feat-wb-topic-nav-bottom-anchor (2027-01-01, commit ce08d03f59): "270101-feat-wb-topic-nav-bottom-anchor Phase 1 keeps Class A opt-in at each caller." — bearing: constrains
- 261231-bug-m27-closing-suite-browser-regressions (2026-12-31, Decisions): "Add `dashboard-board-json.js` to the four staging fixtures" — bearing: constrains
- 261224-refactor-split-dashboard-css-rem-wave2 (2026-12-24, commit c1a7feba80): "Preserved per-sheet isolated reads per (6950) instead of substituting full dashboard.css bundle;" — bearing: constrains
- c2c4646a9f (2026-12-03, commit): "Implemented Option B ((2052)=a) single-owner prefix-sum variable-height virtual list (BoardViewport) across the existing classic script fragments without editing pages.go or dashboard-session-swap.js." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js`, `dashboard-gallery-dock.css`, and scoped tests. |
| scope.surface | internal | Dashboard-local DOM/CSS behavior; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js#L353-L395`; Decisions retain T0 assets-only scope. |
| scope.new_public_symbol | no | Phase 1 introduces a local decorative DOM flyout and `data-open`; no exported API, MCP, wire, store, config, or schema additions. |
| scope.new_type_contract | no | Phase 1 uses existing classic JS assets and DOM attributes; Decisions exclude protocol, config, and schema changes. |
| scope.test_surface | new-files | Verification requires a dedicated Option A browser suite plus existing `agents-plugin-tool/internal/wsdashboard/testdata/board-dial-and-preview.test.cjs#L494-L524` and `board_snap_deck_browser_test.go#L43-L72`. |
| complexity.reuse_points | confirmed | `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js#L365-L378` anchorCards; `dashboard-board-dial.js#L386-L393` frozen window; `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl#L4` closed-more; approved mockup `ai-docs/assets/mockups/270101/wb-board-dial-hover/dial.js#L42-L82`. |
| complexity.side_effect_risk | moderate | Existing pointer, keyboard, scrub, tooltip, and navigation behavior shares the modified dial; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js#L453-L496` and `#L611-L634`. |
| risk.correctness | moderate | Shared dot-row coordinates and window hold must preserve frozen scrub and bottom-align picks; `agents-plugin-tool/internal/wsdashboard/testdata/board-dial-and-preview.test.cjs#L494-L524`. |
| risk.fit | moderate | Approved visual reference must be adapted to scoped production anchorCards and default-dark tokens; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js#L365-L378`; Constraints and visual acceptance. |
| risk.test | moderate | New visual and input-state coverage spans themes, short panes, over-18 windows, and idle-rAF behavior; existing P4 scrub integration `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs#L841-L866`. |
| risk.security_or_contract | moderate | Dial navigation admission, decorative pointer isolation, and keyboard dismissal are explicit contracts; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-dial.js#L483-L496`; Decisions require zero fetching by the footer. |

## Phases

### Phase 1: Option A Ghost Whisper Veil Hover Legend on `#bdial`

**Goal:** Implement the approved Option A Ghost Whisper Veil hover legend directly in `dashboard-board-dial.js` and `dashboard-gallery-dock.css`, preserving all production dial semantics (including frozen drag scrub), T0 compatibility, zero Part 1 overlap, and fixing the Light/900px lower-fade overlap.

**Scope:**
- **DOM & CSS (`dashboard-board-dial.js`, `dashboard-gallery-dock.css`):**
  - Mount a pooled (`<= 18` rows) `aria-hidden="true"` legend flyout sibling of the dial mask with `pointer-events: none`, `overflow: hidden`, `isolation: isolate`, and Option A's borderless right-to-left `--wb-bg` veil adapted to production's canonical light/dark tokens (including default dark without `data-theme="dark"`).
  - Drive open state via a unified `data-open` contract (pointer hover on `#bdial`, `:has(:focus-visible)`, or active scrub; document `Escape` dismissal; immediate close on pointerleave unless actively scrubbing; legacy body tooltip suppressed while open). Replace every `:focus-within` bloom selector with `:has(:focus-visible)`.
  - Compute stable nav height and 1:1 `slotY` alignment (`16px` open stride / short-pane clamp vs `22px` resting pitch) using Read -> Compute -> Write scheduling without hot-listener layout thrash.
  - Render right-aligned single-line ellipsis title rows (italic for closed, active/hovered emphasis with `10px` hairline), decorative `▲`/`▼` window-overflow cues, and decorative unloaded-closed footer read-only from `button.closed-more[data-closed-more]` (hiding when state filters hide `button.closed-more`, deriving localized copy from existing `wsT`/`button.closed-more`), with expanded vertical mist/fade clearance fixing the Light/900px lower-fade overlap.
  - Maintain post-click/drag window hold while preserving production's frozen 18-item scrub window during active `>18` drag scrub. Use current open slot geometry for pointer-to-item mapping, refresh pre-open/touch geometry in the same scheduled frame as scrub mapping/selection (including final resolution on pointerup before that frame, per 10945), and hide the active reticle when its item is outside the frozen window (10940). Release hold on external board-reading input rather than the dial pick's own viewport settling (10941).
  - Below the 11px mockup floor, keep `count = min(18, N)` and shrink shared pitch plus row line boxes/text to fit the available pane after cue/footer clearance, with no clipped rows (10944).
  - Keep hide states (`overview`, `gal-away`, `file-preview`, `board-max`, compact), reduced motion, `wbPill.beforeNavigate` order gate, `#bcol` non-padding layout, and rest-state `.d-board-dial` obstacle rect intact. An already-open flyout must close or remain hidden in every dial hide state (10942).

**Verification:**
- Frontend build & contract gates (from `agents-plugin-tool/`):
  - `node frontend/build.mjs --install`
  - `npm run --prefix frontend verify`
  - `python3 scripts/generate-package-assets.py`
- Targeted Node & Go unit tests:
  - Keep behavioral assertions outside the two approved hover/focus replacements intact; update only mechanical helper/state stubs where required by dial-local refactoring in the scoped fixtures, including `board-order.test.cjs`. Preserve the bare-pointerover tooltip test as a legend-closed case and add actual legend-open suppression coverage (10943).
  - `node --test internal/wsdashboard/testdata/board-dial-and-preview.test.cjs internal/wsdashboard/testdata/board-order.test.cjs internal/wsdashboard/usage-render-perf.test.js` (updating `:focus-within` expectation at `board-dial-and-preview.test.cjs:767` to `:has(:focus-visible)` and keeping `:494` frozen scrub stability passing).
  - `go test ./internal/wsdashboard -run '^(TestDashboardAssetSourceAssembly|TestConversationSplitHandle)$'`
- Targeted Playwright browser tests & side-by-side visual capture:
  - Update `internal/wsdashboard/testdata/board-snap-deck-p2.browser.cjs:281-303` hover expectation to Option A legend-open / legacy-tooltip-suppressed and run `WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser -count=1 ./internal/wsdashboard -run '^(TestBoardSnapDeckP2Browser|TestBoardSnapDeckP4Browser|TestCompanionNarrowEntryBrowser)$'`.
  - Add a dedicated Option A targeted browser suite covering: Dark & Light themes (including 900px lower-fade clearance & short-pane clamping), `<=18` / `>18` / first / last windows and exact 1:1 `|dy| <= 1px` dot-row alignment, hover-only `Escape`, `:has(:focus-visible)` keyboard open & mouse-focus non-trapping, active drag outside `#bdial` until `pointerup`/`pointercancel`, post-click/drag window hold + frozen scrub stability, zero click/wheel interception over the left veil, `▲`/`▼` vs unloaded `+<N>` refresh & filter hiding, hide transitions with the legend already open (`overview`/`gal-away`/`file-preview`/`board-max`/`compact`), reduced motion, zero idle rAF, and side-by-side visual capture comparison against `ai-docs/assets/mockups/270101/wb-board-dial-hover/index.html`.
  - Assert short-pane pointer-to-row agreement for both `<=18` and `>18` items: the row under the pointer equals the committed item after touch-triggered opening and clamped-stride drag; also cover an active item outside the frozen window, post-click hold through the pick's own settling followed by release on external reading input, and panes below the 11px floor with all rows unclipped.

### Result (8a3c8df) - 2027-01-01

**Landed** (`e89c7156325c..8a3c8df0dabb`):
- `f8b1ac1c0e`: Option A legend in `dashboard-board-dial.js` and `dashboard-gallery-dock.css`, with Node tests.
- `c810cff0b0`, `2941285ba7`: short-pane fixes. The open strip moves into the free space below the board toolbar, and the veil no longer overflows its box.
- `6f9348f6a5`, `f09a4a2c6a`: `TestBoardDialLegendBrowser` and the updated P2 hover expectation.
- `8a3c8df0da`: gallery CSS size check applied per shipped file.

**Verification:**
- Frontend build, `generate-package-assets.py`, typecheck, `npm run contract`: pass.
- `npm test`: 5890 tests, 0 fail, 3 skipped on the rerun. The first run failed once in `src/scenery/scenery-host.test.ts:905`, outside this diff; it then passed 5/5 alone. Cause not investigated.
- `npm run test:node` on `8a3c8df0da`: 5852 tests, 0 fail, 3 skipped, plus 341/341.
- Targeted Go tests, `frontendcontract`, `wstestutil`, wait ratchets, Windows static guards: pass, no new baseline rows.
- `TestBoardDialLegendBrowser`: 28/28 in three separate runs and through the Go wrapper. P4 and CompanionNarrowEntry: pass.
- `TestBoardSnapDeckP2Browser`: the updated hover test passes; the second test fails at `board-snap-deck-p2.browser.cjs:486` (`.gal-pop`). The same failure was reproduced on `e89c7156325c` sources.
- Side-by-side captures at 1280x900 against the v2 mockup, dark and light: match, with the adaptations below.
- Review: `full`, four `:large` lenses on `e89c7156325c..8a3c8df0dabb`, all clean with receipts. All four clear the rAF hold/replay helper in `board-dial-legend.browser.cjs`.

**Decisions:**
- The capsule stays 292px high (mockup 296px), so the launcher obstacle rect does not move.
- The footer reuses `js.board.filter.closed` (`+12 종료`; the mockup said `+12 종료 토픽`), so no translation key was added.
- Panes shorter than about 430px shift the strip down (`--dial-shift`), as far as the nav still holds every slot. `[data-tight]` hides the cues only where they cannot fit, at about 100px.
- `gallery-unheld-asks.test.cjs` applied the 40960-byte limit to two joined files; the lead approved applying the same limit to each file.

**Follow-ups (not blocking):**
- Below about 240px pane height, all 18 rows fit as (10944) requires, but the text is too small to read.
- `dashboard-board-dial.js` is 40,440 bytes, close to the 40,960-byte ceiling used for sibling files.
- `releaseFrames` in the legend browser suite does not keep old frame IDs, so a cancel after replay would miss. No current test depends on it.
- The older P2 `.gal-pop` failure and the intermittent scenery test are still open.
