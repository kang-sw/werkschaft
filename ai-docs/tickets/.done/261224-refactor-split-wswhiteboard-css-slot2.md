---
title: Wave 2 화이트보드 CSS Slot 2 기계적 분할 (page-stream.css·page-items.css)
blocked-by:
  - 261224-refactor-split-wswhiteboard-assets-slot1
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-wswhiteboard-assets-slot1: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ae53ce4571be5cdf
sage-review-completeness-reviewed: ae53ce4571be5cdf
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Whiteboard CSS Slot 2 (`page-stream.css`, `page-items.css`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), two oversized first-party CSS assets under `agents-plugin-tool/internal/wswhiteboard/assets/` exceed `35 KiB` (`35,840 B`) and are serialized behind WB Slot 1 (`261224-refactor-split-wswhiteboard-assets-slot1`, which also touches `internal/wswhiteboard/render_assets.go`, `asset_source_test.go`, and `internal/wsdashboard/testdata/asset-source.cjs`):

1. `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css` (`48,620 B`, `523` lines, LF-only via `git ls-files --eol` `i/lf w/lf`, 0 `allowlist.tsv` rows).
   - The three infinite animation selectors pinned by `internal/wsdashboard/css_animation_invariant_test.go:83-85` span `.wb-history-placeholder > .wb-history-spin` (`L76`), `.history-gap[data-loading] .gap-gutter::after` (`L340`), and `.entry-body[data-lazy][data-loading]::before` (`L341`), with paused/reduced-motion guards at `L342-350` and hidden-subtree + reduced-motion guards at `L503-511` (`css_animation_invariant_test.go:174`). Because `L76` to `L511` spans `> 30,720 B`, no contiguous 2-way split keeps all three selectors and the hidden-subtree guard in one file.
   - Clean cascade-preserving 2-way split at `L263/L264` (`L258-263` closes `@keyframes wb-flash-panel`; `L264` starts `/* Option B paired card (page-pair.tmpl)... */`): `page-stream.css` (`L1..263`, `26,370 B`) + `page-stream-paired.css` (`L264..523`, `22,250 B`), exact sum `48,620 B` (both `<= 30,720 B`).
2. `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css` (`42,798 B`, `470` lines, LF-only via `git ls-files --eol` `i/lf w/lf`, 0 `allowlist.tsv` rows).
   - Clean cascade-preserving 2-way split at `L263/L264` (`L263` is blank after `.arow > .wb-askjump, .ckrow > .wb-askjump` at `L262`; `L264` starts `/* browser-local hold toggle and parked ask appearance (pill.js) */`): `page-items.css` (`L1..263`, `24,627 B` — retains `.wb-state-pill` at `L9-25`, `/* Dependency popovers` at `L26`, and `/* Isolate clock updates` at `L74`, leaving `dependency_popover_test.go:10-33` and `render_state_test.go:54-59` zero-edit) + `page-items-status.css` (`L264..470`, `18,171 B`), exact sum `42,798 B` (both `<= 30,720 B`).

`internal/wswhiteboard/render_assets.go:26` already globs `assets/page-*.css`, so new `page-stream-paired.css` and `page-items-status.css` files auto-embed; manually inserting them into `pageStyleFiles` (`render_assets.go:31-42`) immediately after `page-items.css` (`L33`) and `page-stream.css` (`L34`) preserves exact CSS cascade and frame hash (`render_assets.go:29-30`, `374`). `internal/wsdashboard/css_collision_test.go` already reads assembled `wswhiteboard.PageAssets().CSS` (`L228,232,310,311`) and requires zero edits.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal whiteboard CSS fragment split only; assembled page stylesheet bytes, CSS cascade order, frame hash, and visual rendering remain byte-equivalent.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split `page-stream.css` into `page-stream.css` (`L1..263`, `26,370 B`) + `page-stream-paired.css` (`L264..523`, `22,250 B`), and `page-items.css` into `page-items.css` (`L1..263`, `24,627 B`) + `page-items-status.css` (`L264..470`, `18,171 B`), preserving LF line endings and exact concatenation order in `pageStyleFiles` (`render_assets.go:31-42`).
- **`(7060)` Shared `readAssetSource('wswhiteboard', ...)` fragment map & test reader migration (technical, auto-confirmed):** Add a separate `wswhiteboardFragments` map on its own lines in `internal/wsdashboard/testdata/asset-source.cjs` (after `L39`, leaving line 38's single-line `wsdashboard` `fragments` map untouched to avoid merge conflicts with concurrent dashboard Wave 2 tickets) mapping `'page-stream.css'` -> `['page-stream.css', 'page-stream-paired.css']` and `'page-items.css'` -> `['page-items.css', 'page-items-status.css']` for `pkg === 'wswhiteboard'` (keeping existing `declarations['wswhiteboard/page.css']` intact). Migrate all direct JS/browser readers of `page-stream.css` and `page-items.css` (and `hover_invalidation_browser_test.go:28,38` / `testdata/hover-invalidation.browser.cjs:11-15`, which exercises `.atext >` held-row rules at `page-items.css:280-281` in part 2, plus `testdata/indicator-compositing.browser.cjs:24-30,101-103`) to assembled CSS via `readAssetSource('wswhiteboard', ...)`. Leave `internal/wsdashboard/dependency_popover_test.go:10` and `internal/wswhiteboard/render_state_test.go:54` untouched because every selector they assert remains in `page-items.css` (`L1..263`).
- **Animation invariant test sync:** Update `internal/wsdashboard/css_animation_invariant_test.go`:
  - `L83`: keep `"wswhiteboard/assets/page-stream.css|.wb-history-placeholder > .wb-history-spin": "ws-step-rot"` (part 1 `L76`).
  - `L84-85`: move `.history-gap[data-loading] .gap-gutter::after` (`L340`) and `.entry-body[data-lazy][data-loading]::before` (`L341`) allowlist keys from `page-stream.css` to `wswhiteboard/assets/page-stream-paired.css`.
  - `L122-166`: add a `pageStreamCSS` group combining `page-stream.css` + `page-stream-paired.css` (mirroring `wsViewCSS` at `L122-127` and `dashboardCoreCSS` at `L128-139`) and wire it into `guardCSS` (`L160-165`) so `.wb-history-spin` in `page-stream.css` verifies against its reduced-motion guard (`L346-350,507-511`) in `page-stream-paired.css`.
  - `L174`: update the hidden-subtree guard path list from `wswhiteboard/assets/page-stream.css` to `wswhiteboard/assets/page-stream-paired.css` (`L503-505`).
- **Serialized behind WB Slot 1:** Blocked by `261224-refactor-split-wswhiteboard-assets-slot1` so `render_assets.go`, `asset_source_test.go`, and `asset-source.cjs` edits land serially without merge conflicts.
- **Rejected:** Reordering CSS rules to cluster animation guards into one file (risks CSS cascade regressions); editing frozen historical test fixtures under `internal/wswhiteboard/testdata/panel-v050/manifest.json` (`L67-68,82-83` verify frozen `source.tar.gz`, not live assets); replacing `page-stream.css` / `page-items.css` in isolated tests with the entire `page.css` 12-file bundle (could perturb isolated selector/cascade assertions, matching `(6950)`'s dashboard CSS split discipline).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Strict behavioral and visual equivalence: exact cascade order preserved; byte-for-byte zero-separator concatenation parity for both `page-stream.css` + `page-stream-paired.css` (`48,620 B`) and `page-items.css` + `page-items-status.css` (`42,798 B`).
- Every split output CSS file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (`git ls-files --eol` `w/lf`, zero CR bytes).
- Keep leading comments attached to the rules they document (`L264-268` in `page-stream-paired.css`, `L264` in `page-items-status.css`).
- Do not modify `internal/wswhiteboard/testdata/panel-v050/manifest.json`, `internal/frontendcontract/testdata/allowlist.tsv`, `internal/wsdashboard/pages.go`, or `.gitattributes`.
- Do not split whiteboard JS files (`stream*.js`, `pill.js`) in this ticket (owned by WB Slots 3 & 4).

## Affected Files

- `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css` (modify: `L1..263`, `26,370 B`) + `page-stream-paired.css` (add: `L264..523`, `22,250 B`)
- `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css` (modify: `L1..263`, `24,627 B`) + `page-items-status.css` (add: `L264..470`, `18,171 B`)
- `agents-plugin-tool/internal/wswhiteboard/render_assets.go` (`L31-42`, insert `"page-items-status.css"` after `"page-items.css"` and `"page-stream-paired.css"` after `"page-stream.css"` in `pageStyleFiles`)
- `agents-plugin-tool/internal/wswhiteboard/asset_source_test.go` (`L67`, update expected `files` slice in `TestPageSourceAssembly`)
- `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go` (`L83-85`, `L122-166`, `L174` in `TestCSSInfiniteAnimationBudget`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L38-39`, add `wswhiteboard` fragment support for `page-stream.css` and `page-items.css`)
- `agents-plugin-tool/internal/wsdashboard/hover_invalidation_browser_test.go` (`L28,38`) & `testdata/hover-invalidation.browser.cjs` (`L11-15`) — load assembled `page-items.css` + `page-items-status.css` (via `readAssetSource('wswhiteboard', 'page-items.css')` or passing both paths)
- Direct JS/browser test readers requiring assembled CSS migration (part-2 rules used):
  - `agents-plugin-tool/internal/wsdashboard/frontend-mockup-idle.test.js` (`L82`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs` (`L24-30,101-103`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (`L78-79`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs` (`L34-35,148-150`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs` (`L45-46,145-147`)
- Additional direct JS/browser test readers migrated to `readAssetSource('wswhiteboard', ...)` for exact-source parity (currently part-1-only assertions, zero behavioral risk):
  - `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js` (`L88`)
  - `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs` (`L111`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-audit.browser.cjs` (`L12`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-live-blank.browser.cjs` (`L51`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.browser.cjs` (`L27`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p2.browser.cjs` (`L40-42`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p3.browser.cjs` (`L122-124`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-p1-fixes.browser.cjs` (`L27-29`)
- Confirmed already using `readAssetSource('wswhiteboard', ...)` (zero edits needed once `asset-source.cjs` maps both files):
  - `agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2-contracts-0.cjs` (`L413`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-feel.browser.cjs` (`L18,20`)

## Prior Decisions

- 4811751c (2026-12-24, commit): "Per (6951), TestCSSInfiniteAnimationBudget evaluates checkMotionCSSGuards over the assembled 3-fragment dashboard.css core group (extending the wsViewCSS pattern) while keeping per-file guards for unsplit sheets." — bearing: supports
- 4811751c (2026-12-24, commit): "Per (6950), the 15 raw dashboard.css JS/TS/CJS readers use ordered 3-fragment core-sheet concatenation rather than the 81-file logical dashboard.css bundle, preserving negative and isolated assertions." — bearing: constrains
- 170104ff (2026-12-24, commit): "Kept wsViewStyleFiles and boardPopupComposerFiles as explicit []string lists with trailing commas and no interior comments so asset-source.cjs regex parsing stays compatible." — bearing: constrains
- 8224d0c9 (2026-12-05, commit): "The shared image viewer adds viewer.css between page-sticky.css and page-bpc.css in the production stylesheet assembly. Align the test expectation with that order and retain missing-fragment error coverage." — bearing: constrains
- 68d0709f (2026-12-08, commit): "Template/CSS split: logrow and the new replyentry define live in page-fold.tmpl, styles in page-fold.css (appended to pageStyleFiles)." — bearing: supports
- f71116b2 (2026-12-09, commit): "Put CSS in page-code.css and leave ws-view.css and page-items.css byte-identical." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Splits 2 wswhiteboard CSS assets into 4 fragments plus render_assets.go, 2 Go tests, hover browser test/fixture, asset-source.cjs, and 13 JS/browser test readers. |
| scope.surface | cross-module | Shared across internal/wswhiteboard (assets, render_assets.go, tests) and internal/wsdashboard (css_animation_invariant_test.go, hover_invalidation_browser_test.go, testdata/asset-source.cjs, test readers). |
| scope.new_public_symbol | no | PageAssets().CSS, frameCSSFile hash, and CSS selectors remain byte-identical; no new exported Go or CSS symbols. |
| scope.new_type_contract | no | Reuses existing pageStyleFiles []string assembly in render_assets.go and wsViewCSS/dashboardCoreCSS guard grouping in css_animation_invariant_test.go. |
| scope.test_surface | existing | Existing wswhiteboard asset_source_test.go/render_state_test.go, wsdashboard css_animation_invariant_test.go/css_collision_test.go/dependency_popover_test.go/hover_invalidation_browser_test.go, and Node/Playwright test suites. |
| complexity.reuse_points | confirmed | render_assets.go#L26,L31-L42 (assets/page-*.css glob & pageStyleFiles), css_animation_invariant_test.go#L122-L166 (wsViewCSS/dashboardCoreCSS guardCSS), asset-source.cjs#L38-L50 (fragments & readAssetSource). |
| complexity.side_effect_risk | moderate | Splitting CSS across fragments must preserve exact pageStyleFiles cascade order, frameCSSFile hash, reduced-motion/hidden-subtree animation guards, and browser fixture stylesheet completeness. |
| risk.correctness | moderate | page-stream.css infinite animations straddle the cut (L76 vs L340-341, guards L342-350/L503-511) and hover-invalidation.browser.cjs depends on page-items.css L280-281 in part 2. |
| risk.fit | low | Directly mirrors the landed wsViewCSS and dashboardCoreCSS split patterns in render_assets.go, css_animation_invariant_test.go, and asset-source.cjs. |
| risk.test | moderate | 13 direct JS/browser readers plus hover_invalidation_browser_test.go and indicator-compositing.browser.cjs must receive assembled CSS rather than part 1 alone. |
| risk.security_or_contract | moderate | Byte-for-byte concatenated stylesheet parity, frame CSS hash identity, and TestCSSInfiniteAnimationBudget / TestCSSClassesDoNotCollideAcrossModules invariants must hold verbatim. |

## Phases

### Phase 1: Mechanically split `page-stream.css` and `page-items.css` into `<= 30 KiB` fragments

1. **Split CSS files:**
   - Cut `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css` at `L263/L264` into `page-stream.css` (`L1..263`, `26,370 B`) + `page-stream-paired.css` (`L264..523`, `22,250 B`, starting with `/* Option B paired card (page-pair.tmpl)... */`).
   - Cut `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css` at `L263/L264` into `page-items.css` (`L1..263`, `24,627 B`) + `page-items-status.css` (`L264..470`, `18,171 B`, starting with `/* browser-local hold toggle and parked ask appearance (pill.js) */`).
   - Verify LF-only bytes (zero CR), both pairs `<= 30,720 B` per file, and exact byte-for-byte concatenation identity against pre-split `HEAD`.
2. **Update loader & Go tests:**
   - `internal/wswhiteboard/render_assets.go:31-42`: insert `"page-items-status.css"` immediately after `"page-items.css"` and `"page-stream-paired.css"` immediately after `"page-stream.css"` in `pageStyleFiles` (keep trailing commas and zero interior comments for `asset-source.cjs:42-50`).
   - `internal/wswhiteboard/asset_source_test.go:67`: update `files` in `TestPageSourceAssembly` to match `pageStyleFiles`.
   - `internal/wsdashboard/css_animation_invariant_test.go`: update `L84-85` to `wswhiteboard/assets/page-stream-paired.css` (keeping `L83` on `page-stream.css`), add `pageStreamCSS` grouping (`page-stream.css` + `page-stream-paired.css`) wired into `guardCSS` at `L160-165`, and update `L174` hidden-subtree guard path to `wswhiteboard/assets/page-stream-paired.css`.
3. **Update `asset-source.cjs` & migrate direct test readers:**
   - `internal/wsdashboard/testdata/asset-source.cjs` (after `L39`): add a separate `wswhiteboardFragments` map for `pkg === 'wswhiteboard'` with `'page-stream.css': ['page-stream.css', 'page-stream-paired.css']` and `'page-items.css': ['page-items.css', 'page-items-status.css']` without modifying line 38's `wsdashboard` `fragments` map.
   - `internal/wsdashboard/hover_invalidation_browser_test.go:28,38` & `testdata/hover-invalidation.browser.cjs:11-15`: load assembled `page-items.css` + `page-items-status.css` (e.g., via `readAssetSource('wswhiteboard', 'page-items.css')` inside `hover-invalidation.browser.cjs` or passing both paths).
   - Migrate the 5 required and 8 parity direct JS/browser readers listed in `## Affected Files` (including `indicator-compositing.browser.cjs:24-30` routing `WB + 'page-stream.css'` through `readAssetSource('wswhiteboard', 'page-stream.css')`) to assembled CSS, and run a final `rg` sweep for any remaining direct readers.
4. **Verify:**
   - Byte-size (`wc -c <= 30720`), LF-only (`git ls-files --eol` / zero CR), and zero-separator concatenation byte-identity check on all 4 `.css` files.
   - `gofmt -l` clean on modified Go files and `(cd agents-plugin-tool && go vet ./internal/wswhiteboard ./internal/wsdashboard)`.
   - Run Go suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wswhiteboard)` (covers `TestPageSourceIncludesAllEmbeddedStyles`, `TestPageSourceAssembly`, `TestTopicStateCompactElapsedBoundaries`, `TestWSViewRuntime`)
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run '^(TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestDependencyPopoverCSSScope|TestCSSClassesDoNotCollideAcrossModules|TestWhiteboardPillEdgesCannotMatchHeaderTop|TestBoardSnapDeck0512Contracts)$')`
     - `(cd agents-plugin-tool && go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$')`
   - Run Node unit tests:
     - `node --test agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js agents-plugin-tool/internal/wsdashboard/frontend-mockup-idle.test.js agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2-contracts-0.cjs`
   - Run Playwright browser checks where Playwright is configured (`NODE_PATH`, `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`), using `-v` and verifying every listed test reports `--- PASS:` (never silent `--- SKIP:`):
     - `(cd agents-plugin-tool && go test -tags=browser -v -count=1 ./internal/wsdashboard -run '^(TestHoverInvalidationBrowser|TestIndicatorCompositingBrowser|TestBoardScrollUpdateBoundaryBrowser|TestBoardSnapDeck0512Browser|TestBoardSnapDeckP4Browser|TestBoardScrollP1FixesBrowser|TestBoardSnapDeckP2Browser|TestBoardSnapDeckFeelBrowser|TestBoardSnapDeckP3Browser|TestBoardScrollStabilityBrowser|TestBoardViewportLiveBlankBrowser)$')`
     - `node agents-plugin-tool/internal/wsdashboard/testdata/board-audit.browser.cjs` (exercises migrated `board-audit.browser.cjs` directly)

### Result (511845774b) - 2026-12-24

- Split `page-stream.css` and `page-items.css` verbatim at `L263/L264` with zero-separator byte parity against base `303fa1575f` (all 4 files `<= 30,720 B`, `CR=0`, `git ls-files --eol` `i/lf w/lf attr/text=auto eol=lf`):
  - `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css`: `26,370 B` (`263` lines) + `page-stream-paired.css`: `22,250 B` (`260` lines) = `48,620 B` (SHA-256 `c149ad18a20e1c11d31025a794cb12a15298c08941218d650eb154e894b5d273`)
  - `agents-plugin-tool/internal/wswhiteboard/assets/page-items.css`: `24,627 B` (`263` lines) + `page-items-status.css`: `18,171 B` (`207` lines) = `42,798 B` (SHA-256 `06f459604b1e187eba1d44ed757240c052b033f26f3e6cfa2f841c6fc71eb25a`)
- Updated `pageStyleFiles` (`render_assets.go:31-44`), `TestPageSourceAssembly` (`asset_source_test.go:67`), `TestCSSInfiniteAnimationBudget` (`css_animation_invariant_test.go`: `pageStreamCSS` group + moved `.history-gap`/`.entry-body` allowances and hidden-subtree guard path to `page-stream-paired.css`), `asset-source.cjs` (separate `wswhiteboardFragments` map below untouched `wsdashboard` `fragments` map), `hover_invalidation_browser_test.go` + `testdata/hover-invalidation.browser.cjs` (explicit paired path concatenation), and all 13 direct JS/browser readers (expanding only `page-items.css`/`page-stream.css` via `readAssetSource('wswhiteboard', f)`).
- Kept `panel-v050/manifest.json`, `allowlist.tsv`, `pages.go`, `.gitattributes`, `dependency_popover_test.go`, `render_state_test.go`, and pre-existing alignment drift in `render_assets.go` untouched.
- Verification:
  - `go vet ./internal/wswhiteboard ./internal/wsdashboard`: exit 0; `gofmt -l` clean on edited `asset_source_test.go`, `hover_invalidation_browser_test.go`, `css_animation_invariant_test.go`.
  - `go test -count=1 ./internal/wswhiteboard`: PASS (`470.834s`).
  - `go test -count=1 ./internal/wsdashboard -run '^(TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestDependencyPopoverCSSScope|TestCSSClassesDoNotCollideAcrossModules|TestWhiteboardPillEdgesCannotMatchHeaderTop|TestBoardSnapDeck0512Contracts)$'`: PASS (`3.225s`).
  - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: PASS (`5.928s`).
  - `node --test` (`ws-view.test.cjs`, `frontend-idle.test.js`, `frontend-mockup-idle.test.js`, `frontend-loaf-phase2-contracts-0.cjs`): 36 pass / 3 pre-existing unrelated failures in `frontend-idle.test.js` (`dashboard-rail*.css` `drop-shadow(`, `page.css` missing `ws-led-blink`, 8 `:has()` hits in `dashboard-*.css`/`insights-report.css`); `page-items.css` clock containment assertion verified PASS.
  - Playwright browser (`-tags=browser -v -count=1`, non-SKIP): 5 PASS (`TestBoardScrollUpdateBoundaryBrowser` 85.00s, `TestBoardScrollStabilityBrowser` 16.82s, `TestBoardViewportLiveBlankBrowser` 2.66s, `TestHoverInvalidationBrowser` 2.40s, `TestIndicatorCompositingBrowser` 74.37s); 6 FAIL (`TestBoardSnapDeck0512Browser`, `TestBoardScrollP1FixesBrowser`, `TestBoardSnapDeckP2Browser`, `TestBoardSnapDeckFeelBrowser`, `TestBoardSnapDeckP3Browser`, `TestBoardSnapDeckP4Browser`) + `board-audit.browser.cjs` proven disjoint via exact string equality `readAssetSource('wswhiteboard', 'page-items.css'|'page-stream.css') === HEAD` and unedited `board-snap-deck-feel.browser.cjs` also failing (fixture/stub drift: missing `window.wsReadPhase`, `boardJsonActive`, `boardChoiceResets`, null `#bdial`).
- Review (`full`, clamped from `:large` to `:medium` matching worker tier; covered `303fa1575f05dcaba1a92ca0743c0996a51fa03b..511845774bf645142f7ad93b0e414c89b0d87c58`): all 4 lenses returned `clean` with `ws/review.receipt` recorded and zero `escalation:` signals (5 minor notes only: comment wording on `hover-invalidation`, duplicated fragment list / raw `readFileSync` in `hover-invalidation.browser.cjs`, 1-space `gofmt` alignment on `css_animation_invariant_test.go:25`, negative assertion narrowing in untouched `render_state_test.go:54-59`).
