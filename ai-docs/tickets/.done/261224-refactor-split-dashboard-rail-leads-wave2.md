---
title: Wave 2 대시보드 레일·리드권한 프래그먼트 JS 3종 기계적 분할 (rail·rail-interactions·lead-permissions)
blocked-by:
  - 261224-refactor-split-dashboard-composer-ucmd-exec-hud-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-composer-ucmd-exec-hud-wave2: prerequisite
  261224-feat-per-session-workflow-mode-selector: "excludes dashboard-new-session.js until 261224-feat-per-session-workflow-mode-selector lands (per 261127:68,79)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4e75b75b891eb406
sage-review-completeness-reviewed: 4e75b75b891eb406
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Rail, Interactions & Lead Permissions (`rail`, `rail-interactions`, `lead-permissions`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three cohesive oversized no-separator Rail & Lead-Permission fragments inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:158-174`, joined with `""`) exceed `35 KiB` (`35,840 B`) and are all verified LF-only (`0 CR`) on HEAD `cd4cd4c11206` (`dashboard-new-session.js` remains explicitly deferred behind live `ready/` feature ticket `261224-feat-per-session-workflow-mode-selector`, per `261127:68,79`):

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js` (`46,428 B`, `852` lines, LF-only, SHA-256 `5d4533be77a0...`, `pages.go:158`; `allowlist.tsv:87-89` `raf` for `railBarQueue`, `railMarks`, `railScrollTo` at `L171-272`). Verified after-parent seam: `L440/L441` (before `// railRelease lands...` + `function railRelease() {`) -> `dashboard-rail.js` (`L1..440`, `22,978 B`) + `dashboard-rail-render.js` (`L441..852`, `23,450 B`; `min_margin = 7,270 B`), keeping all 3 `allowlist.tsv` sites (`L171-272`) and `railEl`/`railStore` (`L18,L65`, read by `selection_composer_test.go:301`) inside `dashboard-rail.js` with zero `allowlist.tsv` edits.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions.js` (`56,435 B`, `1,220` lines, LF-only, SHA-256 `1f422a08b224...`, `pages.go:159`; `allowlist.tsv:85` `raf` `rdOverAt` at `L907`). Verified **before-parent** seam: `L636/L637` (before `function rdLineBox(rp, box, lr) {`) -> `dashboard-rail-interactions-drag.js` (`L1..636`, `28,869 B`) + `dashboard-rail-interactions.js` (`L637..1220`, `27,566 B`; `min_margin = 1,851 B` vs draft `L662/L663` `728 B`), keeping `rdOverAt` (`L907`) inside `dashboard-rail-interactions.js` with zero `allowlist.tsv` edits. Note: `internal/wsdashboard/rail_drag_trackpad_test.go:12` uses `dashboardTestAsset("assets/dashboard-rail-interactions.js")` (single-file read) and must concatenate both fragments.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-permissions.js` (`41,696 B`, `785` lines, LF-only, SHA-256 `241499d151c1...`, `pages.go:174`; 0 `allowlist.tsv` rows). Verified after-parent seam: `L392/L393` (before `function permPreflight(harness, level, done) {`) -> `dashboard-lead-permissions.js` (`L1..392`, `21,169 B`) + `dashboard-lead-permissions-ui.js` (`L393..785`, `20,527 B`; `min_margin = 9,551 B`), keeping `var LEAD_MODES` (`L22`, sliced by `testdata/permission-controls-fixture.cjs:24` and `testdata/lead-popover.test.cjs:111`) in Part 1.

Loader exclusivity verified on HEAD `cd4cd4c11206`: all 3 files appear exclusively in `dashboardScriptFiles` (`pages.go:158-159,174`), with 0 hits in `script_bundles.go`, `frame_assets.go`, or `companion_rig_studio.go`, and all `dashboard-*.js` files are automatically embedded by `pages.go:29` (`//go:embed assets/dashboard-*.js`). Zero `ready/` file overlap confirmed: `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` touches Go backend only, and `dashboard-new-session.js` stays excluded behind `261224-feat-per-session-workflow-mode-selector`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles`; assembled `dashboard.js` bytes and all rail, drag/reorder interaction, and lead permission behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 3 files verbatim into 2 adjacent LF-only fragments (`6` output `.js` files total, each strictly `<= 30,720 B`), registered in `dashboardScriptFiles` (`pages.go`), `asset_source_test.go:46`, and `testdata/asset-source.cjs:39` `fragments`.
- **`(7151)` Concrete seams, before/after ordering, and zero-allowlist-churn placement (technical, auto-confirmed):** Use `dashboard-rail.js` + `dashboard-rail-render.js` (`L440/L441`, `min_margin = 7,270 B`, after-parent keeping `allowlist.tsv:87-89` in `dashboard-rail.js`), `dashboard-rail-interactions-drag.js` + `dashboard-rail-interactions.js` (`L636/L637`, `min_margin = 1,851 B` over draft `L662/L663` `728 B`, before-parent keeping `allowlist.tsv:85` `rdOverAt` in `dashboard-rail-interactions.js`), and `dashboard-lead-permissions.js` + `dashboard-lead-permissions-ui.js` (`L392/L393`, `min_margin = 9,551 B`, after-parent keeping `var LEAD_MODES` at `L22` in Part 1); migrate `rail_drag_trackpad_test.go:12`, `railscript_test.go:892-899` (`TestRailRowMenuSquadPromotionScript`, which extracts `layoutPost`/`layoutSave`/`railMove` at `:1096-1098`), `selection_composer_test.go:301` (verify `railEl`/`railStore` in Part 1), and all direct Node/CJS raw readers to `readAssetSource` or paired fragment reads.
- **Serialized behind Ticket 1:** Blocked by `261224-refactor-split-dashboard-composer-ucmd-exec-hud-wave2`.
- **Rejected:** Editing `.gitattributes` or `allowlist.tsv`; racing `261224-feat-per-session-workflow-mode-selector` on `dashboard-new-session.js`; using any harness token (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`) in new fragment filenames.

## Constraints

- Every output `.js` file MUST be strictly `<= 30,720 B`, LF-only (`0 CR` bytes), and preserve exact byte-for-byte `""`-concatenation parity for assembled `dashboard.js`.
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (`L85,87-89` all remain on their original filenames; verified by `go test ./internal/frontendcontract/...`).
- Zero edits to `.gitattributes` and zero harness tokens in all new filenames (verified by `go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`).
- Do NOT touch `dashboard-new-session.js` (excluded behind `ready/` `261224-feat-per-session-workflow-mode-selector`).
- Keep `pages.go` `dashboardScriptFiles` as an explicit multi-line string literal list with trailing commas and no interior comments.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js` (split `L1..440`) & new `dashboard-rail-render.js` (`L441..852`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions.js` (split `L637..1220`) & new `dashboard-rail-interactions-drag.js` (`L1..636`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-permissions.js` (split `L1..392`) & new `dashboard-lead-permissions-ui.js` (`L393..785`)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:158-159,174`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly:46`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments:39` — add all 3 parent->2-fragment mappings)
- `agents-plugin-tool/internal/wsdashboard/rail_drag_trackpad_test.go` (`L12` — concatenate `dashboard-rail-interactions-drag.js` + `dashboard-rail-interactions.js`)
- `agents-plugin-tool/internal/wsdashboard/railscript_test.go` (`L892-899` — concatenate `dashboard-rail.js` + `dashboard-rail-render.js` for `dashRail` and `dashboard-rail-interactions-drag.js` + `dashboard-rail-interactions.js` for `dashInter` so `TestRailRowMenuSquadPromotionScript` `L1096-1098` extracts `layoutPost`, `layoutSave`, and `railMove`)
- Direct Node/CJS raw readers migrated to `readAssetSource('wsdashboard', ...)`:
  - `agents-plugin-tool/internal/wsdashboard/frontend-rail-scrollbar.test.js` (`L11` — `dashboard-rail.js`)
  - `agents-plugin-tool/internal/wsdashboard/new-session.test.js` (`L902` — `dashboard-rail.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js` (`L9,312,1739,2945` — `dashboard-rail-interactions.js`, `dashboard-lead-permissions.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-settings-gear-scope.test.js` (`L11,65` — `dashboard-rail.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-choices-refresh.test.js` (`L494,725,772` — `dashboard-lead-permissions.js`)
  - `agents-plugin-tool/internal/wsdashboard/new-session-fixture.cjs` (`L406` — `dashboard-lead-permissions.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-rail-layout.test.js` (`L6,61,266` — route `dashboard-rail.js` through `readAssetSource`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/tkdrawer-overlay.test.cjs` (`L12` — `dashboard-rail.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/rail-header-menu.test.cjs` (`L37` — `dashboard-rail-interactions.js`)
- Verified `readAssetSource`-only / Part-1-safe consumers (auto-covered once `testdata/asset-source.cjs:39` is updated; run in verification): `selection_composer_test.go:301`, `frontend/src/lib/rail-label-feedback.test.ts:228-229,354,609-612,748,797`, `frontend/src/lib/rail-session-migrate-handlers.test.ts:21`, `testdata/subagent-close.test.cjs:5,10`, `testdata/conv-reveal.test.cjs:94`, `testdata/hold-confirm.test.cjs:768`, `testdata/harness-switch-env.cjs:11`, `testdata/model-catalog-refresh.browser.cjs:33`, `testdata/composer-meter-fixture.cjs:61`, `testdata/permission-controls-fixture.cjs:21,24`, `testdata/lead-popover.test.cjs:111,1107`, `frontend-perf-switch-scroll.test.js:28,1052`.

## Prior Decisions

- `f7e2ed00` (2026-12-24, commit): "Wave 2 mechanical split (T0 transparent) under Owner (6927)=a, (6928)=a... Kept explicit multi-line []string list with trailing commas and no interior comments so asset-source.cjs regex parsing remains compatible." — bearing: supports
- `261224-feat-per-session-workflow-mode-selector` (2026-12-24, ready/): "Modifies dashboard-new-session.js; must stay excluded from Wave 2 rail/leads mechanical split to avoid merge conflict." — bearing: constrains
- `261224-refactor-split-dashboard-composer-ucmd-exec-hud-wave2` (2026-12-24, Decisions): "Serialized Wave 2 dashboardScriptFiles split chain; before-parent ordering keeps allowlist.tsv untouched where sites reside in Part 2." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 split JS files -> 6 fragments plus pages.go, asset_source_test.go, asset-source.cjs, rail_drag_trackpad_test.go, railscript_test.go, and 9 direct JS/CJS test readers. |
| scope.surface | cross-module | Touches internal/wsdashboard assets/tests and verified by frontend/src/lib TS tests via testdata/asset-source.cjs. |
| scope.new_public_symbol | no | Pure intra-IIFE verbatim classic-JS fragment splits; no exported Go, TS, or global JS symbols added. |
| scope.new_type_contract | no | No Go struct/interface, wire schema, or config manifest changes. |
| scope.test_surface | existing | Updates existing Go/Node/CJS test readers and runs existing TS tests; no new test files required. |
| complexity.reuse_points | confirmed | Reuses testdata/asset-source.cjs:39 fragments map and pages.go:29 //go:embed wildcard. |
| complexity.side_effect_risk | low | Pure mechanical verbatim cut with zero-separator concatenation; assembled dashboard.js SHA-256 is byte-for-byte identical. |
| risk.correctness | low | Exact byte-for-byte concatenation parity verified against pre-split SHA-256; zero runtime logic edits. |
| risk.fit | low | Follows established Wave 2 dashboardScriptFiles and asset-source.cjs fragments pattern and excludes dashboard-new-session.js behind ready/ feature ticket. |
| risk.test | moderate | 11 direct Go/Node/CJS readers (including railscript_test.go:892-899 and rail_drag_trackpad_test.go:12) plus 2 frontend TS test suites and 10 readAssetSource-backed suites/fixtures exercise rail, drag, and lead-permission helpers. |
| risk.security_or_contract | moderate | Must preserve assembled dashboard.js SHA-256 parity, zero allowlist.tsv churn (L85,87-89), zero harness tokens, and exclusion of dashboard-new-session.js. |

## Phases

### Phase 1: Mechanical verbatim split of 3 Rail & Lead-Permissions fragments and test-reader updates

1. **Record pre-split baseline SHA-256** of assembled `dashboard.js` and each of the 3 target `.js` files.
2. **Split all 3 JS files verbatim** into `6` adjacent LF-only fragments (`<= 30,720 B` each, `0 CR`, byte-for-byte `part1 + part2 == original`):
   - `dashboard-rail.js` (`L1..440`, `22,978 B`) + `dashboard-rail-render.js` (`L441..852`, `23,450 B`)
   - `dashboard-rail-interactions-drag.js` (`L1..636`, `28,869 B`) + `dashboard-rail-interactions.js` (`L637..1220`, `27,566 B`) (before-parent)
   - `dashboard-lead-permissions.js` (`L1..392`, `21,169 B`) + `dashboard-lead-permissions-ui.js` (`L393..785`, `20,527 B`)
3. **Update loader & source registries:**
   - `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:158-159,174`): insert all 3 new sibling filenames in exact before/after adjacency (multi-line literal, trailing commas, no interior comments).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`L46`): mirror exact `dashboardScriptFiles` order.
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L39` `fragments`): register all 3 parent->2-fragment mappings in exact loader order.
4. **Migrate all direct Go/Node/CJS readers:**
   - `agents-plugin-tool/internal/wsdashboard/rail_drag_trackpad_test.go:12`: concatenate `dashboardTestAsset("assets/dashboard-rail-interactions-drag.js")` + `dashboardTestAsset("assets/dashboard-rail-interactions.js")`.
   - `agents-plugin-tool/internal/wsdashboard/railscript_test.go:892-899`: concatenate `dashboardFS.ReadFile("assets/dashboard-rail.js")` + `dashboardFS.ReadFile("assets/dashboard-rail-render.js")` into `dashRail`, and `dashboardFS.ReadFile("assets/dashboard-rail-interactions-drag.js")` + `dashboardFS.ReadFile("assets/dashboard-rail-interactions.js")` into `dashInter` (keeping `layoutPost`, `layoutSave`, and `railMove` extraction at `L1096-1098` intact).
   - Switch direct `fs.readFileSync` reads to `readAssetSource('wsdashboard', ...)` in `frontend-rail-scrollbar.test.js:11`, `new-session.test.js:902`, `frontend-settings.test.js:9,312,1739,2945`, `frontend-settings-gear-scope.test.js:11,65`, `frontend-choices-refresh.test.js:494,725,772`, `new-session-fixture.cjs:406`, `frontend-rail-layout.test.js:6,61,266`, `testdata/tkdrawer-overlay.test.cjs:12`, and `testdata/rail-header-menu.test.cjs:37`.
5. **Verify exact byte-for-byte parity, size/LF caps, zero `allowlist.tsv` diff, and all Go/Node/TS/browser tests.**

## Verification

- Exact byte parity & LF/size verification script: confirm all 6 output files are `<= 30,720 B`, `0 CR` bytes, each pair's `""` concatenation AND assembled `dashboard.js` match their pre-split SHA-256 baselines, and `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes agents-plugin-tool/internal/wsdashboard/assets/dashboard-new-session.js` is empty.
- `cd agents-plugin-tool && go test ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestRailDrag|TestRailRowMenuSquadPromotionScript|TestSelectionComposer|TestJankSourceMap|TestDashboardAssets'`
- `cd agents-plugin-tool && go test ./internal/frontendcontract/...`
- `cd agents-plugin-tool && go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`
- `cd agents-plugin-tool && node --test internal/wsdashboard/frontend-rail-scrollbar.test.js internal/wsdashboard/new-session.test.js internal/wsdashboard/frontend-settings.test.js internal/wsdashboard/frontend-settings-gear-scope.test.js internal/wsdashboard/frontend-choices-refresh.test.js internal/wsdashboard/frontend-rail-layout.test.js internal/wsdashboard/frontend-perf-switch-scroll.test.js internal/wsdashboard/testdata/tkdrawer-overlay.test.cjs internal/wsdashboard/testdata/rail-header-menu.test.cjs internal/wsdashboard/testdata/subagent-close.test.cjs internal/wsdashboard/testdata/conv-reveal.test.cjs internal/wsdashboard/testdata/hold-confirm.test.cjs internal/wsdashboard/testdata/lead-popover.test.cjs internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs`
- `cd agents-plugin-tool && node --check internal/wsdashboard/testdata/model-catalog-refresh.browser.cjs` (and opt-in Playwright lane when available: `go test -tags browser ./internal/wsdashboard -run TestModelCatalogRefresh`)
- `cd agents-plugin-tool/frontend && node --test "src/lib/rail-label-feedback.test.ts" "src/lib/rail-session-migrate-handlers.test.ts"`

### Result (0d3fbfedaa) - 2026-12-24

Landed the verbatim 3→6 fragment split (`dashboard-rail.js` L1..440 + `dashboard-rail-render.js`; `dashboard-rail-interactions-drag.js` L1..636 + `dashboard-rail-interactions.js`; `dashboard-lead-permissions.js` L1..392 + `dashboard-lead-permissions-ui.js`), registered in `pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`, and migrated Go/Node readers (also `frontend-choices-refresh.test.js`, `frontend-rail-layout.test.js`).

- Sizes (B): rail 22,978; rail-render 23,450; interactions-drag 28,869; interactions 27,566; lead-permissions 21,169; lead-permissions-ui 20,527; 0 CR.
- Assembled `dashboard.js` SHA-256 `f24c59f3b0eb3c9070729075dc47cf49cfd89ffda8fd8b20c9117cf702e86111` (4,340,794 B) identical pre/post. `allowlist.tsv`, `.gitattributes`, `dashboard-new-session.js` untouched.
- Go: targeted wsdashboard tests, frontendcontract, wsagent `TestCommonCodeHasNoHarnessNameBranch`, full `go test ./internal/wsdashboard` (-timeout 25m, 934.7s) pass. Node 191/192; TS 29/29.
- Pre-existing failure (also on HEAD): `frontend-perf-switch-scroll.test.js:1053` regex expects `var rdrag = null, railSaving...` but `dashboard-rail.js:72` has `railRootKey = null`.
- Review: lite, clean, covering b9599cb9be..0d3fbfedaa.
