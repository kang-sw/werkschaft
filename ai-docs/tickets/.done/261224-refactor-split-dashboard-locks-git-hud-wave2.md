---
title: Wave 2 대시보드 락·깃·HUD·카드갤러리글로벌 프래그먼트 JS 4종 기계적 분할 (잔여 대시보드 JS 100% 완결)
blocked-by:
  - 261224-refactor-split-dashboard-daemon-holders-wave2
  - 261224-refactor-split-dashboard-cards-tracker-rem-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-daemon-holders-wave2: prerequisite
  261224-refactor-split-dashboard-cards-tracker-rem-wave2: "prerequisite — both modify cardsScriptFiles in pages.go, asset_source_test.go, jank_sourcemap_test.go, and cards_test.go"
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: "prerequisite already merged & .done/ @ b6aa00844d11; cards-gallery-global.js confirmed untouched by Office (7043)=a"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4c31a1b763b1ec2f
sage-review-completeness-reviewed: 4c31a1b763b1ec2f
completed: 2026-12-25
---

# Wave 2 Mechanical Split: Dashboard Locks, Git, HUD & Cards-Gallery-Global Fragments (`locks`, `git`, `hud`, `cards-gallery-global`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), the FINAL four remaining unblocked oversized no-separator JS fragments in `internal/wsdashboard/assets/` (`#1-#3` in `dashboardScriptFiles` `pages.go:98,139,169`, `#4` in `cardsScriptFiles` `pages.go:487`, all joined with `""`) exceed `35 KiB` (`35,840 B`) and are all verified LF-only (`0 CR`) on HEAD `cd4cd4c11206` (completing 100% of unblocked Wave 2 `internal/wsdashboard/assets/` JS; `dashboard-new-session.js` remains deferred behind live `ready/` `261224-feat-per-session-workflow-mode-selector`, and `dashboard-companion-messenger-control.js`/`dashboard-shell-host.js` behind `261210`):

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js` (`54,402 B`, `1,040` lines, LF-only, SHA-256 `c678da902960...`, `pages.go:169`; 0 `allowlist.tsv` rows).
   - **CRITICAL HEADROOM & PURE-HELPERS CONTRACT:** Draft baseline `L518/L519` (`30,707 + 23,695 B`) leaves only `13 B` margin under `30,720 B`. Verified on HEAD: `// --- lk pure helpers` .. `// --- end lk pure helpers` (the ONLY block sliced by `frontend/src/lock-view-elastic.test.ts:64`, `frontend/src/lock-view-wheel.test.ts:22`, and `testdata/locks-helpers.test.cjs:17-27`) ends at `L278` (byte `16,784`), and zero tests reference `// --- lk telemetry pure helpers` (`L280..518`). Cutting cleanly at **`L464/L465`** (before `function lkSeriesLower(points, ts, after) {`) yields `dashboard-locks.js` (`L1..464`, `27,534 B`) + `dashboard-locks-panel.js` (`L465..1040`, `26,868 B`; `min_margin = 3,186 B` — `245x` more headroom!) while keeping `// --- lk pure helpers`..`// --- end lk pure helpers` 100% intact in Part 1! `testdata/locks-helpers.test.cjs:12` directly `fs.readFileSync`s `dashboard-locks.js` and must switch to `readAssetSource('wsdashboard', 'dashboard-locks.js')`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-git.js` (`53,325 B`, `1,091` lines, LF-only, SHA-256 `80f475771c9f...`, `pages.go:139`; `allowlist.tsv:162` `read-phase-write` `mk` at `L44-49`, `:201` `scroll-listener` `(top)` at `L636`, `:202` `scroll-listener` `gwBuild` at `L720`, `:248` `scroll-listener-read` `gwSpy` at `L1045`). Verified **before-parent** seam: `L531/L532` (before `function glWalkTo(oid, cap, done) {`) -> `dashboard-git-log.js` (`L1..531`, `26,116 B`) + `dashboard-git.js` (`L532..1091`, `27,209 B`; `min_margin = 3,511 B`).
   - **Mathematically unavoidable 1-row `allowlist.tsv` filename-only relocation:** `mk` (`L44`, byte `2,271`) through `gwSpy` (`L1045`, byte `51,835`) spans `49,564 B > 30,720 B`, so no contiguous `<= 30,720 B` verbatim fragment can hold all 4 rows. Before-parent ordering keeps 3 of 4 rows (`L201 (top)`, `L202 gwBuild`, `L248 gwSpy`) untouched on `dashboard-git.js` and relocates ONLY `L162` (`read-phase-write` `mk`) `file` column to `internal/wsdashboard/assets/dashboard-git-log.js` (zero net row additions; `frontendcontract/checker.go:397-401`, `allowlist.go:16,73-81`). Note: `testdata/git-request-guard.test.cjs:5` directly `fs.readFileSync`s `dashboard-git.js` and must switch to `readAssetSource('wsdashboard', 'dashboard-git.js')`.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js` (`41,159 B`, `759` lines, LF-only, SHA-256 `cc4a3e36fb08...`, `pages.go:98`; `allowlist.tsv:80` `raf` `hudScheduleConnectors` at `L320-322`). Verified after-parent seam: `L387/L388` (before `function hudShowTooltip(id, refresh) {`) -> `dashboard-hud.js` (`L1..387`, `21,242 B`) + `dashboard-hud-tooltip.js` (`L388..759`, `19,917 B`; `min_margin = 9,478 B`), keeping `hudScheduleConnectors` (`L320-322`) inside `dashboard-hud.js` with zero `allowlist.tsv` edits.
4. `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js` (`57,325 B`, `1,112` lines, LF-only, SHA-256 `6e14116030d4...`, `pages.go:487` `cardsScriptFiles` `""` join, 0 `allowlist.tsv` rows). Verified clean function-boundary after-parent seam: `L538/L539` (before `function mountOrUpdateGlobalPanel(panel) {`) -> `cards-gallery-global.js` (`L1..538`, `27,881 B`) + `cards-gallery-global-panels.js` (`L539..1112`, `29,444 B`; `min_margin = 1,276 B` vs draft mid-function `L575/L576` `869 B`).
   - Direct readers verified on HEAD: `frontend/src/card-menu.test.ts:12,18-24` (directly `readFileSync`s `cards-gallery-global.js` and slices `dockingAllowed`..`cardMenuItems` across both halves -> concatenate both fragments or use `readAssetSource`), `internal/wsdashboard/cards_test.go:99` (`dashboardTestAsset("assets/cards-gallery-global.js")` reads a single file, while `gal-dot-wrap` lives at `L743` in Part 2 -> concatenate both fragments), `testdata/auxiliary-deferral.test.cjs:6,63,71-72,82,84,94-95` (already migrated to `readAssetSource` in Ticket 1; verify covered here), `asset_source_test.go:51` (`cards.js` list), `jank_sourcemap_test.go:205` (`FrameFiles` expected list), and `testdata/asset-source.cjs:39` `fragments` map (`'cards-gallery-global.js': ['cards-gallery-global.js', 'cards-gallery-global-panels.js']` — does NOT shadow logical `'wsdashboard/cards.js'` declared at `:30`).

Loader exclusivity verified on HEAD `cd4cd4c11206`: `#1-#3` appear exclusively in `dashboardScriptFiles` (`pages.go:98,139,169`), `#4` appears exclusively in `cardsScriptFiles` (`pages.go:487`), 0 hits in `script_bundles.go`, `frame_assets.go`, or `companion_rig_studio.go`, and all `dashboard-*.js`/`cards-*.js` files are automatically embedded by `pages.go:29`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles` (`#1-#3`) and `cardsScriptFiles` (`#4`); assembled `dashboard.js` and `cards.js` bytes and all lock-view telemetry, git pane, HUD tooltip/telemetry, and global card gallery behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 files verbatim into 2 adjacent LF-only fragments (`8` output `.js` files total, each strictly `<= 30,720 B`), registered in `pages.go` (`dashboardScriptFiles` & `cardsScriptFiles`), `asset_source_test.go:46,51`, `jank_sourcemap_test.go:205`, and `testdata/asset-source.cjs:39` `fragments`.
- **`(7155)` Concrete seams for `locks`, `git`, `hud`, and `cards-gallery-global` (technical, auto-confirmed):** Use `dashboard-locks.js` + `dashboard-locks-panel.js` at `L464/L465` (`27,534 + 26,868 B`, `min_margin = 3,186 B` over draft `L518/L519` `13 B`, keeping `// --- lk pure helpers`..`// --- end lk pure helpers` `L24..278` intact in Part 1), `dashboard-git-log.js` + `dashboard-git.js` at `L531/L532` (`26,116 + 27,209 B`, before-parent keeping 3 of 4 `allowlist.tsv` rows on `dashboard-git.js`), `dashboard-hud.js` + `dashboard-hud-tooltip.js` at `L387/L388` (`21,242 + 19,917 B`, after-parent keeping `allowlist.tsv:80` untouched), and `cards-gallery-global.js` + `cards-gallery-global-panels.js` at clean function boundary `L538/L539` (`27,881 + 29,444 B`, `min_margin = 1,276 B` over draft mid-function `L575/L576` `869 B`); register `'cards-gallery-global.js'` in `testdata/asset-source.cjs:39` `fragments` without shadowing logical `'wsdashboard/cards.js'` at `:30`.
- **`(7156)` Unavoidable 1-row filename-only `allowlist.tsv` relocation for `dashboard-git.js` `mk` (technical, auto-confirmed):** Relocate ONLY the `file` column of `allowlist.tsv:162` (`read-phase-write` `mk`) to `internal/wsdashboard/assets/dashboard-git-log.js` (zero net row additions; 3 of 4 rows `L201,L202,L248` stay on `dashboard-git.js`) over non-verbatim function reordering, because `mk` (`L44-49`, byte `2,271`) through `gwSpy` (`L1045`, byte `51,835`) spans `49,564 B > 30,720 B` (`frontendcontract/checker.go:397-401`, `allowlist.go:16,73-81`; matches Wave 2 precedent `f7e2ed0061` and `(7153)`).
- **Dual serialization prerequisites:** Blocked by BOTH `261224-refactor-split-dashboard-daemon-holders-wave2` (shared `dashboardScriptFiles`) and `261224-refactor-split-dashboard-cards-tracker-rem-wave2` (shared `cardsScriptFiles`, `asset_source_test.go:51`, `jank_sourcemap_test.go:205`, `cards_test.go`).
- **Rejected:** Splitting across `// --- lk pure helpers` .. `// --- end lk pure helpers` (`L24..278`); keeping tight `13 B` margin at `dashboard-locks.js` `L518/L519`; mid-function cut at `cards-gallery-global.js` `L575/L576`; reordering functions inside `dashboard-git.js`; editing `.gitattributes` or adding net new `allowlist.tsv` rows; using any harness token in new fragment filenames.

## Constraints

- Every output `.js` file MUST be strictly `<= 30,720 B`, LF-only (`0 CR` bytes), and preserve exact byte-for-byte `""`-concatenation parity for BOTH assembled `dashboard.js` and assembled `cards.js`.
- Zero net `allowlist.tsv` row additions: relocate ONLY the `file` column on `L162` (`read-phase-write` `mk` -> `internal/wsdashboard/assets/dashboard-git-log.js`); all other 4 allowlist rows (`L80,201-202,248`) remain untouched on their original filenames; verified by `go test ./internal/frontendcontract/...`.
- Preserve `// --- lk pure helpers` .. `// --- end lk pure helpers` (`L24..278`) intact inside `dashboard-locks.js` (Part 1).
- Zero edits to `.gitattributes` and zero harness tokens in all new filenames (verified by `go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`).
- Keep `pages.go` `dashboardScriptFiles` and `cardsScriptFiles` as explicit multi-line string literal lists with trailing commas and no interior comments.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js` (split `L1..464`) & new `dashboard-locks-panel.js` (`L465..1040`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-git.js` (split `L532..1091`) & new `dashboard-git-log.js` (`L1..531`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js` (split `L1..387`) & new `dashboard-hud-tooltip.js` (`L388..759`)
- `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js` (split `L1..538`) & new `cards-gallery-global-panels.js` (`L539..1112`)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:98,139,169` & `cardsScriptFiles:487`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly:46,51`)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (`L205` — add `cards-gallery-global-panels.js` to expected `FrameFiles`)
- `agents-plugin-tool/internal/wsdashboard/cards_test.go` (`L99` — concatenate `dashboardTestAsset("assets/cards-gallery-global.js")` + `dashboardTestAsset("assets/cards-gallery-global-panels.js")`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments:39` — add all 4 parent->2-fragment mappings, keeping `'wsdashboard/cards.js'` at `:30` unshadowed)
- `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (relocate ONLY `file` column on `L162` `read-phase-write` `mk` -> `internal/wsdashboard/assets/dashboard-git-log.js`; zero net row additions)
- Direct TS/CJS readers:
  - `agents-plugin-tool/frontend/src/card-menu.test.ts` (`L12,18` — read both `cards-gallery-global.js` + `cards-gallery-global-panels.js` or via `readAssetSource`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs` (`L12` — switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-locks.js')`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/git-request-guard.test.cjs` (`L5` — switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-git.js')`)
- Verified `readAssetSource`-only / Part-1-safe consumers (run in verification): `frontend/src/lock-view-elastic.test.ts:64`, `frontend/src/lock-view-wheel.test.ts:22`, `testdata/auxiliary-deferral.test.cjs:6,63,71-72,82,84,94-95` (migrated to `readAssetSource` in Ticket 1), `testdata/git-graph-worktree-row.test.cjs:16`, `testdata/session-switch-stale-hud.test.cjs:19,26`, `testdata/agents-island.test.cjs:6`, `testdata/bundle-badge-surfaces.test.cjs:15`, `testdata/cards-session.test.cjs:7`, `testdata/board-audit.browser.cjs:9`.

## Prior Decisions

- `2100ee5c` (2026-12-24, commit): "Implements Phase 1 of 261218-refactor-split-dashboard-locks-view-asset (T0 behavior-preserving verbatim split, each fragment < 35,840 B)." — bearing: supports
- `25e21e68` (2026-12-24, commit): "DockAdapter.menu is an optional client-only hook. WsCards.refreshGlobalMenu marks a gallery that reads it, so adapters on an older page keep their own menu." — bearing: constrains
- `4738a59c` (2026-12-24, commit): "Left cards-gallery-global.js, cardsScriptFiles, cards_test.go, jank_sourcemap_test.go, allowlist.tsv... untouched" — bearing: supports
- `f7e2ed00` (2026-12-24, commit): "Relocated only the 9 moved allowlist.tsv rows... (267 -> 267 lines, zero net additions); updated jank_sourcemap_test.go..." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 split JS files -> 8 fragments across dashboardScriptFiles and cardsScriptFiles plus pages.go, 3 Go tests, allowlist.tsv (1 row), asset-source.cjs, 1 TS test, and 2 CJS raw readers. |
| scope.surface | cross-module | Touches internal/wsdashboard (dashboard.js and cards.js bundles), internal/frontendcontract/testdata/allowlist.tsv, and frontend/src TS tests. |
| scope.new_public_symbol | no | Pure intra-IIFE verbatim classic-JS fragment splits; no exported Go, TS, or global JS symbols added. |
| scope.new_type_contract | no | No Go struct/interface, wire schema, or config manifest changes. |
| scope.test_surface | existing | Updates existing Go, TS, and CJS test readers; no new test files required. |
| complexity.reuse_points | confirmed | Reuses testdata/asset-source.cjs:39 fragments map (without shadowing logical cards.js at :30) and pages.go:29 //go:embed wildcard. |
| complexity.side_effect_risk | low | Pure mechanical verbatim cut with zero-separator concatenation; assembled dashboard.js and cards.js SHA-256 hashes are byte-for-byte identical. |
| risk.correctness | low | Exact byte-for-byte concatenation parity verified against pre-split SHA-256 for both bundles; zero runtime logic edits. |
| risk.fit | low | Follows established Wave 2 dashboardScriptFiles, cardsScriptFiles, jank_sourcemap_test.go, and filename-only allowlist.tsv relocation precedents. |
| risk.test | moderate | Coordinates cards_test.go:99, jank_sourcemap_test.go:205, card-menu.test.ts:18, lock-view-{elastic,wheel}.test.ts markers, locks-helpers.test.cjs, and git-request-guard.test.cjs. |
| risk.security_or_contract | moderate | Must preserve both dashboard.js and cards.js SHA-256 parity, zero net allowlist.tsv growth (1 filename-only relocation on L162), unshadowed logical cards.js in asset-source.cjs, and zero harness tokens. |

## Phases

### Phase 1: Mechanical verbatim split of 4 Locks, Git, HUD & Cards-Gallery-Global fragments and test-reader updates

1. **Record pre-split baseline SHA-256** of assembled `dashboard.js`, assembled `cards.js`, and each of the 4 target `.js` files, plus baseline `allowlist.tsv` line count.
2. **Split all 4 JS files verbatim** into `8` adjacent LF-only fragments (`<= 30,720 B` each, `0 CR`, byte-for-byte `part1 + part2 == original`):
   - `dashboard-locks.js` (`L1..464`, `27,534 B`, keeping `// --- lk pure helpers`..`// --- end lk pure helpers` `L24..278` intact) + `dashboard-locks-panel.js` (`L465..1040`, `26,868 B`)
   - `dashboard-git-log.js` (`L1..531`, `26,116 B`) + `dashboard-git.js` (`L532..1091`, `27,209 B`) (before-parent)
   - `dashboard-hud.js` (`L1..387`, `21,242 B`) + `dashboard-hud-tooltip.js` (`L388..759`, `19,917 B`)
   - `cards-gallery-global.js` (`L1..538`, `27,881 B`) + `cards-gallery-global-panels.js` (`L539..1112`, `29,444 B`)
3. **Update loader, allowlist, and source registries:**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert the 3 dashboard sibling filenames in `dashboardScriptFiles` (`L98,139,169`) and `cards-gallery-global-panels.js` after `cards-gallery-global.js` in `cardsScriptFiles` (`L487`) (multi-line literals, trailing commas, no interior comments).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`L46,51`): mirror exact `dashboardScriptFiles` and `cardsScriptFiles` order.
   - `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (`L205`): include `"cards-gallery-global-panels.js"` in expected `FrameFiles`.
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L39` `fragments`): register all 4 parent->2-fragment mappings in exact loader order, ensuring `'wsdashboard/cards.js'` in `declarations` at `:30` stays unshadowed.
   - `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`: relocate ONLY the `file` column on `L162` (`read-phase-write` `mk`) from `internal/wsdashboard/assets/dashboard-git.js` to `internal/wsdashboard/assets/dashboard-git-log.js` (zero net row growth; verify line count unchanged).
4. **Update Go, TS, and CJS direct readers:**
   - `agents-plugin-tool/internal/wsdashboard/cards_test.go:99`: concatenate `dashboardTestAsset("assets/cards-gallery-global.js")` + `dashboardTestAsset("assets/cards-gallery-global-panels.js")` for `global`.
   - `agents-plugin-tool/frontend/src/card-menu.test.ts:12,18`: concatenate both `cards-gallery-global.js` + `cards-gallery-global-panels.js` (or load via `readAssetSource`).
   - `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs:12`: switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-locks.js')`.
   - `agents-plugin-tool/internal/wsdashboard/testdata/git-request-guard.test.cjs:5`: switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-git.js')`.
   - Verify `testdata/auxiliary-deferral.test.cjs:6` already uses `readAssetSource('wsdashboard', name + '.js')` (from Ticket 1) and passes all `cards-gallery-global` assertions.
5. **Verify exact byte-for-byte parity for both `dashboard.js` and `cards.js`, size/LF caps, `allowlist.tsv` zero net growth, and all Go/Node/TS tests.**

### Result (5914b1a3a5) - 2026-12-25

Split 4 JS files verbatim into 8 LF-only fragments (<= 29,444 B): locks 27,534+26,868; git-log+git 26,116+27,209; hud 21,242+19,917; cards-gallery-global 27,881+29,444. Each pair `cmp`-identical to the HEAD original, so assembled dashboard.js/cards.js bytes are unchanged. Registered in pages.go, asset_source_test.go, jank_sourcemap_test.go, asset-source.cjs fragments; cards_test.go, card-menu.test.ts, locks-helpers/git-request-guard cjs readers updated. allowlist.tsv: only the `mk` row file column moved to dashboard-git-log.js (265 lines unchanged). Verification: go test -short ./internal/wsdashboard ./internal/frontendcontract ok; TestCommonCodeHasNoHarnessNameBranch ok; frontend card-menu/lock-view tests 21/21; node cjs 8/9 pass. `cards-session.test.cjs` fails on base HEAD b9cd3465 too (reads `const cardsDOMBase` from cards_test.go, now in cards_contracts_1_test.go) - pre-existing, untouched. Lite review: clean, receipt recorded.

## Verification

- Exact byte parity & LF/size verification script: confirm all 8 output files are `<= 30,720 B`, `0 CR` bytes, each pair's `""` concatenation matches pre-split SHA-256 (for both `dashboard.js` and `cards.js`), `allowlist.tsv` has identical line count with only 1 filename-only relocation (`mk`), and `git diff -- .gitattributes` is empty.
- `cd agents-plugin-tool && go test ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestGalleryCloseControls|TestJankSourceMap|TestDashboardAssets'`
- `cd agents-plugin-tool && go test ./internal/frontendcontract/...`
- `cd agents-plugin-tool && go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`
- `cd agents-plugin-tool && node --test internal/wsdashboard/testdata/locks-helpers.test.cjs internal/wsdashboard/testdata/git-request-guard.test.cjs internal/wsdashboard/testdata/git-graph-worktree-row.test.cjs internal/wsdashboard/testdata/session-switch-stale-hud.test.cjs internal/wsdashboard/testdata/agents-island.test.cjs internal/wsdashboard/testdata/bundle-badge-surfaces.test.cjs internal/wsdashboard/testdata/auxiliary-deferral.test.cjs internal/wsdashboard/testdata/cards-session.test.cjs internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs`
- `cd agents-plugin-tool/frontend && node --test "src/card-menu.test.ts" "src/lock-view-elastic.test.ts" "src/lock-view-wheel.test.ts"`
