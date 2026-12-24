---
title: Wave 2 대시보드 Cards·잔여 Tracker 4종 기계적 분할 (cards-toolbar/gallery, tracker-render/view-helpers)
blocked-by:
  - 261224-refactor-split-dashboard-files-preview-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-files-preview-wave2: prerequisite (pages.go)
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: explicit exclusion of cards-gallery-global.js and cards-unit.js
  261224-refactor-split-dashboard-assets-wave2-slot2: sibling precedent (pages_script_map.go untouched, cards-gallery-global.js exclusion, tracker-mockup sync)
  261224-refactor-split-dashboard-assets-wave2-slot3: sibling precedent (tracker-mockup sync)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: c8d9a0af5041e41f
sage-review-design-reviewed: c8d9a0af5041e41f
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Cards & Remaining Tracker Fragments (`cards-toolbar.js`, `cards-gallery.js`, `tracker-render.js`, `tracker-view-helpers.js`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four remaining no-separator fragments in `cardsScriptFiles` (`pages.go:474-485`, joined with `""` at `pages.go:1073`) and `trackerScriptFiles` (`pages.go:417-446`, joined with `""` at `pages.go:1007`) under `agents-plugin-tool/internal/wsdashboard/assets/` exceed `35 KiB` (`35,840 B`) at baseline `6cb7264b`, are LF-only (`i/lf w/lf attr/text=auto eol=lf`, 0 CR bytes), and are serialized behind `261224-refactor-split-dashboard-files-preview-wave2`:

1. `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js` (`42,343 B`, `821` lines, LF-only, `pages.go:476` `cardsScriptFiles` no-sep fragment) — cut at `L410/L411` (`L410` `}`, `L411` `// A swap prepares ...` -> `fitToolbarPhased` at `L416`): `20,741 B` (`L1..410`) + `21,602 B` (`L411..821`) = `42,343 B`.
   - `allowlist.tsv` rows: `:36` `raf` `buildToolbar` (`L48`), `:185` `scroll-listener` `buildStateFilter` (`L243`), `:186` `scroll-listener` `floatToolbar` (`L155`), `:237` `scroll-listener-read` `readStatePop` (`L348`) — **all 4 stay in Part 1 (`<= L410`)**, so `allowlist.tsv` stays untouched!
   - Readers: `asset_source_test.go:51`, `jank_sourcemap_test.go:185`; `readAssetSource` callers extracting Part 2 symbols (`testdata/board-scroll-update-harness.cjs:6,9-10,170,178` -> `settle` `L628`; `testdata/board-scroll-ownership.test.cjs:7,14-15,197` -> `restoreFreeNode` `L782`) work automatically once `"cards-toolbar.js"` is added to `testdata/asset-source.cjs:38`; raw `fs.readFileSync` readers MUST migrate to `readAssetSource`: `testdata/session-swap-layout.test.cjs:10-15,263,292,551,665` (`fitToolbarPhased` `L416` -> **Part 2**), `testdata/board-scroll-update-boundary-fixture.cjs:28-53,172-174` (`captureFreeOffset` `L774`, `suspendFreeNode` `L765`, `restoreFreeNode` `L782` -> **Part 2**), `testdata/board-scroll-stability.browser.cjs:18-24,99-101` (same 3 **Part 2** symbols), plus `testdata/board-virtualize-r3.test.cjs:470-471` and `testdata/board-virtualize-harness.cjs:311-312` (raw-concatenate `cards-toolbar.js` where `L409` invokes `fitToolbarPhased`).
2. `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery.js` (`38,682 B`, `799` lines, LF-only, `pages.go:477` `cardsScriptFiles` no-sep fragment, 0 `allowlist.tsv` rows) — cut at `L446/L447` (`L446` `}`, `L447` `// away stands ...` -> `away`, `slide` at `L466`): `21,591 B` (`L1..446`) + `17,091 B` (`L447..799`) = `38,682 B`.
   - Readers: `asset_source_test.go:51`, `jank_sourcemap_test.go:185`, `cards_test.go:91-98` (`dashboardTestAsset("assets/cards-gallery.js")` single-file fallback performing whole-file negative `gal-dot-close` check — concatenate both parts so negative check stays whole-file), `testdata/panel-freeze-harness.cjs:3-4` + `testdata/panel-freeze.test.cjs:480-481` (already calls `readAssetSource('wsdashboard', 'cards-gallery.js')` and extracts `slide` at `L466` -> **Part 2**; works automatically once `"cards-gallery.js"` is added to `testdata/asset-source.cjs:38`).
3. `agents-plugin-tool/internal/wsdashboard/assets/tracker-render.js` (`39,053 B`, `686` lines, LF-only, `pages.go:441` `trackerScriptFiles` no-sep fragment, 0 `allowlist.tsv` rows) — cut at `L431/L432` (`L431` `}`, `L432` `// Collapsing the open ...` -> `L433` `function collapse()`): `25,448 B` (`L1..431`) + `13,605 B` (`L432..686`) = `39,053 B`.
   - Readers: `asset_source_test.go:50`, `testdata/asset-source.cjs:38` (existing `"tracker-render.js": ["tracker-render.js", "tracker-search.js"]` — inserting `"tracker-render-collapse.js"` automatically serves `drawer_height_test.go:22,37`, `testdata/drawer-height.test.cjs:13`, `frontend-perf-switch-scroll.test.js:25`, and `testdata/tkdrawer-overlay.test.cjs:10,582-583` which extracts `collapse` `L433` in **Part 2**), and `ai-docs/ref/tracker-mockup/index.html:88`. (`jank_sourcemap_test.go:183` tracks only `"tracker.js"` and `"tracker-mount.js"`, not `tracker-render.js`.)
4. `agents-plugin-tool/internal/wsdashboard/assets/tracker-view-helpers.js` (`36,422 B`, `460` lines, LF-only, `pages.go:421` `trackerScriptFiles` no-sep fragment, 0 `allowlist.tsv` rows) — cut at `L213/L214` (`L213` `}`, `L214` `// An opened item's ...` -> `openChip`): `17,202 B` (`L1..213`, keeps `labelOf` `L178` and `labelRemoving` `L196`) + `19,220 B` (`L214..460`) = `36,422 B`.
   - Readers: `asset_source_test.go:50`, `testdata/confirmation.test.cjs:6-10,161-164` (already calls `readAssetSource`), and `ai-docs/ref/tracker-mockup/index.html:88`.

`pages.go:29` `//go:embed` already covers `assets/cards.js assets/cards-*.js` and `assets/tracker.js assets/tracker-*.js`, so all four new fragments embed automatically with zero `//go:embed` glob edits. Sibling files `cards-gallery-global.js` and `cards-unit.js` are explicitly excluded from this ticket due to active overlap with Office ticket `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (`ready/`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim internal no-separator JS fragment splits; assembled `cards.js` and `tracker.js` bytes, DOM behavior, and runtime APIs remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 files verbatim into 2 adjacent `<= 30,720 B` LF-only fragments (`8` output `.js` files total), concatenated with `""` in `cardsScriptFiles` and `trackerScriptFiles`:
  - `cards-toolbar.js` (`L1..410`, `20,741 B`, keeps all 4 `allowlist.tsv` rows `:36,185,186,237`) + `cards-toolbar-swap.js` (`L411..821`, `21,602 B`)
  - `cards-gallery.js` (`L1..446`, `21,591 B`) + `cards-gallery-away.js` (`L447..799`, `17,091 B`)
  - `tracker-render.js` (`L1..431`, `25,448 B`) + `tracker-render-collapse.js` (`L432..686`, `13,605 B`)
  - `tracker-view-helpers.js` (`L1..213`, `17,202 B`, retains `labelOf`/`labelRemoving`) + `tracker-view-helpers-chips.js` (`L214..460`, `19,220 B`)
- **Tracker mockup loader synchronization:** Insert `"tracker-view-helpers-chips.js"` after `"tracker-view-helpers.js"` and `"tracker-render-collapse.js"` after `"tracker-render.js"` in `ai-docs/ref/tracker-mockup/index.html:88` `var files = [...]` (matching Slot 2 and Slot 3 precedent).
- **Preserve `testdata/asset-source.cjs` declaration precedence and migrate raw Part-2 / whole-file negative readers:**
  - In `testdata/asset-source.cjs:38` `fragments`, update `"tracker-render.js": ["tracker-render.js", "tracker-render-collapse.js", "tracker-search.js"]` and add `"cards-toolbar.js": ["cards-toolbar.js", "cards-toolbar-swap.js"]`, `"cards-gallery.js": ["cards-gallery.js", "cards-gallery-away.js"]`, and `"tracker-view-helpers.js": ["tracker-view-helpers.js", "tracker-view-helpers-chips.js"]` (never add logical `"cards.js"` or `"tracker.js"`, which are declared at `:26,30`).
  - Migrate the raw `fs.readFileSync` readers (`testdata/session-swap-layout.test.cjs`, `testdata/board-scroll-update-boundary-fixture.cjs`, `testdata/board-scroll-stability.browser.cjs`) to `readAssetSource` for `cards-toolbar.js` (preserving overlay fallback in `board-scroll-update-boundary-fixture.cjs` via a `TOOLBAR_PARTS` block matching existing `VIRTUAL_PARTS`), expand ONLY `'cards-toolbar.js'` to `['cards-toolbar.js', 'cards-toolbar-swap.js']` in `testdata/board-virtualize-r3.test.cjs` and `testdata/board-virtualize-harness.cjs` (keeping `'cards.js'` as a raw single-fragment read so it does not expand the closed `cardsScriptFiles` bundle), and concatenate both `cards-gallery` fragments in `cards_test.go:91-98` so the negative `gal-dot-close` check remains whole-file.
- **Serialized behind Files & Preview split:** `blocked-by: [261224-refactor-split-dashboard-files-preview-wave2]`.
- **Rejected:** Touching `cards-gallery-global.js` or `cards-unit.js` (excluded for Office `261224-feat-ext-chat-ui-polish-and-mail-docked-header`); introducing harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) in new fragment filenames; adding `"tracker-render-collapse.js"` or `"tracker-view-helpers-chips.js"` to `jank_sourcemap_test.go:183` (which tracks only `"tracker.js"` and `"tracker-mount.js"`); editing `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Strict verbatim byte-parity: `cat <part1> <part2>` must equal pre-split bytes (`cmp` exit 0) for all 4 pairs.
- Every output `.js` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Keep all 4 `allowlist.tsv` rows (`:36,185,186,237`) inside `cards-toolbar.js` Part 1 (`<= L410`) so `allowlist.tsv` stays untouched (`267` lines).
- Preserve the whole-file negative `gal-dot-close` assertion in `cards_test.go:91-98` across both `cards-gallery.js` and `cards-gallery-away.js`.
- New fragment filenames (`cards-toolbar-swap.js`, `cards-gallery-away.js`, `tracker-render-collapse.js`, `tracker-view-helpers-chips.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Do not modify `cards-gallery-global.js`, `cards-unit.js`, `ext-chat-drawer*.css`, `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.
- Rebase onto `develop` after `261224-refactor-split-dashboard-files-preview-wave2` lands; locate Go/JS/HTML insertion points by filename/symbol rather than fixed baseline line numbers.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar-swap.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-away.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-render.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/tracker-render-collapse.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-view-helpers.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/tracker-view-helpers-chips.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (update `cardsScriptFiles` `:474-485` and `trackerScriptFiles` `:417-446`; `//go:embed` at `:29` already covers `assets/cards-*.js` and `assets/tracker-*.js`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (update expected `"tracker.js"` `:50` and `"cards.js"` `:51` lists)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (update `TestFrameScriptSourceMapSubFiles` `:185` with `cards-toolbar-swap.js` and `cards-gallery-away.js`)
- `agents-plugin-tool/internal/wsdashboard/cards_test.go` (concatenate `cards-gallery.js` + `cards-gallery-away.js` at `:91-98` for whole-file negative `gal-dot-close` check)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (update `"tracker-render.js"` and add `"cards-toolbar.js"`, `"cards-gallery.js"`, `"tracker-view-helpers.js"` in `fragments` at `:38`)
- `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs` (route `cards-toolbar.js` through `readAssetSource` at `:10-15`)
- `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (add `TOOLBAR_PARTS` / `readAssetSource` branch for `cards-toolbar.js` mirroring `VIRTUAL_PARTS` at `:41-50`)
- `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.browser.cjs` (route `cards-toolbar.js` through `readAssetSource` at `:18-24`)
- `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize-r3.test.cjs` (`:470-471`) & `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize-harness.cjs` (`:311-312`) (expand `'cards-toolbar.js'` to `'cards-toolbar.js', 'cards-toolbar-swap.js'` while keeping `'cards.js'` raw)
- `ai-docs/ref/tracker-mockup/index.html` (insert `"tracker-view-helpers-chips.js"` and `"tracker-render-collapse.js"` in `var files = [...]` at `:88`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Result): "Post-Wave-1 byte audit confirmed 0 missed >= 60 KiB Bucket A code files; Wave 2 targets 35-60 KiB files <= 30,720 B under (6927)=a, (6928)=a." — bearing: constrains
- `261224-refactor-split-dashboard-assets-wave2-slot2` (2026-12-24, Decisions): "Exclusion of cards-gallery-global.js deferred out of Wave 2 dashboard splits; (7090) keep pages_script_map.go unchanged and update Go test readers directly." — bearing: constrains
- `c29135fd5cbd` (2026-11-29, commit): "Split cards.js into single-IIFE fragments joined with \"\" in cardsScriptFiles." — bearing: supports
- `7cab759e8caf` (2026-12-18, commit): "Narrow target-id guard in cards-toolbar.js verified by session-swap-layout.test.cjs." — bearing: constrains
- `0f61073d8698` (2026-12-07, commit): "Preserve existing module teardown order across board cards and gallery mounts." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 JS assets split into 8 fragments plus `pages.go`, 3 Go tests, `testdata/asset-source.cjs`, 5 JS/browser test readers, and `ai-docs/ref/tracker-mockup/index.html` |
| scope.surface | cross-module | Touches `internal/wsdashboard` assets/tests and `ai-docs/ref/tracker-mockup/index.html` |
| scope.new_public_symbol | no | Served `cards.js` and `tracker.js` bytes, globals, and runtime APIs are byte-for-byte identical |
| scope.new_type_contract | no | Zero HTTP, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing `asset_source_test.go`, `jank_sourcemap_test.go`, `cards_test.go`, `testdata/asset-source.cjs`, and 5 JS/browser test readers |
| complexity.reuse_points | confirmed | Extends existing `cardsScriptFiles`/`trackerScriptFiles` (`pages.go:417-485`), `//go:embed` (`pages.go:29`), `testdata/asset-source.cjs:38`, and `VIRTUAL_PARTS` overlay pattern in `board-scroll-update-boundary-fixture.cjs:41-50` |
| complexity.side_effect_risk | moderate | Modifies shared `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, `tracker-mockup/index.html`, and 5 JS/browser test harnesses |
| risk.correctness | moderate | Preserves exact `""` joins, keeps all 4 `allowlist.tsv` rows (`:36,185,186,237`) in `cards-toolbar.js` Part 1, syncs `tracker-mockup/index.html:88`, and excludes `cards-gallery-global.js`/`cards-unit.js` |
| risk.fit | low | Mechanical Wave 2 split serialized behind Files & Preview; `pages.go:29` `//go:embed` globs already cover all 4 new filenames |
| risk.test | moderate | Part 2 moves (`fitToolbarPhased`, `settle`, `captureFreeOffset`/`suspendFreeNode`/`restoreFreeNode`, `slide`, `collapse`) break raw readers and harnesses unless `asset-source.cjs` and all 5 raw readers update atomically |
| risk.security_or_contract | moderate | Preserves byte-identical served `cards.js`/`tracker.js`, untouched `allowlist.tsv`, `cards_test.go` negative `gal-dot-close` check, `TestCommonCodeHasNoHarnessNameBranch`, and Office ticket exclusion |

## Phases

### Phase 1: Mechanically split cards-toolbar, cards-gallery, tracker-render, and tracker-view-helpers into <= 30 KiB fragments

Before editing any file (after rebasing onto Files & Preview), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for verbatim byte-parity and untouched-path checks in `## Verification`.

1. **Split the 4 JS fragments verbatim (LF-only, `<= 30,720 B` each):**
   - `cards-toolbar.js` (`42,343 B`, `821` L): retain `L1..410` (`20,741 B`, keeps `buildToolbar` `L48`, `floatToolbar` `L155`, `buildStateFilter` `L243`, `readStatePop` `L348` for `allowlist.tsv:36,185,186,237`) in `cards-toolbar.js`; move `L411..821` (`21,602 B`, starting at `// A swap prepares ...`) into `cards-toolbar-swap.js`.
   - `cards-gallery.js` (`38,682 B`, `799` L): retain `L1..446` (`21,591 B`) in `cards-gallery.js`; move `L447..799` (`17,091 B`, starting at `// away stands ...`) into `cards-gallery-away.js`.
   - `tracker-render.js` (`39,053 B`, `686` L): retain `L1..431` (`25,448 B`) in `tracker-render.js`; move `L432..686` (`13,605 B`, starting at `// Collapsing the open ...`) into `tracker-render-collapse.js`.
   - `tracker-view-helpers.js` (`36,422 B`, `460` L): retain `L1..213` (`17,202 B`, keeps `labelOf` `L178` and `labelRemoving` `L196`) in `tracker-view-helpers.js`; move `L214..460` (`19,220 B`, starting at `// An opened item's ...`) into `tracker-view-helpers-chips.js`.
2. **Update Go registries, mockup loader, and Go tests (locate by symbol/filename after rebase):**
   - `pages.go`: insert `"cards-toolbar-swap.js"` after `"cards-toolbar.js"` and `"cards-gallery-away.js"` after `"cards-gallery.js"` in `cardsScriptFiles` (`:474-485`); insert `"tracker-view-helpers-chips.js"` after `"tracker-view-helpers.js"` and `"tracker-render-collapse.js"` after `"tracker-render.js"` in `trackerScriptFiles` (`:417-446`). (`//go:embed` at `:29` already covers `assets/cards-*.js` and `assets/tracker-*.js`.)
   - `asset_source_test.go`: mirror the exact 4 insertions in `"tracker.js"` (`:50`) and `"cards.js"` (`:51`).
   - `jank_sourcemap_test.go`: insert `"cards-toolbar-swap.js"` after `"cards-toolbar.js"` and `"cards-gallery-away.js"` after `"cards-gallery.js"` in `TestFrameScriptSourceMapSubFiles` (`:185`). (Leave `:183` unchanged; it lists only `"tracker.js"` and `"tracker-mount.js"`.)
   - `cards_test.go:91-98`: concatenate `dashboardTestAsset("assets/cards-gallery.js")` and `dashboardTestAsset("assets/cards-gallery-away.js")` so the negative `gal-dot-close` check covers both parts.
   - `ai-docs/ref/tracker-mockup/index.html:88`: insert `"tracker-view-helpers-chips.js"` after `"tracker-view-helpers.js"` and `"tracker-render-collapse.js"` after `"tracker-render.js"` in `var files = [...]`.
3. **Update `testdata/asset-source.cjs` and migrate raw readers:**
   - `testdata/asset-source.cjs:38`: update `"tracker-render.js": ["tracker-render.js", "tracker-render-collapse.js", "tracker-search.js"]` and add `"cards-toolbar.js": ["cards-toolbar.js", "cards-toolbar-swap.js"]`, `"cards-gallery.js": ["cards-gallery.js", "cards-gallery-away.js"]`, and `"tracker-view-helpers.js": ["tracker-view-helpers.js", "tracker-view-helpers-chips.js"]` in `fragments` (automatically serving `drawer_height_test.go`, `testdata/drawer-height.test.cjs`, `frontend-perf-switch-scroll.test.js`, `testdata/tkdrawer-overlay.test.cjs`, `testdata/confirmation.test.cjs`, `testdata/panel-freeze-harness.cjs`, `testdata/board-scroll-update-harness.cjs`, and `testdata/board-scroll-ownership.test.cjs`).
   - `testdata/session-swap-layout.test.cjs:10-15`: route `wsdashboard` single-asset lookups in `fn(file, name)` through `readAssetSource('wsdashboard', file)` (already imported at `:9`) so Part 2 `fitToolbarPhased` (`L416`) resolves.
   - `testdata/board-scroll-update-boundary-fixture.cjs:28-53`: add a `TOOLBAR_PARTS = ['cards-toolbar.js', 'cards-toolbar-swap.js']` branch mirroring existing `VIRTUAL_PARTS` (`:41-50`; `readAssetSource` is already imported at `:9`) so `WS_BOARD_NAV_ASSETS` overlay fallback and default `readAssetSource('wsdashboard', name)` both assemble `captureFreeOffset`/`suspendFreeNode`/`restoreFreeNode` (`L765-782`).
   - `testdata/board-scroll-stability.browser.cjs:18-24`: require `{ readAssetSource } = require('./asset-source.cjs')` and route `dir === WSD && name === 'cards-toolbar.js'` through `readAssetSource('wsdashboard', name)` so `captureFreeOffset`/`suspendFreeNode`/`restoreFreeNode` resolve.
   - `testdata/board-virtualize-r3.test.cjs:470-471` (does not import `readAssetSource`) and `testdata/board-virtualize-harness.cjs:311-312` (`readAssetSource` imported at `:5`): expand ONLY `'cards-toolbar.js'` in the raw fragment array to `'cards-toolbar.js', 'cards-toolbar-swap.js'` (or call `readAssetSource('wsdashboard', 'cards-toolbar.js')` exclusively for `'cards-toolbar.js'`). **Never** pass `'cards.js'` to `readAssetSource` in these two harnesses — `'wsdashboard/cards.js'` expands the entire closed `cardsScriptFiles` bundle ending in `})();` and would break `vm.runInNewContext(src + '... })();')`.

### Result (374e0ca082) - 2026-12-24

- Split all 4 no-separator JS fragments verbatim (LF-only, 0 CR bytes, each `<= 30,720 B`, SHA-256 and `cmp` parity verified against `8cd2bc0bc585e74d581de12c81fb3c2fb48685a1`):
  - `cards-toolbar.js` (20,741 B, L1..410, retains all 4 `allowlist.tsv` rows `:36,185,186,237`) + `cards-toolbar-swap.js` (21,602 B, L411..821)
  - `cards-gallery.js` (21,591 B, L1..446) + `cards-gallery-away.js` (17,091 B, L447..799)
  - `tracker-render.js` (25,448 B, L1..431) + `tracker-render-collapse.js` (13,605 B, L432..686)
  - `tracker-view-helpers.js` (17,202 B, L1..213, retains `labelOf`/`labelRemoving`) + `tracker-view-helpers-chips.js` (19,220 B, L214..460)
- Synced `pages.go` (`trackerScriptFiles`, `cardsScriptFiles`), `asset_source_test.go`, `jank_sourcemap_test.go`, `cards_test.go` (whole-file `gal-dot-close` check), `ai-docs/ref/tracker-mockup/index.html`, `testdata/asset-source.cjs` (`tracker-render.js` updated in place; 3 new entries via `Object.assign` matching `preview-region.js`), and all 5 raw JS/browser test readers (`session-swap-layout.test.cjs` scoped strictly to `file === 'cards-toolbar.js'`; `board-scroll-update-boundary-fixture.cjs` `TOOLBAR_PARTS` mirror; `board-scroll-stability.browser.cjs`, which already imported `readAssetSource`; `board-virtualize-harness.cjs` & `board-virtualize-r3.test.cjs` expanding only `'cards-toolbar.js'`).
- Excluded files confirmed untouched via `git diff --exit-code 8cd2bc0bc585e74d581de12c81fb3c2fb48685a1`: `.gitattributes`, `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, `cards-gallery-global.js`, `cards-unit.js`, `ext-chat-drawer*.css`.
- Verification:
  - `cmp` byte-parity & size/CR checks: PASS (all 4 pairs / 8 files)
  - `gofmt -l` (4 Go files), `go vet ./internal/wsdashboard`: PASS
  - `go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestCards|TestGalleryCloseControls|TestDrawerHeight|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard`: PASS (2.692s)
  - `go test -short -timeout 10m ./internal/wsdashboard`: PASS (248.899s); earlier unfiltered non-short `go test ./internal/wsdashboard` hit Go's 10m default timeout (`601.930s`) at `TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds` with `TestPreRouterRouteContractAndSSEPropagation` failing under load — both passed in isolation (`0.97s`, `4.78s`, total `7.910s`)
  - `go test ./internal/frontendcontract`: PASS (6.580s)
  - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: PASS (3.191s)
  - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: PASS (4.781s)
  - `go test -tags browser -c -o /dev/null ./internal/wsdashboard`: PASS
  - Playwright `board-scroll-stability.browser.cjs` (6/6 PASS, 17.15s) & `board-scroll-update-boundary.browser.cjs` (28/28 PASS, 43.53s)
  - Standalone Node unit tests: 201/202 PASS + `drawer-height.test.cjs` PASS (2/2); pre-existing unrelated failure at `frontend-perf-switch-scroll.test.js:1055` (`dashboard-rail.js:72` added `railRootKey = null`, untouched by this diff; logged separately by lead)
- Review (`full`, clamped `:large` -> `:medium` to match `ticket-worker:medium`, range `8cd2bc0bc585e74d581de12c81fb3c2fb48685a1..374e0ca0829738611a44b4f2c2096c3d24003640`, escalation: none):
  - `code-review-correctness:medium` (`lengthanywayfrettedjackpot`): clean — `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/b6c4a547-01-findings.md`
  - `code-review-fit:medium` (`glaciercrimsonswungfabric`): clean — `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/c51c7f95-01-findings.md`
  - `code-review-test:medium` (`statesubtyperantingneatness`): clean — `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/154c6c32-01-findings.md`
  - `code-review-performance:medium` (`stuntenjoymentunprovenoverrule`): clean — `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/2b9ea215-01-findings.md`

## Verification

1. **Byte-size, LF-only EOL, and verbatim parity** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 8 output `.js` files (`cards-toolbar.js`, `cards-toolbar-swap.js`, `cards-gallery.js`, `cards-gallery-away.js`, `tracker-render.js`, `tracker-render-collapse.js`, `tracker-view-helpers.js`, `tracker-view-helpers-chips.js`).
   - Confirm `cmp <(git show "$PRE_SPLIT_SHA:<orig>") <(cat <part1> <part2>)` exits 0 for all 4 pairs.
   - Confirm `gofmt -l agents-plugin-tool/internal/wsdashboard/pages.go agents-plugin-tool/internal/wsdashboard/asset_source_test.go agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go agents-plugin-tool/internal/wsdashboard/cards_test.go` produces empty output, `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`, and `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsdashboard/pages_script_map.go agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js 'agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer*.css'`.
2. **Go suites** (`ws/exec.locked` for full-package runs):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestCards|TestGalleryCloseControls|TestDrawerHeight|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
   - Compile-check `//go:build browser` tests: `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node & opt-in browser tests:**
   - Standalone Node unit tests: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-perf-switch-scroll.test.js testdata/confirmation.test.cjs testdata/panel-freeze.test.cjs testdata/session-swap-layout.test.cjs testdata/tkdrawer-overlay.test.cjs testdata/board-scroll-ownership.test.cjs testdata/board-scroll-update-boundary.test.cjs testdata/board-virtualize.test.cjs testdata/board-virtualize-r3.test.cjs && node testdata/drawer-height.test.cjs)`
   - Opt-in Playwright browser tests (`testdata/board-scroll-stability.browser.cjs`, `testdata/board-scroll-update-boundary.browser.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit omission.
