---
title: Wave 2 대시보드 Files·Preview 번들 2종 기계적 분할 (preview-region, files)
blocked-by:
  - 261224-refactor-split-dashboard-usage-bundle-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-usage-bundle-wave2: prerequisite (pages.go)
  261210-feat-electron-ctrl-r-card-routing: explicit exclusion of files-dom.js
sage-review-completeness: completed
sage-review-design-reviewed: fda3102a592e5ce5
sage-review-completeness-reviewed: fda3102a592e5ce5
sage-review-design: completed
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Files & Preview Bundles (`preview-region.js`, `files.js`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), two clean no-separator fragments in `previewScriptFiles` (`pages.go:487-493`) and `filesScriptFiles` (`pages.go:495-502`) under `agents-plugin-tool/internal/wsdashboard/assets/` exceed `35 KiB` (`35,840 B`) at baseline `6cb7264b`, are LF-only (`i/lf w/lf attr/text=auto eol=lf`, 0 CR bytes), and are serialized behind `261224-refactor-split-dashboard-usage-bundle-wave2`:

1. `agents-plugin-tool/internal/wsdashboard/assets/preview-region.js` (`48,835 B`, `1,049` lines, LF-only, `pages.go:491` `previewScriptFiles` interior no-sep fragment inside the `preview.js:1`..`preview-edit.js:875` IIFE, joined with `""` at `script_bundles.go:64-68` / `pages_script_map.go:38-41,50`) — cut at `L528/L529` (`L527` `}`, `L528` blank; `L529` `// regionScale is ...`): `25,396 B` (`L1..528`) + `23,439 B` (`L529..1049`) = `48,835 B`.
   - `allowlist.tsv` rows (baseline `6cb7264b`: `267` lines total): `:106` `raf` `regionBind.schedule` (`L473-477` -> **Part 1**, unchanged), `:221` `scroll-listener` `regionListen` (`L469,481-517` -> **Part 1**, unchanged), `:107` `raf` `regionChromeHide` (definition + `requestAnimationFrame` at `L995,1002` -> **Part 2**, relocate filename to `preview-region-scale.js`).
   - Readers: `asset_source_test.go:52`; raw readers `preview_region_capture_test.go:11` (`mustAsset`, extracts `L164-236` -> all Part 1) and `frontend/src/preview-region-wait.test.ts:7` (raw `readFileSync`, slices `regionLiveCapture`..`regionFrameProduce` at `L257-307` -> all Part 1). (`jank_sourcemap_test.go:186` lists only `"preview.js"`, not `preview-region.js`.)
2. `agents-plugin-tool/internal/wsdashboard/assets/files.js` (`43,923 B`, `829` lines, LF-only, `pages.go:497` `filesScriptFiles` no-sep head opening IIFE `(function () {` at `L1`, closed by untouched `files-dom.js:883`, joined with `""` at `pages.go:1082` / `script_bundles.go:65-68`) — cut at `L307/L308` (`L307` `function typeLabels() ...`, `L308` `// arranged is ...`): `16,829 B` (`L1..307`) + `27,094 B` (`L308..829`) = `43,923 B`.
   - `allowlist.tsv` rows: `:261` `scroll-listener-read` `create.shows` (`L174` -> **Part 1**, unchanged), `:103` `raf` `create.reconcileMarks` (`L470` inside `create` `L139` -> **Part 2**, relocate filename to `files-arranged.js`; `frontendcontract/source.go` parses the assembled `filesScriptFiles` unit and preserves the enclosing `create.` scope across fragments).
   - Readers: `asset_source_test.go:53`, `jank_sourcemap_test.go:187`, `testdata/asset-source.cjs:32` (auto-reads `filesScriptFiles` from `pages.go`), `files_browser_test.go:47,106` (`mustAsset(t, "files.js")` -> assembled logical `files.js`, no edit needed), `terminal_page_test.go:61` (assembled, no edit needed), `explorer_cards_browser_test.go:21-23` (assembled, no edit needed), `files_sort_group_browser_test.go:67-70` (`assets.data.FilesScript` -> assembled, no edit needed), `cards_test.go:11,31-34` (assembled), `testdata/files-dblclick-open.test.cjs:4-6`, `testdata/files-mkdir.browser.cjs:6,15`, `testdata/folder-sheet-dock.browser.cjs:9,11,16`, and `frontend-files-dnd.test.js:56-64` (all assembled).

Sibling file `agents-plugin-tool/internal/wsdashboard/assets/files-dom.js` is explicitly excluded from this ticket and deferred behind active `ready/` ticket `261210-feat-electron-ctrl-r-card-routing` per umbrella `261127-refactor-split-oversized-multi-responsibility-files.md:68,79` and settled decision `(7120)`.

`pages.go:29` `//go:embed` already covers `assets/preview.js assets/preview-*.js` and `assets/files.js assets/files-*.js`, so both new fragments embed automatically with zero `//go:embed` glob edits.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim internal no-separator JS fragment splits; assembled `preview.js` and `files.js` bytes, DOM behavior, and runtime APIs remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 2 files verbatim into 2 adjacent `<= 30,720 B` LF-only fragments (`4` output `.js` files total), concatenated with `""` in `previewScriptFiles` and `filesScriptFiles`:
  - `preview-region.js` (`L1..528`, `25,396 B`) + `preview-region-scale.js` (`L529..1049`, `23,439 B`)
  - `files.js` (`L1..307`, `16,829 B`) + `files-arranged.js` (`L308..829`, `27,094 B`)
- **`(7120)` (confirmed, Option a) Exclude `files-dom.js` and defer behind `261210-feat-electron-ctrl-r-card-routing`:** Drop `files-dom.js` from this ticket and record `261210-feat-electron-ctrl-r-card-routing: explicit exclusion of files-dom.js` in `related:`, strictly enforcing the active Wave 2 exclusion contract in `261127-refactor-split-oversized-multi-responsibility-files.md:68,79` and Owner's `(6927)=a`, `(6928)=a` directive. Splitting only `preview-region.js` and `files.js` keeps `testdata/gallery-launch.test.cjs` untouched and keeps the serial `pages.go` chain `usage-bundle -> files-preview -> cards-tracker-rem` completely unblocked by `261210`.
  - *Rejected:* Option (b) keeping `files-dom.js` in this ticket with `blocked-by: [261210-feat-electron-ctrl-r-card-routing]` and reordering the serial chain to `usage-bundle -> cards-tracker-rem -> files-preview`; Option (c) splitting `files-dom.js` ahead of `261210` by superseding `261127`'s active exclusion.
- **Strict `allowlist.tsv` filename-only relocation (2 rows moved, net delta = `0`, total rows unchanged vs `$PRE_SPLIT_SHA`; baseline `6cb7264b` has `267` lines):** Relocate ONLY the filename column on the exact 2 pre-existing rows whose `requestAnimationFrame` site moves to Part 2, leaving rule, symbol, kind, reason, and follow-up columns intact and keeping the other 3 rows on `preview-region.js`/`files.js` (and all 3 `files-dom.js` rows `:102,:215,:259`) untouched:
  - `:103` `files.js` -> `files-arranged.js` (`raf`, `create.reconcileMarks`, `L470`)
  - `:107` `preview-region.js` -> `preview-region-scale.js` (`raf`, `regionChromeHide`, `L995,1002`)
  - Stay unchanged in Part 1: `:106` (`preview-region.js`, `regionBind.schedule`), `:221` (`preview-region.js`, `regionListen`), `:261` (`files.js`, `create.shows`).
- **Preserve `testdata/asset-source.cjs` declaration precedence:**
  - In `testdata/asset-source.cjs:38` `fragments`, add ONLY `"preview-region.js": ["preview-region.js", "preview-region-scale.js"]` — **never** add `"files.js"` or `"preview.js"` to `fragments`, because `fragments[name]` (`:39`) is checked before `declarations` (`:31-32,40`) and would shadow the full `filesScriptFiles` / `previewScriptFiles` bundles.
  - Leave Part-1-only raw readers (`preview_region_capture_test.go:11`, `frontend/src/preview-region-wait.test.ts:7`) untouched (their extracted helpers at `L164-236` and `L257-307` stay strictly in Part 1).
- **Serialized behind Usage bundle split:** `blocked-by: [261224-refactor-split-dashboard-usage-bundle-wave2]` so `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, and `testdata/asset-source.cjs` land serially.
- **Rejected:** Touching `files-dom.js` or `testdata/gallery-launch.test.cjs` (excluded per `(7120)`); adding any new `allowlist.tsv` debt row; adding `"files.js"` or `"preview.js"` to `testdata/asset-source.cjs:38` `fragments` (shadows logical bundle declarations); adding `preview-region-scale.js` to `jank_sourcemap_test.go:186` (which tracks only `"preview.js"`, not `previewScriptFiles` interior parts); introducing harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) in new fragment filenames; editing `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Strict verbatim byte-parity: `cat <part1> <part2>` must equal pre-split bytes (`cmp` exit 0) for both pairs (`preview-region.js` + `preview-region-scale.js`, `files.js` + `files-arranged.js`).
- Every output `.js` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- `internal/frontendcontract/testdata/allowlist.tsv` total row count must remain unchanged vs `$PRE_SPLIT_SHA` (baseline `6cb7264b`: `267` lines; strict filename-only relocation on `:103` and `:107`; `go test ./internal/frontendcontract` passes with zero new debt).
- Do not add `"files.js"` or `"preview.js"` to `testdata/asset-source.cjs:38` `fragments` (logical declarations at `:31-32` assemble `previewScriptFiles` and `filesScriptFiles` automatically from `pages.go`).
- New fragment filenames (`preview-region-scale.js`, `files-arranged.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Do not modify `files-dom.js`, `testdata/gallery-launch.test.cjs`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.
- Rebase onto `develop` after `261224-refactor-split-dashboard-usage-bundle-wave2` lands; locate Go/JS insertion points by filename/symbol rather than fixed baseline line numbers.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/preview-region.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/preview-region-scale.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/files.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/files-arranged.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (update `previewScriptFiles` `:487-493` and `filesScriptFiles` `:495-502`; `//go:embed` at `:29` already covers `assets/preview-*.js` and `assets/files-*.js`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (update expected `"preview.js"` `:52` and `"files.js"` `:53` lists)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (update `TestFrameScriptSourceMapSubFiles` `:187` with `files-arranged.js`)
- `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (relocate filename column only on `:103` and `:107`; zero new rows)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (add non-logical fragment entry for `"preview-region.js"` at `:38`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Explicit Wave 2 exclusion for 261210-feat-electron-ctrl-r-card-routing excludes internal/wsdashboard/assets/files-dom.js until 261210 lands/rebases." — bearing: constrains
- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Result): "Post-Wave-1 byte audit confirmed 0 missed >= 60 KiB Bucket A code files; Wave 2 targets 35-60 KiB files <= 30,720 B under (6927)=a, (6928)=a." — bearing: constrains
- `c29135fd5cbd` (2026-11-29, commit): "Preserved single-IIFE closure semantics by joining filesScriptFiles and cardsScriptFiles with \"\" while retaining \"\\n;\\n\" between standalone modules." — bearing: supports
- `6c0544b38621` (2026-12-08, commit): "Shared classic fragments keep preview.js under its 40 KiB guard." — bearing: supports
- `3a3c59ff53f2` (2026-12-04, commit): "Extracted script assembly helpers (readDashboardSource, readNamedScriptParts) out of pages.go to keep pages.go under its non-exempt file-size ceiling." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 2 JS assets split into 4 fragments plus `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `allowlist.tsv`, `testdata/asset-source.cjs` |
| scope.surface | cross-module | Touches `internal/wsdashboard` assets/tests and `internal/frontendcontract/testdata/allowlist.tsv` |
| scope.new_public_symbol | no | Served `preview.js` and `files.js` bytes, globals, and runtime APIs are byte-for-byte identical |
| scope.new_type_contract | no | Zero HTTP, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing `asset_source_test.go`, `jank_sourcemap_test.go`, `allowlist.tsv`, and `testdata/asset-source.cjs` |
| complexity.reuse_points | confirmed | Extends existing `previewScriptFiles`/`filesScriptFiles` (`pages.go:487-502`), `//go:embed` (`pages.go:29`), `frontendcontract/source.go` bundle scope mapping, and `testdata/asset-source.cjs:38` |
| complexity.side_effect_risk | moderate | Modifies shared `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, `allowlist.tsv`, and single-IIFE `filesScriptFiles`/`previewScriptFiles` fragments |
| risk.correctness | moderate | Preserves single-IIFE open/close (`files.js:1`..untouched `files-dom.js:883`), exact `""` joins, and exact 2-row `allowlist.tsv` filename relocation (`:103,:107`) |
| risk.fit | low | Mechanical Wave 2 split serialized behind Usage bundle; `pages.go:29` `//go:embed` globs already cover both new filenames and `files-dom.js` is cleanly excluded per `(7120)` |
| risk.test | moderate | `go test ./internal/frontendcontract` enforces exact 2-row allowlist relocation; `asset-source.cjs:38` must not shadow logical `files.js`/`preview.js` |
| risk.security_or_contract | moderate | Preserves byte-identical served `preview.js`/`files.js`, zero net new `allowlist.tsv` debt, `TestCommonCodeHasNoHarnessNameBranch`, and `261210` `files-dom.js` exclusion |

## Phases

### Phase 1: Mechanically split preview-region.js and files.js into <= 30 KiB fragments

Before editing any file (after rebasing onto Usage bundle), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for verbatim byte-parity, `allowlist.tsv` row-count parity, and untouched-path checks in `## Verification`.

1. **Split the 2 JS fragments verbatim (LF-only, `<= 30,720 B` each):**
   - `preview-region.js` (`48,835 B`, `1,049` L): retain `L1..528` (`25,396 B`) in `preview-region.js`; move `L529..1049` (`23,439 B`, starting at `// regionScale is ...`) into `preview-region-scale.js`.
   - `files.js` (`43,923 B`, `829` L): retain `L1..307` (`16,829 B`, keeps IIFE open at `L1`) in `files.js`; move `L308..829` (`27,094 B`, starting at `// arranged is ...`) into `files-arranged.js`.
2. **Update Go registries, `allowlist.tsv`, and Go tests (locate by symbol/filename after rebase):**
   - `pages.go`: insert `"preview-region-scale.js"` after `"preview-region.js"` in `previewScriptFiles` (`:487-493`); insert `"files-arranged.js"` after `"files.js"` in `filesScriptFiles` (`:495-502`). (`//go:embed` at `:29` already covers `assets/preview-*.js` and `assets/files-*.js`.)
   - `asset_source_test.go`: mirror the exact 2 insertions for `"preview.js"` (`:52`) and `"files.js"` (`:53`).
   - `jank_sourcemap_test.go`: insert `"files-arranged.js"` after `"files.js"` in `TestFrameScriptSourceMapSubFiles` (`:187`). (Leave `"preview.js"` at `:186` unchanged; `TestFrameScriptSourceMapSubFiles` does not list `previewScriptFiles` interior parts.)
   - `internal/frontendcontract/testdata/allowlist.tsv`: relocate ONLY the filename column on the exact 2 rows whose `requestAnimationFrame` site moved to Part 2 (preserving tab-separated columns and zero net line-count delta vs `$PRE_SPLIT_SHA`):
     - `:103` `internal/wsdashboard/assets/files.js` -> `internal/wsdashboard/assets/files-arranged.js` (`create.reconcileMarks`)
     - `:107` `internal/wsdashboard/assets/preview-region.js` -> `internal/wsdashboard/assets/preview-region-scale.js` (`regionChromeHide`)
     - Keep `:106`, `:221`, `:261` (and all untouched `files-dom.js` rows `:102,:215,:259`) unchanged.
3. **Update `testdata/asset-source.cjs`:**
   - `testdata/asset-source.cjs:38`: add ONLY `"preview-region.js": ["preview-region.js", "preview-region-scale.js"]` to `fragments` (do NOT add `"files.js"` or `"preview.js"`, which are served via `declarations` at `:31-32`).
   - (Grounded no-op confirmation: `preview_region_capture_test.go:11` (`L164-236`) and `frontend/src/preview-region-wait.test.ts:7` (`L257-307`) read Part-1-only helpers and remain green; `files_browser_test.go:47,106`, `terminal_page_test.go:61`, `explorer_cards_browser_test.go:21-23`, `files_sort_group_browser_test.go:67-70`, `cards_test.go:11,31-34`, `testdata/files-dblclick-open.test.cjs:4-6`, `testdata/files-mkdir.browser.cjs:6,15`, `testdata/folder-sheet-dock.browser.cjs:9,11,16`, and `frontend-files-dnd.test.js:56-64` already read assembled logical `files.js`; `testdata/gallery-launch.test.cjs` needs no change because `files-dom.js` is untouched per `(7120)`.)

### Result (7b2faffa14) - 2026-12-24

- Split both Wave 2 targets verbatim (T0 transparent, LF-only, 0 CR bytes, all `<= 30,720 B`, exact zero-separator `cmp` & SHA-256 parity vs `fa5f46436d5934e1894f31069188ff8a133a7532`):
  - `preview-region.js` (`25,396 B`, `L1..528`) + `preview-region-scale.js` (`23,439 B`, `L529..1049`) = `48,835 B` (SHA-256 `c0ecd4902f134bd1c05fe23fe38dfff1a3076f48ca7842910b7d758b9251bb06`).
  - `files.js` (`16,829 B`, `L1..307`, keeps IIFE open) + `files-arranged.js` (`27,094 B`, `L308..829`) = `43,923 B` (SHA-256 `c24f47941d401cbbae96ae921da6e6085a7d9bb1aea80616d669e1f72395ea05`).
- Updated `pages.go` (`previewScriptFiles:506-513`, `filesScriptFiles:515-523`; `//go:embed` at `:29` untouched), `asset_source_test.go:52-53`, `jank_sourcemap_test.go:207` (`files-arranged.js` only; `"preview.js"` untouched), `testdata/asset-source.cjs:40` (non-logical `"preview-region.js"` entry only; logical `"files.js"` and `"preview.js"` declarations preserved), and `internal/frontendcontract/testdata/allowlist.tsv` (filename-only relocation on `:103` `files.js -> files-arranged.js` and `:107` `preview-region.js -> preview-region-scale.js`; total lines unchanged `267 == 267`).
- Guarded/excluded files verified untouched (`git diff --exit-code` exit 0): `.gitattributes`, `pages_script_map.go`, `harness_name_scan_test.go`, `assets/files-dom.js`, `testdata/gallery-launch.test.cjs`.
- Verification:
  - Sizes, 0 CR bytes, `cmp` zero-separator concat parity, `allowlist.tsv` line count (`267 == 267`), `gofmt -l` empty, `go vet ./internal/wsdashboard` exit 0.
  - `go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestTerminalPage|TestCards' ./internal/wsdashboard`: pass (`2.642s`).
  - `go test -timeout 25m -count=1 ./internal/wsdashboard` (`ws/exec.locked`): pass (`899.196s`).
  - `go test -count=1 ./internal/frontendcontract`: pass (`6.101s`).
  - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: pass (`2.725s`).
  - `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: pass (`4.357s`).
  - `go test -tags browser -c -o /dev/null ./internal/wsdashboard`: pass.
  - Node suites `testdata/gallery-launch.test.cjs testdata/files-dblclick-open.test.cjs frontend-files-dnd.test.js`: 63/63 pass.
  - Frontend TS suite `src/preview-region-wait.test.ts`: 9/9 pass.
  - Omitted: opt-in Playwright browser tests (`testdata/files-mkdir.browser.cjs`, `testdata/folder-sheet-dock.browser.cjs`) not run per fast-verification-first policy on this verbatim zero-diff byte-parity split.
- Review: `full` 4-lens read-only review (`correctness`, `fit`, `test`, `performance`, clamped to `medium` matching worker tier) over `fa5f46436d5934e1894f31069188ff8a133a7532..7b2faffa141abe1d4f1d4ae3b68e48e06e14f155` returned **clean** across all 4 lenses with receipts recorded and zero `escalation:` signals:
  - `correctness`: `d73a3a52-01-findings.md`
  - `fit`: `0321142f-01-findings.md`
  - `test`: `0867a456-01-findings.md`
  - `performance`: `df223e34-01-findings.md`

## Verification

1. **Byte-size, LF-only EOL, verbatim parity, and zero-net-debt checks** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 4 output `.js` files (`preview-region.js`, `preview-region-scale.js`, `files.js`, `files-arranged.js`).
   - Confirm `cmp <(git show "$PRE_SPLIT_SHA:<orig>") <(cat <part1> <part2>)` exits 0 for both pairs.
   - Confirm `wc -l agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` equals `git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv" | wc -l` (zero net row delta; baseline `6cb7264b`: `267` lines), `gofmt -l agents-plugin-tool/internal/wsdashboard/pages.go agents-plugin-tool/internal/wsdashboard/asset_source_test.go agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` produces empty output, `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`, and `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/wsdashboard/pages_script_map.go agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/assets/files-dom.js agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs`.
2. **Go suites** (`ws/exec.locked` for full-package runs):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestTerminalPage|TestCards' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
   - Compile-check `//go:build browser` tests (covers `preview_region_capture_test.go`, `files_browser_test.go`, `explorer_cards_browser_test.go`, `files_sort_group_browser_test.go`): `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node & Frontend TS unit tests:**
   - `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/gallery-launch.test.cjs testdata/files-dblclick-open.test.cjs frontend-files-dnd.test.js)`
   - `(cd agents-plugin-tool/frontend && node --test src/preview-region-wait.test.ts)`
   - Opt-in Playwright browser tests (`testdata/files-mkdir.browser.cjs`, `testdata/folder-sheet-dock.browser.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit omission.


## Resolution (2026-12-24)

Split Wave 2 preview-region.js and files.js verbatim into 4 LF-only <= 30,720 B fragments with exact zero-separator concat parity; excluded files-dom.js untouched; all Go/Node/TS checks and 4-lens read-only review cleared.
