---
title: "wswhiteboard ws-view.css 및 board-popup-composer.js 30KiB 이하 기계적 분할"
related:
  261224-refactor-split-frontend-ts-wave1: "Coordination only: disjoint allowlist rows and shared frontend rebuild; no landing prerequisite"
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 6 (wswhiteboard assets)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0e11b65bf2c4cc9e
sage-review-completeness-reviewed: 0e11b65bf2c4cc9e
completed: 2026-12-24
---

# Split wswhiteboard ws-view.css and board-popup-composer.js Under 30 KiB

## Background

Two assets under `agents-plugin-tool/internal/wswhiteboard/assets/` exceed 60 KiB:

- `ws-view.css` (`87,924 B` / `2,641 L`, above the 80 KiB hard size limit)
- `board-popup-composer.js` (`70,343 B` / `1,928 L`, currently grandfathered in `internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs`)

Under Owner decisions `(6927)=a`, `(6928)=a`, and the 2026-12-24 04:34 KST overnight autonomy directive (Wave 1 parallel lane 6 of `261127-refactor-split-oversized-multi-responsibility-files`), split these 2 assets into cohesive ordered CSS partials and JS fragments, each `<= 30 KiB` (`30,720 B`), preserving byte-for-byte concatenated runtime output.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change split. Concatenated runtime CSS (both Go-served `wb-ws-view-<hash>.css` and `frontend/build.mjs` `VIEW_FRAME_CSS`) and concatenated runtime JS (`SharedAssets.AnswersScript`) MUST preserve exact cascade and evaluation order byte-for-byte.
- `(6935)` Grounding technical correction: test and bundle assembled sources across fragment boundaries, rather than treating each fragment as a complete stylesheet/script. Empty separators between the contiguous fragments preserve the required byte-for-byte output; existing outer bundle separators remain unchanged. Preserve individual source-part attribution and existing guard coverage.
- **`ws-view.css` (`87,924 B` / `2,641 L`) -> 5 contiguous CSS partials** (`<= 24.5 KiB` each; line ranges and byte counts reflect the pre-split source as evidence):
  1. `ws-view.css` (`L1–575`, `23,901 B`): palette tokens, base/kv/tabs, `<v:card>`, `<v:popover>`, `<v:drawer>`.
  2. `ws-view-canvas.css` (`L576–1141`, `13,853 B`): 2D dot-grid canvas, scene lens, camera toolbar/viewport, minimap, animated SVG arrows (`.wsv-mmd-svg .wsv-edge-active`), fallback Mermaid nodes.
  3. `ws-view-controls.css` (`L1142–1543`, `14,126 B`): narrow popover/side sheet, control dock, beat deck, wide grid, `<v:chart>`, reduced-motion/sizing.
  4. `ws-view-editorial.css` (`L1544–2141`, `14,116 B`): editorial header/beats, `<v:em>`, `<v:term>`, `<v:deep>`.
  5. `ws-view-surfaces.css` (`L2142–2641`, `21,928 B`): `<v:compare>`, `<v:figure>`, `<v:metric>`, MathML, breakpoints, matte dark theme, nested surfaces, diff compare washes, maximized frame.
  - **Wiring & test sync:** add a `wsViewStyleFiles` slice and `//go:embed` entries in `agents-plugin-tool/internal/wswhiteboard/render_assets.go:26,343`; mirror the exact ordered list in `agents-plugin-tool/frontend/build.mjs:189,208` (`viewFrameCssPaths`), joining the five ws-view fragments with an empty separator before the existing newline plus `page-code.css`; expose via `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs`; update `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go:86` key (`wswhiteboard/assets/ws-view-canvas.css|.wsv-mmd-svg .wsv-edge-active`) and run its guard check (`:135,233-267`) over assembled ws-view CSS: animation definition `ws-view.css:774` moves to canvas, while reduced-motion and pause rules (`:1518-1520,1531,1533`) move to controls; update direct single-file test readers (`wswhiteboard/ws_view_css_test.go:10,25`, `wswhiteboard/testdata/ws-view.test.cjs`, `wswhiteboard/testdata/dogfood-browser.test.cjs:25`, `wsdashboard/testdata/indicator-compositing.browser.cjs:95`) to load the concatenated ordered partials.
- **`board-popup-composer.js` (`70,343 B` / `1,928 L`) -> 4 contiguous JS fragments** (`<= 23.5 KiB` each, keeping strict line order inside the shared classic IIFE):
  1. `board-popup-composer.js` (`L1–652`, `23,013 B`): constants, pure helpers, and `createBoardNotesStore`.
  2. `board-popup-composer-ui.js` (`L653–1205`, `20,050 B`): `BoardPopupComposer` constructor, DOM build, static/open listeners, voice UI and provenance (`_scheduleRepositionOnFrame`, `_bindOpenListeners`, `_syncVoiceProvenance`).
  3. `board-popup-composer-lifecycle.js` (`L1206–1645`, `16,048 B`): content/auto-grow (`_syncTextAndGrow`), focus, and target lifecycle (`open`/`close`/`apply`/`discard`/`reset`).
  4. `board-popup-composer-position.js` (`L1646–1928`, `11,232 B`): getters/setters, voice controls, `reposition`/`reanchor`/`destroy`, and `sharedByDoc` singleton wiring.
  - **Wiring & test sync:** update `agents-plugin-tool/internal/wswhiteboard/render_assets.go:26,85,296`, the assembly call at `render.go:178`, and `script_bundles.go:16,37,45-53`. `namedScriptParts` currently inserts `"\n;\n"` between list entries; concatenate the four composer fragments with an empty separator inside their shared IIFE, retaining existing separators around answers.js and topic-reply-bar.js and preserving per-file `part.Body`/source attribution checked by `script_bundles_test.go:10-44`; register both wswhiteboard assembled assets in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` so `readAssetSource('wswhiteboard', name)` follows the same ordered lists. The existing `fragments` gate at `:35` only serves wsdashboard; the declarations parser at `:41-42` requires explicit `[]string` lists with trailing commas; update the 3 existing rows in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:122,123,225` to their exact moved fragment paths without adding new debt rows: `_scheduleRepositionOnFrame` and `_bindOpenListeners` move to `board-popup-composer-ui.js`; `_syncTextAndGrow` moves to `board-popup-composer-lifecycle.js`; replace the composer entry in `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs:8` with all four fragment names and remove the grandfather exemption at `:10` (all are `<= 30 KiB`); its standalone `vm.Script` check at `:19` cannot parse the open/close IIFE fragments individually, so check size per fragment and syntax on the assembled composer instead; update `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-attribution.test.cjs:32-42` to read the assembled composer through the same `readAssetSource` helper; update direct single-file test readers (`wswhiteboard/check_form_test.go:111`, `wsdashboard/check_answers_test.go:15`, `wsdashboard/note_images_test.go:15`, `wsdashboard/selection_composer_test.go:355`, `wsdashboard/testdata/{board-popup-placement,session-swap-audit-bootstrap-composer,topic-reply-bar}.test.cjs`, and browser specs `{board-snap-deck-0512,board-snap-deck-p4}.browser.cjs`) to read assembled content: JS/browser readers reuse `testdata/asset-source.cjs` `readAssetSource`; package-local Go readers reuse the ordered assembly used by `SharedAssets`, keeping any existing helper package-local. The board-anchor, board-hold-all, chat-wb-card-staged-empty, composer-note-chips, wbupdate-virtualstore-perf, composer-inline and note-typing harnesses already use `readAssetSource` and need no individual reader edits.
- **Rejected alternative:** Turning `board-popup-composer.js` into an ES module or separate IIFEs was rejected because classic IIFE fragment concatenation guarantees exact runtime evaluation order, zero scoping risk, and byte-for-byte output equivalence.

## Constraints

- **Compatibility:** `T0 transparent`; preserve byte-for-byte concatenated runtime CSS and JS output and exact embed/bundle order.
- **Tracker relationship:** The umbrella is an actionable coordination tracker rather than an epic parent or hard prerequisite. Commit `5be2c6455fff` records confirmed Owner scope `(6927)=a` and `(6928)=a`; this ticket restates the complete implementation contract.
- **Shared edit surface:** `internal/frontendcontract/testdata/allowlist.tsv` is also named by `261224-refactor-split-frontend-ts-wave1`, with disjoint rows (this ticket: 122,123,225; FE: 25–27,183). Both rebuild generated frontend output; regenerate from the integrated sources and rerun `wswhiteboard/testdata/ws-view.test.cjs` after integrating both lanes.
- **Watcher fact:** `internal/mcp/dashboard_page_test.go:888-902` appends to the retained `ws-view.css` for revision detection; it is not an assembled-content reader and needs no concatenation edit.
- **Scope guard:** Zero edits to `internal/wsdashboard/pages.go` or `asset_source_test.go`; zero new `allowlist.tsv` debt rows; no `.gitattributes` edits.
- **Required manuals** (read before editing covered paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wswhiteboard/assets/)

## Prior Decisions

- 5b1ce1327dbc0e5d1631bff48d84678544c42fee (2026-12-21, commit): "Retry reset rule: reposition(attempt=0) is an external trigger — if _rafId is pending it cancels that frame and schedules attempt 1; only scheduled retries (attempt>0) coalesce." — bearing: constrains
- f115ab5c297749b7797a04bba4cac4dc280b47fc (2026-12-16, commit): "Derive offsets and line positions from actual frame content and raw LF source rather than pinning absolute offsets; preserve 59392/49152 byte caps and the default 40960 cap." — bearing: constrains
- 23ef66bc59f584174c478a59e62c1109adb1f14b (2026-12-14, commit): "VIEW_FRAME_BASE_CSS is appended AFTER the ws-view stylesheet (spine text said BASE + assets) so frame overrides win on equal specificity" — bearing: constrains
- 1e32875ed6cbed67079622a79d406ca0e1c2c967 (2026-12-13, commit): "Reused the existing dashboard and whiteboard serving lists and extracted shared frame, viewer, document-frame, answer, and settings assembly helpers to prevent manifest drift." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Two source assets become nine fragments; render_assets.go, script_bundles.go, render.go, build.mjs and existing readers are synchronized. |
| scope.surface | cross-module | wswhiteboard, wsdashboard, frontend build and frontendcontract share the ordered asset manifests. |
| scope.new_public_symbol | no | SharedAssets.AnswersScript and existing served CSS/JS remain byte-identical; no new caller-facing symbol. |
| scope.new_type_contract | no | Existing SharedAssets and manifest source-part contract retained; no wire/store schema additions. |
| scope.test_surface | existing | Existing Go/JS/browser readers, CSS animation guard, loaf attribution and frontendcontract suites. |
| complexity.reuse_points | confirmed | render_assets.go#L57-L72 readPageSource; script_bundles.go#L151-L172 namedScriptParts; asset-source.cjs readAssetSource. |
| complexity.side_effect_risk | moderate | Classic IIFE spans four files; CSS cascade and both Go/frontend embedding orders must remain exact. |
| risk.correctness | moderate | script_bundles.go inserts separators; CSS animation and guards occupy different new partials. |
| risk.fit | low | Existing ordered page/stream lists and frontendcontract/source.go#L171-L208 already concatenate parts with source attribution. |
| risk.test | moderate | Standalone vm.Script checks and browser build-tag readers require explicit synchronized verification. |
| risk.security_or_contract | moderate | Exact runtime bytes, per-part attribution and three existing allowlist rows must remain invariant. |

## Phases

### Phase 1: Split ws-view.css (5 partials) and board-popup-composer.js (4 fragments) <= 30 KiB

Split `ws-view.css` into 5 ordered partials and `board-popup-composer.js` into 4 ordered classic-IIFE fragments, wire both ordered lists into `render_assets.go`, `script_bundles.go`, `frontend/build.mjs`, and `testdata/asset-source.cjs`, remove the `loaf-phase4-assets.test.cjs` grandfather exemption, update the 3 existing `allowlist.tsv` rows to their moved paths without adding debt rows, and sync all listed Go/JS/browser test readers to load concatenated ordered sources.

Deferred scope: no visual, CSS rule, composer behavior, or `pages.go` changes; other oversized files remain in sibling Wave 1 tickets referenced under `261127-refactor-split-oversized-multi-responsibility-files`.

Verification:
- `npm run --prefix agents-plugin-tool/frontend build && node agents-plugin-tool/frontend/build.mjs --check`
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- `npm run --prefix agents-plugin-tool/frontend verify` (run via `ws/exec.locked`; includes `TestFrontendSourceContract`, `TestJSTestwaitRatchet`, `ws-view.test.cjs`, `loaf-phase4-*.test.cjs`, `board-popup-placement.test.cjs`, and `topic-reply-bar.test.cjs`)
- `node --test agents-plugin-tool/internal/wsdashboard/testdata/session-swap-audit-bootstrap-composer.test.cjs`
- With an installed Chromium and `WS_PLAYWRIGHT_MODULE` set to the absolute Playwright module path, set `WS_REQUIRE_FRONTEND_BUILD=1` and run `node --test agents-plugin-tool/internal/wswhiteboard/testdata/dogfood-browser.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs`; require execution without skips. Run `node agents-plugin-tool/internal/wsdashboard/testdata/indicator-compositing.browser.cjs` with the same environment. Use `ws/exec.locked` for this browser suite; record inherited `NODE_PATH` / `PLAYWRIGHT_BROWSERS_PATH` where needed.
- `(cd agents-plugin-tool && go test -count=1 ./internal/wswhiteboard)`
- `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run '^TestCSSInfiniteAnimationBudget$')`
- `(cd agents-plugin-tool && go test -tags browser -count=1 ./internal/wsdashboard -run '^(TestBoardSwapCarriesACheckRowsAnswer|TestBoardNoteImages|TestRestoreHeldKeepsTheNewestSendsAnswer|TestSelectionComposer|TestSelectionSourceExtractionCRLFParity|TestComposerCapsuleVisibility)$')` (verify every named case executes without skips; check_answers_test.go, note_images_test.go and selection_composer_test.go require the browser build tag). Use the repository browser harness environment documented in frontend-authoring.md; `verify` alone does not run browser-tagged cases or *.browser.cjs.
- `(cd agents-plugin-tool && go test -count=1 ./internal/mcp -run '^TestDashboardBoardMemoTracksDevAssetGenerations$')` (verify `>0` tests execute and pass)
- Capture original `ws-view.css` and `board-popup-composer.js` from the implementation base and compare their raw bytes with the ordered concatenation after splitting; verify exact equality for each, alongside bundle-order and source-attribution tests.
- Confirm `wc -c <= 30,720 B` on all 9 split asset files:
  - `ws-view.css`, `ws-view-canvas.css`, `ws-view-controls.css`, `ws-view-editorial.css`, `ws-view-surfaces.css`
  - `board-popup-composer.js`, `board-popup-composer-ui.js`, `board-popup-composer-lifecycle.js`, `board-popup-composer-position.js`

### Result (ed1c595174) - 2026-12-24

- **Landed commits** (branch `impl/develop/why-traps-stir`, base `a2ef787bce3f457cbd2d4f50d85d180d65c73ea0`):
  - `170104ff5e` — mechanically split `ws-view.css` into 5 ordered partials and `board-popup-composer.js` into 4 ordered classic-IIFE fragments (all `<= 30,720 B`), wired ordered manifests into `render_assets.go`, `render.go`, `script_bundles.go`, `frontend/build.mjs`, and `testdata/asset-source.cjs`, and relocated the 3 existing `allowlist.tsv` rows alphabetically with zero new debt (`DebtCeiling = 243`).
  - `ed1c595174` — synchronized all 17 Go/CJS/browser test readers (`css_animation_invariant_test.go`, `loaf-phase4-{assets,attribution}.test.cjs`, `ws_view_css_test.go`, `script_bundles_test.go`, `check_form_test.go`, `ws-view.test.cjs`, `dogfood-browser.test.cjs`, `indicator-compositing.browser.cjs`, `check_answers_test.go`, `note_images_test.go`, `selection_composer_test.go`, `board-popup-placement.test.cjs`, `session-swap-audit-bootstrap-composer.test.cjs`, `topic-reply-bar.test.cjs`, `board-snap-deck-{0512,p4}.browser.cjs`) and added embedded-fragment completeness and `ScriptBundles()["answers"]` / `PageAssets().AnswersScript` parity tests.
- **Exact byte sizes (`wc -c`, all `<= 30,720 B`) and SHA-256 byte-identity vs `a2ef787bce3f`:**
  - `ws-view.css` (`23,901 B`), `ws-view-canvas.css` (`13,853 B`), `ws-view-controls.css` (`14,126 B`), `ws-view-editorial.css` (`14,116 B`), `ws-view-surfaces.css` (`21,928 B`) -> total `87,924 B`, SHA-256 `63bf05fa3f16b5d2605579e569449666e4bbc10af80507f24c9189338fe426a1` (exact match).
  - `board-popup-composer.js` (`23,013 B`), `board-popup-composer-ui.js` (`20,050 B`), `board-popup-composer-lifecycle.js` (`16,048 B`), `board-popup-composer-position.js` (`11,232 B`) -> total `70,343 B`, SHA-256 `2c6b9b27379154284d00b370df52a17d397a82de5ec535e57453a07ca2b53d90` (exact match).
- **Verification:**
  - `npm run --prefix agents-plugin-tool/frontend build && node agents-plugin-tool/frontend/build.mjs --check && npm run --prefix agents-plugin-tool/frontend verify`: PASS (zero `assets/generated/` diff; includes `TestFrontendSourceContract`, `TestJSTestwaitRatchet`, `ws-view.test.cjs`, `loaf-phase4-*.test.cjs`, `board-popup-placement.test.cjs`, `topic-reply-bar.test.cjs`).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS.
  - `node --test agents-plugin-tool/internal/wsdashboard/testdata/session-swap-audit-bootstrap-composer.test.cjs`: PASS (27/27, 0 skip).
  - `(cd agents-plugin-tool && go test -count=1 ./internal/wswhiteboard)`: PASS.
  - `(cd agents-plugin-tool && go test -v -count=1 ./internal/wsdashboard -run '^TestCSSInfiniteAnimationBudget$')`: PASS.
  - `(cd agents-plugin-tool && go test -v -count=1 ./internal/mcp -run '^TestDashboardBoardMemoTracksDevAssetGenerations$')`: PASS (1/1).
  - `(cd agents-plugin-tool && go test -v -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$')`: PASS.
  - Browser suites (`NODE_PATH`/`WS_PLAYWRIGHT_MODULE`/`PLAYWRIGHT_BROWSERS_PATH`/`WS_REQUIRE_FRONTEND_BUILD=1`): `dogfood-browser.test.cjs` PASS (1/1), `indicator-compositing.browser.cjs` PASS (66 cases, 57 targets), Go `-tags browser` PASS for `TestBoardSwapCarriesACheckRowsAnswer`, `TestBoardNoteImages`, `TestRestoreHeldKeepsTheNewestSendsAnswer`, `TestSelectionSourceExtractionCRLFParity`, `TestComposerCapsuleVisibility`, `TestSelectionComposerPopupImagesAndOwnership`, `TestSelectionComposerPopupLifecycle`, `TestSelectionComposerDraftTextOnlyAndLostBytes` (0 skip).
  - Pre-existing unrelated harness failures (lead-confirmed out of scope, verified SHA-256 byte-identical input): `board-snap-deck-0512.browser.cjs`/`board-snap-deck-p4.browser.cjs` (`ReferenceError: boardJsonActive is not defined` in untouched `dashboard-board-staging.js:801`, commit `549dbf6650`) and `TestSelectionComposerSendSnapshotsAndCancel` (`ReferenceError: assetsSkewed is not defined` in untouched `dashboard-composer`, commit `33911218b3`).
- **Review (`full` 4-lens `:large` over `a2ef787bce3f457cbd2d4f50d85d180d65c73ea0..ed1c595174a4f00bd6f909a1e56988e86598c65a`):** `correctness` clean, `fit` clean (3 Minor nits noted), `test` clean (1 Minor nit noted), `performance` clean; 0 Critical, 0 Important, 0 escalation signals; 4 authenticated read-only clean receipts recorded.

