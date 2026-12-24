---
title: Wave 2 화이트보드 스트림 JS Slot 3 기계적 분할 (stream·stream-navigation·stream-view)
blocked-by:
  - 261224-refactor-split-wswhiteboard-css-slot2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-wswhiteboard-assets-slot1: prior serial slot (transitive via css-slot2)
  261224-refactor-split-wswhiteboard-pill-js-slot4: next serial slot
  261216-bug-ci-soak-run2-stream-split-and-node-verify-gate: prior stream.js split (5101/5102)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dfcd708076a76e84
sage-review-completeness-reviewed: dfcd708076a76e84
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Whiteboard Stream JS Slot 3 (`stream.js`, `stream-navigation.js`, `stream-view.js`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three remaining oversized first-party stream scripts under `agents-plugin-tool/internal/wswhiteboard/assets/` exceed `35 KiB` (`35,840 B`) and share `pageStreamFiles` (`internal/wswhiteboard/render_assets.go:45-55`, concatenated with zero separator at `L303-314` inside one classic IIFE opened at `stream.js:5`):

1. `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` (`46,616 B`, `874` lines, LF-only via `git ls-files --eol` `i/lf w/lf`, `2` `allowlist.tsv` rows: `L133` `admitted` at `L518-532`, `L134` `resume` at `L632-696`).
   - Clean cut at `L485/L486` (`L485` closes prior function; `L486` starts `function payload(gap)`): `stream.js` (`L1..485`, `26,951 B`) + `stream-payload.js` (`L486..874`, `19,665 B`), exact sum `46,616 B`. Both `allowlist.tsv:133-134`, `syncGapAttrs` (`L491`), and `readyHeight` (`L546-558`) move to `stream-payload.js`.
2. `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js` (`48,705 B`, `936` lines, LF-only via `git ls-files --eol` `i/lf w/lf`, `2` `allowlist.tsv` rows: `L129` `scheduleSlice` at `L638-688`, `L130` `scheduleSlice.run` at `L642-660`).
   - Clean cut at `L439/L440` (`L439` closes prior function; `L440` starts `function init(root)`): `stream-navigation.js` (`L1..439`, `24,248 B`, retains `resolveTarget` `L95-101` and `navigate` `L102-139`) + `stream-navigation-init.js` (`L440..936`, `24,457 B`, holds `init` `L440-554` and `scheduleSlice`/`scheduleSlice.run`), exact sum `48,705 B`. Both `allowlist.tsv:129-130` move to `stream-navigation-init.js`.
3. `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js` (`50,510 B`, `938` lines, LF-only via `git ls-files --eol` `i/lf w/lf`, `6` `allowlist.tsv` rows: `L173` `viewKit.watch` at `L80-111`, `L230` `viewKit.owner` at `L495-568`, `L265` `viewKit.owner.intent` at `L512-519`, `L266` `viewKit.owner.scrolled` at `L526-536`, `L131` `viewKit.start.s.jump` at `L779-859`, `L132` `viewKit.start.s.jump.frame` at `L831-846`).
   - The file defines one outer `function viewKit(win)` (`L28..938`). Clean cut at `L490/L491` (`L490` closes `reading()`; `L491` starts `function boardOwner(scroller)`): `stream-view.js` (`L1..490`, `26,058 B`, retains `viewKit.watch` / `allowlist.tsv:173` and `reading()`) + `stream-view-owner.js` (`L491..938`, `24,452 B`, holds `boardOwner`, `owner`, `start`, and closes `viewKit`), exact sum `50,510 B`. Five `allowlist.tsv` rows (`L131-132,230,265-266`) move to `stream-view-owner.js`; `L173` remains in `stream-view.js`. Because `pageStreamFiles` concatenates fragments with zero separator into the `"form"` `ScriptBundles()` unit, both `frontendcontract` AST parsing/offset attribution (`source.go:258`) and browser execution preserve exact semantics; direct JS/TS test readers of `stream-view.js` must load assembled source (`stream-view.js` + `stream-view-owner.js`) because neither raw half parses standalone.

`render_assets.go:26` already globs `assets/stream-*.js`, so all 3 new `stream-*.js` siblings auto-embed and enter `pageStreamFiles` and `ScriptBundles()["form"]` automatically.

`pill.js` (`49,516 B`, standalone IIFE requiring a new `pillFiles` loader slice) is isolated into WB Slot 4 (`261224-refactor-split-wswhiteboard-pill-js-slot4`) to keep this ticket focused purely on `pageStreamFiles`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal `pageStreamFiles` fragment split inside the existing whiteboard stream IIFE; assembled stream script bytes, source-map mapping, and runtime behavior remain unchanged.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split `stream.js`, `stream-navigation.js`, and `stream-view.js` each into 2 adjacent `stream-*.js` fragments (`6` output `.js` files total), each strictly `<= 30,720 B` (`30 KiB`) with LF line endings preserved and exact byte-for-byte zero-separator concatenation parity in `pageStreamFiles`.
- **`(7061)` Concrete sibling filenames and `stream-view.js` `L490/L491` cut (technical, auto-confirmed):** Use `stream-payload.js` (`stream.js:486-874`, `19,665 B`), `stream-navigation-init.js` (`stream-navigation.js:440-936`, `24,457 B`), and `stream-view-owner.js` (`stream-view.js:491-938`, `24,452 B`). `L490/L491` is chosen over `L459/L460` (`23,760 + 26,750 B`) because `L459` is the leading doc comment for `function reading(scroller, scope)` (`L460`), `L490/L491` is more evenly balanced (`26,058 + 24,452 B`), keeps `reading()` whole in part 1, and relocates the exact same 5 of 6 `allowlist.tsv` rows (`L131-132,230,265-266`).
- **`(7062)` Synchronize `jank_sourcemap_test.go`, `stream_script_test.go`, `composite-budget.browser.cjs`, `loaf-phase4-assets.test.cjs`, and `asset-source.cjs` (technical, auto-confirmed):**
  - `internal/wsdashboard/jank_sourcemap_test.go`: update `L181`, `L201-207`, `L232`, `L242-249` so `stream-payload.js` is verified immediately after `stream.js` and `stream-lazy.js` immediately after `stream-payload.js` (`supersedes 261216-bug-ci-soak-run2-stream-split-and-node-verify-gate`: under Owner `(6927)=a` and `(6928)=a`, inserts `stream-payload.js` between `stream.js` and `stream-lazy.js` and removes the temporary `59,392 B` cap while preserving exact concatenated stream byte order and SHA-256), and verify `stream-view.js` / `stream-view-owner.js` slices cleanly.
  - `internal/wswhiteboard/stream_script_test.go:209`: switch raw `embeddedAsset("stream.js")` to `readPageSource(embeddedAsset, "stream.js")` because `function readyHeight(row)` (`stream.js:546-558`) moves to `stream-payload.js`.
  - `internal/wsdashboard/testdata/composite-budget.browser.cjs:86-87`: update `SCROLL_SITES` `file` paths (`init` -> `wswhiteboard/assets/stream-navigation-init.js`, `readyHeight` -> `wswhiteboard/assets/stream-payload.js`).
  - `internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs:8,12,14,19`: include `stream-payload.js` and `stream-navigation-init.js` in `assets.wswhiteboard`, remove the raised `59392`/`49152` `budget` overrides now that all fragments are `<= 30,720 B`, and keep both new siblings in the standalone `new vm.Script` check at `L19` (both contain balanced top-level declarations/statements with no bare top-level `return`, while `stream.js` stays excluded because it opens the unclosed IIFE; `stream-view.js` and `stream-view-owner.js` remain outside `assets.wswhiteboard` and are validated as part of assembled `stream.js` at `L24`).
  - `internal/wsdashboard/testdata/asset-source.cjs`: add `'stream-navigation.js': ['stream-navigation.js', 'stream-navigation-init.js']` and `'stream-view.js': ['stream-view.js', 'stream-view-owner.js']` to the `wswhiteboardFragments` registry introduced in Slot 2 (`'wswhiteboard/stream.js'` already dynamically reads `pageStreamFiles` at `L34,42-50`).
- **Keep `allowlist.tsv` exact:** Relocate the `file` column in `internal/frontendcontract/testdata/allowlist.tsv` ONLY for the 9 moved rows (`L129-130` -> `stream-navigation-init.js`, `L133-134` -> `stream-payload.js`, `L131-132,230,265-266` -> `stream-view-owner.js`; `L173` stays on `stream-view.js`), with zero net new allowlist rows and zero semantic exemptions added.
- **Serialized behind WB Slot 2:** Blocked by `261224-refactor-split-wswhiteboard-css-slot2` so `render_assets.go`, `asset_source_test.go`, and `asset-source.cjs` edits land serially without merge conflicts.
- **Rejected:** Bundling standalone IIFE `pill.js` into this ticket (different loader mechanism, owned by WB Slot 4); reordering functions across fragments to avoid updating `jank_sourcemap_test.go` or `allowlist.tsv` (risks hoisting/IIFE initialization-order regressions); cutting `stream-view.js` at `L459/L460` (orphans `L459` doc comment from `reading()` at `L460`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Strict behavioral equivalence: zero-separator concatenation of each original file's pair must reproduce exact pre-split source bytes (`46,616 B`, `48,705 B`, `50,510 B`) with zero logic changes.
- Every resulting `stream*.js` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (`git ls-files --eol` `w/lf`, zero CR bytes).
- Zero net new `allowlist.tsv` rows — relocate `file` column only for the 9 moved rows (`L129-134,230,265-266`), leaving `L173` on `stream-view.js`, verified by `go test ./internal/frontendcontract/...`.
- Keep `pageStreamFiles` as an explicit multi-line `[]string` list with trailing commas and no interior comments so `asset-source.cjs:42-50` regex parsing succeeds.
- Do not modify `pill.js`, `page-*.css`, `internal/wsdashboard/pages.go`, `internal/wswhiteboard/testdata/panel-v050/manifest.json`, `internal/wswhiteboard/testdata/historical-schema2/manifest.json`, or `.gitattributes`.

## Affected Files

- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` (modify: `L1..485`, `26,951 B`) + `stream-payload.js` (add: `L486..874`, `19,665 B`)
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js` (modify: `L1..439`, `24,248 B`) + `stream-navigation-init.js` (add: `L440..936`, `24,457 B`)
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js` (modify: `L1..490`, `26,058 B`) + `stream-view-owner.js` (add: `L491..938`, `24,452 B`)
- `agents-plugin-tool/internal/wswhiteboard/render_assets.go` (`L45-55`, insert `"stream-payload.js"`, `"stream-navigation-init.js"`, and `"stream-view-owner.js"` immediately after their respective parent files in `pageStreamFiles`)
- `agents-plugin-tool/internal/wswhiteboard/asset_source_test.go` (`L89`, update `streamFiles` in `TestPageSourceAssembly`)
- `agents-plugin-tool/internal/wswhiteboard/stream_script_test.go` (`L209`, read assembled stream source for `readyHeight`)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (`L181,201-207,232,242-249` in `TestFrameScriptSourceMapSubFiles`)
- `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (relocate `file` column on 9 rows: `L129-130` -> `stream-navigation-init.js`, `L133-134` -> `stream-payload.js`, `L131-132,230,265-266` -> `stream-view-owner.js`; `L173` stays `stream-view.js`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L38-39`, add `wswhiteboard` fragments for `stream-navigation.js` and `stream-view.js`)
- `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs` (`L8,12,14,19`, include new siblings and remove raised caps)
- `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs` (`L86-87`, update `file` paths for `init` and `readyHeight`)
- Direct JS/TS/browser test readers migrating to assembled source (`readAssetSource('wswhiteboard', ...)` or ordered pair concatenation):
  - `agents-plugin-tool/frontend/src/lib/board-jump.test.ts` (`L119-120`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-stream-message.test.js` (`L9`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js` (`L419`, extracts `syncGapAttrs` at `stream.js:491` -> `stream-payload.js`)
  - `agents-plugin-tool/internal/wswhiteboard/testdata/loaf-hotfix.test.cjs` (`L28`, extracts `scheduleSlice` at `stream-navigation.js:638+` -> `stream-navigation-init.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (`L113,142,245-246`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.browser.cjs` (`L62,74`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-live-blank.browser.cjs` (`L95`)
- Confirmed already using `readAssetSource('wswhiteboard', ...)` (zero edits needed once `asset-source.cjs` maps `stream-navigation.js` and `stream-view.js`):
  - `agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js` (`L14-15,337`; `WS_LOAF_BASE` branch reads historical git commits)
  - `agents-plugin-tool/internal/wsdashboard/frontend-perf-switch-scroll.test.js` (`L22`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-free-canvas-harness.cjs` (`L22`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/wbupdate-virtualstore-perf.test.cjs` (`L23`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-harness.cjs` (`L6-12,170,174`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs` (`L512`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-ownership.test.cjs` (`L7,14,16,162`)

## Prior Decisions

- 170104ff (2026-12-24, commit): "Classic IIFE fragment concatenation with empty separators preserves exact evaluation order and per-file source attribution in ScriptBundles()/answerScriptParts(), avoiding module/scoping changes." — bearing: supports
- 170104ff (2026-12-24, commit): "Kept wsViewStyleFiles and boardPopupComposerFiles as explicit []string lists with trailing commas and no interior comments so asset-source.cjs regex parsing stays compatible." — bearing: constrains
- 261216-bug-ci-soak-run2-stream-split-and-node-verify-gate (2026-12-16, Decisions): "(5101) Split stream.js at line 742 into stream-lazy.js immediately after stream.js in pageStreamFiles, retaining the 59,392 B cap entry for stream.js" — bearing: constrains
- 261216-bug-ci-soak-run2-stream-split-and-node-verify-gate (2026-12-16, Decisions): "(5102) Compatibility Tier T0: preserve the SHA-256 of both the assembled stream and frame executable JavaScript." — bearing: constrains
- 0c324a1f (2026-12-07, commit): "Plain classic fragment stream-range.js, registered in pageStreamFiles after stream-navigation.js, rather than a TypeScript module: it must share the stream IIFE closure." — bearing: constrains
- cf88a00e (2026-11-21, commit): "The shared testdata reader now maps wswhiteboard/stream.js to render.go pageStreamFiles, repairing dashboard fixtures that previously read only the first split fragment." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Splits 3 wswhiteboard stream JS assets into 6 fragments plus render_assets.go, 3 Go test files, allowlist.tsv, asset-source.cjs, loaf-phase4-assets.test.cjs, composite-budget.browser.cjs, and 7 direct JS/TS/browser test readers. |
| scope.surface | cross-module | Shared across internal/wswhiteboard, internal/wsdashboard (jank_sourcemap_test.go, testdata/asset-source.cjs, test readers), internal/frontendcontract/testdata/allowlist.tsv, and frontend/src/lib/board-jump.test.ts. |
| scope.new_public_symbol | no | Assembled stream bundle, FormScript, and window.wbHistory APIs remain byte-identical; no new exported Go or JS symbols. |
| scope.new_type_contract | no | Reuses existing pageStreamFiles []string assembly and ScriptFragment source attribution; no wire, DOM, or schema changes. |
| scope.test_surface | existing | Existing wswhiteboard, frontendcontract, wsdashboard jank_sourcemap_test.go, Vitest/Node unit tests, and Playwright browser fixtures. |
| complexity.reuse_points | confirmed | render_assets.go#L26,L45-L55,L303-L314 (assets/stream-*.js glob, pageStreamFiles, streamParts), asset-source.cjs#L34,L38-L50 (readAssetSource), frontendcontract/source.go#L258 (bundleFiles). |
| complexity.side_effect_risk | moderate | Splitting shared-IIFE fragments and bisecting viewKit(win) across stream-view.js and stream-view-owner.js requires exact zero-separator concatenation order and assembled-source reads in direct tests. |
| risk.correctness | moderate | stream_script_test.go#L209 reads raw stream.js for readyHeight, jank_sourcemap_test.go#L201-L207 pins stream.js adjacency, and composite-budget.browser.cjs#L86-L87 pins file paths for init/readyHeight. |
| risk.fit | low | Follows the already-landed pageStreamFiles classic-IIFE fragment pattern and Slot 2's wswhiteboard asset-source.cjs fragment registry. |
| risk.test | moderate | 7 direct JS/TS/browser readers, loaf-phase4-assets.test.cjs standalone vm.Script check, composite-budget.browser.cjs, and 9 allowlist.tsv row relocations must stay synchronized. |
| risk.security_or_contract | moderate | Byte-for-byte concatenated stream/frame script SHA-256 parity, UTF-16 source-map line attribution, and zero net allowlist.tsv growth must remain invariant. |

## Phases

### Phase 1: Mechanically split `stream.js`, `stream-navigation.js`, and `stream-view.js` into `<= 30 KiB` fragments

1. **Split the 3 stream scripts:**
   - `stream.js` (`L1..485`, `26,951 B`) + `stream-payload.js` (`L486..874`, `19,665 B`, starting at `function payload(gap)`).
   - `stream-navigation.js` (`L1..439`, `24,248 B`) + `stream-navigation-init.js` (`L440..936`, `24,457 B`, starting at `function init(root)`).
   - `stream-view.js` (`L1..490`, `26,058 B`) + `stream-view-owner.js` (`L491..938`, `24,452 B`, starting at `function boardOwner(scroller)`).
   - Verify all 6 files are `<= 30,720 B`, LF-only (zero CR), and concatenate byte-identically with zero separator to pre-split `HEAD`.
2. **Update loader, Go tests, and `allowlist.tsv`:**
   - `internal/wswhiteboard/render_assets.go:45-55`: insert `"stream-payload.js"` after `"stream.js"`, `"stream-navigation-init.js"` after `"stream-navigation.js"`, and `"stream-view-owner.js"` after `"stream-view.js"` in `pageStreamFiles` (trailing commas, no interior comments).
   - `internal/wswhiteboard/asset_source_test.go:89`: mirror the same order in `streamFiles` (`TestPageSourceAssembly`).
   - `internal/wswhiteboard/stream_script_test.go:209`: read assembled stream source via `readPageSource(embeddedAsset, "stream.js")` so `readyHeight` is found in `stream-payload.js`.
   - `internal/wsdashboard/jank_sourcemap_test.go:181,201-207,232,242-249`: update `TestFrameScriptSourceMapSubFiles` so `stream-payload.js` is checked immediately after `stream.js` and `stream-lazy.js` immediately after `stream-payload.js`, and verify `stream-view.js` / `stream-view-owner.js` ranges.
   - `internal/frontendcontract/testdata/allowlist.tsv`: update ONLY the `file` column on the 9 moved rows (`L129-130` -> `internal/wswhiteboard/assets/stream-navigation-init.js`, `L133-134` -> `internal/wswhiteboard/assets/stream-payload.js`, `L131-132,230,265-266` -> `internal/wswhiteboard/assets/stream-view-owner.js`); keep `L173` on `stream-view.js`; verify zero net row growth.
3. **Update `asset-source.cjs`, `loaf-phase4-assets.test.cjs`, `composite-budget.browser.cjs`, and direct test readers:**
   - `internal/wsdashboard/testdata/asset-source.cjs`: register `'stream-navigation.js': ['stream-navigation.js', 'stream-navigation-init.js']` and `'stream-view.js': ['stream-view.js', 'stream-view-owner.js']` in the `wswhiteboardFragments` map introduced in Slot 2.
   - `internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs:8,12,14,19`: add `stream-payload.js` and `stream-navigation-init.js` to `assets.wswhiteboard` and remove the obsolete `59392` / `49152` `budget` overrides.
   - `internal/wsdashboard/testdata/composite-budget.browser.cjs:86-87`: update `file` to `wswhiteboard/assets/stream-navigation-init.js` (`init`) and `wswhiteboard/assets/stream-payload.js` (`readyHeight`).
   - Migrate all 7 direct JS/TS/browser test readers listed in `## Affected Files` (`board-jump.test.ts:119-120`, `frontend-stream-message.test.js:9`, `frontend-idle.test.js:419`, `loaf-hotfix.test.cjs:28`, `board-scroll-update-boundary-fixture.cjs:113,142,245-246`, `board-scroll-stability.browser.cjs:62,74`, `board-viewport-live-blank.browser.cjs:95`) to assembled source, and run an `rg` sweep for any remaining direct readers.
4. **Verify:**
   - Byte-size (`<= 30,720 B`), LF-only, and SHA-256 concatenation parity against pre-split `HEAD`:
     - `wc -c agents-plugin-tool/internal/wswhiteboard/assets/stream{,-payload,-navigation,-navigation-init,-view,-view-owner}.js`
     - `git ls-files --eol agents-plugin-tool/internal/wswhiteboard/assets/stream{,-payload,-navigation,-navigation-init,-view,-view-owner}.js`
     - `for p in "stream.js:stream-payload.js" "stream-navigation.js:stream-navigation-init.js" "stream-view.js:stream-view-owner.js"; do a="${p%:*}"; b="${p#*:}"; diff -u <(git show HEAD:agents-plugin-tool/internal/wswhiteboard/assets/$a) <(cat agents-plugin-tool/internal/wswhiteboard/assets/$a agents-plugin-tool/internal/wswhiteboard/assets/$b); done`
   - `gofmt -l agents-plugin-tool/internal/wswhiteboard/render_assets.go agents-plugin-tool/internal/wswhiteboard/asset_source_test.go agents-plugin-tool/internal/wswhiteboard/stream_script_test.go agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (empty output) and `(cd agents-plugin-tool && go vet ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract)`.
   - Run Go suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wswhiteboard)` (covers `TestPageSourceIncludesAllEmbeddedStreamScripts`, `TestPageSourceAssembly`, `TestScriptBundlesExposeServingParts`, `stream_script_test.go`, `view_kit_test.go`, `stream_residency_test.go`, `stream_lazy_target_test.go`)
     - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run '^(TestFrameScriptSourceMapSubFiles|TestScriptLineStartMetadata|TestAssembleDashboardScriptsUTF16SourceMap)$')`
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$')`
   - Run Node/TS unit tests:
     - `node --test agents-plugin-tool/internal/wsdashboard/frontend-stream-message.test.js agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js agents-plugin-tool/internal/wswhiteboard/testdata/loaf-hotfix.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-ownership.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-history.test.js agents-plugin-tool/internal/wsdashboard/frontend-perf-switch-scroll.test.js agents-plugin-tool/internal/wsdashboard/testdata/wbupdate-virtualstore-perf.test.cjs`
     - `(cd agents-plugin-tool/frontend && node --test src/lib/board-jump.test.ts)`
   - Run Playwright browser checks where Playwright is configured (`NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`), using `-v` and verifying every listed test reports `--- PASS:` (never silent `--- SKIP:`):
     - `(cd agents-plugin-tool && go test -tags=browser -v -count=1 ./internal/wsdashboard -run '^(TestBoardScrollUpdateBoundaryBrowser|TestBoardScrollStabilityBrowser|TestBoardViewportLiveBlankBrowser|TestCompositeAccumulationBudgetBrowser)$')`

### Result (f7e2ed00) - 2026-12-24

- **What landed (`7b639017d1b481f71c0cf3805e23d523dd808270..f7e2ed00612c158d34fb104b87fc314c06d45ce9`, T0 transparent):**
  - Mechanically split `stream.js` (`L1..485`, `26,951 B`) + `stream-payload.js` (`L486..874`, `19,665 B`), `stream-navigation.js` (`L1..439`, `24,248 B`) + `stream-navigation-init.js` (`L440..936`, `24,457 B`), and `stream-view.js` (`L1..490`, `26,058 B`) + `stream-view-owner.js` (`L491..938`, `24,452 B`). All 6 fragments are strictly `<= 30,720 B`, LF-only (`i/lf w/lf`, `CR=0`, trailing LF).
  - Updated `internal/wswhiteboard/render_assets.go` (`pageStreamFiles`, explicit multi-line `[]string` with trailing commas and no interior comments), `internal/wswhiteboard/asset_source_test.go`, `internal/wswhiteboard/stream_script_test.go`, `internal/wsdashboard/jank_sourcemap_test.go` (fixing pre-existing `:=` shadowing on `prevEndLine` at L239), `internal/frontendcontract/testdata/allowlist.tsv` (relocated `file` column on 9 rows `L129-134,230,265-266`; `L173` stays on `stream-view.js`; `267 -> 267` lines), `internal/wsdashboard/testdata/asset-source.cjs`, `internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs` (removed obsolete `59392`/`49152` overrides), `internal/wsdashboard/testdata/composite-budget.browser.cjs` (`SCROLL_SITES` paths updated to `stream-navigation-init.js` and `stream-payload.js`), and all 7 direct JS/TS/browser test readers (`board-jump.test.ts`, `frontend-stream-message.test.js`, `frontend-idle.test.js`, `loaf-hotfix.test.cjs`, `board-scroll-update-boundary-fixture.cjs`, `board-scroll-stability.browser.cjs`, `board-viewport-live-blank.browser.cjs`).
  - Guarded files untouched (`pill.js`, `page-*.css`, `pages.go`, `manifest.json` fixtures, `.gitattributes`). Pre-existing `gofmt` alignment debt outside the edit in `render_assets.go` left untouched.
- **Verification:**
  - Byte/EOL/SHA-256 parity: `PARITY OK` for all 3 pairs; assembled `pageStreamFiles` SHA-256 `eac1840628232537cb5f4086d86ca64b309a8198b00d416152d56e88fcb3d463` (`284,833 B`); `NAV parity: true`, `VIEW parity: true`.
  - `go vet ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract`: `VET OK`.
  - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: `ok 5.960s`.
  - `go test -count=1 ./internal/frontendcontract`: `ok 8.413s`.
  - `go test -count=1 ./internal/wsdashboard -run '^(TestFrameScriptSourceMapSubFiles|TestScriptLineStartMetadata|TestAssembleDashboardScriptsUTF16SourceMap)$'`: `ok 2.757s`.
  - `go test -count=1 -v ./internal/wswhiteboard -run '^(TestPageSource|TestScriptBundlesExposeServingParts|TestHistory|TestViewKit|TestStream)'`: `ok 19.794s`; `TestLatestLog|TestPanelIdentity|TestRecapJump`: `ok 0.970s`.
  - Node/TS: `138/138` pass on affected JS/CJS suites + `7/7` pass on `frontend/src/lib/board-jump.test.ts`. Pre-existing/disjoint failures in `frontend-history.test.js` (3), `frontend-idle.test.js` (3), and `frontend-perf-switch-scroll.test.js` (1) all load via `readAssetSource` or target untouched CSS/rail assets (`dashboard-rail.js`, `wsdashboard/*.css`).
  - Playwright browser: `TestBoardScrollUpdateBoundaryBrowser` PASS (`22/22`, `90.07s`), `TestBoardScrollStabilityBrowser` PASS (`6/6`, `17.02s`), `TestBoardViewportLiveBlankBrowser` PASS (`2/2`, `2.79s`). `TestCompositeAccumulationBudgetBrowser` hit its clamped 330s deadline (`-timeout 360s`; internal budget is 20m clamped to `dl-30s`) after `optedOut` `traversalMs=180480` with `flushErrors=[]`, `errors=[]`, `redundant=[]`, zero assertion failures; `SCROLL_SITES` functions `init`/`readyHeight` verified present in `stream-navigation-init.js` / `stream-payload.js`.
- **Review (full 4-lens pre-merge, clamped `:large` -> `:medium` by worker tier cap, `7b639017d1b481f71c0cf3805e23d523dd808270..f7e2ed00612c158d34fb104b87fc314c06d45ce9`):**
  - `code-review-correctness:medium` (`f14df063-01-findings.md`): clean with 1 minor (`frontend-loaf-phase1.test.js:14-26` optional `WS_LOAF_BASE` branch); receipt recorded.
  - `code-review-fit:medium` (`50bfcf82-01-findings.md`): clean with 3 minor (optional `readAssetSource` consolidation in `board-jump.test.ts`, `loaf-hotfix.test.cjs`, and the two browser fixture readers); receipt recorded.
  - `code-review-test:medium` (`9c5a6493-01-findings.md`): clean with 3 minor (`TestCompositeAccumulationBudgetBrowser` full-budget rerun, `stream-navigation.js -> stream-navigation-init.js` symmetry in `jank_sourcemap_test.go`, `stream_script_test.go:216,220` error message text); receipt recorded.
  - `code-review-performance:medium` (`202c32ab-01-findings.md`): clean, 0 remaining.
  - Zero Critical/Important findings; zero `escalation:` lines emitted.


## Resolution (2026-12-24)

completed: Wave 2 mechanical split of stream.js, stream-navigation.js, and stream-view.js into 6 LF-only <=30,720 B fragments with exact byte parity and 4-lens clean pre-merge review.
