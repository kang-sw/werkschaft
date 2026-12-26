---
title: 화이트보드 열린 질문 인라인 펼침 및 36px sticky 점프 바로 전환
related:
  261226-feat-wb-look-thread-rework: landed 706230d1b5; this ticket reverses its (7631)=a horizontal-snap paged dock per Owner (7718)=a and retires the pager-dock residuals
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: bf89d431d87a9b9e
sage-review-completeness-reviewed: bf89d431d87a9b9e
promoted: 2026-12-26
completed: 2026-12-26
---

# Whiteboard Open Questions Inline Expansion with a 36px Sticky Jump Bar

## Background

`261226-feat-wb-look-thread-rework` (commit `706230d1b5`, `ai-docs/tickets/.done/261226-feat-wb-look-thread-rework.md`) kept open questions anchored at the bottom of the topic ((7598)=a, line 27) and presented them as a horizontal-snap paged sticky dock ((7631)=a, lines 33-36; T0 per (8290), line 39). In daily use the paged dock is uncomfortable: questions are clipped into pages, packed by a ResizeObserver height budget, forced into a 60% viewport-height fallback (`data-wb-pg-flow`) when a card does not fit, and hidden behind a collapse chevron. The Owner confirmed on 2026-12-26 17:39 KST that this UX is a top-priority fix ("이거 일단 지금 UX가 꽤 불편해서, 최우선 착수 대상으로 삼죠").

The replacement renders every open (and held) question card expanded inline in normal flow, and offers navigation through a slim 36px sticky jump bar instead of a pager.

## Decisions

- (7718)=a [policy, Owner-confirmed 2026-12-26 17:39 KST, TOP PRIORITY]:
  1. Render all open (and held) question cards expanded inline in normal flow at the bottom of `section.topic`: no horizontal snap pagination, no page-budget packing, no 60% viewport-height `data-wb-pg-flow` fallback, no collapse/expand toggle.
  2. Replace the paged sticky dock with a slim ~36px sticky jump bar positioned right before `.wb-asks` inside `section.topic`, with natural header docking: while scrolling the topic body above `.wb-asks`, the 36px bar sticks to the bottom of the scrollport above the reply bar/bottom capsule; once scrolled down to `.wb-asks`, it naturally docks as the inline header directly above the first open question card and scrolls with the questions, so it never covers question cards.
  3. Keep on the 36px bar: the "열린 질문 N건" title, flat per-item status dots (open / answered / held, no page grouping; clicking an individual dot smoothly scrolls to that question card), and the live "M/N 응답" progress counter. Clicking the bar smoothly jumps down to the open questions area.
  4. Remove: the left collapse/expand chevron (`.wb-pg-tog` chevron), the right-side page counter (`.wb-pg-num`) and prev/next chevrons (`.wb-pg-prev`/`.wb-pg-next`), horizontal scroll-snap paging, ResizeObserver height-budget packing, collapse state, and `data-wb-pg-flow`.
  - Supersedes: (7631)=a (horizontal-snap paged dock from `261226-feat-wb-look-thread-rework`) and (7717) (60% vh `data-wb-pg-flow` fallback policy); supersedes 261226-feat-wb-look-thread-rework (706230d1b5).
  - Rejected: keeping the horizontal-snap paged dock with 60% fallback adjustments; keeping the 36px bar stuck at the viewport bottom even while scrolling inside `.wb-asks` (Option B: crowds the reply bar and overlaps question reading); deferring the change (Option C).
- (9190)=confirmed [technical, auto-confirmed under standing Owner policy pref.ticket-settlement-autonomy, 2026-12-26] Client-only sibling bar carrying `wb-pg-ui` placed directly inside `section.topic` immediately before `.wb-asks` over a server-rendered Go template node or wrapping `.wb-asks` - `frontend/src/board-json/patch-inspect.ts:96-107,217,308-311,334-336,366` and `patch-morph.ts:366-368` already skip `.wb-pg-ui` everywhere, avoiding server template / `board_nodes.go` / `board_node_keys.go` / board-json golden churn and keeping the change pure T0; wrapping `.wb-asks` breaks `section.topic > .wb-asks` selectors and node matching.
  - Rejected: a server-rendered Go template node for the bar; wrapping `.wb-asks` in a new container.
- (9191)=confirmed [technical, auto-confirmed under standing Owner policy pref.ticket-settlement-autonomy, 2026-12-26] Keep filename `agents-plugin-tool/internal/wswhiteboard/assets/pill-pager.js` (rewriting internals cleanly to delete all dead paging/collapse/ResizeObserver/flow code) over renaming to `pill-jump.js` - avoids unnecessary churn in `render_assets.go:88-92` and `asset_source_test.go:131-148` while retiring 100% of the dead pager logic.
  - Rejected: renaming the file to `pill-jump.js`.
- (9192)=confirmed [technical, auto-confirmed under standing Owner policy pref.ticket-settlement-autonomy, 2026-12-26] Bottom capsule and anchor reserve reports a fixed ~36px (measured bar height) only while a jump bar is actively stuck at the bottom (0 when no bar is stuck) over dropping the bottom reserve entirely - preserves the `pill-ui.js:302-308` bottom capsule lift and the `dashboard-board-anchor.js:161-162` / `dashboard-board-gesture-frame.js:15,279,371` / `dashboard-board-virtual-state.js:7` reserve plumbing cleanly, without dynamic per-page ResizeObserver measurements or -80% edge-band fragility.
  - Rejected: dropping the bottom reserve entirely.
- (9193)=confirmed [technical, auto-confirmed under standing Owner policy pref.ticket-settlement-autonomy, 2026-12-26] Clicking the jump bar itself smoothly scrolls to the first unanswered open ask (falling back to the `.wb-asks` top when all are answered or held), while clicking an individual `.wb-pg-dot` smoothly scrolls to that specific ask card, over always scrolling to the `.wb-asks` top - matches existing header-chip `jumpToAsks` behavior in `form.js:109-132` and gives one-click navigation directly to pending questions.
  - Rejected: always scrolling to the `.wb-asks` top on bar and dot click.
- (9195)=confirmed [technical, auto-confirmed grounding gap under pref.ticket-settlement-autonomy, 2026-12-26] Extract the target selection of `jumpToAsks` (`form.js:109-132`; first unanswered, unheld ask, falling back to `.wb-asks`) into one shared helper taking the topic, the wanted state and a scroll behavior, so header chips keep `wbHistory.navigate(target, {behavior: "instant"})` while the jump bar and its dots call `wbHistory.navigate(target, {behavior: "smooth"})` (`stream-navigation.js:102-137`, smooth honors `prefers-reduced-motion` at `:111`) over calling `jumpToAsks` verbatim (it hard-codes `behavior: "instant"` at `form.js:129`, contradicting the smooth jump in (7718)-3) or duplicating the selection in `pill-pager.js`.
  - Rejected: calling `jumpToAsks` verbatim (instant jump); duplicating the ask-selection predicate in `pill-pager.js`.
- (9196)=confirmed [technical, auto-confirmed grounding gap under pref.ticket-settlement-autonomy, 2026-12-26] The explicit `section.topic[data-topic] > .wb-pg-bar` override mirrors the existing `.wb-asks` override at `dashboard-board.css:92` exactly (`content-visibility: visible; contain: none; contain-intrinsic-block-size: none;`) over only `content-visibility` + `contain` - `dashboard-board.css:86` (`> :not(.tophead) { contain-intrinsic-block-size: auto 480px }`) has no `:not(...)` guard and would otherwise reserve a 480px intrinsic block size for the 36px bar.
  - Rejected: overriding only `content-visibility` and `contain` on the bar.
- (9197)=confirmed [technical, auto-confirmed reviewer autonomous issue under pref.ticket-settlement-autonomy, 2026-12-26] Each clickable `.wb-pg-dot` gets an accessible name from a new per-dot i18n key `js.pill.dock.dot` (all 11 locales plus the `pill-pager.js` EN fallback) over leaving the per-dot label optional - the dots become interactive scroll targets under (7718)-3 and need an accessible name; settling it keeps the i18n scope deterministic for the parity tests.
  - Rejected: leaving the per-dot aria-label optional.
- (9194)=confirmed [announced, auto-confirmed under standing Owner policy pref.ticket-settlement-autonomy, 2026-12-26] Compatibility tier T0 (client-only whiteboard presentation, zero server HTML / node-key / wire / store changes, matching the (8290) T0 precedent in `261226-feat-wb-look-thread-rework`; no new `release-compatibility.md` row required) and complete 11-locale i18n parity in `agents-plugin-tool/internal/wsi18n/tables/*.json` plus the `pill-pager.js` fallback table (per `pill_pager_i18n_test.go:12-54`: remove dead `js.pill.dock.{next,prev,page,toggle}`, keep title and progress updating ko.json progress to "{0}/{1} 응답", add `js.pill.dock.jump` aria-label for the jump bar and optional per-dot aria-label across all 11 locales).

## Constraints

- Follow the AGENTS.md manuals: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`.
- Unified test wait rules (`testing.md`): condition-based waits only in Playwright/JS, no raw sleeps.
- Headless Playwright only on the Home Mac (`rule.no-windowed-electron-on-home-mac`; default chrome-headless-shell). Inspect dark and light mode visually via captures in the scratchpad; never commit raster captures.
- Retired wb-look backlog items (eliminated by this ticket, not to be re-implemented): `data-wb-pg-flow` 60% vh fallback, horizontal snap paging, edge-band -80% under-reserve, pager innerHeight budget packing, maximized-sheet dock reply-bar clearance, per-frame reserve tuning, pager TS authoring.
- Out of scope (remains separate backlog): far-topic height model accuracy, PanelFullscreen dest-hold, the pre-existing `TestBoardTopicMaximizeBrowser` `.d-max` click flake.
- No dead code may remain: all paging/collapse/ResizeObserver/flow code, CSS rules, i18n keys and test assertions of the retired dock are deleted, not stubbed.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)

## Prior Art and Verified Code Anchors

- Prior ticket: `ai-docs/tickets/.done/261226-feat-wb-look-thread-rework.md` (`706230d1b5`; (7598)=a line 27, (7631)=a lines 33-36, (8290) T0 line 39).
- Client patcher already skips `.wb-pg-ui` (verified, no change needed): `agents-plugin-tool/frontend/src/board-json/patch-inspect.ts:96-107` (`isClientOnlyElement`, `wb-pg-ui` at `:106`) with call sites `:217,310,335,366`; `agents-plugin-tool/frontend/src/board-json/patch-morph.ts:366-368`. `section.topic` is its own shell host (`page.tmpl:42` renders `{{.Page.NodeChildren}}` directly inside the section, so `hostPath` is empty and `prefixElements` is 0 in `inspectShellFragment`, `patch-inspect.ts:162-197`), and the live child loop at `:308-311` skips the client-only bar. The built bundle `internal/wsdashboard/assets/generated/board-json.mjs` is git-ignored (`.gitignore:30`); no patcher source changes, so no rebuild is needed.
- Go server (verified, no change needed): `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:43,80-82`; `board_nodes.go:60,178-181`; `board_node_keys.go:194-197`; `board_json.go:73`; `render_assets.go:88-92`.
- Existing header-chip jump behavior: `agents-plugin-tool/internal/wswhiteboard/assets/form.js:109-132` (`jumpToAsks`, instant `wbHistory.navigate` at `:129`); smooth navigation support: `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js:102-137`.
- Retired-API readers outside `pill-pager.js` (all must move to the bar in the same cutover): `pill-ui.js:302-306` (`window.wbAskPager.docks`, `dk.dockH`, `dk.asks`, `dk.stopped`); `internal/wsdashboard/testdata/board-json-anchor.browser.cjs:219,221,222,316,319,356,417,423` (`[data-wb-pg="on"]`, `wbAskPager.dockReserve()`, `wbAskPager.docks`). The `dock` viewport size written at `pill-pager.js:378` is consumed at `dashboard-board-gesture-frame.js:15,279,371` and `dashboard-board-anchor.js:162`.

## Prior Decisions

- 47d1c570cc (2026-12-26, commit): "No page wrapper elements: board-json patch-inspect locatePrevTree/patch index .wb-asks children directly" — bearing: supports
- 47d1c570cc (2026-12-26, commit): ".topic hides overflow (scroll container) which defeated sticky bottom outside .wb-rail; a topic holding a pager now uses overflow: clip" — bearing: supports
- 5e10debf8f (2026-12-26, commit): "Fix excludes [data-max] from the clip rule so the maximized sheet stays the scroller" — bearing: constrains
- 84679ced8a (2026-12-26, commit): "Dedup: recordViewportSizes now returns false when the viewport is dead; the pager then clears st.reported so the next live viewport receives the write" — bearing: constrains
- cfced949be (2026-12-26, commit): "TestFrontendSourceContract (npm verify) flagged pill-pager.js scrollRoot as read-phase-unresolved [scrollRoot]." — bearing: constrains
- 9e7bedf7b0 (2026-12-26, commit): "scrollRoot returned #bcol in dashboard board mode, where .dgrid.board > #bcol does not scroll (dashboard-layout-explorer.css:178-179) and the document does" — bearing: constrains
- e8fe626a04 (2026-12-26, commit): "Phase 2 L3 pager dock (pill-pager.js report/anchorBotReserve) keeps open questions on screen. A/B showed TestBoardBulkHoldBrowser passes with the dock term disabled" — bearing: constrains
- 261117-bug-ws-dashboard-pwa-renderer-crash-content-visibility (2026-11-17, commit eb29c99971): "Its Outcome 1 (remove board content-visibility skipping entirely) is overridden." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | pill-pager.js, pill-ui.js, form.js, page-sticky.css (wswhiteboard/assets); dashboard-frames.js, dashboard-board.css (wsdashboard/assets); 11 wsi18n/tables/*.json; browser and node tests in both packages |
| scope.surface | cross-module | wswhiteboard assets + wsdashboard assets + wsi18n tables; client-only, no Go server HTML, node key, wire or store change (page.tmpl, board_nodes.go, board_node_keys.go verified unchanged) |
| scope.new_public_symbol | no | none; new client i18n key js.pill.dock.jump (and optional per-dot key) and client-internal window.wbAskPager reshaping only; no exported Go, MCP or HTTP symbol |
| scope.new_type_contract | no | none; viewport sizes object keeps its existing dock key (dashboard-board-virtual-state.js:7) |
| scope.test_surface | existing | ask_pager_browser_test.go + testdata/ask-pager.browser.cjs, pill_pager_i18n_test.go, board_frame_bands_test.go:55-79, board_json_rich_browser_test.go + board-json-anchor.browser.cjs, board-cv-asks.test.cjs, topic_recap_sticky_browser_test.go are rewritten or extended in place |
| complexity.reuse_points | confirmed | pill-pager.js state() :64-72, ITEM_SEL :24, wbBindBoard wrap :404-466; jumpToAsks selection form.js:109-132; wbHistory.navigate smooth stream-navigation.js:102-137; isClientOnlyElement patch-inspect.ts:96-107; recordViewportSizes dashboard-board-gesture-frame.js:371 |
| complexity.side_effect_risk | moderate | changes topic overflow clip keying (page-sticky.css:134), board containment / content-visibility rules (dashboard-board.css:86-93, PWA crash history 261117), cvWatch (dashboard-frames.js:288-308) and the bottom reserve feeding anchorBotReserve (dashboard-board-anchor.js:162) and the capsule lift (pill-ui.js:302-308) |
| risk.correctness | moderate | stuck-bar detection must pick the real scroller (document in dashboard board mode per 9e7bedf7b0, #bcol in worktree/history/live, maximized sheet per 5e10debf8f) and keep the recordViewportSizes dedup reset (84679ced8a) |
| risk.fit | moderate | must satisfy TestFrontendSourceContract read-phase rules (cfced949be), dashboard-style and frontend-authoring manuals; 11-locale i18n parity (wsi18n keys_test.go:356,380) |
| risk.test | moderate | headless browser rewrites across two packages (ask-pager, board-json-anchor incl. :356,:417,:423 outside cited ranges); reserve-sensitive TestBoardBulkHoldBrowser (e8fe626a04); known TestBoardTopicMaximizeBrowser .d-max flake out of scope |
| risk.security_or_contract | low | T0 client-only presentation per (9194); verified no server HTML, node key, board-json wire or store change; patcher already skips .wb-pg-ui |

## Phases

### Phase 1: Inline asks and 36px sticky jump bar (one atomic cutover)

JS, CSS, i18n and browser tests form one behavior cutover with no half-migrated intermediate state, so this is a single phase.

#### JS

- `agents-plugin-tool/internal/wswhiteboard/assets/pill-pager.js` (466 lines) becomes a compact rewrite under the same filename:
  - On scan and `wbBindBoard`, inject/prune a client-only `.wb-pg-bar.wb-pg-ui` element as a direct sibling immediately before `.wb-asks` in `section.topic`.
  - Keep `state(el)` (`:64-72`), `ITEM_SEL` (`:24`), the MutationObserver wiring (`:123-138`), the `WsBoardNotes.subscribe` (`:162`), and the `wbBindBoard` wrap (`:404-466`).
  - Delete: ResizeObserver, IntersectionObserver edge-band, regroup/budget/page logic, `st.collapsed`, `data-wb-pg-flow` / `data-wb-pg-collapsed` writes (`:282,317`), horizontal `scrollTo`, the focusin page-turner, and the `:17` early return that refuses to load without `ResizeObserver`/`IntersectionObserver`.
  - Re-target the `--wb-pg-bot` write (`:278`, currently set on `.wb-asks` from `st.replyClear`; cleared at `:316`) to the sibling bar that `page-sticky.css` keys its `bottom` on.
  - Bar click smoothly scrolls to the first unanswered, unheld open ask (held asks are skipped, matching the `jumpToAsks` "open" predicate at `form.js:126`), falling back to the `.wb-asks` top when all are answered or held; individual `.wb-pg-dot` click smoothly scrolls to that specific ask card (shared selection helper and smooth `wbHistory.navigate` per (9195)).
  - Prune the bar whenever its `.wb-asks` leaves the topic (`stream_residency_test.go:86` removes `.wb-asks`).
  - Report a fixed ~36px reserve to the bottom capsule and anchor plumbing only while a jump bar is actively stuck at the bottom (0 when none is stuck); update the stuck-bar detection that `pill-ui.js` and `WsBoardViewport.recordViewportSizes` consume. Detect "stuck" by comparing the bar rect with the scrollport bottom minus `--wb-pg-bot` against the real scroller of each context (the document in dashboard board mode per 9e7bedf7b0, `#bcol` in worktree/history/live, the `[data-max]` sheet per 5e10debf8f); do the read in the read phase with no layout write (TestFrontendSourceContract, cfced949be) and keep the `recordViewportSizes` false-return dedup reset (84679ced8a).
- `agents-plugin-tool/internal/wswhiteboard/assets/pill-ui.js:267-325` (especially `:302-308`, which reads the `wbAskPager` stuck bar rect/height to lift the `wraps.bot` capsule): keep the lift, now keyed on the stuck jump bar.
- `agents-plugin-tool/internal/wswhiteboard/assets/form.js:109-132`: extract the `jumpToAsks` ask-selection into the shared helper of (9195); header chips keep their instant jump.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:288,295,305-308`: `cvWatch` must skip `.wb-pg-ui` / `.wb-pg-bar` so the sibling jump bar never receives `data-wbcv` / `content-visibility:auto`.
- Reserve plumbing consistency check, aligned with the stuck jump-bar height with no dead stubs: `dashboard-board-anchor.js:161-162`, `dashboard-board-gesture-frame.js:15,279,371`, `dashboard-board-virtual-state.js:7`.

#### CSS

- `agents-plugin-tool/internal/wswhiteboard/assets/page-sticky.css:124-181`: delete all paged-dock / snap / collapse / `data-wb-pg-flow` (`:144`) / `.wb-pg-tog` / `.wb-pg-chev` / `.wb-pg-nav` / `.wb-pg-num` / `.wb-pg-pg` / `.wb-pg-mark` rules. Restyle `.wb-pg-bar` as a slim ~36px `position: sticky; bottom: var(--wb-pg-bot, 0px)` jump bar with flat `.wb-pg-strip`, `.wb-pg-dot` (open / `.wb-pg-ans` / `.wb-pg-held`), `.wb-pg-prog`, `.wb-pg-sp` and a subtle jump affordance (no collapse or prev/next chevrons).
- CRITICAL trap: `page-items.css:2` sets `.topic { overflow: hidden }`, which would trap sticky. Re-key `page-sticky.css:134` from `.topic:not([data-max]):has(.tbody.wb-asks[data-wb-pg="on"])` to `.topic:not([data-max]):has(> .wb-pg-bar) { overflow: clip; }`. Keep `[data-max]` excluded (`dashboard-board.css:156` `overflow: auto` lets the bar stick to the maximized sheet bottom). Keep `page-items.css:254` (`.tbody.wb-asks > .checks { margin: 0 }`) and remove `page-sticky.css:135` (`.tbody.wb-asks[data-wb-pg] > :not(.wb-pg-ui) { margin: 0; }`).
- CRITICAL trap: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css:86-93`: add `:not(.wb-pg-bar)` to lines 87-88 and add an explicit `section.topic[data-topic] > .wb-pg-bar { content-visibility: visible; contain: none; contain-intrinsic-block-size: none; }` beside lines 92-93 (per (9196); `:86` applies `contain-intrinsic-block-size: auto 480px` to every non-`.tophead` child), so paint containment / content-visibility never clips or skips the sibling sticky bar.
- Verify compatibility of `dashboard-board-controls.css:204-212` (free-board mode `#bcol[data-board-free]`) and `dashboard-overview.css:56` (preview-stage `overflow-y: auto`).

#### i18n

All 11 locales under `agents-plugin-tool/internal/wsi18n/tables/`: de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant.

- Remove the dead `js.pill.dock.{next,prev,page,toggle}`.
- Keep `js.pill.dock.title` and `js.pill.dock.progress`; update `ko.json` progress from "{0}/{1} 선택" to "{0}/{1} 응답".
- Add `js.pill.dock.jump` (jump bar aria-label) and `js.pill.dock.dot` (per-dot aria-label, per (9197)), in all 11 locales.
- Keep exact bidirectional parity with the `pill-pager.js` fallback table (`pill_pager_i18n_test.go:12-54`).

#### Tests

- `agents-plugin-tool/internal/wswhiteboard/ask_pager_browser_test.go` + `testdata/ask-pager.browser.cjs`: rewrite to verify all asks expanded inline (no pages, clipping, 60% fallback, collapse chevron or prev/next arrows); the 36px bar sticks at the bottom while reading the topic body above `.wb-asks`; it naturally docks right above `.wb-asks` on scroll down without covering ask cards; bar click scrolls to the first unanswered ask; individual dot click scrolls to that exact ask; live M/N progress and dot state updates; dark and light mode; maximized topic (`[data-max]`) sticky behavior; free-mode check; bar clearance above the reply bar and bottom capsule.
- `agents-plugin-tool/internal/wswhiteboard/pill_pager_i18n_test.go`: update the expected key set and verify exact bidirectional parity of the `pill-pager.js` EN fallback with `en.json` (it reads only `en.json`); 11-locale key parity is enforced by `agents-plugin-tool/internal/wsi18n/keys_test.go:356,380` (`TestOtherTablesHoldOnlyEnglishKeysAndNames`, `TestOtherTablesHoldEveryEnglishKey`), which must stay green.
- `agents-plugin-tool/internal/wsdashboard/testdata/board-cv-asks.test.cjs` (run by `board_snap_deck_test.go:82` and `frontend/test-node-suites.mjs:10`): extend so `cvWatch` never observes or stamps `.wb-pg-bar`.
- `agents-plugin-tool/internal/wsdashboard/board_frame_bands_test.go:55-79` (`TestBoardAsksNeverSkippedOrContained`): extend to enforce `.wb-pg-bar` is also never skipped or paint-contained.
- `agents-plugin-tool/internal/wsdashboard/board_json_rich_browser_test.go` + `testdata/board-json-anchor.browser.cjs` (lines 177-252, 307-327, plus `:356` maximized-sheet check and `:417,423` swapped-board probe): update from `.wb-asks[data-wb-pg="on"]` / `wbAskPager.dockReserve()` / `wbAskPager.docks` to `.wb-pg-bar`; verify bottom reserve and capsule-above-stuck-bar clearance.
- `agents-plugin-tool/internal/wswhiteboard/topic_recap_sticky_browser_test.go:28`: the recap fixture prose mentions "open questions move to the pager dock" (no overflow assertion exists in the file); update the prose and add an assertion that `.tophead` sticky and panel sticky stacking stay clean under `overflow: clip`.
- Reserve-sensitive browser test that must stay green: `agents-plugin-tool/internal/wsdashboard/board_bulk_hold_browser_test.go` (`TestBoardBulkHoldBrowser`).
- Existing server HTML tests must stay green unchanged (they match only the server string `<div class="tbody wb-asks">`): `wswhiteboard/render_test.go:255`, `check_test.go:189`, `timeline_checks_test.go:105`, `timeline_view_test.go:102`, `history_items_test.go:192`, `topic_tickets_test.go:335`, `asset_source_test.go:131-148`, `board_json_test.go:274` (`shellNodeKey` helper); `wsdashboard/css_collision_test.go:67` (`wb-asks` allowlist entry); `wswhiteboard/check_form_test.go:315` and `stream_residency_test.go:74,86`.

#### Verification

Targeted Go tests for the touched packages plus the browser tests above under headless Playwright (see Constraints); dark and light visual inspection of the jump bar in docked, stuck, and maximized states.

Done when: every test listed under Tests passes (rewritten, extended, and must-stay-green), no `data-wb-pg-flow` / `data-wb-pg-collapsed` / `.wb-pg-tog` / `.wb-pg-num` / `.wb-pg-prev` / `.wb-pg-next` / `js.pill.dock.{next,prev,page,toggle}` reference remains under `agents-plugin-tool/`, and the dark/light captures of the docked, stuck and maximized states have been inspected.

### Result (24f5d88a32) - 2026-12-26

Landed on `impl/develop/yard-dress-tasty`, range `83d149bac0..24f5d88a32` (8 commits):

- `6e104fe143` cutover: `pill-pager.js` is rewritten under the same name (9191). A client-only `.wb-pg-bar.wb-pg-ui` sits as a direct sibling right before `.wb-asks` (9190). The bar holds a `button.wb-pg-jump` (title plus chevron), a flat `.wb-pg-strip` of `button.wb-pg-dot` (open/`.wb-pg-ans`/`.wb-pg-held`, each with a `js.pill.dock.dot` aria-label, 9197), `.wb-pg-prog` and `.wb-pg-sp`. Asks render inline in normal flow. All paging, collapse, ResizeObserver, edge-band IO and `data-wb-pg-flow` code is deleted. Registry: `wbAskPager.bars` / `dockReserve()`. `form.js` exports the shared `window.wbAskJump(topic, want, behavior)` (9195): header chips jump instantly, while the bar and its dots scroll smoothly (9193). `pill-ui.js` lifts the capsule above stuck bars. `page-sticky.css` adds the 36px sticky bar and re-keys the clip rule to `.topic:not([data-max]):not(.overview-preview-stage > .topic):has(> .wb-pg-bar)`. `dashboard-board.css` applies the `.wb-pg-bar` containment / content-visibility override (9196), and `dashboard-frames.js` cvSkip keeps the bar out of cv management. The 11 locales add `js.pill.dock.{jump,dot}` and drop `next/prev/page/toggle`; ko progress now reads "{0}/{1} 응답" (9194, T0).
- `9e3994f803`: `dashboard-board-virtual.js` virtualCollapse keeps `.wb-pg-ui` children in place. Before this, a virtual hydrate re-inserted a serialized copy as an orphan second bar.
- `5904b58756`: browser tests rewritten. `TestAskJumpBarBrowser` (renamed from `TestAskPagerDockBrowser`) runs dark and light at 1280x800 and 390x844. `board-json-anchor.browser.cjs` and `topic-recap-sticky` are migrated.
- `feb16b0ed9` / `24f5d88a32`: reply clearance (`--wb-pg-bot`) applies only on the board scroller (document / `#bcol`), so a bar in a `[data-max]` sheet, gallery pane or preview stage sits on its own scroller's bottom edge. A bar whose stack moves to another scroller (maximize, gallery dock) re-measures.
- `6afcc3a8ee`: the pill node fixture's stub document no longer returns pill items for `.wb-asks`. This is a harness fix: the deleted RO/IO early return now lets pill-pager run in that fixture.
- `266c5def9e` / `596518d251` (review repair): `scan()` measures only scoped bars (no per-event O(N) rect sweep). Stuck is keyed on the stack's own IO crossing (`asksIn`) plus the bar sitting on the sticky line. IO re-observe is narrowed and `onCross` lookup is O(1). Fit cleanups. Added test pins for sheet `pgBot === 0`, free mode, the positive capsule lift, the empty-stack prune/reinsert, and instant header chips.

Stuck detection uses one IntersectionObserver per scroller with rootMargin bottom = -clearance. Crossings only queue a `wsReadPhase`; geometry is read there and written in `wsWritePhase`. There is no scroll listener and no rAF loop. `dockReserve()` is the bar height while a bar is stuck on the board scroller, else 0; the 84679ced8a dedup reset and the generation re-send are kept.

Verification (headless chrome-headless-shell, final head unless noted):
- `go test -tags browser ./internal/wswhiteboard -run '^(TestAskJumpBarBrowser|TestTopicRecapStickyBrowser)$'`: PASS
- `go test -tags browser ./internal/wsdashboard -run '^TestBoardJSONAnchorBrowser$'` and `'^TestBoardBulkHoldBrowser$'`: PASS
- `-run '^(TestBoardStubContracts|TestBoardScalarResidencyContracts|TestBoardSnapDeck0512Contracts)$'`: PASS
- `go test ./internal/wswhiteboard ./internal/wsi18n`: ok
- `go test ./internal/frontendcontract/...`: ok
- `node --test board-cv-asks.test.cjs`: 5/5
- `go vet` (default and browser tags): clean, 0 warnings
- git grep for the retired names under `agents-plugin-tool/`: empty
- Captures: `{dark,light}-{stuck,docked,max}-{desktop,mobile}.png`, inspected and untracked, in the session scratch `captures/261226-jumpbar/`.

`TestBoardHoldHeaderOverviewRailBrowser` fails at its :335 overview panel width assertion. This is pre-existing: the same assertion fails with every branch file reverted to base `83d149bac0`. Its new instant-chip assertion at :261 passes.

Review: FULL, four `:large` lenses over `83d149bac0..6afcc3a8ee`. The one Important (performance: scan O(N)) was fixed. Round 2 (correctness and performance `:large` over `6afcc3a8ee..596518d251`) was clean. Its one Minor (gallery re-scroller) was fixed in `24f5d88a32`. No escalation signals.
