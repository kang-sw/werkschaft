---
title: Wave 2 대시보드 Usage 번들 5종 기계적 분할 (JS 4종 + usage.css)
blocked-by:
  - 261224-refactor-split-dashboard-css-conv-trace-composer-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-css-conv-trace-composer-wave2: prerequisite (pages.go)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7bd85efdc6039587
sage-review-completeness-reviewed: 7bd85efdc6039587
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Usage Bundle (`usage-charts.js`, `usage.css`, `usage-popover.js`, `usage.js`, `usage-popover-slots.js`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), five remaining oversized files in the dashboard Usage bundle (`usageScriptFiles` at `pages.go:454-466` and `usageStyleFiles` at `pages.go:448-452` under `agents-plugin-tool/internal/wsdashboard/assets/`) exceed `35 KiB` (`35,840 B`) at baseline `6cb7264b`, are LF-only (`i/lf w/lf attr/text=auto eol=lf`, 0 CR bytes), and are serialized behind `261224-refactor-split-dashboard-css-conv-trace-composer-wave2`:

1. `agents-plugin-tool/internal/wsdashboard/assets/usage-charts.js` (`50,616 B`, `906` lines, LF-only, `pages.go:456` `usageScriptFiles` no-sep fragment, 0 `allowlist.tsv` rows) — cut at `L427/L428` (`L426` `}`, `L427` blank; `L428` `// ---- Mode A: ...` -> `L429` `function drawModeA`): `24,212 B` (`L1..427`) + `26,404 B` (`L428..906`) = `50,616 B`. Readers: `asset_source_test.go:57`, `jank_sourcemap_test.go:184`, `assets_id_heavy_test.go:46,55` (probe stays valid since `usage-charts.js` remains embedded and `:55` iterates `usageScriptFiles...`), and `usage-slots.test.js:611` (raw `fs.readFileSync`, executes `setFocus` at `L877` and `setPreview` at `L894` -> **Part 2**, MUST migrate to `readAssetSource('wsdashboard', 'usage-charts.js')`).
2. `agents-plugin-tool/internal/wsdashboard/assets/usage.css` (`41,376 B`, `461` lines, LF-only, `pages.go:449` `usageStyleFiles`, 0 `allowlist.tsv` rows, 0 `css_animation_invariant_test.go` hits) — `pages_script_map.go:15-57` joins `usageStyleFiles` with **zero separator (`""`)** (`pages.go:1132` inserts `"\n"` only *between* logical `dashboard.css`, `memo.css`, and `usage.css`, not between `usageStyleFiles` fragments). Cascade-preserving cut at `L224/L225` (`depth=0`, `inCmt=false`, `L224` blank, `L225` `/* Groups & pills */`): `17,358 B` (`L1..224`) + `24,018 B` (`L225..461`, keeps `.up-rm-redeem`, `@keyframes up-hold-bar`, and `@media(prefers-reduced-motion:reduce)` at `L457-461` together) = `41,376 B`. Readers: `asset_source_test.go:56`, `testdata/asset-source.cjs:27` (auto-reads `usageStyleFiles` from `pages.go`), `ide_shell_test.go:101` (`mustAsset` -> assembled `usageStyleFiles`, no edit needed), `ide_shell_browser_test.go:132` (`readAssetSource` -> assembled, no edit needed), `assets_id_heavy_test.go:56` (`"usage.css"` remains embedded, no edit needed), `usage*.test.js`, and `testdata/usage-*.browser.cjs` (all assembled via `readAssetSource`).
3. `agents-plugin-tool/internal/wsdashboard/assets/usage-popover.js` (`40,891 B`, `891` lines, LF-only, `pages.go:465` `usageScriptFiles` no-sep tail closing IIFE `})(window);` at `L891`, `allowlist.tsv:113-114` `raf` `window.WsUsage.mount.makePopover` / `window2.WsUsage.mount.makePopover` at `L529` in Part 2) — cut at `L528/L529` (`L528` `}`, `L529` `function makePopover(onPlace, onClose) {`): `26,341 B` (`L1..528`, `usage-popover-render.js`, loaded BEFORE `usage-popover.js`) + `14,550 B` (`L529..891`, `usage-popover.js`, holding `makePopover` + terminal IIFE close) = `40,891 B`. Readers: `asset_source_test.go:57`, `jank_sourcemap_test.go:184`, `usage-slots.test.js:378-390` (checks `pages.go` order, `< 40960` B cap, and `!includes('function buildSlotPills')`).
4. `agents-plugin-tool/internal/wsdashboard/assets/usage.js` (`40,637 B`, `710` lines, LF-only, `pages.go:455` `usageScriptFiles` no-sep head opening IIFE `(function (window) {` at `L2`, 0 `allowlist.tsv` rows) — cut at `L346/L347` (`L346` `}`, `L347` `function svgIcon(paths, cls) {`): `17,721 B` (`L1..346`) + `22,916 B` (`L347..710`) = `40,637 B`. Readers: `asset_source_test.go:57`, `jank_sourcemap_test.go:184`, `testdata/asset-source.cjs:28` (auto-reads `usageScriptFiles`), `usage*.test.js`, and `testdata/usage-*.cjs` (all assembled).
5. `agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots.js` (`40,173 B`, `757` lines, LF-only, `pages.go:460` `usageScriptFiles` no-sep fragment, `allowlist.tsv:111-112` `raf` `window.WsUsage.mount.holdFrame` / `window2.WsUsage.mount.holdFrame` at `L220` in Part 1) — cut at `L399/L400` (`L399` `}`, `L400` `function buildProviderRow`): `22,437 B` (`L1..399`) + `17,736 B` (`L400..757`) = `40,173 B`. Readers: `asset_source_test.go:57`, `jank_sourcemap_test.go:184`, `usage-slots.test.js:380-385`.

`pages.go:29` `//go:embed` already covers `assets/usage.js assets/usage-*.js assets/usage.css assets/usage-*.css`, so all five new fragments embed automatically with zero `//go:embed` glob edits. All four JS files are zero-separator (`""`) concatenated fragments in `usageScriptFiles` (`pages.go:1058`), and `usage.css` is zero-separator (`""`) concatenated in `usageStyleFiles` (`pages_script_map.go:15-57`). Splitting verbatim preserves exact runtime assembly and brings every individual file strictly under `30,720 B` (also resolving the pre-existing `usage-slots.test.js:382-385` `40,960 B` ceiling pressure on `usage-popover.js` and `usage-popover-slots.js`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim internal no-separator JS fragment and CSS cascade splits; assembled `usage.js` and `usage.css` runtime output remains byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 5 files verbatim into 2 adjacent `<= 30,720 B` LF-only fragments (`10` output files total), keeping zero-separator (`""`) concatenation exact for all 4 JS files and `usage.css`:
  - `usage.js` (`L1..346`, `17,721 B`) + `usage-icons.js` (`L347..710`, `22,916 B`)
  - `usage-charts.js` (`L1..427`, `24,212 B`) + `usage-charts-mode.js` (`L428..906`, `26,404 B`)
  - `usage-popover-slots.js` (`L1..399`, `22,437 B`, retains `allowlist.tsv:111-112` `holdFrame` at `L220`) + `usage-popover-slots-rows.js` (`L400..757`, `17,736 B`)
  - `usage-popover-render.js` (`L1..528`, `26,341 B`, loaded BEFORE `usage-popover.js`) + `usage-popover.js` (`L529..891`, `14,550 B`, retains `allowlist.tsv:113-114` `makePopover` at `L529` and terminal IIFE close `L891`)
  - `usage.css` (`L1..224`, `17,358 B`) + `usage-groups.css` (`L225..461`, `24,018 B`)
- **Preserve `allowlist.tsv`, `asset-source.cjs` declaration precedence, and `usage-slots.test.js` invariants:**
  - Naming the first half of `usage-popover.js` as `usage-popover-render.js` keeps `makePopover` inside `usage-popover.js` (`allowlist.tsv:113-114` untouched; total `allowlist.tsv` rows remain `267`).
  - In `testdata/asset-source.cjs:38` `fragments`, add ONLY the non-logical fragment entries (`"usage-charts.js"`, `"usage-popover-slots.js"`, `"usage-popover.js"`) — **never** add `"usage.css"` or `"usage.js"` to `fragments`, because `fragments[name]` (`:39`) is checked before `declarations` (`:27-28,40`) and would shadow the full `usageStyleFiles` / `usageScriptFiles` bundles.
  - Update `usage-slots.test.js:611` to `readAssetSource('wsdashboard', 'usage-charts.js')` (already imported at `:6`) and extend `:378-390` to verify the preserved ordering (`usage-werk.js` -> `usage-popover-slots.js` -> `usage-popover-slots-rows.js` -> `usage-popover-render.js` -> `usage-popover.js`), `< 40,960` B cap on all four popover fragments, and `!includes('function buildSlotPills')` on both `usage-popover-render.js` and `usage-popover.js`.
- **Serialized behind `pages.go` CSS Group B:** `blocked-by: [261224-refactor-split-dashboard-css-conv-trace-composer-wave2]`.
- **Rejected:** Adding new comment bytes at cut seams (breaks verbatim `cmp` byte-parity); adding `"usage.css"` or `"usage.js"` to `testdata/asset-source.cjs:38` `fragments` (shadows logical bundle declarations); introducing harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) in new fragment filenames; editing `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Strict verbatim byte-parity: `cat <part1> <part2>` must equal pre-split bytes (`cmp` exit 0) for all 4 JS pairs and for `usage.css` + `usage-groups.css` (`usageStyleFiles` joins with `""` at `pages_script_map.go:15-57`).
- Every output `.js` and `.css` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- New fragment filenames (`usage-icons.js`, `usage-charts-mode.js`, `usage-popover-slots-rows.js`, `usage-popover-render.js`, `usage-groups.css`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Do not add `"usage.css"` or `"usage.js"` to `testdata/asset-source.cjs:38` `fragments` (logical declarations at `:27-28` assemble `usageStyleFiles` and `usageScriptFiles` automatically from `pages.go`).
- Do not modify `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.
- Rebase onto `develop` after `261224-refactor-split-dashboard-css-conv-trace-composer-wave2` lands; locate `pages.go` / `asset_source_test.go` / `jank_sourcemap_test.go` insertion points by filename/symbol rather than fixed baseline line numbers.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/usage.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/usage-icons.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/usage-charts.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/usage-charts-mode.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots-rows.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/usage-popover.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/usage-popover-render.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/usage.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/usage-groups.css` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (update `usageStyleFiles` `:448-452` and `usageScriptFiles` `:454-466`; `//go:embed` at `:29` already covers `assets/usage-*.css` and `assets/usage-*.js`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (update expected `"usage.css"` `:56` and `"usage.js"` `:57` lists)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (update `TestFrameScriptSourceMapSubFiles` `:184` with the 4 new `usage-*.js` fragments in exact `usageScriptFiles` order)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (add non-logical fragment entries for `"usage-charts.js"`, `"usage-popover-slots.js"`, `"usage-popover.js"` at `:38`)
- `agents-plugin-tool/internal/wsdashboard/usage-slots.test.js` (migrate raw `usage-charts.js` read at `:611` to `readAssetSource` and extend `:378-390` order/size/absence assertions to cover all 4 popover fragments)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Result): "Post-Wave-1 byte audit confirmed 0 missed >= 60 KiB Bucket A code files; Wave 2 targets 35-60 KiB files <= 30,720 B under (6927)=a, (6928)=a." — bearing: constrains
- `e57f606b7a4a` (2026-12-24, commit): "T0 transparent verbatim mechanical split under Wave 1 Batch 2B (Owner (6927)=a, (6928)=a): all nine fragments are < 35,840 B, LF-only, and concatenate byte-identically." — bearing: supports
- `ff5b15aac3f5` (2026-12-21, commit): "Keep assets/usage-popover.js < 40960 bytes and preserve delegated rAF-coalesced hover/focus in usage-popover.js." — bearing: constrains
- `1639522a9f11` (2026-11-29, commit): "Popover split: new usage-popover-slots.js between usage-werk.js and usage-popover.js in usageScriptFiles (pages.go, jank_sourcemap_test.go list)." — bearing: supports
- `a7d3b91d8535` (2026-11-28, commit): "Split the usage script into usage.js, usage-charts.js, and usage-popover.js concatenated via pages.go / asset-source.cjs." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 assets split into 10 fragments plus `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, `usage-slots.test.js` |
| scope.surface | internal | All modified files live inside `agents-plugin-tool/internal/wsdashboard/` with no exported Go symbols or cross-package API changes |
| scope.new_public_symbol | no | Served `usage.js` and `usage.css` bytes, globals, and selectors are byte-for-byte identical |
| scope.new_type_contract | no | Zero HTTP, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, and `usage-slots.test.js` |
| complexity.reuse_points | confirmed | Extends existing `usageScriptFiles`/`usageStyleFiles` (`pages.go:448-466`), `//go:embed` (`pages.go:29`), and `testdata/asset-source.cjs:38` `fragments` map |
| complexity.side_effect_risk | moderate | Modifies shared `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, and single-IIFE usage JS fragments |
| risk.correctness | moderate | Preserves single-IIFE open/close (`usage.js:2`..`usage-popover.js:891`), exact `usage-popover-render.js` before `usage-popover.js` ordering, `""` joins, and `allowlist.tsv:111-114` ownership |
| risk.fit | low | Mechanical Wave 2 split serialized behind CSS Group B; `pages.go:29` `//go:embed` globs already cover all 5 new filenames |
| risk.test | moderate | `usage-slots.test.js:611` executes Part 2 `setFocus`/`setPreview` (`L877,894`) and fails unless migrated; `asset-source.cjs:38` `fragments` must not shadow logical `usage.js`/`usage.css` |
| risk.security_or_contract | moderate | Preserves byte-identical served `usage.js`/`usage.css`, untouched `allowlist.tsv:111-114`, `TestFrameScriptSourceMapSubFiles`, and `TestCommonCodeHasNoHarnessNameBranch` |

## Phases

### Phase 1: Mechanically split Usage bundle JS (4 files) and usage.css into <= 30 KiB fragments

Before editing any file (after rebasing onto CSS Group B), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` and record the baseline output of `(cd agents-plugin-tool/internal/wsdashboard && node --test usage-render-perf.test.js)` for the verbatim byte-parity, untouched-path, and zero-new-failure checks in `## Verification`.

1. **Split the 5 files verbatim (LF-only, `<= 30,720 B` each):**
   - `usage.js` (`40,637 B`, `710` L): retain `L1..346` (`17,721 B`, keeps IIFE open at `L2`) in `usage.js`; move `L347..710` (`22,916 B`, starting at `function svgIcon`) into `usage-icons.js`.
   - `usage-charts.js` (`50,616 B`, `906` L): retain `L1..427` (`24,212 B`) in `usage-charts.js`; move `L428..906` (`26,404 B`, starting at `// ---- Mode A: ...`) into `usage-charts-mode.js`.
   - `usage-popover-slots.js` (`40,173 B`, `757` L): retain `L1..399` (`22,437 B`, keeps `holdFrame` at `L220` for `allowlist.tsv:111-112`) in `usage-popover-slots.js`; move `L400..757` (`17,736 B`, starting at `function buildProviderRow`) into `usage-popover-slots-rows.js`.
   - `usage-popover.js` (`40,891 B`, `891` L): move `L1..528` (`26,341 B`) into `usage-popover-render.js` (loaded BEFORE `usage-popover.js`); retain `L529..891` (`14,550 B`, starting at `function makePopover` for `allowlist.tsv:113-114` and ending with IIFE close `})(window);` at `L891`) in `usage-popover.js`.
   - `usage.css` (`41,376 B`, `461` L): retain `L1..224` (`17,358 B`, `depth=0`, `inCmt=false`) in `usage.css`; move `L225..461` (`24,018 B`, starting at `/* Groups & pills */`, keeping `.up-rm-redeem` animation + `@keyframes` + reduced-motion guard at `L457-461` together) into `usage-groups.css`.
2. **Update Go asset lists and Go tests (locate by symbol/filename after rebase):**
   - `pages.go`: insert `"usage-groups.css"` after `"usage.css"` in `usageStyleFiles` (`:448-452`); insert `"usage-icons.js"` after `"usage.js"`, `"usage-charts-mode.js"` after `"usage-charts.js"`, `"usage-popover-slots-rows.js"` after `"usage-popover-slots.js"`, and `"usage-popover-render.js"` BEFORE `"usage-popover.js"` in `usageScriptFiles` (`:454-466`). (`//go:embed` at `:29` already covers `assets/usage-*.css` and `assets/usage-*.js`.)
   - `asset_source_test.go`: mirror the exact insertions for `"usage.css"` (`:56`) and `"usage.js"` (`:57`).
   - `jank_sourcemap_test.go`: mirror the exact 4 JS insertions in `TestFrameScriptSourceMapSubFiles` (`:184`).
   - (Grounded no-op confirmation: `ide_shell_test.go:101`, `ide_shell_browser_test.go:132`, and `assets_id_heavy_test.go:46,55-56` already read assembled `usage.css` or iterate `usageScriptFiles...` / probe remaining embedded assets and need no edits.)
3. **Update `testdata/asset-source.cjs` and `usage-slots.test.js`:**
   - `testdata/asset-source.cjs:38`: add ONLY `"usage-charts.js": ["usage-charts.js", "usage-charts-mode.js"]`, `"usage-popover-slots.js": ["usage-popover-slots.js", "usage-popover-slots-rows.js"]`, and `"usage-popover.js": ["usage-popover-render.js", "usage-popover.js"]` to `fragments` (do NOT add `"usage.css"` or `"usage.js"`, which are served via `declarations` at `:27-28`).
   - `usage-slots.test.js`:
     - `:611`: replace `fs.readFileSync(path.join(__dirname, 'assets/usage-charts.js'), 'utf8')` with `readAssetSource('wsdashboard', 'usage-charts.js')` (already imported at `:6`, required so Part 2 `setFocus`/`setPreview` load).
     - `:378-390`: extend the order and `< 40,960` B cap assertions to check `['usage-werk.js', 'usage-popover-slots.js', 'usage-popover-slots-rows.js', 'usage-popover-render.js', 'usage-popover.js']`, and check `!includes('function buildSlotPills')` on both `usage-popover-render.js` and `usage-popover.js`.

### Result (4bf511c9) - 2026-12-24

- Split all 5 Wave 2 Usage bundle assets verbatim into 10 LF-only files (`<= 30,720 B` each, zero CR bytes, zero harness tokens in new filenames) in commit `4bf511c9d0a644a60640bdcc758f98a2526140cf` (base `843551a3d7dfe2a979d5c881be584e254b7d70ac`):
  - `usage.js` (17,721 B) + `usage-icons.js` (22,916 B) = 40,637 B (`cmp` exit 0)
  - `usage-charts.js` (24,212 B) + `usage-charts-mode.js` (26,404 B) = 50,616 B (`cmp` exit 0)
  - `usage-popover-slots.js` (22,437 B) + `usage-popover-slots-rows.js` (17,736 B) = 40,173 B (`cmp` exit 0)
  - `usage-popover-render.js` (26,341 B) + `usage-popover.js` (14,550 B) = 40,891 B (`cmp` exit 0)
  - `usage.css` (17,358 B) + `usage-groups.css` (24,018 B) = 41,376 B (`cmp` exit 0)
- Updated `pages.go` (`usageStyleFiles`, `usageScriptFiles`; `//go:embed` at `:29` untouched), `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs` (only non-logical `usage-charts.js`, `usage-popover-slots.js`, `usage-popover.js` added to `fragments`), and `usage-slots.test.js` (`:378-391` order/size/absence checks across all 4 popover fragments; `:612` migrated to `readAssetSource('wsdashboard', 'usage-charts.js')`).
- Guarded files (`.gitattributes`, `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, `pages.go:29`) verified untouched (`git diff --exit-code` exit 0).
- Verification:
  - `gofmt -l` clean; `go vet ./internal/wsdashboard` exit 0.
  - `go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestIDEShell|TestAssetsIDHeavy' ./internal/wsdashboard`: pass (`2.726s`).
  - `go test -timeout 25m ./internal/wsdashboard`: pass (`955.015s`; initial default 10m run hit timeout at `TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds`, which also passed isolated in `6.718s`).
  - `go test ./internal/frontendcontract`: pass (`6.335s`).
  - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: pass (`3.170s`).
  - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: pass (`5.241s`).
  - `go test -tags browser -c -o /dev/null ./internal/wsdashboard`: pass.
  - Node suites `usage-slots.test.js usage-axis.test.js usage-trend.test.js usage.test.js usage-werk.test.js`: 73/75 pass (both edited tests pass; 2 pre-existing `:has(` failures in untouched `usage-token-views.css:372` and `usage-werk.css:162`, confirmed on base `843551a3`).
  - Node suite `usage-render-perf.test.js`: 6/8 pass, matching pre-split baseline on `843551a3` identically.
- Review: `full` review (`correctness`, `fit`, `test`, `performance` — all clamped to `medium` matching worker tier) over `843551a3d7dfe2a979d5c881be584e254b7d70ac..4bf511c9d0a644a60640bdcc758f98a2526140cf` returned **clean** across all 4 lenses with receipts recorded and zero `escalation:` signals.

## Verification

1. **Byte-size, LF-only EOL, and verbatim parity** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 10 output files (`usage.js`, `usage-icons.js`, `usage-charts.js`, `usage-charts-mode.js`, `usage-popover-slots.js`, `usage-popover-slots-rows.js`, `usage-popover-render.js`, `usage-popover.js`, `usage.css`, `usage-groups.css`).
   - Confirm `cmp <(git show "$PRE_SPLIT_SHA:<orig>") <(cat <part1> <part2>)` exits 0 for all 5 pairs (note `usage-popover-render.js` precedes `usage-popover.js`).
   - Confirm `gofmt -l agents-plugin-tool/internal/wsdashboard/pages.go agents-plugin-tool/internal/wsdashboard/asset_source_test.go agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` produces empty output, `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`, and `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsdashboard/pages_script_map.go agents-plugin-tool/internal/wsagent/harness_name_scan_test.go`.
2. **Go suites** (`ws/exec.locked` for full-package runs):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestIDEShell|TestAssetsIDHeavy' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
   - Compile-check `//go:build browser` tests: `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node tests:**
   - Clean expected-pass suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test usage-slots.test.js usage-axis.test.js usage-trend.test.js usage.test.js usage-werk.test.js)`
   - Pre-existing unrelated HEAD-failing suite (compare against the pre-split baseline captured before editing to confirm zero new failures): `(cd agents-plugin-tool/internal/wsdashboard && node --test usage-render-perf.test.js)`.


## Resolution (2026-12-24)

Split 5 Wave 2 usage bundle assets verbatim into 10 LF-only <= 30,720 B fragments with exact concat parity; all Go suites and full 4-lens read-only review cleared.
