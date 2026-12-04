---
title: 화이트보드 한 눈에 보기 패널 반투명 오버레이 전환 및 4열 Quick Look 높이 고정 placeholder 격리
related:
  261202-refactor-ws-dashboard-board-viewport-controller: BoardViewport single-owner virtual scroll and geometry controller that Overview must stop suspending or disturbing
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a332cd72ac96d100
sage-review-completeness-reviewed: a332cd72ac96d100
completed: 2026-12-03
---

# Whiteboard Overview Panel: Translucent Overlay with Zero-Touch Virtual Scroll and Height-Locked Quick Look Placeholder

## Background

The whiteboard "한 눈에 보기" (Overview) panel currently folds the live `#bcol` board in place rather than rendering as an independent overlay:

- Entering Overview sets `:root[data-overview]`, calls `suspendForOverview()`, tears down `BoardViewport` virtual positioning (`top: auto`, `min-height: 0`, `height: auto`), hides all card bodies/grips/summaries with `display: none !important`, and disconnects ResizeObserver tracking (`overview.js`, `dashboard-board-gesture.js`, `dashboard-board-free-canvas.js`, `dashboard-board.css`).
- Exiting Overview has to reverse the entire layout flip: resume `BoardViewport`, dirty order/viewport/geometry, flush held board updates (`boardOverviewHeld`), re-resolve the landing node, jump/select, and fire a synthetic `scroll` event.
- In wide 4-column mode, Quick Look moves a real live card DOM node out of `#bcol` into `#bgal` without locking its exact virtual-scroll slot geometry cleanly under a live `BoardViewport`.

Sharing `#bcol` and its native scroll container between normal virtual-scroll mode and Overview's document-flow mode creates recurring scroll jumps, re-measurement churn, and virtual-scroll state collisions on every enter/exit cycle.

This ticket restructures Overview into a **standalone translucent overlay** that leaves `#bcol`, its native `scrollTop`, and `BoardViewport` completely untouched while open, preserves interactive 4-column Quick Look via a **height-locked, RO-skipped placeholder** in `#bcol`, and commits a single clean virtual-scroll navigation jump only when the user selects a target card.

## Decisions

- **Standalone translucent overlay over untouched `#bcol` (Owner confirmed `(2071)=a`):** Overview renders a dedicated summary-card overlay container with its own independent vertical scroll container on top of the live board. Entering, scrolling, or dismissing Overview (`Esc`, backdrop click, toggle button, `Ctrl+Q`, middle-click) MUST NOT touch `#bcol`'s DOM layout, `scrollTop`, `BoardViewport` running state (`READY(free)` stays active), ResizeObserver bindings, or virtualized card slots.
  - *Rejected:* Keeping `:root[data-overview]` in-place `#bcol` folding with `suspendForOverview()` / resume patchwork — fundamentally collides with virtual scroll geometry and ResizeObserver measurement ownership.
- **Retire in-place board folding and Overview suspension paths (supersedes `261202-refactor-ws-dashboard-board-viewport-controller` Decisions 2/5/9 for Overview `SUSPENDED(overview)`/resume and `496eb4e358`):** Remove `:root[data-overview]` `#bcol` flow-switching CSS rules (`top: auto`, `min-height: 0`, card-body `display: none !important`), `suspendForOverview()` / `resume` transitions for Overview (keeping `SUSPENDED(hidden)` untouched), `boardOverviewHeld` full-board freeze coupling (replace with lightweight live summary-card refresh inside the overlay while `#bcol` continues normal guarded updates), and the synthetic `scroll` event dispatched on fast exit. Also add a brief note in `261202-refactor-ws-dashboard-board-viewport-controller` so its remaining acceptance work does not test or reintroduce `SUSPENDED(overview)`.
- **Single-shot target commit on card selection:** Clicking a summary card (or pressing `Enter` on the roving-focused summary card) closes the overlay, restores any Quick Look previewed live card back to its placeholder first, and commits a single clean navigation jump to that topic/card's stable identity through `BoardViewport` / `wbHistory.place` (with `preventScroll` focus restoration). Dismissing without selection (`Esc`, backdrop click, toggle button, `Ctrl+Q`) restores any previewed live card and closes the overlay with **0px** `#bcol.scrollTop` change when no card height changed (and when a Quick Look card resized or live board updates landed above the reading slot, normal single-owner anchor compensation preserves the reading line within `0.5px`).
- **4-column Quick Look preserved via BoardViewport-keyed height-locked placeholder (Owner confirmed `(2071)=a`):** On wide 4-column non-tab viewports (`WsCards.isFourCol()`), hovering/roving or selecting a topic for Quick Look may still host the live interactive card in the overlay/gallery preview stage so interactive answers, disclosures, and iframes stay live, strictly obeying four invariants:
  1. **BoardViewport-keyed placeholder in `#bcol` (single geometry writer):** Before moving a mounted live card out of `#bcol`, Overview inserts an inert, `aria-hidden="true"` placeholder (`data-overview-placeholder`) for that card's key, without writing `top` itself. `BoardViewport` recognizes `[data-overview-placeholder]` in `anchorCards()` as standing in for its target key with its height locked to the card's current cached committed height (never reading a hidden DOM node), and `BoardViewportDOM` remains the sole writer of card `top` positions so `#bcol`'s prefix-sum geometry shifts by **0px**.
  2. **RO isolation on the reparented live card (`skipsMeasure`):** While the live card is hosted inside `#bgal`, `skipsMeasure` (`dashboard-board-gesture.js:37`) skips `[data-overview-live]` so preview-time height changes (e.g., expanding `<v:deep>`, answering an item, or live SSE topic patching) do not write back into `#bcol`'s height cache. Only after the live card returns to `#bcol` (replacing its placeholder) does normal single-owner `BoardViewport` RO re-measure it via `markExemptDirty` (`overview.js:223`) and compensate cleanly around the active anchor.
  3. **Async off-window / `data-wb-stub` card preview:** If the Quick Look target is off-screen (virtualized / dehydrated / `data-wb-stub`), hydrate its body asynchronously inside the preview stage (`boardStubWant`, `dashboard-board-virtual.js:185`, `dashboard-board-stub.js:11-138`, with `data-overview-live` exempt from dehydration), handling pending/empty body states and session-swap or target-switch races before the fetch lands, while keeping `#bcol`'s scroll position and cached height untouched.
  4. **Summary-card data source for virtualized topics:** Build overlay summary cards from lightweight head-only DOM metadata / `virtualStore` / topic index rather than forcing full hydration of off-window topics, keeping `overview.js` under 40,960 bytes.
  - *Rejected:* Retiring 4-column Quick Look completely (loses live card interaction and iframe preview during wide-screen triage), cloning a read-only static preview (loses live item answering, focus/form state, and interactive iframe continuity), or having Overview write `top` directly on an unkeyed placeholder (violates `261202` Decision 17 and collapses the slot during `anchorCards()` rebuild).
- **Open Decision Queue:** Empty — all owner policy decisions are settled under `(2071)=a`.
- **Overlay stacking, focus, and input boundaries (Technical):** Place the translucent overlay in the shell z-index hierarchy (`dashboard-shell.css`) cleanly above cards (`1`) and panels (`40`) and below popovers (`60`), companion messenger, and modals (`70`) via a dedicated shell layer token (e.g., `--z-overview: 50`). Preserve roving keyboard navigation (`ArrowUp`/`ArrowDown`, `Enter`, `Esc` yielding to open modals/palette/popovers, `Ctrl+Q`, `Ctrl+Backquote`, middle-click toggle inside `#bcol` excluding links/terminals/popovers/dialogs/toolbar), session-swap reset cleanup, worktree-mode omission, iframe host bridge integration (`dashboard-shell-bridge.js`, `dashboard-frames.js`), and URL hash navigation compatibility.
- **Module split to respect file-size and CSS guardrails (Technical):** Split the new translucent overlay rendering/lifecycle and Quick Look placeholder bridge into clean focused assets (`overview.js` + a dedicated companion module if needed, plus a dedicated `dashboard-overview.css` asset registered in Go `pages.go` / `frame_assets.go`) rather than adding bytes to already-oversized `dashboard-board.css` or pushing `overview.js` over 40,960 bytes.

## Constraints

- **Implementation conventions (required reading before editing):**
  - `ai-docs/manuals/dashboard-style.md` — borderless Material tonal surface system, canonical CSS tokens, translucent scrim/blur/backdrop ergonomics, dark/light theme parity.
  - `ai-docs/manuals/performance.md` — avoid layout thrash / forced synchronous reflows; zero-copy / lightweight summary-card rendering.
  - `ai-docs/manuals/testing.md` — event-driven waits, zero real-time `sleep` flakiness.
  - `ai-docs/manuals/shipped-surface-boundary.md` — host-neutral, downstream-safe behavior.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- **File size and CSS guardrails:**
  - Every new or edited non-exempt JS/CSS file MUST remain strictly `< 40,960` bytes (`overview.js` is currently 39,363 B; `dashboard-gallery.css` is 37,973 B — keep both well below 40,960 B).
  - Pre-existing oversized files (`dashboard-board.css` 56,340 B, cap 57,259 B; `cards-toolbar.js` 41,333 B; `dashboard-frames.js` 43,810 B; `dashboard.tmpl` 163,600 B) MUST have `<= 0` net byte growth (retiring old `:root[data-overview]` folding rules in `dashboard-board.css` will shrink it).
  - Zero new `:has(` CSS selectors (enforced aggregate cap of 58 in `testdata/css-layers.test.cjs`).
  - Zero defensive `typeof` guards added in production JS; stub missing siblings in test harnesses instead.
  - LF-only line endings, clean `git diff --check`.
- **Compatibility:** Internal dashboard UI refactor (T0 — no MCP tool schema, wire protocol, or persisted storage schema change; `sessionStorage` RID-keyed overview restore state remains compatible or cleans stale entries gracefully).
- **BoardViewport coordination:** Must compose cleanly with the 50% vertical-center anchor SoT and `BoardViewport` single-owner scroll model without reintroducing `suspendForOverview()` or competing scroll writers.

## Prior Art

- Search for existing Overview entrypoints and hooks across `agents-plugin-tool/internal/wsdashboard/`:
  - `assets/overview.js` (current toggle/enter/exit, roving focus, Quick Look preview lifecycle, sessionStorage persistence)
  - `assets/dashboard-board-mount.js` (`mountBoardOverview`, toolbar callback, preview resize sync, live preview patching)
  - `assets/dashboard-board-gesture.js`, `assets/dashboard-board-free-canvas.js`, `assets/dashboard-board-virtual.js`, `assets/dashboard-board-staging.js` (`suspendForOverview`, `data-overview-live`, `boardOverviewHeld`, `skipsMeasure`)
  - `assets/dashboard-board.css`, `assets/dashboard-gallery.css`, `assets/dashboard-shell.css` (overview styles, gallery preview swap, shell z-index tokens)
  - `pages.go`, `frame_assets.go`, `assets/dashboard.tmpl`, `assets/dashboard-session-reset.js`, `assets/dashboard-shell-bridge.js`, `assets/dashboard-frames.js`, `assets/dashboard-conv-navigation.js`
  - Existing Overview tests: `overview_test.go`, `overview_focus_test.go`, `overview_shortcut_test.go`, `overview_shortcut_browser_test.go`, `board_hold_header_overview_rail_browser_test.go`, `testdata/overview-preview-shape.test.cjs`, `testdata/css-layers.test.cjs`, and board scroll/snap-deck browser tests referencing Overview.

## Prior Decisions

- 261202-refactor-ws-dashboard-board-viewport-controller (2026-12-03, Result): "Delivered as Option B: a single-owner prefix-sum BoardViewport controller replaces the legacy board viewport." — bearing: constrains
- 261123-feat-ws-dashboard-main-panel-snap-deck (2026-11-24, commit): "Strict exemptions include Overview Quick Look live previews and are enforced in the planner." — bearing: supports
- b49e101af9 (2026-11-24, commit): "Updated buildPlaceholder to clone the visible summary shell with inert and aria-hidden content." — bearing: supports
- c1e91f9199 (2026-11-24, commit): "Overview exit performance uses a fast exit with an atomic jump and compositor settle." — bearing: supports
- d92283fbf8 (2026-11-26, commit): "Compatibility tier: T0 transparent (UI-only JS/CSS changes)." — bearing: supports
- 496eb4e358 (2026-11-24, commit): "Coordinates cross-module invariants with Overview suspend/resume and FLIP bypass." — bearing: contradiction-candidate

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/overview.js, dashboard-board.css, dashboard-board-mount.js, dashboard-board-gesture.js, pages.go, frame_assets.go, and existing tests |
| scope.surface | cross-module | Overview, BoardViewport, board mounting, shell CSS, Go asset registration, and browser-test surfaces are coordinated; no MCP surface is named |
| scope.new_public_symbol | no | Existing internal globals `window.WsOverview` and `window.WsBoardViewport` are used in overview.js and dashboard-board-gesture.js; no new public API is specified |
| scope.new_type_contract | no | The ticket declares T0 UI-only behavior with no MCP tool, wire-protocol, or persisted-storage schema change (ticket line 48) |
| scope.test_surface | existing | Existing overview Go tests, overview-shortcut.browser.cjs, CSS-layer and asset-source tests, and named browser suites are present in agents-plugin-tool/internal/wsdashboard/ |
| complexity.reuse_points | confirmed | Reuses WsOverview preview lifecycle, WsCards.isFourCol(), BoardViewport/BoardAnchor selection, wbHistory.place, and existing iframe/frame bridge callbacks |
| complexity.side_effect_risk | high | DOM card relocation, placeholder restoration, scroll ownership, ResizeObserver measurement, focus, and live iframe preview lifecycles all change together |
| risk.correctness | high | The phase requires zero #bcol scroll delta, no SUSPENDED transition, single-shot target navigation, and zero orphaned placeholders |
| risk.fit | moderate | The change must fit the existing BoardViewport single-owner model, shell z-index tokens, asset registration, and strict file-size/CSS ceilings |
| risk.test | high | Existing unit and Node suites plus real Chromium, package generation, frontend verification, Windows vet, and diff checks are named |
| risk.security_or_contract | moderate | The ticket is T0 and UI-only, but it preserves shell/iframe hosting and host-neutral shipped-surface behavior across dashboard modules |

## Phases

### Phase 1: Translucent overview overlay with zero-touch BoardViewport and height-locked Quick Look placeholder

#### Goals

1. **Translucent overlay DOM & independent scroll container:**
   - Render Overview as a dedicated fixed/positioned translucent scrim + summary-card panel overlay above `#bcol` (styled in a new dedicated `dashboard-overview.css` using canonical `dashboard-style.md` surface tokens and `--z-overview` between panels `40` and popovers `60`).
   - Summary cards reflect the current board's topics/cards (title, state, open-ask/badge indicators, recap/latest headline, active/current highlight) built from lightweight head-only DOM / `virtualStore` / topic index metadata in their own independent scrollable container without hiding, folding, or re-flowing `#bcol`.
   - When live WebSocket/SSE board updates arrive while Overview is open, `#bcol` handles updates normally (no full-board `boardOverviewHeld` freeze) and the overlay refreshes its lightweight summary cards in place (preserving overlay scroll position and roving focus).
2. **Retire `BoardViewport` Overview suspension & in-place `#bcol` folding:**
   - Remove `suspendForOverview()` calls and `:root[data-overview]` layout/visibility overrides that switch `#bcol` out of virtualized free-canvas mode (keeping `SUSPENDED(hidden)` untouched, and adding a brief supersession note in `261202-refactor-ws-dashboard-board-viewport-controller`).
   - Verify that when no live board update or Quick Look card height change occurs, `#bcol.scrollTop`, mounted virtual window, ResizeObserver observations, and card heights remain unchanged (`0px` scroll delta) throughout open -> scroll overlay -> close (`Esc`, backdrop click, toggle button, `Ctrl+Q`, middle-click); when live updates or returned Quick Look resizes occur, normal single-owner `BoardViewport` anchor compensation preserves the reading line within `0.5px`.
3. **Single-shot target commit on selection:**
   - Clicking a summary card or pressing `Enter` restores any Quick Look previewed live card back to its placeholder, closes the overlay, and commits one clean target jump to the chosen topic/card via `BoardViewport` / navigation commit (updating focus with `preventScroll`).
   - URL hash navigation and session-swap reset close/clean the overlay cleanly without leaving orphaned placeholders or listeners.
4. **4-column Quick Look with BoardViewport-keyed height-locked placeholder:**
   - On wide 4-column non-tab viewports, Quick Look moves the target live card into the overlay/preview pane while Overview inserts an inert, `aria-hidden="true"` placeholder (`data-overview-placeholder`) in `#bcol`. `BoardViewport` treats `[data-overview-placeholder]` as standing in for its target key in `anchorCards()` with height locked to the cached committed height, and `BoardViewportDOM` positions it as the sole `top` writer (`0px` geometry shift).
   - `skipsMeasure` (`dashboard-board-gesture.js:37`) skips the reparented live card (`[data-overview-live]`) while hosted in `#bgal`, isolating preview-time height mutations from `#bcol`'s height cache until the live card returns to `#bcol` and is re-measured via `markExemptDirty` (`overview.js:223`).
   - Off-window `data-wb-stub` / virtualized cards hydrate asynchronously inside the preview pane (`boardStubWant`, `data-overview-live` exempt from dehydration), handling pending/empty states and session-swap/target-switch races cleanly without mutating `#bcol.scrollTop` or cached virtual heights.
   - Switching preview target, resizing below 4-column threshold, closing Overview, or resetting the session ALWAYS restores the live card cleanly and removes its placeholder.
5. **Module hygiene & asset wiring:**
   - Keep `overview.js` and any new helper JS/CSS modules strictly `< 40,960` bytes; shrink `dashboard-board.css` by removing obsolete in-place folding CSS; register any new CSS/JS asset in `pages.go`, `frame_assets.go`, and asset tests (`asset_source_test.go`, `css-layers.test.cjs`).
   - Preserve iframe hosting (`dashboard-shell-bridge.js`, `dashboard-frames.js`), worktree-mode omission, and `ko.json` / `en.json` localization strings.

#### Verification

- **Unit & contract tests (`env -u CI -u WS_MCP_NAMESPACE`):**
  - Update and pass `overview_test.go`, `overview_focus_test.go`, `overview_shortcut_test.go`, `testdata/overview-preview-shape.test.cjs`, `testdata/css-layers.test.cjs`, `TestCSSClassesDoNotCollideAcrossModules`, `asset_source_test.go`, and Node board scroll/virtual/anchor suites.
  - Assert zero `:has(` growth, `dashboard-board.css` <= ceiling, all new/edited non-exempt files `< 40,960` B.
- **Real Playwright Chromium verification (`WS_PLAYWRIGHT_MODULE` + `PLAYWRIGHT_BROWSERS_PATH`):**
  - Pass updated `TestBoardOverviewShortcutBrowser` (agents-plugin-tool/internal/wsdashboard/overview_shortcut_browser_test.go#L14-L14), `TestBoardHoldHeaderOverviewRailBrowser`, and virtual-scroll / session-swap browser suites (`TestBoardScrollUpdateBoundaryBrowser`, `TestBoardViewportLiveBlankBrowser` (agents-plugin-tool/internal/wsdashboard/board_viewport_live_blank_browser_test.go#L8-L8), `TestSessionSwapBrowser`).
  - Add explicit browser regression assertions covering:
    1. Open Overview -> scroll overlay up/down -> dismiss (`Esc` & backdrop click) with no live mutations: `#bcol.scrollTop` delta is **0px** and `BoardViewport` never entered `SUSPENDED`.
    2. Open Overview -> click a far-off virtualized topic summary card: overlay closes and `#bcol` commits cleanly to that topic with zero blank gap or bounce.
    3. 4-column Quick Look on both an on-screen mounted card and an off-screen virtualized/`data-wb-stub` card: BoardViewport-keyed placeholder preserves exact locked height (`0px` `#bcol` shift when card height unchanged; reading line preserved within `0.5px` after return when height changed during preview), live interaction/disclosure inside Quick Look works, and switching/closing/session-swap restores the live card cleanly with zero orphaned placeholder.
    4. Live board update arriving while Overview is open refreshes summary cards (and Quick Look topic if active) without freezing `#bcol` and preserves the reading reference within `0.5px` (`0px` `scrollTop` delta when updates occur below the reading line).
- **Build & cross-platform checks:**
  - `cd agents-plugin-tool/frontend && node build.mjs --check && npm run verify`
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
  - `cd agents-plugin-tool && GOOS=windows go vet ./...`
  - `git diff --check` (LF-only, clean tree).

### Result (64d6a11de) - 2026-12-03

- **Landed commits (`792b50aee..64d6a11de`):**
  - `6b161698d`: Replaced in-column `:root[data-overview]` folding with a standalone translucent fixed overlay (`.d-ov-layer`, `.d-ov-scrim`, `.d-ov-panel`, `.d-ov-scroll`, `.d-ov-list`, `.d-ov-card`) in new `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css` (`7,618` B, `0` `:has(`) wired into `pages.go` and layered at `--z-overview: 50` in `dashboard-shell.css` (`dashboard-gallery.css` raised to `calc(var(--z-overview, 50) + 1)`). Retired `suspendForOverview` / `resumeFromOverview` (preserving `SUSPENDED(hidden)`), `boardOverviewHeld` full-board freeze coupling, frame overview deferral, and synthetic `scroll` dispatch on fast exit; recorded supersession note in `261202-refactor-ws-dashboard-board-viewport-controller`. Preserved 4-col Quick Look live card hosting in `#bgal > .overview-preview > .overview-preview-stage` with inert, `aria-hidden="true"`, `BoardViewport`-keyed `[data-overview-placeholder]` locked to exact subpixel cached height (`0px` shift), RO/`skipsMeasure` isolation for `[data-overview-live]`/`[data-overview-placeholder]`, clean off-window `data-wb-stub` hydration in `.overview-preview-stage`, and focus blur + `style.top` handoff before `moveBefore` in `restorePreviewNode`.
  - `860fc2e41`: Updated Go/Node/Playwright test contracts (`asset_source_test.go`, `overview_test.go`, `overview_focus_test.go`, `overview_shortcut_browser_test.go`, `testdata/css-layers.test.cjs`, `testdata/overview-preview-shape.test.cjs`, `testdata/board-{anchor,free-canvas,navigation}.test.cjs`, `testdata/board-{hold-header-overview-rail,scroll-stability,scroll-update-boundary,snap-deck-0512,snap-deck-p3,snap-deck-p4}.browser.cjs`) and added the 4-invariant Chromium regression suite `testdata/overview-translucent-overlay.browser.cjs` (`TestBoardOverviewTranslucentOverlayBrowser`).
  - `64d6a11de`: Resolved the sole Important `code-review-lite` finding in `overview_focus_test.go` (`commitLand(selKey, done, options, liveKeep)` and `teardownPreview(...)` assertions) and updated `dashboard-board-gesture.js` `onInput` to ignore non-primary `pointerdown` (`e.button > 0`) so middle-click Overview toggles on `#bcol` do not clear `landedKey`.
- **Verification (on `w5090` with real Chromium Playwright + local hygiene checks):**
  - Post-fix `w5090` gate (`64d6a11de`): `TestOverview*` (6/6), `TestBoardAnchor*`, `TestBoardFreeCanvas*` (16/16), `TestCSSClassesDoNotCollideAcrossModules`, `TestBoardSnapDeckP3Browser` (4/4), `TestBoardOverviewTranslucentOverlayBrowser` (4/4 invariants), `TestBoardOverviewShortcutBrowser` (ko/en/visible-session/no-board), and `GOOS=windows go vet ./...` — all **PASS**.
  - Prior full-matrix `w5090` runs on identical board/scroll code: `TestBoardFrameBands`, `TestBoardHoldHeaderOverviewRailBrowser` (dark + light), `TestBoardScrollUpdateBoundaryBrowser` (36/36), `TestBoardScrollStabilityBrowser` (6/6), `TestBoardViewportLiveBlankBrowser` (2/2), `TestBoardNavigation`, `TestBoardHomeAck`, `TestBoardSnapDeck0512`, `TestSessionSwapBrowser` (4/4, including `board-restore-1/280/1000`) — all **PASS**.
  - Local hygiene: `overview.js` `40,674` B (`< 40,960` B), `dashboard-overview.css` `7,618` B (`< 40,960` B), `dashboard-board.css` `47,576` B (down `-8,764` B from `56,340` B), `dashboard-frames.js` `42,371` B (down `-1,439` B from `43,810` B), total `:has(` = `57` (`<= 58`), `git diff --check` clean.
- **Pre-existing/out-of-scope observations:**
  - `dashboard-shell-bridge.js:556,595` has a pre-existing race where `shShellInit()` sets `ent.ready = true` without setting `ent.swap` when an initial iframe finishes before the shell registers its message listener (and `sync` does not re-post `ready`), causing intermittent cold reload in `TestSessionSwapBrowser` step 1 on `w5090`.
  - `asset_source_test.go:43-44` already lacked pre-existing `dashboard-ticketmap-date.{js,css}` on `develop` (`792b50a`); `w5090` remote `frontend/node_modules` lacked `@noble/ciphers`, `@noble/curves`, `qr` (untouched `frontend/`); `generate-package-assets.py --check` reported pre-existing `wsflow/` drift (untouched `agents-plugin-wsflow/`).
- **Decisions:**
  - Blurring focused descendants and copying `ph.style.top` onto `node` before `moveBefore` in `overview.js` `restorePreviewNode` prevents Chromium from auto-scrolling `#bcol` to `0` when returning a live card whose `<summary>` or control held focus inside Quick Look.
  - Using `Math.round(cached * 100) / 100` in `overview.js` `lockedHeight()` matches `BoardViewport` `vpPx()` subpixel precision to eliminate `0.5px` placeholder drift.
  - Ignoring non-primary `pointerdown` (`e.button > 0`) in `dashboard-board-gesture.js` `onInput` prevents middle-click Overview toggle on `#bcol` from falsely entering `GESTURING` and clearing `landedKey`.


#### Edition (5c2e6d83f) - 2026-12-04

- Integrated exact `develop` `8d12dffa3ee6d275a616a5039543a5fb7578e3d4` with branch history preserved. Kept newer stub update transactions, glyph metadata, frame sizing, session-reset cleanup, history templates, and board update batching. All production `boardOverviewHeld` / Overview suspend-resume references remain retired.
- Owner clarification: opening follows the topic intersecting the main viewport vertical centerline, centers its summary in the independent `.d-ov-scroll`, and lets native scroll bounds clamp the result. Cached virtual geometry avoids target rectangle reads. Keyboard reveal behavior remains intact. Added focused Node checks and Chromium verification at 1280/2560 widths, including conflicting selection, middle/top/bottom positions, and unchanged main scroll.
- Updated only the retired Overview suspension assertion in the newer scroll-controller contract and the Overview lifecycle fixture geometry/restore expectation. Preserved unrelated existing pin/scroll assertions.
- Local verification: two `node --test` groups passed **63/63** and **154/154**. Group 1: `testdata/{overview-preview-shape,board-anchor,board-free-canvas,board-stub,css-layers}.test.cjs`; group 2: `testdata/{board-navigation,board-virtualize,board-scroll-controller,board-scroll-stability,board-home-ack,board-scroll-update-boundary}.test.cjs` plus `frontend-loaf-phase2.test.js` (all under `agents-plugin-tool/internal/wsdashboard/`).
- Final w5090 command (within the requested sys-lock `remote w5090 parallel-run power-stark-drool 10 --sync` wrapper, with the documented Node/Go PATH and Playwright environment): `cd agents-plugin-tool; env -u CI -u WS_MCP_NAMESPACE go test -count=1 -v ./internal/wsdashboard/... -run "^(TestOverview.*|TestBoardOverview.*Browser|TestBoardHoldHeaderOverviewRailBrowser|TestBoardScrollControllerContracts)$"` — **PASS**. Overlay browser covers all four required invariants plus opening alignment; shortcuts pass ko/en and visible-session/no-board; header/rail passes dark/light.
- Focused folded-placeholder Chromium check also passed after explicitly hovering Topic 1 (opening now follows the centerline): `node --test --test-name-pattern="0.51.2|Important #7 & #8" --test-skip-pattern="Finding #|0.51.3|Important #4|Important #5|a palette" internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs` — 2/2 TAP tests, remote exit 0 (local transport timed out after remote completion).
- Broader w5090 gate passed `TestBoardScrollUpdateBoundaryBrowser`, `TestBoardViewportLiveBlankBrowser`, `TestBoardSnapDeckP3Browser`, `TestBoardScrollStabilityBrowser`, anchor/free-canvas/navigation/virtualize/home-ack contracts, `TestSessionSwapBrowser` (1/280/1000 topics), CSS collision and asset assembly checks. `node frontend/build.mjs --check`, `npm run --prefix frontend verify` (**701/701**), and `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` passed.
- Remaining browser reds reproduced against exact develop production sources with matching generated assets and missing sibling fixture stubs supplied: StateFilter includes a hidden 0x0 Files action in row alignment; PanelFullscreen expects timeout to stop compensation (`offset/top` 453/968 -> 453/1078 on both); SnapDeckP4 expects `freePin` immediately after `select` although reading-anchor ownership is active; document-mode HoldPill uses the wrong real scroll root on both (the eight bounded cases pass). SnapDeck0512 reproduces the same seven collapsed-topic/mounted-window assertions on both. Comparison commands: `go test -count=1 -v ./internal/wsdashboard/... -run "^TestBoard(HoldPillBrowser|PanelFullscreenBrowser|StateFilterBrowser|SnapDeckP4Browser)$"` and `-run "^TestBoardSnapDeck0512Browser$"` in the isolated exact-develop archive. These unrelated assertions are unchanged, per lead scope guidance.
- `python3 scripts/generate-package-assets.py --check` reports existing embedded wsflow package drift; this branch has no package-source or package-output delta against develop. This broader gate is explicitly not fully green.
- `git diff 8d12dffa3 --check` and unstaged `git diff --check` pass; no unresolved merge paths. The comparison against the old branch HEAD includes inherited develop generated declaration EOF whitespace. Ticket remains closed in `.done/`; ready for fresh `code-review-lite`, with the baseline failures above disclosed. No merge into develop, push, or worktree release performed.

#### Edition (e5c71722d) - 2026-12-04

- Fixed Important review finding F1 from `71c5edfd-01-findings.md`: the null-section terminal stub callback now settles Quick Look loading and removes stage `aria-busy` without requesting hydration again. Requests against an already exhausted retry budget deliver the same terminal outcome, so reopening a failed stub also settles immediately. The stub remains available for later stream-reopen recovery; retry-in-flight and successful fill behavior are preserved.
- Added a production-source Node regression exhausting all four fetch failures, checking loading/busy through each retry, absence of further requests, unchanged board scroll, subsequent exhausted requests, and successful stream-reopen recovery. Added real Chromium coverage of four failing gated fetches with unchanged main scroll and cleared loading/busy state.
- Local: `node --test --test-name-pattern='Quick Look settles|failed fill retries|after four failures|translucent overlay|Overview' agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/overview-preview-shape.test.cjs` — **6/6 PASS**, 127.5309ms. Full two-file run — **23/23 PASS**.
- w5090: `bash D:/sys_lock.sh remote w5090 parallel-run power-stark-drool-review 6 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/chowder-pectin-wince' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && env -u CI -u WS_MCP_NAMESPACE go test -count=1 -v ./internal/wsdashboard/... -run "^TestBoardOverviewTranslucentOverlayBrowser$"'` — **PASS**, 7/7 TAP tests, Go package 6.742s, remote exit 0.
- `git diff --check` passes; `overview.js` remains 40,548 bytes, below 40,960. This is a separate follow-up commit; the prior merge commit is preserved.

#### Edition (ec85187eb) - 2026-12-04

- Fixed Important review finding F1 from `74343609-01-findings.md`: successful and failed stub request completions now verify both the captured viewport generation and active `stubState` identity before changing loader state, scheduling a retry, installing data, or notifying Overview. A queued retry also verifies its captured state is still active. Session A's late fourth rejection cannot clear Session B's pending Quick Look loading or `aria-busy`.
- Added six gated Node cases separating state identity and generation changes at early-retry and terminal thresholds, plus a discarded-state retry timer regression. They verify B's request, retry budget, loading and busy state survive A's rejection until B itself settles.
- Added a Chromium regression using production `resetSessionDoc()` and `BoardViewport.reset()`: A's fourth request remains pending, B boots and opens a fetching stub preview, A rejects, B remains busy, and B's successful fill clears busy without moving the board. Scroll measurements bracket the stale completion after the new preview layout settles.
- Local exact command: `node --test agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/overview-preview-shape.test.cjs` — **30/30 PASS**, 258.1773ms.
- Targeted w5090 command uses the same `power-stark-drool-review 6 --sync` wrapper and Node/Go/Playwright environment as the preceding Edition: `cd agents-plugin-tool && env -u CI -u WS_MCP_NAMESPACE go test -count=1 -v ./internal/wsdashboard/... -run "^TestBoardOverviewTranslucentOverlayBrowser$"` — **PASS**, 8/8 TAP tests, Go package 9.799s, remote exit 0.
- `git diff --check` passes. Separate follow-up commit; no amend, merge, push, or worktree release.

## Resolution (2026-12-03)

Replaced the in-column board Overview folding mode with a standalone translucent fixed overlay decoupled from #bcol and BoardViewport, retired Overview suspension and full-board freeze coupling, kept 4-column Quick Look interactive with BoardViewport-keyed height-locked inert placeholders, added the 4-invariant Chromium regression suite, resolved the lite code review finding, and verified all affected Go/Node/Chromium suites plus go vet on w5090.
