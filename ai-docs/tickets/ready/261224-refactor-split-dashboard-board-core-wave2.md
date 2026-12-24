---
title: Wave 2 대시보드 보드 코어 프래그먼트 JS 5종 기계적 분할 (board·board-json·staging·stub·gesture)
blocked-by:
  - 261224-refactor-split-dashboard-core-shell-scenery-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-core-shell-scenery-wave2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 427ab30f8b5cef08
sage-review-completeness-reviewed: 427ab30f8b5cef08
---

# Wave 2 Mechanical Split: Dashboard Board Core Fragments (`board`, `board-json`, `board-staging`, `board-stub`, `board-gesture`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), five cohesive oversized no-separator fragments inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:65-75`, joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`55acc5889b`) and are all LF-only (0 CR bytes, trailing LF). All five appear **exclusively** in `dashboardScriptFiles` (**0 hits** in `script_bundles.go` standalone slices, `frame_assets.go`, or `companion_rig_studio.go`), are automatically embedded by `pages.go:29` (`assets/dashboard-*.js`), and can all be split 2-way verbatim with every file `<= 30,720 B` and **zero `allowlist.tsv` edits** (all 7 allowlisted sites stay in their exact original filenames):

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js` (`40,780 B`, `713` lines, UTF-8, LF-only, `pages.go:65`; `allowlist.tsv:54` `raf` `queueSwapDot` at `L462..468` `L467`).
   - Verified verbatim seam: **`L428/L429`** (before `// --- board morph: unchanged topics...` `L429`) placing the new sibling **before** the original file: `dashboard-board-swap.js` (`L1..428`, `24,372 B`) + `dashboard-board.js` (`L429..713`, `16,408 B`) = `40,780 B`.
   - Keeps `allowlist.tsv:54` (`queueSwapDot`), `devassets_heavy_test.go:70`, `devassets_test.go:216`, `selection_composer_test.go:296` (`boardSeen`/`boardOwn`/`boardChanges` `L440-442`), and `testdata/conv-closed-batch.test.cjs:34` (`morphBoard` `L503-687`) intact, and both halves parse cleanly under standalone `new vm.Script(...)` for `testdata/loaf-phase4-assets.test.cjs:5,19`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js` (`50,540 B`, `893` lines, ASCII, LF-only, `pages.go:66`; 0 `allowlist.tsv` rows).
   - Verified verbatim seam: **`L455/L456`** (before `function boardJsonReorder(el, order)` `L456`): `dashboard-board-json.js` (`L1..455`, `24,992 B`) + `dashboard-board-json-apply.js` (`L456..893`, `25,548 B`) = `50,540 B`.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js` (`42,475 B`, `812` lines, ASCII, LF-only, `pages.go:69`; 4 `allowlist.tsv` rows: `:49` `boardHoldIndicators` `L735`, `:50` `boardHoldIndicators.n.wbHoldNudge` `L736`, `:51` `boardScheduleFlushViewed` `L756`, `:52` `frameShow` `L242`).
   - Verified verbatim seam: **`L235/L236`** (before `// frameShow reveals pending frame` `L236`; replacing draft `L414/L415`, which split `frameShow` from `boardHoldIndicators`/`boardScheduleFlushViewed` and forced 3 `allowlist.tsv` edits!) placing the new sibling **before** the original file: `dashboard-board-staging-keep.js` (`L1..235`, `12,950 B`) + `dashboard-board-staging.js` (`L236..812`, `29,525 B`) = `42,475 B`. Keeps all 4 `allowlist.tsv` rows (`:49-52`), `selection_composer_test.go:296` (`boardFlushViewed` `L761`), and `frontend-stream-message.test.js:10` (`boardKeep` `L285`) intact.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js` (`35,927 B`, `694` lines, ASCII, LF-only, `pages.go:74`; `allowlist.tsv:53` `raf` `stubYield` at `L59..62` `L60`).
   - Verified verbatim seam: **`L364/L365`** (before `function stubFill(t, board)` `L365`): `dashboard-board-stub.js` (`L1..364`, `19,391 B`, keeping `allowlist.tsv:53`) + `dashboard-board-stub-fill.js` (`L365..694`, `16,536 B`) = `35,927 B`.
5. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js` (`44,068 B`, `840` lines, ASCII, LF-only, `pages.go:75`; `allowlist.tsv:147` `post-write-read` `flush` at `L366..414` `L403`).
   - Verified verbatim seam: **`L414/L415`** (before `function measureFrame()` `L415`): `dashboard-board-gesture.js` (`L1..414`, `20,453 B`, keeping `allowlist.tsv:147` AND `testdata/composite-classify.cjs:96` `GESTURE_LOOP` `flush()` call-stack match) + `dashboard-board-gesture-frame.js` (`L415..840`, `23,615 B`) = `44,068 B`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles`; assembled `dashboard.js` bytes and all whiteboard/board rendering, JSON patching, staging, stub, and scroll-gesture contracts remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 5 files verbatim into 2 adjacent LF-only fragments (`10` output `.js` files total, each strictly `<= 30,720 B`), registered immediately adjacent in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs`, with **zero `allowlist.tsv` edits**.
- **`(7142)` (auto-confirmed technical) Concrete zero-allowlist-edit verbatim seams, `before`-parent ordering for `board`/`staging`, and exhaustive Go/Node/TS reader migration:**
  - Place `dashboard-board-swap.js` (`L1..428`, `24,372 B`) **before** `dashboard-board.js` (`L429..713`, `16,408 B`) so `allowlist.tsv:54` (`queueSwapDot` `L467`), `devassets_heavy_test.go:70`, `devassets_test.go:216`, `selection_composer_test.go:296`, and `testdata/conv-closed-batch.test.cjs:34` stay intact and both halves parse standalone in `testdata/loaf-phase4-assets.test.cjs:19`.
  - Split `dashboard-board-json.js` (`L1..455`, `24,992 B`) + `dashboard-board-json-apply.js` (`L456..893`, `25,548 B`) at `boardJsonReorder`.
  - Place `dashboard-board-staging-keep.js` (`L1..235`, `12,950 B`) **before** `dashboard-board-staging.js` (`L236..812`, `29,525 B`) at `L235/L236` (over draft `L414/L415`, which broke `frameShow` vs `boardHoldIndicators`/`boardScheduleFlushViewed` across files) so all 4 `allowlist.tsv` rows (`:49-52`) remain in `dashboard-board-staging.js` with zero allowlist churn.
  - Split `dashboard-board-stub.js` (`L1..364`, `19,391 B`, keeping `allowlist.tsv:53`) + `dashboard-board-stub-fill.js` (`L365..694`, `16,536 B`) at `stubFill`.
  - Split `dashboard-board-gesture.js` (`L1..414`, `20,453 B`, keeping `allowlist.tsv:147` and `composite-classify.cjs:96` `GESTURE_LOOP`) + `dashboard-board-gesture-frame.js` (`L415..840`, `23,615 B`) at `measureFrame`, and add `dashboard-board-gesture-frame.js` to `testdata/composite-budget.browser.cjs:62` `DEFERRED` alongside `dashboard-board-gesture.js`.
  - Register all 5 logical keys in `testdata/asset-source.cjs:39` (transparently covering 34 existing `readAssetSource` callers across `wsdashboard` and `wswhiteboard/history_range_click.test.cjs:361`), update `frontend-loaf-phase1.test.js:9-13` `splitDashboardAssets` map for `WS_LOAF_BASE` fallback, add `dashboard-board-swap.js` to `testdata/loaf-phase4-assets.test.cjs:5`, and migrate all 17 direct raw Node/TS/budget test readers listed in `## Affected Files`.
- **Serialized on `pages.go` axis:** Blocked by `261224-refactor-split-dashboard-core-shell-scenery-wave2`.
- **Rejected:** Splitting `dashboard-board-staging.js` at `L414/L415` (forces 3 `allowlist.tsv` edits); adding new IIFE wrappers inside no-sep fragments that break outer closure variable sharing; editing `allowlist.tsv`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): verbatim `""`-concatenated byte parity verified via `cmp` against pre-split originals for all 5 files.
- Every resulting `.js` file (all 10 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (all 7 rows `:49-54,:147` stay in their original filenames; verify `go test ./internal/frontendcontract`).
- New filenames (`dashboard-board-swap.js`, `dashboard-board-json-apply.js`, `dashboard-board-staging-keep.js`, `dashboard-board-stub-fill.js`, `dashboard-board-gesture-frame.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`); verify `TestCommonCodeHasNoHarnessNameBranch` with zero `harness_name_scan_test.go` edits.
- Do not modify `.gitattributes`, `allowlist.tsv`, or `harness_name_scan_test.go`.
- Cited line numbers reflect baseline `55acc5889b`; rebase onto `develop` after `261224-refactor-split-dashboard-core-shell-scenery-wave2` lands and locate insertion points in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` by filename/symbol.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-swap.js` (add) + `dashboard-board.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js` (modify) + `dashboard-board-json-apply.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging-keep.js` (add) + `dashboard-board-staging.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js` (modify) + `dashboard-board-stub-fill.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js` (modify) + `dashboard-board-gesture-frame.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles` at `:65,:66,:69,:74,:75`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`dashboardScriptFiles` order at `:46`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:39` `fragments` map for all 5 logical names)
- Direct raw TypeScript test readers (2 files -> `createRequire(import.meta.url)` to `testdata/asset-source.cjs`):
  - `agents-plugin-tool/frontend/src/board-json/board-json.test.ts` (`:419`)
  - `agents-plugin-tool/frontend/src/board-json/patch.test.ts` (`:1225`)
- Direct raw Node/browser test & budget readers (15 files):
  - `agents-plugin-tool/internal/wsdashboard/frontend-interaction.test.js` (`:114` -> `readAssetSource('wsdashboard', 'dashboard-board.js')`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-rail-layout.test.js` (`:41` -> `readAssetSource('wsdashboard', 'dashboard-board.js')`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-mockup-idle.test.js` (`:122` -> `readAssetSource('wsdashboard', 'dashboard-board-staging.js')`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-stream-message.test.js` (`:10` -> `readAssetSource('wsdashboard', 'dashboard-board-staging.js')`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js` (`:9-13` `splitDashboardAssets` map for `WS_LOAF_BASE` git-show fallback)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-export-handoff.test.cjs` (`:377,:380-381` -> `dashboard-board.js`, `dashboard-board-staging.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-reading-store.test.cjs` (`:37` -> `dashboard-board-gesture.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (`:41-52,:118-119,:169,:230,:232` -> route `dashboard-board-gesture.js`, `dashboard-board.js`, `dashboard-board-staging.js`, `dashboard-board-stub.js` through `readAssetSource` with `WS_BOARD_NAV_ASSETS` overlay fallback matching `VIRTUAL_PARTS` at `:41-50`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs` (`:1214` -> `dashboard-board-json.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize-r3.test.cjs` (`:292` -> `dashboard-board-stub.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/loaf-hotfix.test.cjs` (`:30` -> `dashboard-board-stub.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs` (`:5` add `'dashboard-board-swap.js'` alongside `'dashboard-board.js'`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/panelcard.test.cjs` (`:14,:16` -> `dashboard-board.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/stream-region-tasks.test.cjs` (`:95` -> `dashboard-board.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs` (`:62` add `'wsdashboard/assets/dashboard-board-gesture-frame.js'` to `DEFERRED`)
- Verified unchanged (no edits required): `devassets_heavy_test.go:70`, `devassets_test.go:216`, `selection_composer_test.go:296`, `jank_sourcemap_test.go`, `testdata/conv-closed-batch.test.cjs:34`, `testdata/composite-classify.cjs:96`, `testdata/jank-recorder.test.cjs:229,281,300` (synthetic string fixture), `allowlist.tsv`, `harness_name_scan_test.go`, plus 34 existing `readAssetSource` callers (including `internal/wswhiteboard/history_range_click.test.cjs:361`, `testdata/board-scroll-update-boundary.test.cjs:766`, `testdata/board-scroll-update-harness.cjs:173`, `testdata/board-viewport-model.test.cjs:98`, `testdata/board-scroll-stability.test.cjs:13`, `testdata/gallery-unheld-asks.test.cjs:13`, `frontend-loaf-phase2-contracts-{1,2}.cjs`).

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `df20ce0d3677` (2026-11-29, commit): "Split `dashboard-board.js` into contiguous single-IIFE fragments in `dashboardScriptFiles` keeping leading fragment contracts intact for `devassets_test.go` and `jank-recorder.test.cjs`." — bearing: supports
- `10622aeb7a5e` (2026-12-18, commit): "Preserve Overview keyed board JSON integration in `dashboard-board-json.js` without changing exported API or test behavior." — bearing: constrains
- `1916a53af8f2` (2026-12-10, commit): "Retain node-canonical board representation across staging, owner snapshots, stub hydration, and overview readers." — bearing: constrains
- `1eca686f2c02` (2026-12-24, commit): "All Wave 2 verbatim fragments `<= 30,720 B`, LF-only, byte-identical concatenation, zero `allowlist.tsv` or `harness_name_scan_test.go` edits." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 board core fragments split into 10 files plus pages.go, asset_source_test.go, testdata/asset-source.cjs, 2 frontend TS tests, and 15 direct Node/browser test files |
| scope.surface | internal | Verbatim no-separator fragments inside dashboardScriptFiles; assembled dashboard.js bytes and board/JSON/staging/stub/gesture behavior remain byte-identical |
| scope.new_public_symbol | no | Zero new public or global symbols; verbatim split of existing outer-IIFE fragments |
| scope.new_type_contract | no | Zero HTTP, MCP, store, board JSON schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, testdata/asset-source.cjs, 2 frontend/src/board-json TS tests, and 15 direct Node/browser test files |
| complexity.reuse_points | confirmed | Reuses established dashboardScriptFiles verbatim fragment split pattern (df20ce0d3677, 1eca686f2c02), pages.go#L29 assets/dashboard-*.js glob, and testdata/asset-source.cjs#L39 fragments map |
| complexity.side_effect_risk | moderate | Touches 5 high-traffic board core files in pages.go, asset_source_test.go, testdata/asset-source.cjs, 2 TS suites, and 15 direct Node/browser files |
| risk.correctness | moderate | Preserving exact verbatim byte parity, before-parent ordering for board/staging allowlist retention, standalone vm.Script parseability for loaf-phase4-assets.test.cjs:19, and GESTURE_LOOP stack classification |
| risk.fit | low | Follows settled Wave 2 dashboardScriptFiles verbatim fragment split pattern serialized behind 261224-refactor-split-dashboard-core-shell-scenery-wave2 |
| risk.test | moderate | 17 direct raw test/harness readers (15 Node/browser + 2 frontend TS) plus 34 indirect readAssetSource callers including wswhiteboard/history_range_click.test.cjs |
| risk.security_or_contract | moderate | Retains all 7 allowlist.tsv rows (:49-54,:147) in original filenames with zero allowlist edits, compact sourcemap <= 500,000 B (jank_sourcemap_test.go:326), and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split the 5 Dashboard Board Core JS fragments into <= 30 KiB files

Before editing any file (after rebasing onto `261224-refactor-split-dashboard-core-shell-scenery-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for `cmp` parity and untouched-file checks.

1. **Split all 5 JS files verbatim into `10` adjacent LF-only `<= 30,720 B` fragments per `(7142)`:**
   - `dashboard-board-swap.js` (`L1..428`, `24,372 B`) + `dashboard-board.js` (`L429..713`, `16,408 B`, from `// --- board morph` `L429`, keeping `allowlist.tsv:54`).
   - `dashboard-board-json.js` (`L1..455`, `24,992 B`) + `dashboard-board-json-apply.js` (`L456..893`, `25,548 B`, from `function boardJsonReorder` `L456`).
   - `dashboard-board-staging-keep.js` (`L1..235`, `12,950 B`) + `dashboard-board-staging.js` (`L236..812`, `29,525 B`, from `// frameShow reveals` `L236`, keeping `allowlist.tsv:49-52`).
   - `dashboard-board-stub.js` (`L1..364`, `19,391 B`, keeping `allowlist.tsv:53`) + `dashboard-board-stub-fill.js` (`L365..694`, `16,536 B`, from `function stubFill` `L365`).
   - `dashboard-board-gesture.js` (`L1..414`, `20,453 B`, keeping `allowlist.tsv:147` and `composite-classify.cjs:96` `GESTURE_LOOP`) + `dashboard-board-gesture-frame.js` (`L415..840`, `23,615 B`, from `function measureFrame` `L415`).
2. **Register new fragments in Go (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert each sibling at its exact adjacent position in `dashboardScriptFiles` (`dashboard-board-swap.js` BEFORE `dashboard-board.js`, `dashboard-board-json-apply.js` AFTER `dashboard-board-json.js`, `dashboard-board-staging-keep.js` BEFORE `dashboard-board-staging.js`, `dashboard-board-stub-fill.js` AFTER `dashboard-board-stub.js`, `dashboard-board-gesture-frame.js` AFTER `dashboard-board-gesture.js`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror all 5 insertions in `TestDashboardAssetSourceAssembly` (`:46`).
3. **Register in `testdata/asset-source.cjs:39` & migrate all 17 direct Node/TS/budget readers:**
   - Add all 5 ordered pairs to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"dashboard-board.js": ["dashboard-board-swap.js", "dashboard-board.js"]`
     - `"dashboard-board-json.js": ["dashboard-board-json.js", "dashboard-board-json-apply.js"]`
     - `"dashboard-board-staging.js": ["dashboard-board-staging-keep.js", "dashboard-board-staging.js"]`
     - `"dashboard-board-stub.js": ["dashboard-board-stub.js", "dashboard-board-stub-fill.js"]`
     - `"dashboard-board-gesture.js": ["dashboard-board-gesture.js", "dashboard-board-gesture-frame.js"]`
   - Migrate the 2 frontend TS tests (`frontend/src/board-json/board-json.test.ts:419`, `frontend/src/board-json/patch.test.ts:1225`) via `createRequire(import.meta.url)` to `readAssetSource("wsdashboard", "dashboard-board-json.js")`.
   - Migrate all 15 direct Node/browser/budget files listed in `## Affected Files` (`frontend-interaction.test.js`, `frontend-rail-layout.test.js`, `frontend-mockup-idle.test.js`, `frontend-stream-message.test.js`, `frontend-loaf-phase1.test.js`, `testdata/{board-export-handoff,board-reading-store,board-scroll-update-boundary-fixture,board-stub,board-virtualize-r3,loaf-hotfix,loaf-phase4-assets,panelcard,stream-region-tasks}.*`, `testdata/composite-budget.browser.cjs:62`).

## Verification

1. **Byte-size, LF-only EOL, verbatim `cmp` parity, syntax, and untouched-file guards** against `PRE_SPLIT_SHA`:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 10 `.js` files.
   - Verify exact byte parity (`cmp`) of `cat part1 part2` vs `git show "$PRE_SPLIT_SHA":<original>` for all 5 logical files, and syntax check on assembled `dashboard.js` bundle (`testdata/loaf-phase4-assets.test.cjs` checks standalone parse of `dashboard-board-swap.js` + `dashboard-board.js` AND full assembled `dashboard.js`).
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go`.
2. **Go suites** (`ws/exec.locked` for full/multi-package runs per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard ./internal/wswhiteboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSource|TestAssembleDashboardScriptsUTF16SourceMap|TestScriptLineStartMetadata|TestDevAssets|TestSelectionComposer' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
3. **Node, TypeScript & opt-in browser suites:**
   - Pure-Node suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-interaction.test.js frontend-rail-layout.test.js frontend-mockup-idle.test.js frontend-stream-message.test.js frontend-loaf-phase1.test.js testdata/board-export-handoff.test.cjs testdata/board-reading-store.test.cjs testdata/board-scroll-update-boundary.test.cjs testdata/board-stub.test.cjs testdata/board-virtualize-r3.test.cjs testdata/conv-closed-batch.test.cjs testdata/loaf-hotfix.test.cjs testdata/loaf-phase4-assets.test.cjs testdata/panelcard.test.cjs testdata/stream-region-tasks.test.cjs testdata/board-anchor.test.cjs testdata/board-scroll-stability.test.cjs testdata/board-viewport-model.test.cjs testdata/gallery-unheld-asks.test.cjs testdata/notifications.test.cjs testdata/wbupdate-virtualstore-perf.test.cjs)` and `(cd agents-plugin-tool/internal/wswhiteboard && node --test history_range_click.test.cjs)`.
   - Frontend TS tests (`agents-plugin-tool/frontend/package.json:8`): `(cd agents-plugin-tool/frontend && node --test src/board-json/board-json.test.ts src/board-json/patch.test.ts)`
   - Opt-in Playwright browser tests (`testdata/composite-budget.browser.cjs`, `testdata/board-*.browser.cjs`, `testdata/overview-translucent-overlay.browser.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit opt-in omission.
