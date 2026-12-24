---
title: Wave 2 대시보드 CSS 그룹 A 기계적 분할 (ticketmap·board·rail)
blocked-by:
  - 261224-refactor-split-dashboard-assets-wave2-slot3
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-assets-wave2-slot3: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 43e34025181aa0b4
sage-review-completeness-reviewed: 43e34025181aa0b4
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard CSS Group A (`dashboard-ticketmap.css`, `dashboard-board.css`, `dashboard-rail.css`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three oversized first-party stylesheets in `dashboardStyleFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:313-400`, `asset_source_test.go:47`, `pages_script_map.go:15-58` joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `dcd8c839c1`, have **0 `allowlist.tsv` rows**, are LF-only (`i/lf w/lf attr/text=auto eol=lf`, 0 CR bytes), and have zero open CSS rules/comments at their cut seams:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.css` (`54,437 B`, `560` lines, `pages.go:338`) — cascade-preserving seam at `L264/L265` (`L263` closes `.d-tm-searching .d-tm-rmore`, `L264` blank, `L265` starts `/* click-focus: the 3-tier hierarchy, its connectors, the semantic grid */`; P1 braces `230/230`, P2 `274/274`, comments `13/13`): `25,786 B` (`L1..264`) + `28,651 B` (`L265..560`) = `54,437 B`. Guarded by `testdata/css-layers.test.cjs:16,29-34,64` (`BIG_MAX <= 54530`, `will-change` on `.d-tm-grab .d-tm-lb, .d-tm-grab .d-tm-sk` at `L434` -> Part 2), `ticketmap_assets_test.go:42-43,97,199,216` (`dashboard-ticketmap.css` at `c+1` and `dashboard-ticketmap-date.css` at `c+2` after `dashboard-drawer.css`; `TestTicketMapCSSScope` checks `@container tm-pane (max-width: 760px)` at `L414` -> Part 2), and `usage-render-perf.test.js:145,166,177` (raw `readAsset`, checks `.d-tm-ctip` at `L551` -> Part 2).
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css` (`52,142 B`, `484` lines, `pages.go:329`) — cascade-preserving seam at `L258/L259` (`L258` closes `.tm-fold`, `L259` starts `/* Board infrastructure: compact 2-row toolbar... */`; P1 braces `207/207`, P2 `183/183`, comments `19/19`): `25,386 B` (`L1..258`) + `26,756 B` (`L259..484`) = `52,142 B`. Guarded by `testdata/css-layers.test.cjs:17,49-54,64` (`BIG_MAX <= 57259`, `.board-state-seg[aria-checked="true"]` single `drop-shadow` at `L333` -> Part 2), Go live-edit/missing tests (`devassets_heavy_test.go:71`, `devassets_test.go:216` — both remain valid on Part 1), raw JS/browser readers (`stage-fill.test.js:60` checks `.board-acts .board-stage-fill` at `L280` -> Part 2; `testdata/panelcard.test.cjs:17,808,971` checks `details.entry-panel[open][data-max] > .doc-body > .doc-frame` at `L472` -> Part 2; `testdata/board-{audit,scroll-p1-fixes,scroll-stability,snap-deck-0512,viewport-live-blank}.browser.cjs`, `testdata/board-scroll-update-boundary-fixture.cjs:79`), plus `wswhiteboard` readers (`panel_header_rows_browser_test.go:62`, `testdata/dogfood-browser.test.cjs:28`, `testdata/topic-header-hover.cjs:15`).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css` (`49,941 B`, `616` lines, `pages.go:344`) — cascade-preserving seam at `L345/L346` (`L345` closes `.rail-close[data-mode="outcome"] code`, `L346` starts `/* the tree: a parent's children box (.rkids)... */`; P1 braces `198/198`, P2 `148/148`, comments `22/22`): `28,498 B` (`L1..345`) + `21,443 B` (`L346..616`) = `49,941 B`. Guarded by `css_animation_invariant_test.go:29` (`.rail .hb.perm::after` at `L486-491` -> `ws-perm-blink` + its `@media (prefers-reduced-motion: reduce)` guard at `L492-494` all move together into Part 2, so single-file `checkMotionCSSGuards` keeps passing once the key at `:29` is updated to the Part 2 filename), `testdata/rail-horizontal-scroll.test.cjs:9,66-73` (`.rail .rl` `L439`, `.drtail` `L443`, `.drmsg` `L444`, `.sq-ov` `L501` move to Part 2; note pre-existing HEAD failures at `:67` `49,941 >= 40,960` and `:69` 3 `:has(` vs 1), Go tests (`ticketmap_assets_test.go:199`, `rail_actions_browser_test.go:20`, plus `rail_kid_busy_test.go:190` `TestRailSubagentIconCSSContract` and `orbit_css_test.go:44,96` `TestRailHarnessIcon`/`TestRailUnreadAttentionCSS`, whose `dashboardTestAsset`/`mustAsset("dashboard-rail.css")` fall through `readDashboardSource` `pages_script_map.go:15-57` to single-file reads and therefore must concatenate `dashboard-rail.css` + `dashboard-rail-tree.css`), and raw JS/browser readers (`frontend-idle.test.js:17`, `stage-fill.test.js:61`, `testdata/loaf-hotfix.test.cjs:19`, `testdata/rail-worktree-{header,toggle}.test.cjs`, `testdata/indicator-compositing.browser.cjs:62-63`, `testdata/board-snap-deck-0512.browser.cjs:158`, `testdata/note-typing.browser.cjs:24`).

`pages.go:29` `//go:embed` already covers `assets/dashboard-*.css`, so all three new `dashboard-*-*.css` fragments embed automatically without touching `pages.go:29` or `pages_script_map.go`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal CSS fragment decomposition in `dashboardStyleFiles`; assembled stylesheet bytes, cascade order, selectors, and visual rendering remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 3 CSS files verbatim into 2 adjacent cascade-preserving LF-only fragments (`6` output `.css` files total, each `<= 30,720 B`), inserted immediately after its parent file in `dashboardStyleFiles` (`pages.go:313-400`) and `asset_source_test.go:47`:
  - `dashboard-ticketmap.css` (`L1..264`, `25,786 B`) + `dashboard-ticketmap-focus.css` (`L265..560`, `28,651 B`)
  - `dashboard-board.css` (`L1..258`, `25,386 B`) + `dashboard-board-controls.css` (`L259..484`, `26,756 B`)
  - `dashboard-rail.css` (`L1..345`, `28,498 B`) + `dashboard-rail-tree.css` (`L346..616`, `21,443 B`)
- **`(7071)` (auto-confirmed technical) Budget-guard handling in `testdata/rail-horizontal-scroll.test.cjs` and `testdata/css-layers.test.cjs`:**
  - In `testdata/rail-horizontal-scroll.test.cjs`: read assembled rail CSS via `readAssetSource('wsdashboard', 'dashboard-rail.css')` for selector assertions (`L20-64`) and `:has(` check (`L69`), while asserting the `< 40960` per-file byte ceiling (`L67`) on **each individual fragment** (`dashboard-rail.css` `28,498 B` and `dashboard-rail-tree.css` `21,443 B`, alongside `overlayCSS` and `popCSS`) to preserve the original per-file `< 40 KiB` budget intent (`bea88a622abd`, `261204-feat-rail-worktree-collapse-toggle`). Leave the `:has(` expectation at `L69` (`1` vs pre-existing `3` at HEAD: `L126`, `L365`, `L469`) untouched so a mechanical split does not silently weaken a pre-existing failing budget check.
  - In `testdata/css-layers.test.cjs`: keep `read(f)` as a raw single-file `fs.readFileSync` helper for the `SMALL` per-file ceiling (`L62`) and the `fs.readdirSync(dir)` `:has(` directory scan (`L58`, preventing Part 2 `:has(` double-counting and avoiding `SMALL` failures on assembled 54/52 KiB sheets). Use `readAssetSource('wsdashboard', ...)` ONLY for `willChange('dashboard-ticketmap.css')` (`L29-34`), `.board-state-seg[aria-checked="true"]` (`L49-54`), and `BIG_MAX` (`L15-18, L64`), and add all 4 split fragments (`dashboard-ticketmap.css`, `dashboard-ticketmap-focus.css`, `dashboard-board.css`, `dashboard-board-controls.css`) to `SMALL` (`< 40960` per file) while keeping `BIG_MAX` checking assembled `readAssetSource` totals (`<= 54530`, `<= 57259`). Leave `HAS_MAX = 58` (`L14, L57-59`, pre-existing HEAD count `113`) untouched.
  - *Rejected:* checking `rail-horizontal-scroll.test.cjs:67` `< 40960` against concatenated `49,941 B` (contradicts the per-file ceiling); running `rail-horizontal-scroll.test.cjs:69` on Part 1 alone (would spuriously pass by hiding Part 2's 2 `:has(` rules); silently raising `HAS_MAX` or `:has(` budgets in a zero-behavior-change split.
- **Keep `css_animation_invariant_test.go` and `testdata/asset-source.cjs` exact:**
  - Update `css_animation_invariant_test.go:29` key from `wsdashboard/assets/dashboard-rail.css|.rail .hb.perm::after` to `wsdashboard/assets/dashboard-rail-tree.css|.rail .hb.perm::after` (`.rail .hb.perm::after` at `L486-491` and its `@media (prefers-reduced-motion: reduce)` guard at `L492-494` both land in `dashboard-rail-tree.css`, so per-file `checkMotionCSSGuards` continues to pass without adding an assembled-group override).
  - Register all 3 ordered fragment arrays in `testdata/asset-source.cjs:38` `fragments` map (matching `dashboard-locks.css` from Wave 1 `4811751c7d40`), so `usage-render-perf.test.js:193`, `board-anchor.test.cjs:19`, `board-free-canvas-harness.cjs:16`, `html-preview-zoom-dom.cjs:13`, and `overview-preview-shape.test.cjs:10` work transparently, and migrate raw single-file JS/browser/Go readers itemized in Phase 1.
- **Serialized behind `pages.go` Slot 3:** Blocked by `261224-refactor-split-dashboard-assets-wave2-slot3` so `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` edits land serially without merge conflicts.
- **Rejected:** Reordering CSS rules across cascade boundaries; modifying visual styling; weakening or deleting any CSS layer, scope, or animation invariant guard; editing `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Strict behavioral and visual equivalence: exact cascade order preserved; zero-separator (`""`) concatenated CSS byte parity verified via `cmp` against pre-split originals for all 3 stylesheets.
- Every resulting `.css` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- New fragment filenames (`dashboard-ticketmap-focus.css`, `dashboard-board-controls.css`, `dashboard-rail-tree.css`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) so `TestCommonCodeHasNoHarnessNameBranch` stays clean with zero `harness_name_scan_test.go` edits.
- Preserve `testdata/loaf-hotfix.test.cjs:19` isolated negative check (`doesNotMatch(..., /rpop-open/)`): concatenate the 2 rail fragments (`dashboard-rail.css` + `dashboard-rail-tree.css`) via `readAssetSource('wsdashboard', 'dashboard-rail.css')` — never substitute the full `dashboard.css` bundle (per Wave 1 `(6950)`).
- Preserve source-overlay behavior in `testdata/board-scroll-update-boundary-fixture.cjs:79` and baseline string replacement in `testdata/note-typing.browser.cjs:24`.
- Do not modify `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, `dashboard-conv-trace.css`, `dashboard-conversation.css`, `dashboard-composer.css`, or `.gitattributes`.
- Cited line numbers (`pages.go`, `ticketmap_assets_test.go`, `asset_source_test.go`, etc.) are baseline `dcd8c839c1` evidence; rebase onto `develop` after `261224-refactor-split-dashboard-assets-wave2-slot3` lands and locate insertion points by filename/symbol rather than fixed line numbers.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-focus.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-controls.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-tree.css` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardStyleFiles`) & `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`
- `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go` (`:29` key -> `dashboard-rail-tree.css`)
- `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go` (`:42-43`, `:97`, `:199`, `:216`)
- `agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go` (`:190`, `TestRailSubagentIconCSSContract`) & `agents-plugin-tool/internal/wsdashboard/orbit_css_test.go` (`:44`, `TestRailHarnessIcon`, and `:96`, `TestRailUnreadAttentionCSS`)
- `agents-plugin-tool/internal/wsdashboard/rail_actions_browser_test.go` (`:20`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:38` `fragments` map)
- `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js` (`:17`), `stage-fill.test.js` (`:60,61`), `usage-render-perf.test.js` (`:145,166`)
- `agents-plugin-tool/internal/wsdashboard/testdata/{css-layers,rail-horizontal-scroll,rail-worktree-header,rail-worktree-toggle,loaf-hotfix,panelcard}.test.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/{board-audit,board-scroll-p1-fixes,board-scroll-stability,board-snap-deck-0512,board-viewport-live-blank,indicator-compositing,note-typing}.browser.cjs` & `board-scroll-update-boundary-fixture.cjs`
- `agents-plugin-tool/internal/wswhiteboard/panel_header_rows_browser_test.go` (`:62`), `testdata/dogfood-browser.test.cjs` (`:28`), `testdata/topic-header-hover.cjs` (`:15`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-dashboard-css-wave1` (2026-12-24, Decisions): "Verbatim CSS fragment split in `dashboardStyleFiles` with `""` join, `testdata/asset-source.cjs` explicit fragment lists, exact `css_animation_invariant_test.go` allowance key updates, and `(6950)` isolated core-sheet concat for negative readers like `loaf-hotfix.test.cjs`." — bearing: supports
- `bea88a622abd` (2026-12-02, commit): "Added live Chromium regression test (`TestRailHorizontalScrollBrowser`) and CSS contract test (`testdata/rail-horizontal-scroll.test.cjs`); kept `dashboard-rail.css` under 40 KiB." — bearing: constrains
- `261204-feat-rail-worktree-collapse-toggle` (2026-12-04, Result): "The new CSS is hosted in `dashboard-rail-leads.css` to keep `dashboard-rail.css` under the 40,960 B budget enforced by `rail-horizontal-scroll.test.cjs`." — bearing: supports
- `261223-feat-rail-close-modal-noise` (2026-12-23, commit): "Scoped `.rail-close[data-mode=\"preview\"]` and `.rdnote.bad` under `data-mode=\"outcome\"` in `dashboard-rail.css` (retained cleanly in Part 1 through L345)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 CSS assets split into 6 fragments plus `pages.go`, 6 Go tests, `testdata/asset-source.cjs`, 9 pure-Node tests, 8 browser fixtures, and 3 `internal/wswhiteboard` test readers |
| scope.surface | cross-module | Touches `internal/wsdashboard` stylesheets/tests and `internal/wswhiteboard` direct `dashboard-board.css` test readers (`panel_header_rows_browser_test.go:62`, `dogfood-browser.test.cjs:28`, `topic-header-hover.cjs:15`) |
| scope.new_public_symbol | no | CSS selectors, custom properties, and cascade order are byte-for-byte identical |
| scope.new_type_contract | no | Zero HTTP, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing Go/Node/browser contract tests (`asset_source_test.go`, `css_animation_invariant_test.go`, `ticketmap_assets_test.go`, `rail_kid_busy_test.go`, `orbit_css_test.go`, `testdata/asset-source.cjs`, `css-layers.test.cjs`, `rail-horizontal-scroll.test.cjs`, and direct readers) |
| complexity.reuse_points | confirmed | Extends Wave 1 CSS split (`261224-refactor-split-dashboard-css-wave1`, `4811751c7d40`) `dashboardStyleFiles` + `testdata/asset-source.cjs:38` pattern |
| complexity.side_effect_risk | moderate | Edits shared `pages.go` (`dashboardStyleFiles`), `asset_source_test.go`, `css_animation_invariant_test.go`, `ticketmap_assets_test.go`, `testdata/asset-source.cjs`, and cross-package `wswhiteboard` test readers |
| risk.correctness | moderate | Exact verbatim `""` concatenation, brace-balanced seams (`L264/265`, `L258/259`, `L345/346`), `dashboard-ticketmap-date.css` position (`ticketmap_assets_test.go:42`), and `.rail .hb.perm::after` animation key ownership (`L486-494`) |
| risk.fit | low | Mechanical Wave 2 CSS split serialized behind Slot 3; existing `//go:embed assets/dashboard-*.css` (`pages.go:29`) covers all 3 new fragments |
| risk.test | moderate | 19 direct raw CSS test/browser readers across `wsdashboard` and `wswhiteboard`, plus `css-layers.test.cjs` and `rail-horizontal-scroll.test.cjs` size-ceiling handling per `(7071)` |
| risk.security_or_contract | moderate | Preserves byte-identical served `dashboard.css` cascade, `TestCSSInfiniteAnimationBudget` per-file guards, `TestTicketMapCSSScope`, `TestCommonCodeHasNoHarnessNameBranch`, and zero `allowlist.tsv` / `.gitattributes` churn |

## Phases

### Phase 1: Mechanically split dashboard-ticketmap.css, dashboard-board.css, and dashboard-rail.css into <= 30 KiB fragments

1. **Split the 3 CSS files verbatim (LF-only, `<= 30,720 B` each, exact cascade order):**
   - `dashboard-ticketmap.css` (`54,437 B`, `560` L): retain `L1..264` (`25,786 B`) in `dashboard-ticketmap.css`; move `L265..560` (`28,651 B`, `/* click-focus: the 3-tier hierarchy... */`..end) into `dashboard-ticketmap-focus.css`.
   - `dashboard-board.css` (`52,142 B`, `484` L): retain `L1..258` (`25,386 B`, keeps first `{` for `devassets_heavy_test.go:71` and required path for `devassets_test.go:216`) in `dashboard-board.css`; move `L259..484` (`26,756 B`, `/* Board infrastructure: compact 2-row toolbar... */`..end) into `dashboard-board-controls.css`.
   - `dashboard-rail.css` (`49,941 B`, `616` L): retain `L1..345` (`28,498 B`) in `dashboard-rail.css`; move `L346..616` (`21,443 B`, `/* the tree: a parent's children box (.rkids)... */`..end, including `.rail .hb.perm::after` at `L486-491` and its reduced-motion guard at `L492-494`) into `dashboard-rail-tree.css`.
2. **Update loader & Go tests (locate by filename after Slot 3 rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert `"dashboard-board-controls.css"` after `"dashboard-board.css"` (`:329`), `"dashboard-ticketmap-focus.css"` after `"dashboard-ticketmap.css"` (`:338`), and `"dashboard-rail-tree.css"` after `"dashboard-rail.css"` (`:344`) in `dashboardStyleFiles` (`:313-400`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the exact same 3 insertions in `TestDashboardAssetSourceAssembly` (`"dashboard.css"` at `:47`).
   - `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go:29`: update key `"wsdashboard/assets/dashboard-rail.css|.rail .hb.perm::after"` to `"wsdashboard/assets/dashboard-rail-tree.css|.rail .hb.perm::after"`.
   - `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go`:
     - `TestTicketMapAssetPositions` (`:42-43`): check `"dashboard-ticketmap.css"` at `c+1`, `"dashboard-ticketmap-focus.css"` at `c+2`, and `"dashboard-ticketmap-date.css"` at `c+3` after `"dashboard-drawer.css"`.
     - `TestTicketMapCSSScope` (`:97`): read and concatenate `assets/dashboard-ticketmap.css` + `assets/dashboard-ticketmap-focus.css` so full-sheet class/id scope and `@container tm-pane (max-width: 760px)` (`L414`, Part 2) remain enforced.
     - `TestTicketMapPageIntegration` (`:199`): add `"assets/dashboard-ticketmap-focus.css"` and `"assets/dashboard-rail-tree.css"` to the retired-token scan list.
     - `TestTicketMapSourcesNameNoRepositoryTickets` (`:216`): add `"assets/dashboard-ticketmap-focus.css"` to the shipped-surface ticket-stem scan list.
   - `agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go:190` (`TestRailSubagentIconCSSContract`) and `agents-plugin-tool/internal/wsdashboard/orbit_css_test.go:44,96` (`TestRailHarnessIcon`, `TestRailUnreadAttentionCSS`): concatenate `dashboard-rail.css` + `dashboard-rail-tree.css` (because `dashboardTestAsset`/`mustAsset` fall through `readDashboardSource` `pages_script_map.go:15-57` to single-file reads for non-bundle fragment names, and `.rail .rl` `L439`, `.rail .hb.perm`/`.rail .hb.perm::after` `L484-491`, and `--ring-perm` `L513-520` move to `dashboard-rail-tree.css`; this also keeps retired-selector negative scans covering Part 2).
  - `agents-plugin-tool/internal/wsdashboard/rail_actions_browser_test.go:20` and `agents-plugin-tool/internal/wswhiteboard/panel_header_rows_browser_test.go:62` (`//go:build browser`): concatenate the respective Part 2 CSS fragment (`dashboard-rail-tree.css` / `dashboard-board-controls.css`).
3. **Update `testdata/asset-source.cjs` & migrate direct JS/browser readers:**
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38`: register `"dashboard-ticketmap.css": ["dashboard-ticketmap.css", "dashboard-ticketmap-focus.css"]`, `"dashboard-board.css": ["dashboard-board.css", "dashboard-board-controls.css"]`, and `"dashboard-rail.css": ["dashboard-rail.css", "dashboard-rail-tree.css"]` in `fragments` (automatically serving `usage-render-perf.test.js:193`, `board-anchor.test.cjs:19`, `board-free-canvas-harness.cjs:16`, `html-preview-zoom-dom.cjs:13`, and `overview-preview-shape.test.cjs:10`).
   - Update `testdata/css-layers.test.cjs` and `testdata/rail-horizontal-scroll.test.cjs` strictly per `(7071)`.
   - Migrate raw JS/Node readers to `readAssetSource('wsdashboard', ...)`: `frontend-idle.test.js:17`, `stage-fill.test.js:60,61`, `usage-render-perf.test.js:145,166`, `testdata/panelcard.test.cjs:17`, `testdata/loaf-hotfix.test.cjs:19` (rail 2-fragment concat, NOT full bundle), `testdata/rail-worktree-header.test.cjs:9`, `testdata/rail-worktree-toggle.test.cjs:11`.
   - Migrate raw browser/whiteboard fixtures to `readAssetSource('wsdashboard', ...)` (or ordered 2-fragment concat preserving overlays/replacements): `testdata/board-audit.browser.cjs:12`, `testdata/board-scroll-p1-fixes.browser.cjs:35`, `testdata/board-scroll-stability.browser.cjs:28`, `testdata/board-scroll-update-boundary-fixture.cjs:79` (preserve source-overlay), `testdata/board-snap-deck-0512.browser.cjs:156,158`, `testdata/board-viewport-live-blank.browser.cjs:53`, `testdata/indicator-compositing.browser.cjs:62-63` (add `dashboard-rail-tree.css` for `.hb.perm::after`), `testdata/note-typing.browser.cjs:24` (match/replace both rail fragments), `internal/wswhiteboard/testdata/dogfood-browser.test.cjs:28`, `internal/wswhiteboard/testdata/topic-header-hover.cjs:15`. (Skip static display string `testdata/dialog-layout.browser.cjs:71`.)

### Result (f789f2ad81) - 2026-12-24

- **What landed (T0 transparent, code commit `f789f2ad81242934aadbfe4c08d72ba9a8d651f7`, base `a6e2d2f2caa475e689e889266827879b7b0cf2fb`):**
  - Verbatim LF-only split of all 3 stylesheets into 6 balanced fragments (`<= 30,720 B` each, `CR=0`, exact `cmp` + SHA-256 zero-separator parity):
    - `dashboard-ticketmap.css` (`25,786 B`, `L1..264`) + `dashboard-ticketmap-focus.css` (`28,651 B`, `L265..560`) = `54,437 B` (`sha256: c3837735333f77b73ea83e83dce8f19df98221cca8011baf7d6e19171dcb8b65`)
    - `dashboard-board.css` (`25,386 B`, `L1..258`) + `dashboard-board-controls.css` (`26,756 B`, `L259..484`) = `52,142 B` (`sha256: cfd67626212b58415883ef8eaa9df09b9507b351f6a62e94ab5508c4d7e0cbc6`)
    - `dashboard-rail.css` (`28,498 B`, `L1..345`) + `dashboard-rail-tree.css` (`21,443 B`, `L346..616`) = `49,941 B` (`sha256: 22eb7717f2d150c233d1110bb0b66a41660de1701337d750cd3c9d967499f78e`)
  - Updated `pages.go` (`dashboardStyleFiles`), `asset_source_test.go`, `css_animation_invariant_test.go:29` (`.rail .hb.perm::after` key -> `dashboard-rail-tree.css`), `ticketmap_assets_test.go`, `rail_kid_busy_test.go`, `orbit_css_test.go`, `rail_actions_browser_test.go`, `wswhiteboard/panel_header_rows_browser_test.go`, `testdata/asset-source.cjs:39`, `testdata/css-layers.test.cjs` and `testdata/rail-horizontal-scroll.test.cjs` per `(7071)`, and all listed JS/Node/browser/`wswhiteboard` direct readers (preserving isolated 2-fragment concat in `loaf-hotfix.test.cjs`, overlay-aware `DASHBOARD_BOARD_PARTS` in `board-scroll-update-boundary-fixture.cjs`, and baseline replace array in `note-typing.browser.cjs`).
  - Guarded files untouched (`git diff --exit-code`): `.gitattributes`, `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`, `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go`, `agents-plugin-tool/internal/wsdashboard/pages_script_map.go`.
- **Verification:**
  - `cmp`, `shasum -a 256`, `wc -c <= 30720`, `CR=0`: pass for all 3 pairs / 6 files.
  - `gofmt -l` (8 edited Go files): clean; `go vet ./internal/wsdashboard ./internal/wswhiteboard`: pass.
  - Targeted Go tests (`TestDashboardAssetSourceAssembly|TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestTicketMap|TestRailKidBusy|TestRailMarkupKidBusy|TestRailSubagentIconCSSContract|TestOrbitCSS|TestRailHarnessIcon|TestRailUnreadAttentionCSS|TestRailSelectedNeonOutlineCSS|TestDevAssets|TestCSSClassesDoNotCollideAcrossModules|TestAuditCSSUsesAuPrefix`): `ok internal/wsdashboard 26.660s`.
  - Full short Go suite (`go test -short -count=1 ./internal/wsdashboard` via `ws/exec.locked`): `ok internal/wsdashboard 230.207s`. (Earlier non-short `exec_clerical-marbling-corrode` timed out at `600s` exit `124` with no output.)
  - `go test -count=1 ./internal/frontendcontract`: `ok 6.645s`; `TestCommonCodeHasNoHarnessNameBranch`: `ok 3.364s`; `TestTestwaitRatchet|TestWindowsTestStaticGuards`: `ok 4.943s`.
  - `go test -tags browser -c -o /dev/null ./internal/wsdashboard && go test -tags browser -c -o /dev/null ./internal/wswhiteboard`: exit 0.
  - Node tests: `testdata/board-anchor.test.cjs`, `testdata/html-preview-zoom.test.cjs`, `testdata/overview-preview-shape.test.cjs`, `testdata/loaf-hotfix.test.cjs` pass; CSS subtests in `stage-fill.test.js` and `testdata/panelcard.test.cjs` pass (`3/3`). Pre-existing unrelated failures verified unchanged on `a6e2d2f2ca`: `testdata/css-layers.test.cjs` (3/6 fail; `:has(` `114 > 58`), `testdata/rail-horizontal-scroll.test.cjs` (2/3 pass; per-file `< 40960 B` now passes, `:has(` `3 != 1`), `testdata/rail-worktree-header.test.cjs` (2/4 fail on `flex`), `testdata/rail-worktree-toggle.test.cjs` (pre-existing `margin-left: 0;` at `dashboard-rail.css:177`), `frontend-idle.test.js` (7/10 pass, 3 pre-existing), `usage-render-perf.test.js` (6/8 pass, 2 pre-existing), `stage-fill.test.js:100` (pre-existing missing `shCompanionEntrySend`), `testdata/panelcard.test.cjs` (9/12 fail on pre-existing missing `window.wsReadPhase`).
  - Playwright browser tests omitted (not executed in this run; `//go:build browser` binaries compiled cleanly).
- **Review (`full`, 4 independent `read-only` lenses clamped to `:medium` matching worker tier):**
  - `correctness`: clean (`eeb30fdd-01-findings.md`, receipt recorded)
  - `fit`: clean, 2 minor notes (`4d28318f-01-findings.md`, receipt recorded)
  - `test`: clean (`4e772f70-01-findings.md`, receipt recorded)
  - `performance`: clean (`d98dcbba-01-findings.md`, receipt recorded)
  - Escalations: none.

## Verification

1. **Byte-size, LF-only EOL, and verbatim `""`-concatenation parity** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and zero CR bytes (`! grep -l $'\r' ...`) on all 6 `.css` files (`dashboard-ticketmap.css`, `dashboard-ticketmap-focus.css`, `dashboard-board.css`, `dashboard-board-controls.css`, `dashboard-rail.css`, `dashboard-rail-tree.css`).
   - Verify `cmp <(git show "$PRE_SPLIT_SHA:<orig>") <(cat <part1> <part2>)` exits 0 for all 3 stylesheets, plus `gofmt -l` and `go vet ./internal/wsdashboard ./internal/wswhiteboard`.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go`.
2. **Go suites** (use `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestTicketMap|TestRailKidBusy|TestRailMarkupKidBusy|TestRailSubagentIconCSSContract|TestOrbitCSS|TestRailHarnessIcon|TestRailUnreadAttentionCSS|TestRailSelectedNeonOutlineCSS|TestDevAssets|TestCSSClassesDoNotCollideAcrossModules|TestAuditCSSUsesAuPrefix' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
   - Compile-check `//go:build browser` tests (separate per-package `-c` invocations because `go test -c -o /dev/null` rejects multiple packages): `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard && go test -tags browser -c -o /dev/null ./internal/wswhiteboard)`.
3. **Node unit tests:**
   - Clean expected-pass suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test stage-fill.test.js testdata/panelcard.test.cjs testdata/board-anchor.test.cjs testdata/html-preview-zoom.test.cjs testdata/overview-preview-shape.test.cjs testdata/loaf-hotfix.test.cjs testdata/rail-worktree-toggle.test.cjs)`
   - Pre-existing unrelated HEAD-failing suites (run and confirm zero new failures vs pre-split `HEAD` — only the documented pre-existing drift on untouched files): `testdata/css-layers.test.cjs` (selector + `SMALL`/`BIG_MAX` subtests pass; `:has(` count unchanged at `113 > 58`), `testdata/rail-horizontal-scroll.test.cjs` (selector + per-file `< 40960` subtests pass; `:has(` count unchanged at `3 != 1`), `testdata/rail-worktree-header.test.cjs` (pre-existing `flex` drift at `L172,174`), `frontend-idle.test.js` (3 pre-existing failures on untouched CSS/voice files: `drop-shadow()`, stepped voice LED, `:has(` count, per Wave 1 `4811751c7d40`), `usage-render-perf.test.js` (2 pre-existing failures on untouched files: `backdrop-filter` in untouched CSS + `railVirtualRow` in untouched `dashboard-rail-popovers.js`, per Wave 1 `4811751c7d40`).
   - Opt-in Playwright browser tests (`indicator-compositing.browser.cjs`, `note-typing.browser.cjs`, `board-*.browser.cjs`, `wswhiteboard/testdata/dogfood-browser.test.cjs`, `wswhiteboard/testdata/topic-header-hover.cjs` via `TestPanelHeaderRowsBrowser`, `TestRailActionsBrowser`): run under `ws/exec.locked` with Playwright env if configured, or record explicit omission.


## Resolution (2026-12-24)

Split dashboard-ticketmap.css, dashboard-board.css, and dashboard-rail.css verbatim into 6 LF-only <= 30,720 B fragments with T0 byte parity, all loaders/readers migrated, 4-lens read-only review receipts clean on f789f2ad81242934aadbfe4c08d72ba9a8d651f7, and Go/Node verification passing (pre-existing drift documented).
