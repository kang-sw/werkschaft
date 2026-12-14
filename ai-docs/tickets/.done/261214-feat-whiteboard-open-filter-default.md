---
title: 화이트보드 상단 필터에 '열림' 필터 추가 및 초기 기본 필터 '열림'으로 변경
review-posture:
  design: pending
  completeness: pending
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: ab9cb4603b82616f
completed: 2026-12-14
---

# Add 'open' whiteboard state filter and set it as the initial default

## Background

The whiteboard top filter bar (`agents-plugin-tool/internal/wsdashboard/assets/cards.js`, `cards-toolbar.js`, `cards-mount.js`, `dashboard-board.css`) currently exposes Row 1 meta chips `["all", "asks", "closed", "cards", "tickets"]` and Row 2 pipeline segments `["researching", "discussing", "waiting", "implementing", "awaiting-confirmation"]`. When a board has no saved `localStorage` selection (`ws.dashboard.cards.<identity>.state-filter`), it defaults to `"all"`.

Because `"all"` renders closed topics and the `.closed-more` history button alongside active topics, users opening a board with accumulated closed history must switch filters manually, and no single filter shows every open topic (both topics in the 5 active pipeline states and open/legacy topics without a `data-state` attribute) while excluding closed topics.

## Decisions

- `(3859)` Add an `"open"` meta filter chip (`ko`: `"열림"`, `en`: `"Open"`) between `"asks"` (`미결`) and `"closed"` (`종료`), and change the initial fallback default filter from `"all"` to `"open"` when no stored selection exists (existing valid `localStorage` values continue to be honored on mount/re-mount).
  - Row 1 meta chip order: `["all", "asks", "open", "closed", "cards", "tickets"]`.
  - Full `filterValues` order: `["all", "asks", "open", "researching", "discussing", "waiting", "implementing", "awaiting-confirmation", "closed", "cards", "tickets"]` (keeping `labels` in `buildStateFilter` strictly index-aligned).
  - Rejected: keeping `"all"` as the initial default or hiding closed topics without an explicit `"open"` chip.
- `(3864)` Under the `"open"` filter, display all non-closed topics (`!n.classList.contains("closed")`, including both pipeline-state topics and open topics with no `data-state`) **and** unpinned/undocked board cards, while hiding closed topics (`class="closed"`) and `.closed-more`.
  - Rejected: hiding unpinned board cards under `"open"` (since `"open"` becomes the new initial default, hiding active file/HTML board cards would regress default card visibility compared to `"all"`).
- `(3868)` The `"open"` chip mark is the default filled `board-state-dot` (`filterMark("open")` takes the existing fallback branch; no glyph/icon), styled by `.board-state-filter [data-filter="open"] { --state-color: var(--wb-fg); --neon-color: var(--wb-primary); }` beside the other `[data-filter]` token rules in `dashboard-board.css`.
  - Filled foreground dot over a new hue or glyph - a solid dot reads as the active counterpart of `"closed"`'s hollow muted square, reuses canonical tonal tokens instead of adding a hex pair, and avoids colliding with the pipeline hues (blue/amber/purple/green/grey) that already carry state meaning. Uncertainty: visual weight is checked in the live peek, not pinned by a mockup.
  - Rejected: a dedicated glyph or icon (Row 1 glyph/icon marks are reserved for `asks`/`cards`/`tickets` category semantics); reusing `"all"`'s hidden-dot rule (would make `"open"` visually indistinguishable from `"all"`).
- **Compatibility tier:** **T0 (transparent).** Client-side filter state and `wsi18n` table additions only. No wire schema, MCP tool/argument, `/mcp` hello, or config manifest field changes. An older binary reading `"open"` from `localStorage` safely falls back via its existing `filterValues` membership check.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Before editing, read applicable implementation convention manuals: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- `cards.js`, `cards-toolbar.js`, and `cards-mount.js` are canonical classic JS (no TypeScript source under `agents-plugin-tool/frontend/src/`); keep them in place.
- Dynamic count accuracy (`countTopics()` in `cards-toolbar.js`): `totals.open` counts deduplicated non-closed topics across `[board, galEl, cv]` and must **not** add unloaded closed history from `button.closed-more[data-closed-more]` (that `remaining` count applies only to `totals.closed` and `totals.all`).
- Preserve pinned/docked topic and card exemption (pinned/docked items outside `board` remain visible under every filter).
- Add `js.board.filter.open` across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) with `"Open"` (`en`) and `"열림"` (`ko`).
- Style `[data-filter="open"]` explicitly in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css` consistent with `ai-docs/manuals/dashboard-style.md` tonal tokens and Row 1 meta chips, preserving responsive fit transitions (`compact`, `dropdown`, `tight`).

## Prior Decisions

- fa89241e40 (2026-11-22, commit): "Browser test updates align viewport collapse thresholds for the extra filter button and adjust wide-gallery unpinning order in board-state-filter-browser.cjs..." — bearing: constrains
- d376bf7483 (2026-11-17, commit): "Owner-approved mockup ai-docs/assets/mockups/261117/ask-filter/ask-filter.html v2 (plain bold amber ?, right after 전체); count = topics with server-open..." — bearing: constrains
- 261115-feat-ws-whiteboard-toolbar-state-filter (2026-11-15, Decisions): "Use V1, the inline segmented radio filter, on the existing whiteboard toolbar. Rejected: V2 as the ordinary-width default and V3 as the selected design..." — bearing: constrains
- 5ff74a8df3 (2026-12-05, commit): "T0 compatibility fix: purely client-side DOM attribute toggling inside wsdashboard gallery/toolbar scripts; standalone wswhiteboard filtering semantics remain unchanged." — bearing: supports
- b0266934bd (2026-11-24, commit): "Implemented the approved B-2 compact 2-row whiteboard toolbar (50px face + 6px margin-bottom = 56px slot parity with baseline 46px + 10px) with a full-height 38x44px left overview anchor." — bearing: constrains
- 87b093a0f7 (2026-11-22, commit): "Owner reported the toolbar wrapping to two rows in the Tauri shell; a Chromium probe showed the same wrap at 803-850 and >=1003, so the cause was a breakpoint gap in CSS, not WKWebView." — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Ticket 261127-refactor-split-oversized-multi-responsibility-files Wave 1 Stage 2 (Track M4-A): split files.js (88,462 B) into 4 single-IIFE fragments and cards.js (171,909 B) into 9..." — bearing: constrains
- 261115-feat-ws-whiteboard-overview-survives-state-filter (2026-11-15, commit): "Phase 1 follows the settled Decisions in 261115-feat-ws-whiteboard-overview-survives-state-filter: only the dashboard toolbar filter hook uses the new Overview filter method; cards.js and all..." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/cards.js`, `cards-toolbar.js`, `cards-mount.js`, `dashboard-board.css`, 11 locale files in `internal/wsi18n/tables/`, and Go/browser tests |
| scope.surface | internal | Client-side filter UI/state in `wsdashboard` assets and embedded `wsi18n` table key `js.board.filter.open`; no exported Go symbol or wire/MCP change |
| scope.new_public_symbol | no | Adds only `"js.board.filter.open"` i18n key and `"open"` filter value; no new exported Go symbol or `WsCards` API method |
| scope.new_type_contract | no | No Go or TypeScript type/signature changes |
| scope.test_surface | existing | `internal/wsdashboard/board_state_filter_test.go`, `board_toolbar_browser_test.go`, `testdata/board-state-filter-browser.cjs`, `board-toolbar-collapse.browser.cjs`, `pinned-cards-ignore-filter-browser.cjs`, `internal/wsi18n/keys_test.go`, `internal/frontendcontract` |
| complexity.reuse_points | confirmed | Reuses `buildStateFilter`/`countTopics`/`selectFilter`/`filterMark` (`cards-toolbar.js`), `WsCards.mount` (`cards-mount.js`), `.board-state-chip` tokens (`dashboard-board.css`), and `wsi18n` tables |
| complexity.side_effect_risk | moderate | Changes initial default filter from `"all"` to `"open"`, adds a Row 1 chip affecting toolbar width/fit breakpoints, and changes initial board item visibility |
| risk.correctness | moderate | Must keep `filterValues`/`labels` aligned, exclude `.closed-more` remainder from `totals.open`, show non-`data-state` open topics and unpinned board cards under `"open"`, and honor stored selections |
| risk.fit | moderate | Must keep single-row Row 1 layout across `full`/`compact`/`dropdown`/`tight` breakpoints, match `dashboard-style.md` tonal tokens, and align `cards-mount.js` mount/unmount reset |
| risk.test | moderate | Existing Go Node-VM and Playwright tests assert 10 labels (`board-toolbar-collapse.browser.cjs#L206`), `"all"` default (`#L221`), and `Arrow*` adjacency; requires updating assertions and running `-tags browser` tests |
| risk.security_or_contract | low | T0 client-side DOM filter and `wsi18n` key addition; older binary reading `"open"` from `localStorage` falls back via `filterValues.indexOf(stateFilter) < 0` |

## Phases

### Phase 1: Add 'open' whiteboard filter chip and make it the initial default

1. **Filter definitions & default initialization (`cards.js`, `cards-toolbar.js`, `cards-mount.js`):**
   - Set default `stateFilter = "open"` in `cards.js` (`agents-plugin-tool/internal/wsdashboard/assets/cards.js#L99`), insert `"open"` after `"asks"` and before `"closed"` in `filterValues` and `metaFilterValues` (`cards.js#L101-L102`).
   - Update fallback initialization in `buildStateFilter()` (`cards-toolbar.js#L249-L250`) and `WsCards.mount` (`cards-mount.js#L384-L385`; also align the `unmount()` reset at `cards-mount.js#L329`) so missing or unrecognized stored `state-filter` values fall back to `"open"` while preserving stored valid selections (e.g., `"all"`, `"asks"`, `"closed"`).
   - Keep `labels` array in `buildStateFilter()` aligned with `filterValues` using `wsT("js.board.filter.open")` (`cards-toolbar.js#L246`) and let `filterMark("open")` fall through to the default `board-state-dot` branch (`cards-toolbar.js#L235-L241`) per `(3868)`.
2. **Filtering predicate & dynamic counts (`cards-toolbar.js`):**
   - In `countTopics()`:
     - Count `!closed` topics into `totals.open` (deduplicated across `[board, galEl, cv]`, excluding `.closed-more[data-closed-more]` unloaded closed history).
     - Show `!closed` topics when `stateFilter === "open"` and hide `closed` topics.
     - Keep unpinned/undocked board cards visible when `stateFilter === "all" || stateFilter === "open" || stateFilter === "cards"` (hide under other filters).
     - Hide `.closed-more` under `"open"` (visible only when `stateFilter === "all" || stateFilter === "closed"`).
     - Verify SSE / partial board swaps and single-topic hydrates recalculate `totals.open` and trigger `fitToolbar` cleanly.
3. **Styling & i18n (`dashboard-board.css`, `internal/wsi18n/tables/*.json`):**
   - Add the `(3868)` `.board-state-filter [data-filter="open"]` token rule next to the existing `[data-filter]` token rules (`dashboard-board.css#L290-L298`); no `> .board-state-dot` override (keeps the filled default dot).
   - Add `"js.board.filter.open"` to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
4. **Verification:**
   - Update existing filter order, label, default-filter, count, and keyboard-navigation (`Arrow*`/`Home`/`End`) assertions and add explicit `"open"` coverage (non-closed pipeline + no-`data-state` legacy topics visible, unpinned board cards visible, closed topics and `.closed-more` hidden, `totals.open` excluding unloaded closed history, persisted `localStorage` value honored) in:
     - `agents-plugin-tool/internal/wsdashboard/board_state_filter_test.go`
     - `agents-plugin-tool/internal/wsdashboard/board_toolbar_browser_test.go`
     - `agents-plugin-tool/internal/wsdashboard/testdata/board-state-filter-browser.cjs` (and its reference fixture if `TestBoardStateFilterBrowser` checks Row 1 chips)
     - `agents-plugin-tool/internal/wsdashboard/testdata/board-toolbar-collapse.browser.cjs` and `pinned-cards-ignore-filter-browser.cjs` (update `board-toolbar-collapse.browser.cjs#L206,L221` for 11 visible filter labels and initial `'open'` default, plus `boardStateCheck` if testing `'open'`).
   - Run targeted tests (from `agents-plugin-tool/`): `go test -tags browser -run 'TestBoardStateFilter$|TestBoardStateFilter(Asks|Tickets|PinnedGalleryExempt)|TestBoardToolbarPlacementAndCounts' ./internal/wsdashboard` (fast Node VM tests; `TestBoardStateFilterBrowser` skips unless `WS_PLAYWRIGHT_MODULE` is set), `./internal/wsi18n/...`, `./internal/frontendcontract/...`, `node frontend/build.mjs --install`, and `python scripts/generate-package-assets.py --check` (`agents-plugin-tool/scripts/generate-package-assets.py`).
   - The updated Playwright suites run only with `WS_PLAYWRIGHT_MODULE` set (they skip otherwise and under `-short`); run them as one targeted opt-in: `go test -tags browser -run 'TestBoardStateFilterBrowser|TestPinnedCardsIgnoreBoardFilterBrowser|TestBoardToolbarCollapseBrowser' ./internal/wsdashboard` (`board_state_filter_browser_test.go`, `board_toolbar_collapse_browser_test.go`). If Playwright is unavailable, record them as omitted in `### Result` rather than running unfiltered browser sweeps.
   - Live visual peek of the toolbar at full/compact/dropdown/tight widths confirming the `"open"` chip fits Row 1 and its dot reads distinct from `"closed"`.

### Result (14e0cd2700) - 2026-12-14

What landed:
- `84bf00ced4`: added the `"open"` filter to both value lists in `cards.js` and to the index-aligned `labels`.
  - `filterValues`: `all, asks, open, researching…awaiting-confirmation, closed, cards, tickets`.
  - `metaFilterValues`: `all, asks, open, closed, cards, tickets`.
  - The initial value and every fallback are now `"open"`: `cards.js` init, `buildStateFilter()`, and `WsCards.mount` plus the `unmount()` reset. Stored valid values are still honored.
  - The new `topicHidden()` helper in `cards-toolbar.js` handles `"open"` before the generic state match: it hides only `.closed` topics.
  - `totals.open` counts deduplicated non-closed topics. The `.closed-more` remainder feeds only `closed` and `all`. A stray `data-state="open"` is never counted into a pipeline chip.
  - Unpinned board cards stay visible under `all`, `open` and `cards`. `.closed-more` stays hidden under `open`.
  - Added the `(3868)` `[data-filter="open"]` token rule in `dashboard-board.css` (filled default dot).
  - Added `js.board.filter.open` to all 11 `wsi18n` tables (en `Open`, ko `열림`; inserted in alphabetical key order).
  - The asset build and `generate-package-assets.py` produced no generated-file changes.
- `14e0cd2700`: tests.
  - New `TestBoardStateFilterOpen` covers:
    - order and labels
    - the default; invalid-value fallback; stored `all`/`closed` honored on boot and on unmount+mount
    - visibility, including legacy topics without `data-state`, unpinned cards, and hidden closed topics and `.closed-more`
    - counts that exclude the closed-more remainder
    - Arrow/Home/End adjacency
  - `TestBoardStateFilter` and the three Playwright cjs suites were updated for 11 chips and the `open` default.
  - The Korean inline-fit floor in `board-toolbar-collapse.browser.cjs` went from 500 to 520px. The 11th chip causes this: measured, 520px stays inline and 500px switches to dropdown.

Verification:
- `go vet -tags browser ./internal/wsdashboard`: pass.
- `go test ./internal/wsi18n/... ./internal/frontendcontract/...`: ok.
- `go test -tags browser -run 'TestBoardStateFilter$|TestBoardStateFilter(Asks|Tickets|PinnedGalleryExempt|Open)$|TestBoardToolbarPlacementAndCounts' ./internal/wsdashboard`: 6/6 PASS.
- `node frontend/build.mjs --install`: ok.
- `npm run --prefix frontend verify`: 3869 pass, 0 fail, 3 skip.
- `generate-package-assets.py --check`: ok.
- Package-wide `go test -tags browser ./internal/wsdashboard/...` failed only in `TestCompanionChoiceContracts` (`doc.addEventListener is not a function` in `harness-switch-env.cjs`). It is unrelated to this change: that harness evaluates the lead, session and popover sources, which this change does not touch.
- Playwright opt-in (`WS_PLAYWRIGHT_MODULE` set): `TestBoardStateFilterBrowser`, `TestPinnedCardsIgnoreBoardFilterBrowser` and `TestBoardToolbarCollapseBrowser` still fail. The same failures appear on the pre-change baseline:
  - row-1 alignment on a hidden action; the test check was fixed to skip `display:none` actions, after which a keyboard-focus flake remains (also on baseline);
  - `.tpin` click intercepted by `.tlead`;
  - `en w=360 overlap=8.6`.
  Because of these failures, the Playwright suites never reach their `open`-specific assertions. The Node-VM tests cover those contracts instead.
- Live peek of the real session page in Korean and light theme. Screenshots are in the lead scratchpad under `open-filter/`.
  - full (1600px): single row; `열림 5` filled dot next to `종료 35` hollow square.
  - compact (540px): single row, no overlap.
  - dropdown (480px): trigger pill `열림 5`.
  - tight (175px): only the actions are visible.

Decisions:
- `buildStateFilter()` had its own `"all"` fallback (`cards-toolbar.js:250`), so it was also switched to `"open"`.
- The Korean inline floor rose 500 → 520px. This is an accepted consequence of the extra chip; the fit transitions themselves are unchanged and still driven by JS measurement.

Review:
- `code-review-lite`: clean, 3 Minor:
  - The width>0 actRect filter in `board-state-filter-browser.cjs` could mask a collapsed visible action.
  - The Korean-floor change is flagged for owner awareness.
  - The `open` count is asserted only in the new test.
- `code-review-performance:medium`: clean.
