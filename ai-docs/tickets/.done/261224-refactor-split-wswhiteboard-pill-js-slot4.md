---
title: Wave 2 화이트보드 pill.js Slot 4 기계적 분할
blocked-by:
  - 261224-refactor-split-wswhiteboard-stream-js-slot3
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c6ec43d0c2f325d6
sage-review-completeness-reviewed: c6ec43d0c2f325d6
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Whiteboard `pill.js` Slot 4

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (`49,516 B`, `1,156` lines, LF-only via `git ls-files --eol` `i/lf w/lf`, `5` `allowlist.tsv` rows: `L150` `notifyBulkHold` at `L97-101`, `L151` & `L227` `setup` at `L719-1154`, `L172` `setup.rebuildPositions` at `L727-730`, `L228` `setup.st.refresh` at `L1083-1121`) is the final oversized non-vendored asset under `agents-plugin-tool/internal/wswhiteboard/assets/`.

Unlike `pageStreamFiles`, `pill.js` is currently loaded as a single standalone IIFE (`L1` open, `L1155-1156` close) via `pill: get("pill.js")` (`internal/wswhiteboard/render_assets.go:338`) and emitted into `a.formParts` via `appendFormPart("pill.js", a.pill)` (`L365`). Because `a.formParts` flows directly into `PageScriptFragments()` -> `ScriptBundles()["form"]` (`script_bundles.go:19`, verified per-file against disk by `TestScriptBundlesExposeServingParts` at `script_bundles_test.go:39-43` and consumed by `frontendcontract.Sources()` at `source.go:258` so split IIFE fragments are never parsed standalone) and `wsdashboard` `FrameFiles` (`jank_sourcemap_test.go:180`), splitting `pill.js` cleanly mirrors `streamParts` (`render_assets.go:303-314,369-372`) and `boardPopupComposerFiles` (`render_assets.go:68-73`):
1. Add `assets/pill-*.js` to `//go:embed` (`render_assets.go:26`).
2. Declare a multi-line `pillFiles = []string{ "pill.js", "pill-ui.js", }` slice in `render_assets.go` (trailing commas, no interior comments for `asset-source.cjs:42-50`), add `case "pill.js": files = pillFiles` to `readPageSource` (`L75-98`), build `pillParts []ScriptFragment` + `pillBuf` in `buildAssets`, and append `pillParts...` into `a.formParts` with a single leading `"\n"` and zero interior separator (so `L1..560` `23,345 B` + `L561..1156` `26,171 B` concatenates verbatim to `49,516 B` with zero IIFE-boundary rewrite and exact per-file source attribution).
3. Register `'wswhiteboard/pill.js': ['render_assets.go', 'pillFiles']` in `internal/wsdashboard/testdata/asset-source.cjs:33-36` so existing `readAssetSource` callers stay zero-edit, and migrate all 5 raw Go test readers (`check_form_test.go:397`, `markdown_test.go:156`, `pill_title_test.go:50,92`, `pill_segments_test.go:202`, `css_collision_test.go:233`) and all 10 direct JS/CJS/browser test readers to assembled source.

Completing this ticket finishes **100%** of all oversized (`>= 35 KiB`) first-party assets under `agents-plugin-tool/internal/wswhiteboard/assets/`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal `pill.js` fragment assembly only; assembled `FormScript` / `a.pill` script bytes, DOM behavior, hold/retitling/position logic, and external contracts remain identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` into 2 fragments, each strictly `<= 30,720 B` (`30 KiB`) with LF line endings preserved and zero-separator concatenation parity (`49,516 B`).
- **`(7063)` Concrete `pill.js` `L560/L561` cut and `pill-ui.js` sibling name (technical, auto-confirmed):** Cut `pill.js` at `L560/L561` (`L558-560` closes `applyHoldDOM(); syncTopicBars();` plus blank line; `L561-567` begins the dashboard-title comment and `function retitle()`) into `pill.js` (`L1..560`, `23,345 B`) + `pill-ui.js` (`L561..1156`, `26,171 B`, exact sum `49,516 B`). Chosen over `L708/L709` (`29,466 + 20,050 B`, where `setup()` starts at `L719`) for much higher byte headroom (`4,549 B` vs `1,254 B` under `30,720 B`), clean comment attachment (`L561-562`), and identical `allowlist.tsv` relocation (4 of 5 rows move to `pill-ui.js`: `L151,172,227,228`; `L150` `notifyBulkHold` stays in `pill.js`).
- **`(7064)` Per-file `pillParts` `a.formParts` emission + full Go/JS raw reader migration (technical, auto-confirmed):** Assemble `pillParts []ScriptFragment` (mirroring `streamParts` at `render_assets.go:303-314,369-372`, updating `a.formParts` capacity) and register `case "pill.js": files = pillFiles` in `readPageSource` (`render_assets.go:75-98`), instead of keeping a single `appendFormPart("pill.js", a.pill)` entry — required so `TestScriptBundlesExposeServingParts` (`script_bundles_test.go:39-43`), `frontendcontract.Sources()` (`source.go:258`), and `jank_sourcemap_test.go` (`FrameFiles`) attribute each fragment to its authored file and never attempt standalone parsing of `pill-ui.js`. Pin `"pill-ui.js"` in `expected` at `internal/wsdashboard/jank_sourcemap_test.go:180` (`TestFrameScriptSourceMapSubFiles` verifies subset membership at `L179-198`, actively asserting `pill-ui.js` attribution alongside `pill.js`). Migrate all 5 raw Go test readers (`check_form_test.go:397`, `markdown_test.go:156`, `pill_title_test.go:50,92`, `pill_segments_test.go:202`, `css_collision_test.go:233`) and all 10 direct JS/CJS/browser readers to assembled `readPageSource(embeddedAsset, "pill.js")` / `readAssetSource('wswhiteboard', 'pill.js')`.
- **Preserve `allowlist.tsv` zero net growth:** Relocate only the `file` column in `internal/frontendcontract/testdata/allowlist.tsv` for the 4 moved rows (`L151,172,227,228` -> `internal/wswhiteboard/assets/pill-ui.js`; `L150` stays on `pill.js`), with zero new exemptions added.
- **Serialized behind WB Slot 3:** Blocked by `261224-refactor-split-wswhiteboard-stream-js-slot3` so `render_assets.go`, `asset_source_test.go`, `asset-source.cjs`, `allowlist.tsv`, and shared browser fixtures land serially without merge conflicts.
- **Rejected:** Splitting `pill.js` into two separate standalone IIFEs (unnecessary global namespace exposure when `render_assets.go` already supports zero-separator slice assembly); keeping `appendFormPart("pill.js", a.pill)` as one `ScriptFragment` (breaks `TestScriptBundlesExposeServingParts` body parity and causes `frontendcontract.Sources()` to fail parsing `pill-ui.js` standalone); cutting at `L708/L709` (only `1,254 B` headroom in part 1, same 4 allowlist moves).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Strict behavioral equivalence: zero-separator concatenation of `pillFiles` must reproduce pre-split `pill.js` (`49,516 B`) verbatim.
- Both resulting `pill*.js` files must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (`git ls-files --eol` `w/lf`, zero CR bytes).
- Keep `pillFiles` as an explicit multi-line `[]string` list with trailing commas and no interior comments so `asset-source.cjs:42-50` regex parsing succeeds.
- Zero net new `allowlist.tsv` rows — relocate `file` column only on `L151,172,227,228` (`L150` stays on `pill.js`), verified by `go test ./internal/frontendcontract/...`.
- Do not modify `stream*.js`, `page-*.css`, `internal/wsdashboard/pages.go`, `internal/wswhiteboard/testdata/panel-v050/manifest.json`, `internal/wswhiteboard/testdata/historical-schema2/manifest.json`, `internal/wslive/testdata/historical-summary/wsagent.json`, or `.gitattributes`.

## Affected Files

- `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (modify: `L1..560`, `23,345 B`) + `pill-ui.js` (add: `L561..1156`, `26,171 B`)
- `agents-plugin-tool/internal/wswhiteboard/render_assets.go` (`L26` add `assets/pill-*.js` embed, declare `pillFiles`, add `case "pill.js"` in `readPageSource` `L75-98`, assemble `pillParts` + `a.pill`, emit `pillParts...` into `a.formParts` at `L352-365`)
- `agents-plugin-tool/internal/wswhiteboard/asset_source_test.go` (add `TestPageSourceIncludesAllEmbeddedPillScripts` / `pillFiles` assembly & missing-fragment coverage in `TestPageSourceAssembly`)
- Go raw `pill.js` readers migrated to assembled source (`readPageSource(embeddedAsset, "pill.js")` / `whiteboardTestAsset("pill.js")` / `wswhiteboard.PageAssets()`):
  - `agents-plugin-tool/internal/wswhiteboard/check_form_test.go` (`L397`, `TestPillRedrawsTypingOnceAFrame`)
  - `agents-plugin-tool/internal/wswhiteboard/markdown_test.go` (`L156`, `TestMarkdownItemFieldCannotPoseAsAControl`)
  - `agents-plugin-tool/internal/wswhiteboard/pill_title_test.go` (`L50,92`, `TestPillTitleDefersToTheDashboard`, `TestPillCountsAnsweredCheckRows`)
  - `agents-plugin-tool/internal/wswhiteboard/pill_segments_test.go` (`L202`, `pillWithScheduler` used by `TestPillSegments`, `TestPillPendingCountIgnoresObserverDelivery`, `TestPillReadsFarItemsByTheirTopic`)
  - `agents-plugin-tool/internal/wsdashboard/css_collision_test.go` (`L233`, `TestWhiteboardPillEdgesCannotMatchHeaderTop` — read both `pill.js` + `pill-ui.js` or assembled `FormScript`)
  - Note: `internal/wswhiteboard/check_test.go:267` (`TestCheckRowClassIsTheBoardsOwn`) already calls `whiteboardTestAsset("assets/pill.js")`, which strips `"assets/"` (`asset_source_test.go:11`) and delegates to `readPageSource(embeddedAsset, "pill.js")` (zero edit once `case "pill.js"` is added).
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (`L180`, `TestFrameScriptSourceMapSubFiles` — add `"pill-ui.js"` to the `expected` subset list alongside `"pill.js"`)
- `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (relocate `file` column on 4 rows: `L151,172,227,228` -> `internal/wswhiteboard/assets/pill-ui.js`; `L150` stays `pill.js`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L33-36`, register `'wswhiteboard/pill.js': ['render_assets.go', 'pillFiles']`)
- Direct JS/CJS/browser test readers migrating to `readAssetSource('wswhiteboard', 'pill.js')` (all 10 direct disk readers):
  - `agents-plugin-tool/internal/wswhiteboard/testdata/pill-grow.browser.cjs` (`L22`)
  - `agents-plugin-tool/internal/wswhiteboard/testdata/pill-layout.test.cjs` (`L7`)
  - `agents-plugin-tool/internal/wswhiteboard/testdata/pill-hold.test.cjs` (`L8`)
  - `agents-plugin-tool/internal/wswhiteboard/testdata/wb-refresh.browser.cjs` (`L10`)
  - `agents-plugin-tool/internal/wswhiteboard/testdata/rail-scroll-deferral.browser.cjs` (`L7-8,111`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-typing-hotpath.test.cjs` (`L4,7`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (`L251`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p2.browser.cjs` (`L152`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-p1-fixes.browser.cjs` (`L42,157`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-interaction.test.js` (`L20`)
- Confirmed already using `readAssetSource('wswhiteboard', 'pill.js')` (zero edits needed once `asset-source.cjs` maps `pill.js`):
  - `agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js` (`L14-17,431,440`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-free-canvas-harness.cjs` (`L24`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-navigation.test.cjs` (`L491,519,533`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-hold-all.test.cjs` (`L15`)

## Prior Decisions

- 170104ff (2026-12-24, commit): "Classic IIFE fragment concatenation with empty separators preserves exact evaluation order and per-file source attribution in ScriptBundles()/answerScriptParts(), avoiding module/scoping changes." — bearing: supports
- 170104ff (2026-12-24, commit): "Kept wsViewStyleFiles and boardPopupComposerFiles as explicit []string lists with trailing commas and no interior comments so asset-source.cjs regex parsing stays compatible." — bearing: constrains
- 261224-refactor-split-wswhiteboard-assets-slot1 (2026-12-24, Constraints): "Mirror the existing boardPopupComposerFiles pattern in render_assets.go so the classic IIFE opens in the first file and closes in the second with empty interior separator." — bearing: supports
- 261224-refactor-split-wswhiteboard-view-css-and-popup-composer (2026-12-24, Decisions): "test and bundle assembled sources across fragment boundaries, rather than treating each fragment as a complete stylesheet/script. Empty separators between the contiguous fragments." — bearing: constrains
- cf88a00e (2026-11-21, commit): "The shared testdata reader now maps wswhiteboard/stream.js to render.go pageStreamFiles, repairing dashboard fixtures that previously read only the first split fragment." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Splits pill.js into 2 fragments plus render_assets.go, 6 Go test files, allowlist.tsv, asset-source.cjs, and 10 direct JS/CJS/browser test readers. |
| scope.surface | cross-module | Shared across internal/wswhiteboard, internal/wsdashboard (css_collision_test.go, jank_sourcemap_test.go, testdata/asset-source.cjs, test readers), and internal/frontendcontract/testdata/allowlist.tsv. |
| scope.new_public_symbol | no | PageAssets().FormScript, ScriptBundles()["form"] bytes, and window.wbPill behavior remain byte-identical; no new exported Go or JS symbols. |
| scope.new_type_contract | no | Reuses existing ScriptFragment slice assembly pattern (streamParts / boardPopupComposerParts) and readPageSource switch; no wire, DOM, or schema changes. |
| scope.test_surface | existing | Existing wswhiteboard pill/check/markdown/asset_source/script_bundles tests, frontendcontract, wsdashboard css_collision/jank_sourcemap tests, and Node/Playwright test suites. |
| complexity.reuse_points | confirmed | render_assets.go#L26,L68-L98,L303-L314,L365-L372 (embed globs, boardPopupComposerFiles, readPageSource, streamParts), asset-source.cjs#L33-L50 (declarations regex parser), frontendcontract/source.go#L258 (bundleFiles). |
| complexity.side_effect_risk | moderate | Splitting a standalone classic IIFE across pill.js and pill-ui.js requires per-file ScriptFragment emission in a.formParts (zero interior separator) and updating all raw disk/assetFS readers. |
| risk.correctness | moderate | Emitting pillParts into a.formParts must keep a single leading newline before pill.js and zero interior separator before pill-ui.js so FormScript bytes, ScriptBundles()["form"] disk parity, and FrameFiles source-map ranges all match. |
| risk.fit | low | Directly mirrors streamParts and boardPopupComposerFiles in render_assets.go and declarations in asset-source.cjs. |
| risk.test | moderate | 5 Go raw readers (check_form_test.go, markdown_test.go, pill_title_test.go, pill_segments_test.go, css_collision_test.go), 10 direct JS/CJS/browser readers, and 4 allowlist.tsv rows must stay synchronized. |
| risk.security_or_contract | moderate | Exact byte-for-byte FormScript/pill assembly parity, per-file ScriptBundles() attribution, UTF-16 source-map line metadata, and zero net allowlist.tsv growth must remain invariant. |

## Phases

### Phase 1: Mechanically split `pill.js` via `pillFiles` into `<= 30 KiB` fragments

1. **Split `pill.js`:**
   - Cut `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` at `L560/L561` into `pill.js` (`L1..560`, `23,345 B`) + `pill-ui.js` (`L561..1156`, `26,171 B`, starting with `// The dashboard owns the document title...` / `function retitle()`).
   - Verify both files are `<= 30,720 B`, LF-only (zero CR), and concatenate with zero separator to exact pre-split `pill.js` (`49,516 B`).
2. **Add `pillFiles` / `pillParts` loader & update Go tests:**
   - `internal/wswhiteboard/render_assets.go`: add `assets/pill-*.js` to `//go:embed` (`L26`), declare multi-line `pillFiles = []string{ "pill.js", "pill-ui.js", }` (trailing commas, no interior comments), add `case "pill.js": files = pillFiles` to `readPageSource` (`L75-98`), build `pillParts []ScriptFragment` + `pillBuf` mirroring `streamParts` (`L303-314`), set `pill: pillBuf.String()`, and replace `appendFormPart("pill.js", a.pill)` (`L365`) with a single leading `"\n"` separator followed by `a.formParts = append(a.formParts, pillParts...)` (updating `a.formParts` capacity).
   - `internal/wswhiteboard/asset_source_test.go`: add `TestPageSourceIncludesAllEmbeddedPillScripts` (mirroring `TestPageSourceIncludesAllEmbeddedStreamScripts` for `assets/pill-*.js` vs `pillFiles`) and `pillFiles` assembly/missing-fragment checks in `TestPageSourceAssembly`.
   - Migrate the 5 Go raw `pill.js` readers to assembled source: `check_form_test.go:397`, `markdown_test.go:156`, `pill_title_test.go:50,92`, `pill_segments_test.go:202` via `readPageSource(embeddedAsset, "pill.js")`, and `internal/wsdashboard/css_collision_test.go:233` (read concatenated `pill.js` + `pill-ui.js` or assembled `FormScript`). Add `"pill-ui.js"` to `expected` in `internal/wsdashboard/jank_sourcemap_test.go:180` (`TestFrameScriptSourceMapSubFiles` checks subset membership at `L179-198`).
3. **Update `allowlist.tsv`, `asset-source.cjs`, and direct JS/browser readers:**
   - `internal/frontendcontract/testdata/allowlist.tsv`: update ONLY the `file` column on `L151,172,227,228` -> `internal/wswhiteboard/assets/pill-ui.js` (leaving `L150` `notifyBulkHold` on `internal/wswhiteboard/assets/pill.js`; zero net row growth).
   - `internal/wsdashboard/testdata/asset-source.cjs:33-36`: add `'wswhiteboard/pill.js': ['render_assets.go', 'pillFiles']` to `declarations`.
   - Migrate all 10 direct JS/CJS/browser readers listed in `## Affected Files` (`pill-grow.browser.cjs:22`, `pill-layout.test.cjs:7`, `pill-hold.test.cjs:8`, `wb-refresh.browser.cjs:10`, `rail-scroll-deferral.browser.cjs:7-8,111`, `board-typing-hotpath.test.cjs:4,7`, `board-scroll-update-boundary-fixture.cjs:251`, `board-snap-deck-p2.browser.cjs:152`, `board-scroll-p1-fixes.browser.cjs:42,157`, `frontend-interaction.test.js:20`) to `readAssetSource('wswhiteboard', 'pill.js')` (for the 5 readers under `internal/wswhiteboard/testdata/`, import via `require('../../wsdashboard/testdata/asset-source.cjs')`), and run a remaining-reader `rg` sweep.
4. **Verify:**
   - Byte-size (`<= 30,720 B`), LF-only, verbatim concatenation parity, and remaining direct-reader sweep:
     - `wc -c agents-plugin-tool/internal/wswhiteboard/assets/pill.js agents-plugin-tool/internal/wswhiteboard/assets/pill-ui.js`
     - `git ls-files --eol agents-plugin-tool/internal/wswhiteboard/assets/pill.js agents-plugin-tool/internal/wswhiteboard/assets/pill-ui.js`
     - `diff -u <(git show HEAD:agents-plugin-tool/internal/wswhiteboard/assets/pill.js) <(cat agents-plugin-tool/internal/wswhiteboard/assets/pill.js agents-plugin-tool/internal/wswhiteboard/assets/pill-ui.js)`
     - `rg -n '["\x27/]pill\.js["\x27]' agents-plugin-tool/` (verify no unmigrated live disk/assetFS reader remains outside frozen historical fixtures)
   - `gofmt -l agents-plugin-tool/internal/wswhiteboard/render_assets.go agents-plugin-tool/internal/wswhiteboard/asset_source_test.go agents-plugin-tool/internal/wswhiteboard/check_form_test.go agents-plugin-tool/internal/wswhiteboard/markdown_test.go agents-plugin-tool/internal/wswhiteboard/pill_title_test.go agents-plugin-tool/internal/wswhiteboard/pill_segments_test.go agents-plugin-tool/internal/wsdashboard/css_collision_test.go agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (empty output) and `(cd agents-plugin-tool && go vet ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract)`.
   - Run Go suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wswhiteboard)` (covers `TestCheckRowClassIsTheBoardsOwn`, `TestPillRedrawsTypingOnceAFrame`, `TestMarkdownItemFieldCannotPoseAsAControl`, `TestPillTitleDefersToTheDashboard`, `TestPillCountsAnsweredCheckRows`, `TestPillSegments`, `TestPillPendingCountIgnoresObserverDelivery`, `TestPillReadsFarItemsByTheirTopic`, `TestScriptBundlesExposeServingParts`, `TestPageSourceIncludesAllEmbeddedPillScripts`, `TestPageSourceAssembly`)
     - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run '^(TestWhiteboardPillEdgesCannotMatchHeaderTop|TestFrameScriptSourceMapSubFiles|TestScriptLineStartMetadata)$')`
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$')`
   - Run Node unit tests:
     - `node --test agents-plugin-tool/internal/wswhiteboard/testdata/pill-hold.test.cjs agents-plugin-tool/internal/wswhiteboard/testdata/pill-layout.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-hold-all.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-navigation.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-typing-hotpath.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-interaction.test.js agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js`
   - Run Playwright browser checks where Playwright is configured (`NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`), using `-v` and verifying every listed test reports `--- PASS:` (never silent `--- SKIP:`):
     - `(cd agents-plugin-tool && go test -tags=browser -v -count=1 ./internal/wsdashboard -run '^(TestBoardScrollUpdateBoundaryBrowser|TestBoardScrollP1FixesBrowser|TestBoardSnapDeckP2Browser)$')`
     - `(cd agents-plugin-tool && go test -tags=browser -v -count=1 ./internal/wswhiteboard -run '^(TestPillGrowBrowser|TestWbRefreshBrowser|TestRailScrollDeferralBrowser)$')`

### Result (daf26bf9b1) - 2026-12-24

- **Landed:** Mechanically split `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (`49,516 B`, `1,156` lines) at `L560/L561` into `pill.js` (`23,345 B`, `560` lines) and `pill-ui.js` (`26,171 B`, `596` lines) on `impl/develop/affix-paper-props` in commit `daf26bf9b159a7237fe6d8dbbb0b63f4f510a6be` (base `c20b775d5b394bf19429bc50c6d9e98fc303eaa9`).
  - Wired `assets/pill-*.js` embed, multi-line `pillFiles`, `readPageSource` `case "pill.js"`, and `pillParts` / `a.formParts` zero-interior-separator emission in `internal/wswhiteboard/render_assets.go`.
  - Added `TestPageSourceIncludesAllEmbeddedPillScripts` and `pillFiles` assembly/missing-fragment checks in `internal/wswhiteboard/asset_source_test.go`, and `"pill-ui.js"` membership + `pill.js`->`pill-ui.js` contiguity checks in `internal/wsdashboard/jank_sourcemap_test.go`.
  - Registered `'wswhiteboard/pill.js': ['render_assets.go', 'pillFiles']` in `internal/wsdashboard/testdata/asset-source.cjs`, relocated only the 4 moved rows (`L151,172,227,228` -> `internal/wswhiteboard/assets/pill-ui.js`, leaving `L150` `notifyBulkHold` on `pill.js`; `267 -> 267` lines, zero net additions) in `internal/frontendcontract/testdata/allowlist.tsv`, and migrated all 5 Go raw readers (`check_form_test.go`, `markdown_test.go`, `pill_title_test.go`, `pill_segments_test.go`, `css_collision_test.go`) and all 10 direct JS/CJS/browser test readers (`pill-grow.browser.cjs`, `pill-layout.test.cjs`, `pill-hold.test.cjs`, `wb-refresh.browser.cjs`, `rail-scroll-deferral.browser.cjs`, `board-typing-hotpath.test.cjs`, `board-scroll-update-boundary-fixture.cjs`, `board-snap-deck-p2.browser.cjs`, `board-scroll-p1-fixes.browser.cjs`, `frontend-interaction.test.js`).
- **Verification:**
  - Byte sizes & LF parity: `pill.js` `23,345 B` (`<= 30,720 B`, `CR=0`, trailing LF, `i/lf w/lf`), `pill-ui.js` `26,171 B` (`<= 30,720 B`, `CR=0`, trailing LF, `i/lf w/lf`), exact concatenation `49,516 B` (SHA-256 `faef48f1e332135e09fd29699db2c59ed6883a52dbd73648b67a11b534716e8c`), `diff -u` vs `c20b775d5b:.../pill.js` empty, `readAssetSource('wswhiteboard','pill.js') === c20b775d5b:.../pill.js` (`true`, `49,508` UTF-16 chars).
  - `rg -n '["\x27/]pill\.js["\x27]' agents-plugin-tool/`: zero unmigrated live disk/assetFS readers remaining.
  - `gofmt -l` on modified Go test files (`asset_source_test.go`, `check_form_test.go`, `markdown_test.go`, `pill_title_test.go`, `pill_segments_test.go`, `jank_sourcemap_test.go`): empty (pre-existing unrelated alignment in `render_assets.go` and `css_collision_test.go` left untouched; our edited hunks are gofmt-clean); `go vet ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract`: PASS.
  - `go test -count=1 ./internal/wswhiteboard`: PASS (`336.000s`); `go test -count=1 ./internal/frontendcontract`: PASS (`6.138s`).
  - `go test -count=1 ./internal/wsdashboard -run '^(TestWhiteboardPillEdgesCannotMatchHeaderTop|TestFrameScriptSourceMapSubFiles|TestScriptLineStartMetadata)$'`: PASS (`2.456s`).
  - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: PASS (`4.251s`).
  - Node unit suites (`pill-layout.test.cjs`, `board-hold-all.test.cjs`, `board-navigation.test.cjs`, `board-typing-hotpath.test.cjs`, `frontend-loaf-phase1.test.js`): PASS (`90/90`).
  - Playwright browser suites (`-tags=browser -v -count=1`, zero skips): `TestPillGrowBrowser` (`2.50s`), `TestRailScrollDeferralBrowser` (`0.40s`), `TestWbRefreshBrowser` (`1.12s`), and `TestBoardScrollUpdateBoundaryBrowser` (`85.19s`, `22/22`) all `--- PASS:`.
  - Pre-existing baseline failures (byte-identical assembled `pill.js` proven by `strict_equal: true`): `pill-hold.test.cjs` (`14/16` pass; 2 fail in `WsOverview.toggle()` L876 and `card-find.js`-only L976), `frontend-interaction.test.js` (`15/19` pass; 4 fail missing `wsReadPhase` / `rail_motion_test.go` split), `TestBoardScrollP1FixesBrowser` (`1/2` pass; `outerReads: 1` at L442), `TestBoardSnapDeckP2Browser` (`#bdial` null at L234).
- **Review (`full`, 4-lens independent `:large` `read-only` receipts over `c20b775d5b..daf26bf9b1`):**
  - `code-review-correctness:large` (`0a5171ec-01-findings.md`): clean (0 findings, receipt recorded).
  - `code-review-fit:large` (`41fdcf54-01-findings.md`): clean (3 minor notes: unused `fs`/`path` in `board-typing-hotpath.test.cjs:3`, shadowed local `readAssetSource` in `pill-hold.test.cjs:528`, `pill.js` special-case in `rail-scroll-deferral.browser.cjs:8`; receipt recorded).
  - `code-review-test:large` (`2f9ebd4a-01-findings.md`): clean (1 minor note: optional `WS_LOAF_BASE` historical loader in `frontend-loaf-phase1.test.js:14-25`; receipt recorded).
  - `code-review-performance:large` (`dc309b00-01-findings.md`): clean (0 findings, receipt recorded).
- **Decisions:** Compatibility tier T0 transparent confirmed; guarded files (`.gitattributes`, `harness_name_scan_test.go`, `pages_script_map.go`, `pages.go`, `stream*.js`, `page-*.css`, frozen manifests) untouched.
