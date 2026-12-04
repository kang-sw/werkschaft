---
title: "ws-view.js 모듈 분할 및 TypeScript 번들 전환"
related:
  261201-feat-ws-whiteboard-view-dsl: introduces the ws-view.js runtime (done)
  261201-feat-ws-chat-view-dsl: shares ws-view.js for chat reply <ws:view> frames (done)
  261202-feat-ws-view-readable-articles-and-math: expanded ws-view.js with article/typography/math primitives (done)
  261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup: added 3-tier flowchart cards with offscreen DOM sizing and removed sticky depth controls (done)
  261203-feat-ws-view-panel-diff-gutter: added sub-block panel diff gutters and mount-target anchor rebinding in ws-view.js (done)
  261203-feat-ws-view-prompt-default-and-whiteboard-injection: landed prompt default adoption and whiteboard-only ws-view.md injection (done)
  261203-feat-ws-view-mermaid-vertical-default-and-auto-height: added natural pixel height clamping and vertical Mermaid defaults (done)
  261203-feat-ws-view-schema-warnings-and-kv-block-layout: added block-form <v:kv> layout and schema alignment (done)
  261203-feat-ws-act-generic-chat-action-tag: added per-view trust-token <ws:act> validation in ws-view.js (done)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a219888bda0a29c2
sage-review-completeness-reviewed: a219888bda0a29c2
completed: 2026-12-04
---

# Split ws-view.js into modular TypeScript bundles

## Background

After the fullscreen Mermaid viewport expansion (`0fef972e0`) and the subsequent `ws:view` feature tickets (`261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup`, `261203-feat-ws-view-panel-diff-gutter`, `261203-feat-ws-view-mermaid-vertical-default-and-auto-height`, `261203-feat-ws-view-schema-warnings-and-kv-block-layout`, `261203-feat-ws-act-generic-chat-action-tag`, and the doc-frame handler-order fix `6423f6a42`), `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` has grown to `3,489` lines (`151,679` bytes, ~148.1 KiB) as a single classic-script monolith. It mixes i18n/theme/Mermaid queue orchestration, DSL state grammar & preprocessing, HTML/SVG/chip/action sanitization, `<v:*>` primitive & editorial article compilation (including term popovers and panel diff gutters), interactive Mermaid canvas & 3-tier flowchart card measurement, camera/minimap controls, and the fullscreen viewport/focus controller.

Per owner `(59)=a` (2026-12-03), `ws-view.js` was kept untouched during the v0.55 canary window. Now that `v0.55.0` shipped 7/7 GREEN and all related `ws:view` feature tickets have landed in `.done/`, owner `(2106)=a` lifted the hold to modularize `ws-view.js` into typed TypeScript modules under `agents-plugin-tool/frontend/src/` built via `agents-plugin-tool/frontend/build.mjs` per `ai-docs/manuals/frontend-typescript.md`.

## Decisions

- **Post-v0.55-canary hold lifted (owner `(2106)=a`, 2026-12-04; supersedes `(59)=a` hold):** Now that `v0.55.0` shipped 7/7 GREEN and the related `ws:view` feature tickets have landed in `.done/`, proceed with modularizing `ws-view.js` into TypeScript modules and retiring the monolith.
- **Generated `.mjs` tracking and CI/release verification policy (owner-verified, 2026-12-04):** Keep strict compliance with `ai-docs/manuals/frontend-typescript.md` — generated bundles under `agents-plugin-tool/internal/wsdashboard/assets/generated/` (`ws-view.mjs` and `ws-view-classic.mjs`) remain git-ignored build output (only `PLACEHOLDER` is tracked in Git) and are produced at build/CI/release time. Register the new bundles in every build/CI/release verification list that enumerates generated module names (`scripts/dev.py`, `scripts/test_dev_frontend.py`, `agents-plugin-tool/scripts/build-release-assets.sh`, `.github/workflows/ws-mcp-release.yml`, and `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go`, while verifying `.github/workflows/ws-mcp-ci.yml` covers them via `frontend/build.mjs --install`, `npm run --prefix frontend verify`, and `WS_REQUIRE_FRONTEND_BUILD=1`).
- **Dual ESM + classic IIFE bundle delivery (technical, following `textfile.ts` / `textfile-classic.mjs`):** Author `agents-plugin-tool/frontend/src/ws-view.ts` as the ESM entry (compiled by `frontend/build.mjs` to `assets/generated/ws-view.mjs` with typed exports, satisfying `frontend-typescript.md` and `TestGeneratedAssetEmbedSmoke`), and add a companion classic IIFE build in `frontend/build.mjs` compiling a dedicated bootstrap entry `agents-plugin-tool/frontend/src/ws-view/classic.ts` into `assets/generated/ws-view-classic.mjs` (added to `pruneStale`'s `keep` set, matching `textfile-classic.mjs` and `macos-word-nav-classic.mjs`). Using a dedicated classic bootstrap entry rather than `globalName` over `ws-view.ts` keeps `window.WsView` limited strictly to `{ mount, refreshTheme, focusDiagram, evalExpr }` without leaking internal typed exports onto `window`.
  - *Rationale:* `<ws:view>` frames run in opaque-origin `srcdoc` iframes (`frameSandbox` without `allow-same-origin`) via `<script src="wb-ws-view-<hash>.js">`, served by `serveFrameAsset` (`agents-plugin-tool/internal/wsdashboard/page_history_routes.go`) with no CORS header (pinned by `agents-plugin-tool/internal/wsdashboard/pages_routes_test.go`). `<script type="module">` from an opaque origin triggers CORS (`Origin: null`) and defers execution, which would break `serveFrameAsset`'s no-CORS contract, synchronous execution order after `doc-frame.js`/`mermaid-init.js`/`math-init.js`, and `window.WsView` / `window.__wbMermaid` registration.
  - *Rejected:* Switching `<ws:view>` frames to `<script type="module">` with `Access-Control-Allow-Origin: *` (weakens the pinned no-CORS contract on frame routes and alters classic script timing).
- **Single generated directory and `wswhiteboard` provider hook (technical):** Keep `agents-plugin-tool/internal/wsdashboard/assets/generated/` as the single generated-bundle directory rather than adding a second `internal/wswhiteboard/assets/generated/` embed tree. Because `wsdashboard` imports `wswhiteboard` (so `wswhiteboard` cannot import `wsdashboard`), `wswhiteboard` exposes a generated view-script provider hook (wired by `wsdashboard`'s `init()` to read the embedded copy via `generatedAssetFrom(nil, "ws-view-classic.mjs")`), reads `internal/wsdashboard/assets/generated/ws-view-classic.mjs` directly from `wsdevassets.Root` when `wswhiteboard`'s dev assets are enabled, and uses a test-only relative-path disk fallback (`../wsdashboard/assets/generated/ws-view-classic.mjs`) strictly when no provider is registered (standalone package tests such as `go test ./internal/wswhiteboard` where `wsdashboard` is not linked; `cmd/ws-mcp` always links `wsdashboard` and registers the provider). On a clean checkout without Node (`fs.ErrNotExist` and `WS_REQUIRE_FRONTEND_BUILD != "1"`), `buildAssets` treats a missing `ws-view-classic.mjs` (from either the provider or the test-only fallback) as absent (empty `viewJSFile`, omitted `<script>` tag, `FrameAsset("")` returns `ok=false`) so unrelated `wswhiteboard` and `wsdashboard` tests still pass; tests that require the compiled view bundle skip unless `WS_REQUIRE_FRONTEND_BUILD=1`, in which case they fail loudly.
  - *Rejected:* Creating a second `internal/wswhiteboard/assets/generated/` directory and duplicating build outputs, `.gitignore` rules, and release checks.
- **Compatibility tier `T0`:** Client-side runtime bundling and Go asset-loading refactor only (`ai-docs/manuals/release-compatibility.md`); no `<ws:view>` DSL syntax, server payload, MCP tool, `/mcp` hello, tracker event, config/rsrc manifest, or store format change.

## Constraints

- **TypeScript build contract:** Follow `ai-docs/manuals/frontend-typescript.md` (`strict: true`, `erasableSyntaxOnly`, relative `.ts` imports, shared sub-modules under `agents-plugin-tool/frontend/src/ws-view/` so `build.mjs` emits only the intended top-level entry `ws-view.mjs` plus the explicit classic IIFE `ws-view-classic.mjs` into `agents-plugin-tool/internal/wsdashboard/assets/generated/`, never commit generated outputs other than `PLACEHOLDER`).
- **Sandboxed iframe & public-route parity:** Preserve `frameSandbox` (`allow-scripts allow-popups allow-popups-to-escape-sandbox`, no `allow-same-origin` in `agents-plugin-tool/internal/wswhiteboard/render.go`), content-hashed `wb-ws-view-<12-hex>.js` route naming (`FrameAsset`, `pages_routes_test.go`), no-CORS `serveFrameAsset` headers, synchronous classic boot order after `doc-frame.js`/`mermaid-init.js`/`math-init.js`, `window.WsView = { mount, refreshTheme, focusDiagram, evalExpr }`, and shared `window.__wbMermaid` queue serialization.
- **Visual, behavioral & security parity:** Preserve all existing `<ws:view>` UX and CSS contracts (`ws-view.css`), 3-tier flowchart card offscreen DOM sizing, sub-block panel diff gutters (`data-wsv-diff` + `wbPanelDiff.rebind`), vertical Mermaid default & natural pixel height clamping, `<v:kv>` scalar/block layout, term popovers, trusted `<ws:wref>` chip and per-view trust-token `<ws:act>` validation (`data-wsv-act-token` / `data-ws-act-trust`), sanitizer allowlists, fullscreen viewport/zoom modal, and accessibility/animation-pause semantics (`ai-docs/manuals/dashboard-style.md`).
- **Obsolete code retirement:** Phase 2 must delete `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`, remove `assets/ws-view.js` from `wswhiteboard/render.go`'s `//go:embed` directive, and retire the string-replace helper injection hack in `wswhiteboard/testdata/ws-view.test.cjs` (migrating internal helper unit tests to `frontend/src/ws-view/*.test.ts` and testing the compiled classic bundle directly in `ws-view.test.cjs` and `dogfood-browser.test.cjs`).
- **Tests:** Follow `ai-docs/manuals/testing.md` (`npm run --prefix agents-plugin-tool/frontend verify`, `node --test`, Go `generatedAssetFrom` / `TestGeneratedAssetEmbedSmoke` tests, `scripts/test_dev_frontend.py`, and existing `ws-view.test.cjs`, `ws-view.browser.cjs`, `ws-view-fullscreen.browser.cjs`, and `dogfood-browser.test.cjs` suites).
- **No domain coupling:** Preserve zero domain coupling in `ws-view` modules (`261203-feat-ws-act-generic-chat-action-tag`); do not reference host-specific action names or repo-internal metadata in emitted strings (`ai-docs/manuals/shipped-surface-boundary.md`).
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261203-feat-ws-act-generic-chat-action-tag (2026-12-04, commit 07ba36c0): "Preserve createView(rawDsl, mountTarget, diffPayload, sourceEl), the D2 diff bootstrap/rebind, D1 diagram cards and D3 Mermaid sizing." — bearing: constrains
- 1a3e0361 (2026-12-04, commit): "Read data-wsv-diff exclusively from the server-emitted <script type="text/ws-view"> element and never from srcRoot or inner elements" — bearing: constrains
- c2acc9e1 (2026-12-03, commit): "Copying the source srcdoc and exact sandbox retains the opaque-origin boundary; reparenting the source iframe was rejected because it reloads live state" — bearing: constrains
- 261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup (2026-12-03, commit f8886c20): "Use the existing standalone rail toggle path for article disclosures rather than retaining mode/controller state." — bearing: constrains
- 261202-feat-ws-view-readable-articles-and-math (2026-12-02, commit dfc3dcf9): "Tracks SVG allowlist depth via an explicit counter (svgContextDepth) inside <v:term> and <v:figure> and strips <foreignObject> in DANGEROUS_TAGS" — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, commit 7bdd3bf3): "Capture source is byte-preserving apart from resolved wref chips and collision-free script-closing escapes; no persisted shape changes or additional per-render file operations." — bearing: constrains
- 261203-feat-ws-view-panel-diff-gutter (2026-12-03, Decisions): "deferred the TypeScript modularization refactor of ws-view.js past the v0.55 canary to avoid untested structural bundling churn" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/ws-view/, frontend/build.mjs, internal/wswhiteboard/render.go and reply_view.go, internal/wsdashboard/generated_assets_test.go, scripts/dev.py and CI/release workflows under the paths named below |
| scope.surface | cross-module | wswhiteboard provider hook consumed by wsdashboard; shared window.WsView runtime serves board and chat frames |
| scope.new_public_symbol | yes | Phase 2 proposes an exported provider hook such as RegisterGeneratedViewScript |
| scope.new_type_contract | yes | Phase 2 introduces the generated-script provider callback contract across Go packages; Phase 1 adds typed ESM exports |
| scope.test_surface | new-files | frontend/src/ws-view/*.test.ts plus existing wswhiteboard/testdata/ws-view.test.cjs and wsdashboard/generated_assets_test.go |
| complexity.reuse_points | confirmed | frontend/build.mjs entry discovery and classicOptions/wordNavOptions; generated_assets.go generatedAssetFrom; render.go buildAssets/FrameAsset; reply_view.go frameDocument; ws-view.js shared Mermaid queue and compiler |
| complexity.side_effect_risk | high | Replacing the complete shared runtime changes initialization, asset availability, and every board/chat view's execution path |
| risk.correctness | high | Closure extraction must retain compiler state, async diagram sizing, theme redraws, panel diff locators and fullscreen lifecycle across 3,489 lines |
| risk.fit | moderate | Dual bundle and provider design fits existing build and import direction but introduces a new cross-package registration and disk fallback |
| risk.test | high | Helper injection retirement and unbuilt-checkout handling require coordinated TypeScript, Node, Go and real-browser coverage |
| risk.security_or_contract | high | Preserve token-validated actions, sanitizer allowlists, opaque-origin sandbox and exact-name public frame routes during complete runtime replacement |

## Phases

### Phase 1: Extract modular TypeScript ws-view runtime under frontend/ with parity tests and build/CI wiring

Extract all functional responsibilities of the current `3,489`-line `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` into cohesive, strictly typed TypeScript modules under `agents-plugin-tool/frontend/src/ws-view/` and a top-level entry `agents-plugin-tool/frontend/src/ws-view.ts`, without modifying or removing `ws-view.js` yet:

- **Module decomposition (`frontend/src/ws-view/`):**
  - `i18n-theme.ts` (or equivalent): `VIEW_I18N`, `viewT`, palette/color helpers, `resolvePalette`, `buildMermaidConfig`, and shared `window.__wbMermaid` queue integration (`enqueueMermaid`).
  - `dsl.ts`: state grammar (`parseStateSpec`, `evalAtom`, `evalExpr`, `extractPrimaryKey`), tag/attribute/DSL preprocessing (`dedent`, `parseTagAttrs`, `scanTagEnd`, `stripNamedAttr`, `expandSelfClosing`, `extractTermBodies`, `preprocessDsl`), and `assignSourceLocators`.
  - `sanitize.ts`: `DANGEROUS_TAGS`, `SAFE_TAGS`, `SVG_SAFE_TAGS`, `SVG_SAFE_ATTRS`, tone normalization, `safeURL`, `validChip`, `validAct` (`data-ws-act-trust` token check), and `isChipEvent`.
  - `mermaid-helpers.ts`: `diagramType`, `isFlowDiagram`, `declaredFlowIds`, `prepareMermaidSource`, `findNodeHost`, `parseEdgeEndpoints`.
  - `zoom.ts`: `ensureZoomOverlay` and `openZoomPreview` lightbox modal.
  - `terms.ts`: term popover / inline narrow-mode card rendering, hover/pin timers, and positioning.
  - `compiler.ts`: `createView`, element/editorial children compilation for all `<v:*>` primitives (including `<v:article>`, `<v:beat>`, `<v:step>`, `<v:deep>`, `<v:kv>` scalar/block, `<v:compare>`, `<v:tabs>`, `<v:drawer>`, `<v:when>`, `<v:card>`), `recordLocator` / panel diff gutter binding (`data-wsv-diff`, `wbPanelDiff.rebind`), KaTeX hydration (`hydrateViewMath`), interactive actions, and `sync`.
  - `canvas.ts`: `buildInteractiveCanvas` (camera pan/zoom/minimap, 3-tier flowchart card offscreen DOM sizing & tile height retry, natural pixel height clamping, degenerate layout recovery, scene/beat/node focus, detail views, and fullscreen focus handshake) plus `refreshTheme` / `focusDiagram`.
  - `frontend/src/ws-view.ts` (ESM entry) + dedicated classic bootstrap entry `frontend/src/ws-view/classic.ts` wired in `frontend/build.mjs` producing both `assets/generated/ws-view.mjs` (ESM) and `assets/generated/ws-view-classic.mjs` (IIFE, without `globalName`, assigning exclusively `window.WsView = { mount, refreshTheme, focusDiagram, evalExpr }`, observing `data-theme`, and mounting `script[type="text/ws-view"][data-wsv-escape]`).
- **Build configuration (`agents-plugin-tool/frontend/build.mjs`):**
  - Add `ws-view-classic.mjs` to `pruneStale`'s `keep` set and build `frontend/src/ws-view/classic.ts` with `format: "iife"` (no `globalName`, in both one-shot and `--watch` modes) alongside the automatic ESM build of `src/ws-view.ts` -> `ws-view.mjs`.
- **Unit & parity tests (`frontend/src/ws-view/*.test.ts`):**
  - Port and expand unit coverage for every helper previously patched out of `ws-view.js` by `ws-view.test.cjs` (`evalExpr`, `preprocessDsl`, `parseTagAttrs`, `declaredFlowIds`, `prepareMermaidSource`, `diagramType`, `safeURL`, `enqueueMermaid`, `normalizeTone`, `VIEW_I18N`, `viewT`, `SVG_SAFE_TAGS`, `SVG_SAFE_ATTRS`, `DANGEROUS_TAGS`, `assignSourceLocators`, `validAct`, `isChipEvent`), plus modular tests for term popovers, panel diff locator application, and canvas/camera/fullscreen state transitions.

Verification:

- `npm run --prefix agents-plugin-tool/frontend verify` (`tsc` on browser & test tsconfigs + `node --test 'src/**/*.test.ts'`) passes.
- `node agents-plugin-tool/frontend/build.mjs --check` and `node agents-plugin-tool/frontend/build.mjs` succeed cleanly, emitting non-empty `assets/generated/ws-view.mjs` and `assets/generated/ws-view-classic.mjs`, with zero edits to `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`.

### Result (f09bfecf4) - 2026-12-04

- Extracted the 3,489-line `ws-view.js` runtime into strictly typed modules under `agents-plugin-tool/frontend/src/ws-view/` (`types.ts`, `i18n-theme.ts`, `dsl.ts`, `sanitize.ts`, `mermaid-helpers.ts`, `zoom.ts`, `terms.ts`, `canvas.ts`, `compiler.ts`, `bootstrap.ts`, `classic.ts`) plus ESM entry `agents-plugin-tool/frontend/src/ws-view.ts` and modular unit test suites (`i18n-theme.test.ts`, `dsl.test.ts`, `sanitize.test.ts`, `mermaid-helpers.test.ts`, `terms.test.ts`, `runtime.test.ts`, `test-dom.ts`).
- Wired `ws-view-classic.mjs` (IIFE, no `globalName`, one-shot/`--check`/`--watch`, `pruneStale` keep set) alongside `ws-view.mjs` in `agents-plugin-tool/frontend/build.mjs`.
- Commits: `531aaef94`, `fc0b759ae`, `2a7a50068`, `28c18657a`, `dd90eba99`, `f09bfecf4`.
- Verification (on `w5090`): `npm run --prefix agents-plugin-tool/frontend verify` (`tsc` browser + test + `node --test "src/**/*.test.ts"`) passed `754/754` (including `53/53` new `ws-view` tests); `node frontend/build.mjs --check` (`23` bundles in `91ms`) and `node frontend/build.mjs` (`23` bundles in `125ms`) emitted `ws-view.mjs` (`140,997` bytes) and `ws-view-classic.mjs` (`149,277` bytes); `git diff cf67168ff -- agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` was empty and no generated `.mjs` files were tracked.

### Phase 2: Cut over Go asset loading, register CI/release build checks, update tests, and retire monolith ws-view.js

Wire `wswhiteboard` and `wsdashboard` to serve the generated `ws-view-classic.mjs` bundle across embedded, dev-assets, standalone-test, and clean-checkout modes, register `ws-view.mjs` and `ws-view-classic.mjs` in all build/CI/release verification lists, migrate Node/browser test harnesses, and delete the monolith:

- **Go asset loading & clean-checkout handling:**
  - In `agents-plugin-tool/internal/wswhiteboard/render.go` and `reply_view.go`: remove `assets/ws-view.js` from `//go:embed`; expose a generated view-script provider hook (e.g., `RegisterGeneratedViewScript`) so `wsdashboard` supplies `generatedAssetFrom(nil, "ws-view-classic.mjs")` via `init()` without introducing a circular import.
  - When `wswhiteboard` dev assets are active (`devAssets.Load() != nil`), read `internal/wsdashboard/assets/generated/ws-view-classic.mjs` through `wsdevassets.Root` (rebuilding on next request with `node build.mjs --watch`).
  - Strictly when no provider is registered (documented as test-only for standalone package tests such as `go test ./internal/wswhiteboard` where `wsdashboard` is not linked; `cmd/ws-mcp` always registers the provider), fall back to reading `../wsdashboard/assets/generated/ws-view-classic.mjs` on disk and treat `fs.ErrNotExist` as absent.
  - Preserve `wb-ws-view-<12-hex>.js` content-hashed naming via `newFrameFile("js", ...)` and `FrameAsset`; guard against empty `viewJSFile.name` when the frontend build has not run (`fs.ErrNotExist` on a clean checkout without Node) so `FrameAsset("")` returns `ok=false`, `frameDocument` omits `<script src="">`, and unrelated whiteboard/dashboard tests still pass.
- **Build, CI, and release verification registration:**
  - `scripts/dev.py` (`build_remote` non-empty bundle check loop) and `scripts/test_dev_frontend.py`: add `ws-view` and `ws-view-classic` to the verified generated modules list.
  - `agents-plugin-tool/scripts/build-release-assets.sh`: add `test -s` checks for `internal/wsdashboard/assets/generated/ws-view.mjs` and `internal/wsdashboard/assets/generated/ws-view-classic.mjs`.
  - `.github/workflows/ws-mcp-release.yml` (`windows-smoke`): add `Test-Path` / `.Length` checks for `ws-view.mjs` and `ws-view-classic.mjs`.
  - Verify `.github/workflows/ws-mcp-ci.yml` builds, runs `npm run --prefix frontend verify`, and sets `WS_REQUIRE_FRONTEND_BUILD=1` for all Go test shards (no hard-coded module list missed).
  - `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go`: add `ws-view.mjs` and `ws-view-classic.mjs` to `TestGeneratedAssetEmbedSmoke` (checking compiled exports / `WsView`), and add a `generatedAssetFrom` dev-root test (matching `TestUserAlertModuleDevRoot` / `TestGeneratedAssetDevRoot`).
- **Test migration & monolith retirement:**
  - Delete `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`.
  - Update `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs` to load `../../wsdashboard/assets/generated/ws-view-classic.mjs` (skipping cleanly when unbuilt unless `WS_REQUIRE_FRONTEND_BUILD=1`, extending the unconditional unbuilt-bundle skip in `textfile_classic.test.js` with the required CI failure (`agents-plugin-tool/internal/wsdashboard/textfile_classic.test.js#L8-L10`)), removing the monolith string-replace hack and testing public `window.WsView` runtime behavior and `__wbMermaid` script-order parity with `mermaid-init.js` (while internal helper tests live in `frontend/src/ws-view/*.test.ts`).
  - Update `agents-plugin-tool/internal/wswhiteboard/testdata/dogfood-browser.test.cjs` to read `ws-view-classic.mjs` instead of `assets/ws-view.js`.
  - Update clean-checkout skip/fail behavior in `wswhiteboard/ws_view_test.go` (`TestWSViewPanelScopeAndAssets`, `TestWSViewReplyPayloadIdentityAndAssets`) and `wsdashboard/pages_routes_test.go` (`TestWSViewAssetsArePublicExactNames`) so `WS_REQUIRE_FRONTEND_BUILD=1` fails if `ws-view-classic.mjs` is missing while unbuilt clean checkouts skip cleanly.
  - Update stale comments referencing `ws-view.js` in `agents-plugin-tool/internal/wswhiteboard/ws_view_diff.go` and `ws_view_lint.go` to point to `agents-plugin-tool/frontend/src/ws-view/`.

Verification:

- `npm run --prefix agents-plugin-tool/frontend verify` and `node agents-plugin-tool/frontend/build.mjs` pass.
- `python3 -m unittest discover -s scripts -p 'test_dev*.py' -v` passes.
- `WS_REQUIRE_FRONTEND_BUILD=1 go test ./internal/wswhiteboard ./internal/wsdashboard` (including `TestGeneratedAssetEmbedSmoke`, `TestGeneratedAssetDevRoot`, `TestWSViewPanelScopeAndAssets`, `TestWSViewReplyPayloadIdentityAndAssets`, `TestWSViewRuntime`, `TestWSViewAssetsArePublicExactNames`, `TestCSSClassesDoNotCollideAcrossModules`) passes on remote build host (`w5090`).
- Clean-checkout check (temporarily without `ws-view*.mjs` and `WS_REQUIRE_FRONTEND_BUILD` unset): `go test ./internal/wswhiteboard ./internal/wsdashboard -run 'TestGeneratedAsset|TestWSView|TestFrameAssets'` compiles and passes/skips cleanly.
- Playwright browser acceptance suites (`TestWSViewBrowser`, `TestWSViewFullscreenBrowser`, `TestWSViewMermaidFullscreenBrowser`, and `dogfood-browser.test.cjs`) pass on remote build host (`w5090`).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `GOOS=windows go vet ./...` pass, and `git status` confirms no generated `.mjs` files are tracked under `assets/generated/` (only `PLACEHOLDER`).

### Result (c96d7e62f) - 2026-12-04

- Cut over `agents-plugin-tool/internal/wswhiteboard/render.go` and `reply_view.go` from embedded `assets/ws-view.js` to the generated `ws-view-classic.mjs` bundle via exported `RegisterGeneratedViewScript` (wired from `wsdashboard/generated_assets.go`'s `init()`), `wsdevassets.Root` live dev-root loading, test-only relative disk fallback strictly when no provider is registered, clean-checkout `fs.ErrNotExist` degradation (empty `viewJSFile`, `FrameAsset("")` returning `ok=false`, omitted empty `<script>` tag), and retired `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`.
- Registered `ws-view.mjs` and `ws-view-classic.mjs` across `scripts/dev.py`, `scripts/test_dev_frontend.py`, `agents-plugin-tool/scripts/build-release-assets.sh`, `.github/workflows/ws-mcp-release.yml`, and `agents-plugin-tool/internal/wsdashboard/generated_assets_test.go` (including `TestWSViewModuleDevRoot`); confirmed `.github/workflows/ws-mcp-ci.yml` already builds, verifies, and sets `WS_REQUIRE_FRONTEND_BUILD=1`.
- Migrated `ws-view.test.cjs` (removing the monolith string-replace helper-injection hack while keeping compiled-bundle runtime, `__wbMermaid` order, `doc-frame.js`, server-only `data-wsv-diff`, `ws:act`, and CSS checks), `dogfood-browser.test.cjs`, `ws_view_test.go` (plus `TestWSViewAbsentGeneratedScriptDegradesCleanly`), `pages_routes_test.go`, `ws_view_browser_test.go`, `ws_view_fullscreen_browser_test.go`, and updated stale comments in `ws_view_diff.go` and `ws_view_lint.go`. Aligned `wsdashboard/testdata/ws-view-fullscreen.browser.cjs` (`c96d7e62f`) with commit `3c364e0f5`'s 3-tier flowchart card contract (inline `.wsv-tile-detail`, `data-ws-active`, layered `Escape`).
- Commits: `84183be7d` (Phase 2 cutover & monolith deletion), `c96d7e62f` (`wsdashboard` fullscreen flowchart test alignment).
- Verification (on `w5090`):
  - `npm run --prefix agents-plugin-tool/frontend verify`: `754/754` pass; `build.mjs --check` & `build.mjs`: `23` bundles pass.
  - `python3 -m unittest discover -s scripts -p 'test_dev*.py' -v`: `48/48` OK (`1.474s`).
  - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`: pass.
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 ./internal/wswhiteboard`: pass (`145.8s`, including `TestWSViewRuntime` `15/15` CJS subtests, `TestWSViewPanelScopeAndAssets`, `TestWSViewReplyPayloadIdentityAndAssets`, `TestWSViewAbsentGeneratedScriptDegradesCleanly`).
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -v ./internal/wsdashboard -run '^(TestGeneratedAssetEmbedSmoke|TestGeneratedAssetDevRoot|TestWSViewModuleDevRoot|TestWSViewAssetsArePublicExactNames|TestCSSClassesDoNotCollideAcrossModules)$'`: pass. (Full `internal/wsdashboard` also passed all `ws:view`/generated/CSS tests; only pre-existing `TestScriptLineStartMetadata` and `TestSelection*` failed on `w5090` due to untouched `dashboard-bg-exec-monitor.js` `w/crlf` working-copy line endings from the Windows checkout.)
  - Playwright acceptance: `TestWSViewBrowser` (`98.83s`), `TestWSViewFullscreenBrowser` (`9.03s`), `TestWSViewMermaidFullscreenBrowser` (`16.94s`), and `dogfood-browser.test.cjs` (`1/1`, `1.52s`) all passed.
  - Clean-checkout absent-bundle check (without `ws-view*.mjs`): unset `WS_REQUIRE_FRONTEND_BUILD` passed/skipped cleanly in both `wswhiteboard` (`0.67s`) and `wsdashboard` (`0.92s`), while `WS_REQUIRE_FRONTEND_BUILD=1` failed loudly on `TestWSViewPanelScopeAndAssets`, `TestWSViewAssetsArePublicExactNames`, and `ws-view.test.cjs`.
  - `GOOS=windows go vet ./...`: pass; `code-review-lite`: clean (`Remaining: none`); `git status`: no generated `.mjs` files tracked or untracked (only `PLACEHOLDER`).


## Resolution (2026-12-04)

Completed Phase 1 (modular TypeScript extraction under `agents-plugin-tool/frontend/src/ws-view/`, `src/ws-view.ts`, dual ESM + classic IIFE `frontend/build.mjs` wiring, and unit tests) and Phase 2 (Go `RegisterGeneratedViewScript` provider hook, `wsdashboard` `init()` registration, dev-root live loading, clean-checkout absent-bundle degradation, CI/release verification registration, test migration, and deletion of monolith `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js`). All frontend, Python, Go, Playwright browser acceptance, clean-checkout, package-assets, `GOOS=windows go vet`, and `code-review-lite` checks passed.
