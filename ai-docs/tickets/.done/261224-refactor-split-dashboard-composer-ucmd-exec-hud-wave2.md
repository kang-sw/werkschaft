---
title: Wave 2 대시보드 컴포저 Ucmd·Exec HUD 프래그먼트 JS 5종 기계적 분할
blocked-by:
  - 261224-refactor-split-dashboard-composer-core-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-composer-core-wave2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4c16aa928ba4af4d
sage-review-completeness-reviewed: 4c16aa928ba4af4d
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Composer Ucmd & Exec HUD Fragments (`composer-ucmd`, `composer-ucmd-card`, `bg-exec-monitor`, `exec-hud`, `exec-hud-peek`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), five cohesive oversized no-separator Composer Ucmd & Exec HUD fragments inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:114-121`, joined with `""`) exceed `35 KiB` (`35,840 B`) and are all verified LF-only (`0 CR`) on HEAD `cd4cd4c11206`:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd.js` (`47,691 B`, `1,201` lines, LF-only, SHA-256 `c7c81e4af70c...`, `pages.go:115`; 0 `allowlist.tsv` rows). Verified after-parent seam: `L613/L614` (before `function ucmdSyncEmpty() {`) -> `dashboard-composer-ucmd.js` (`L1..613`, `23,900 B`) + `dashboard-composer-ucmd-render.js` (`L614..1201`, `23,791 B`; `min_margin = 6,820 B`).
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd-card.js` (`40,105 B`, `958` lines, LF-only, SHA-256 `7f852f925408...`, `pages.go:114`; 0 `allowlist.tsv` rows). Verified after-parent seam: `L574/L575` (before `// ---- row` / `function ucmdCardSpec`) -> `dashboard-composer-ucmd-card.js` (`L1..574`, `23,911 B`) + `dashboard-composer-ucmd-card-drawer.js` (`L575..958`, `16,194 B`; `min_margin = 6,809 B`). Note: custom non-Lucide `icon: "play"|"ask"|"more"` definitions live at `L592-594` (Part 2), so `internal/wsdashboard/cards_test.go:66-70` must strip both fragments when excluding the card icon vocabulary from the Lucide scan.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-bg-exec-monitor.js` (`54,089 B`, `1,339` lines, LF-only, SHA-256 `75c34ea55453...`, `pages.go:121`; `allowlist.tsv:187` `scroll-listener` `bgRenderDock`, `:239` `scroll-listener-read` `bgRenderDock` at `L894`). Verified **before-parent** seam: `L674/L675` (before `function bgRenderAll() {`) -> `dashboard-bg-exec-monitor-state.js` (`L1..674`, `27,007 B`) + `dashboard-bg-exec-monitor.js` (`L675..1339`, `27,082 B`; `min_margin = 3,638 B`), keeping both `allowlist.tsv` sites (`bgRenderDock` at `L894`) inside `dashboard-bg-exec-monitor.js` with zero `allowlist.tsv` edits.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud.js` (`39,039 B`, `714` lines, LF-only, SHA-256 `1feb43a33312...`, `pages.go:119`; 0 `allowlist.tsv` rows). Verified after-parent seam: `L331/L332` (before `xhLayout`'s leading comment block `L332-336` + `function xhLayout() {`) -> `dashboard-exec-hud.js` (`L1..331`, `19,103 B`) + `dashboard-exec-hud-render.js` (`L332..714`, `19,936 B`; `min_margin = 10,784 B`).
5. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud-peek.js` (`45,088 B`, `927` lines, LF-only, SHA-256 `e492bd51a556...`, `pages.go:120`; `allowlist.tsv:199` `scroll-listener` `xhPeekHead` at `L321`, `:247` `scroll-listener-read` `xhOnScroll` at `L455`). Verified after-parent seam: `L463/L464` (before `// --- output` / `function xhLineEl`) -> `dashboard-exec-hud-peek.js` (`L1..463`, `22,495 B`) + `dashboard-exec-hud-peek-output.js` (`L464..927`, `22,593 B`; `min_margin = 8,127 B`), keeping both `allowlist.tsv` sites inside `dashboard-exec-hud-peek.js` with zero `allowlist.tsv` edits. Cross-package guard `internal/wsi18n/keys_test.go:403` directly reads `../wsdashboard/assets/dashboard-exec-hud-peek.js` and must scan both fragments.

Loader exclusivity verified on HEAD `cd4cd4c11206`: all 5 files appear exclusively in `dashboardScriptFiles` (`pages.go:114-115,119-121`), with 0 hits in `script_bundles.go`, `frame_assets.go`, or `companion_rig_studio.go`, and all `dashboard-*.js` files are automatically embedded by `pages.go:29` (`//go:embed assets/dashboard-*.js`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles`; assembled `dashboard.js` bytes and all composer user-command popover/card and exec HUD/monitor behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 5 files verbatim into 2 adjacent LF-only fragments (`10` output `.js` files total, each strictly `<= 30,720 B`), registered in `dashboardScriptFiles` (`pages.go`), `asset_source_test.go:46`, and `testdata/asset-source.cjs:39` `fragments`.
- **`(7150)` Concrete seams, before/after ordering, and cross-package reader migrations (technical, auto-confirmed):** Use `dashboard-composer-ucmd.js` + `dashboard-composer-ucmd-render.js` (`L613/L614`), `dashboard-composer-ucmd-card.js` + `dashboard-composer-ucmd-card-drawer.js` (`L574/L575`), `dashboard-bg-exec-monitor-state.js` + `dashboard-bg-exec-monitor.js` (`L674/L675`, before-parent), `dashboard-exec-hud.js` + `dashboard-exec-hud-render.js` (`L331/L332`), and `dashboard-exec-hud-peek.js` + `dashboard-exec-hud-peek-output.js` (`L463/L464`) over alternate orderings that would move `bgRenderDock` (`allowlist.tsv:187,239`) or `xhPeekHead`/`xhOnScroll` (`allowlist.tsv:199,247`) and force `allowlist.tsv` churn; update `internal/wsi18n/keys_test.go:403`, `internal/wsdashboard/cards_test.go:66-70`, and all direct Node/CJS raw readers (`testdata/auxiliary-deferral.test.cjs:6`, `testdata/composer-bang.test.cjs:15`, `testdata/composer-usercmd-compact.test.cjs:793`, `exec-hud-adapters.test.js:17-19`, `exec-hud-filter.test.js:8-9`, `exec-hud-reuse.test.js:14-15`, `exec-hud-strip.test.js:17-18`, `frontend-idle.test.js:299`) to read via `readAssetSource` or explicit fragment pairs.
- **Serialized behind P3 (`composer-core-wave2`):** Blocked by `261224-refactor-split-dashboard-composer-core-wave2` (currently `ready/`).
- **Rejected:** Editing `.gitattributes` or `allowlist.tsv`; inserting comment headers or newlines at cut seams (breaks byte-for-byte parity); using any harness token (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`) in new fragment filenames.

## Constraints

- Every output `.js` file MUST be strictly `<= 30,720 B`, LF-only (`0 CR` bytes), and preserve exact byte-for-byte `""`-concatenation parity for assembled `dashboard.js`.
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (`L187,199,239,247` all remain on their original filenames; verified by `go test ./internal/frontendcontract/...`).
- Zero edits to `.gitattributes` and zero harness tokens in all new filenames (verified by `go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`).
- Keep `pages.go` `dashboardScriptFiles` as an explicit multi-line string literal list with trailing commas and no interior comments so `testdata/asset-source.cjs:51-57` regex parsing remains intact.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd.js` (split `L1..613`) & new `dashboard-composer-ucmd-render.js` (`L614..1201`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd-card.js` (split `L1..574`) & new `dashboard-composer-ucmd-card-drawer.js` (`L575..958`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-bg-exec-monitor.js` (split `L675..1339`) & new `dashboard-bg-exec-monitor-state.js` (`L1..674`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud.js` (split `L1..331`) & new `dashboard-exec-hud-render.js` (`L332..714`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-exec-hud-peek.js` (split `L1..463`) & new `dashboard-exec-hud-peek-output.js` (`L464..927`)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:114-121`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly:46`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments:39` — add all 5 parent->2-fragment mappings)
- `agents-plugin-tool/internal/wsi18n/keys_test.go` (`L403` — include `../wsdashboard/assets/dashboard-exec-hud-peek-output.js`)
- `agents-plugin-tool/internal/wsdashboard/cards_test.go` (`L66-70` — read and strip both `dashboard-composer-ucmd-card.js` and `dashboard-composer-ucmd-card-drawer.js`)
- Direct Node/CJS raw readers migrated to `readAssetSource('wsdashboard', ...)`:
  - `agents-plugin-tool/internal/wsdashboard/testdata/auxiliary-deferral.test.cjs` (`L6,16` — reads `dashboard-composer-ucmd` and `dashboard-bg-exec-monitor`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-bang.test.cjs` (`L15,110-115` — reads `dashboard-composer-ucmd-card.js`, `dashboard-composer-ucmd.js`, `dashboard-exec-hud.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-usercmd-compact.test.cjs` (`L793-794` — reads `dashboard-composer-ucmd-card.js` and `dashboard-composer-ucmd.js`)
  - `agents-plugin-tool/internal/wsdashboard/exec-hud-adapters.test.js` (`L17-19` — reads `dashboard-bg-exec-monitor.js`, `dashboard-exec-hud.js`, `dashboard-exec-hud-peek.js`)
  - `agents-plugin-tool/internal/wsdashboard/exec-hud-filter.test.js` (`L8-9` — reads `dashboard-exec-hud.js`, `dashboard-exec-hud-peek.js`)
  - `agents-plugin-tool/internal/wsdashboard/exec-hud-reuse.test.js` (`L14-15` — reads `dashboard-exec-hud.js`, `dashboard-exec-hud-peek.js`)
  - `agents-plugin-tool/internal/wsdashboard/exec-hud-strip.test.js` (`L17-18` — reads `dashboard-exec-hud.js`, `dashboard-exec-hud-peek.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js` (`L299` — reads `dashboard-exec-hud.js`)
- Verified `readAssetSource`-only consumers (auto-covered once `testdata/asset-source.cjs:39` is updated; run in verification): `testdata/usercmd-harness.cjs:295-296`, `testdata/composer-ucmd-card.test.cjs:157`, `testdata/session-commands.test.cjs:13`, `testdata/bg-exec-times.test.cjs:5`, `testdata/hold-confirm.test.cjs:1138`.

## Prior Decisions

- `f7e2ed00` (2026-12-24, commit): "Wave 2 mechanical split (T0 transparent) under Owner (6927)=a, (6928)=a... Kept explicit multi-line []string list with trailing commas and no interior comments so asset-source.cjs regex parsing remains compatible." — bearing: supports
- `d34d3c9b` (2026-12-24, commit): "T0 transparent mechanical split under Wave 2 Batch 2B (261224-refactor-split-dashboard-settings-panels); zero behavior, catalog, i18n, CSS..." — bearing: supports
- `261224-refactor-split-dashboard-composer-core-wave2` (2026-12-24, Decisions): "Verbatim intra-bundle fragment splits in dashboardScriptFiles; assembled dashboard.js bytes remain byte-for-byte identical; before-parent/after-parent ordering preserves allowlist.tsv." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 split JS files -> 10 fragments plus pages.go, asset_source_test.go, asset-source.cjs, 2 Go tests, and 8 direct Node/CJS test readers. |
| scope.surface | cross-module | Touches internal/wsdashboard assets/tests and cross-package internal/wsi18n/keys_test.go:403. |
| scope.new_public_symbol | no | Pure intra-IIFE verbatim classic-JS fragment splits; no exported Go, TS, or global JS symbols added. |
| scope.new_type_contract | no | No Go struct/interface, wire schema, or config manifest changes. |
| scope.test_surface | existing | Updates existing Go tests (asset_source_test.go, cards_test.go, wsi18n/keys_test.go) and existing Node/CJS test readers; no new test files required. |
| complexity.reuse_points | confirmed | Reuses testdata/asset-source.cjs:39 fragments map and pages.go:29 //go:embed wildcard. |
| complexity.side_effect_risk | low | Pure mechanical verbatim cut with zero-separator concatenation; assembled dashboard.js SHA-256 is byte-for-byte identical. |
| risk.correctness | low | Exact byte-for-byte concatenation parity verified against pre-split SHA-256 before committing; zero runtime logic edits. |
| risk.fit | low | Follows established Wave 2 dashboardScriptFiles and asset-source.cjs fragments pattern across prior ready/ Wave 2 tickets. |
| risk.test | moderate | 10 direct Go/Node/CJS readers including cross-package wsi18n/keys_test.go:403 and cards_test.go:66-70 icon exclusion must stay synchronized. |
| risk.security_or_contract | moderate | Must preserve assembled dashboard.js SHA-256 parity, zero allowlist.tsv churn (L187,199,239,247), zero harness tokens in filenames, and asset-source.cjs manifest regex compatibility. |

## Phases

### Phase 1: Mechanical verbatim split of 5 Composer Ucmd & Exec HUD fragments and test-reader updates

1. **Record pre-split baseline SHA-256** of assembled `dashboard.js` and each of the 5 target `.js` files.
2. **Split all 5 JS files verbatim** into `10` adjacent LF-only fragments (`<= 30,720 B` each, `0 CR`, byte-for-byte `part1 + part2 == original`):
   - `dashboard-composer-ucmd.js` (`L1..613`, `23,900 B`) + `dashboard-composer-ucmd-render.js` (`L614..1201`, `23,791 B`)
   - `dashboard-composer-ucmd-card.js` (`L1..574`, `23,911 B`) + `dashboard-composer-ucmd-card-drawer.js` (`L575..958`, `16,194 B`)
   - `dashboard-bg-exec-monitor-state.js` (`L1..674`, `27,007 B`) + `dashboard-bg-exec-monitor.js` (`L675..1339`, `27,082 B`) (before-parent)
   - `dashboard-exec-hud.js` (`L1..331`, `19,103 B`) + `dashboard-exec-hud-render.js` (`L332..714`, `19,936 B`)
   - `dashboard-exec-hud-peek.js` (`L1..463`, `22,495 B`) + `dashboard-exec-hud-peek-output.js` (`L464..927`, `22,593 B`)
3. **Update loader & source registries:**
   - `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:114-121`): insert all 5 new sibling filenames in exact before/after adjacency (multi-line literal, trailing commas, no interior comments).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`L46`): mirror exact `dashboardScriptFiles` order.
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L39` `fragments`): register all 5 parent->2-fragment mappings in exact loader order.
4. **Migrate all direct Go/Node/CJS readers:**
   - `agents-plugin-tool/internal/wsi18n/keys_test.go:403`: scan both `../wsdashboard/assets/dashboard-exec-hud-peek.js` and `../wsdashboard/assets/dashboard-exec-hud-peek-output.js`.
   - `agents-plugin-tool/internal/wsdashboard/cards_test.go:66-70`: read and strip both `assets/dashboard-composer-ucmd-card.js` and `assets/dashboard-composer-ucmd-card-drawer.js`.
   - Switch direct `fs.readFileSync` reads to `readAssetSource('wsdashboard', ...)` in `testdata/auxiliary-deferral.test.cjs:6`, `testdata/composer-bang.test.cjs:15`, `testdata/composer-usercmd-compact.test.cjs:793`, `exec-hud-adapters.test.js:17-19`, `exec-hud-filter.test.js:8-9`, `exec-hud-reuse.test.js:14-15`, `exec-hud-strip.test.js:17-18`, and `frontend-idle.test.js:299`.
5. **Verify exact byte-for-byte parity, size/LF caps, zero `allowlist.tsv` diff, and all tests.**

## Verification

- Exact byte parity & LF/size verification script: confirm all 10 output files are `<= 30,720 B`, `0 CR` bytes, each pair's `""` concatenation matches pre-split SHA-256, and `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes` is empty.
- `cd agents-plugin-tool && go test ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestDashboardIcons|TestJankSourceMap|TestDashboardAssets'`
- `cd agents-plugin-tool && go test ./internal/frontendcontract/... ./internal/wsi18n -run 'Test.*'`
- `cd agents-plugin-tool && go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`
- `cd agents-plugin-tool && node --test internal/wsdashboard/exec-hud-adapters.test.js internal/wsdashboard/exec-hud-filter.test.js internal/wsdashboard/exec-hud-reuse.test.js internal/wsdashboard/exec-hud-strip.test.js internal/wsdashboard/frontend-idle.test.js internal/wsdashboard/testdata/auxiliary-deferral.test.cjs internal/wsdashboard/testdata/bg-exec-times.test.cjs internal/wsdashboard/testdata/composer-bang.test.cjs internal/wsdashboard/testdata/composer-ucmd-card.test.cjs internal/wsdashboard/testdata/composer-usercmd-compact.test.cjs internal/wsdashboard/testdata/hold-confirm.test.cjs internal/wsdashboard/testdata/session-commands.test.cjs internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs`

### Result (d25754b1bb) - 2026-12-24

Landed in `2bcc3d7fdb` (+ minor test cleanup `d25754b1bb`): 5 JS files split verbatim into 10 LF-only fragments (all <= 27,082 B, 0 CR); registries (`pages.go`, `asset_source_test.go`, `asset-source.cjs`), `cards_test.go`, `wsi18n/keys_test.go`, and Node/CJS readers migrated to `readAssetSource`; `allowlist.tsv`/`.gitattributes` untouched.

- HEAD baseline SHA-256 (pre-split): ucmd `c7c81e4af70c`, ucmd-card `7f852f925408`, bg-exec-monitor `75c34ea55453`, exec-hud `5c50a041a72a` (920 lines, 48,909 B; ticket's `1feb43a33312` was stale), peek `e492bd51a556`. Concatenated 10-fragment loader-order SHA-256 identical pre/post (`a2b4b350ac46...`); `cmp` of exec-hud pair vs HEAD blob OK.
- exec-hud seam re-selected on HEAD: `L415/L416` (before the `xhLayoutNow` comment); parts 22,448 B + 26,461 B. Other seams as ticketed (`613/614`, `574/575`, `674/675` before-parent, `463/464`).
- Verification: `go test -count=1 -timeout 40m ./internal/wsdashboard` ok; `./internal/frontendcontract/... ./internal/wsi18n` ok; `./internal/wstestutil` TestTestwaitRatchet|TestWindowsTestStaticGuards ok; node tests 136/139 pass. Failures reproduced identically on a pristine HEAD copy (pre-existing): 3 `frontend-idle` CSS/HUD-animation cases, 6 `composer-bang` browser cases; `wsagent TestCommonCodeHasNoHarnessNameBranch` (`plan_usage_burn.go` "agy") also pre-existing, being fixed separately.
- Review: lite (`code-review-lite` + `code-review-performance:medium`) over `8547f3e9eb..2bcc3d7fdb`; both clean, one minor (unused const) fixed in `d25754b1bb`.
