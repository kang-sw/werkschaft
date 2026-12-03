---
title: "ws:view v:mermaid 수직(TD) 기본화 및 그래프 자연 높이 클램프 자동 배정"
related:
  261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup: sibling ws-view.js / ws-view.md work on track/v0.55.1
  261203-feat-ws-view-panel-diff-gutter: sibling ws-view work on track/v0.55.1
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b1a582c490472264
sage-review-completeness-reviewed: b1a582c490472264
completed: 2026-12-04
---

# Default `<v:mermaid>` to Vertical (`TD`) Flow and Clamped Natural Height

## Background

In `<ws:view>` panels and chat replies, `<v:mermaid>` diagrams retain their authored direction; the convention example uses `flowchart LR`, and omitted heights default to `430px` (`540px` with `<v:beat>`) (`agents-plugin-tool/internal/wsdoc/conventions/ws-view.md#L35-L43`; `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js#L1943-L1959`). Inspection of the renderer (`ws-view.js`, `ws-view.css`) and shipped conventions (`ws-view.md`) confirms that neither the renderer nor the iframe host requires horizontal layout: the renderer preserves authored direction and independently defaults omitted height to `430px` (`540px` with beats), while the single diagram example in `ws-view.md` requests `flowchart LR` and `height="430"`.

Because `<v:node>` flowchart tiles are horizontally wide relative to their height (`174–238px` wide × `46–64px` tall in the current tree at `ws-view.js#L417-L418`, expanding to `340px` wide embedded 3-tier cards under sibling ticket `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup`, with `rankSpacing: 64` at `ws-view.js#L156`), `flowchart LR` grows rapidly along the horizontal axis. At the default `100%` readable zoom inside narrow/medium chat bubbles, whiteboard columns, Messenger panes, or panes sharing horizontal space with a `336px` side sheet (for native SVG diagrams), multi-rank `LR` diagrams overflow horizontally while under-utilizing vertical space.

Switching the default authoring convention to vertical `flowchart TD` and sizing diagrams with omitted or `height="auto"` to the laid-out graph's natural pixel height clamped to `[360px, 720px]` (`min 440px` when `<v:beat>` is present) lets compact and medium vertical diagrams render cleanly at `100%` zoom without horizontal clipping, awkward vertical void on small graphs, or iframe resize loops, while bounding tall graphs at `720px` with pan, minimap, `Fit` overview, and fullscreen expand.

## Decisions

- **Default authoring direction = `flowchart TD` (vertical)** (Owner `(1942)=a`): Update `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (the canonical bundled `ws-view` convention) so `<v:mermaid>` examples and guidance default to `flowchart TD`, reserving `flowchart LR` for compact 2–3 node horizontal pipelines.
  - *Rejected:* Silently rewriting authored `flowchart LR` into `TD` in the renderer (could break explicitly intended horizontal pipelines or timelines).
- **Omitted or `height="auto"` = clamped natural pixel height `[360px, 720px]`** (Owner `(1942)=a`): When `<v:mermaid>` omits `height`, sets `height="auto"` (case-insensitive), or supplies a non-positive/non-numeric value, compute the rendered diagram's natural pixel height from settled SVG geometry plus chrome padding (`computePadding()` returns `{ x: 24, top: scenes ? 54 : 38, bottom: 56 }` at `ws-view.js#L2058-L2063`) and breathing margin, and set `--wsv-canvas-h` to `clamp(360, naturalH, 720)` (`min 440` when `<v:beat>` is present so the beat split stays usable). Explicit positive numeric `height="<px>"` (including `px` suffix parsed by `parseInt`) continues to be honored verbatim.
  - *Rejected:* Raising the static fallback height only (`430px -> 580px`) — wastes vertical space on small 2-node graphs while still clipping multi-rank vertical flows; auto-starting in `Fit` zoom — owner prefers `100%` crisp readable start with vertical space sized to fit.
- **(1943) [announced] Compatibility with sibling 3-tier flowchart card ticket (`261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` Decisions `(06)=a`, `(11)=a`):** Auto-height computes `--wsv-canvas-h` dynamically from the settled rendered SVG height (`worldSize.h`) inside `mountSvgGeometry()` whenever a non-degenerate layout commits, so it works identically with both current compact tiles (`174–238px`) and post-3tier measured `340px` embedded cards (including post-font/post-card-growth re-layouts). Preserve click-only `>= 860px` right side-sheet (`max-height` tracking `--wsv-canvas-h`) and `< 860px` glass popover interactions for every diagram type that uses them (non-flowchart native SVG diagrams after `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` lands, and detail diagrams prior to it); do **not** re-introduce retired flowchart popovers or side-sheets.
  - *Rejected:* Hardcoding tile-height heuristics or preserving flowchart popovers/side-sheets contrary to confirmed predecessor decision `(06)=a`.
- **(1944) [technical] Vertical breathing margin = `32px` total (`16px` top + `16px` bottom):** Compute `naturalH = Math.ceil(worldSize.h) + pad.top + pad.bottom + 32` before clamping to `[hasBeats ? 440 : 360, 720]`.
  - *Rejected:* `0px` margin (visually crowds the floating scene/camera bar and bottom nav dock, and risks subpixel rounding triggering `overflows = true` against the `4px` threshold in `rebuildMinimap()` at `ws-view.js#L2116-L2119`); `>= 64px` margin (wastes vertical space on compact diagrams and hits the `720px` ceiling prematurely).
- **Compatibility tier: T0 transparent**: Pure client-side `<v:mermaid>` canvas height calculation (`ws-view.js`, `ws-view.css`) and bundled `ws-view.md` authoring guidance (`ws_view_lint.go#L26` already allowlists `height` on `v:mermaid`). No MCP tool argument, `/mcp` hello, `.board.sqlite` schema, or stored board format changes. Older binaries ignore `height="auto"` gracefully (`parseInt("auto", 10)` evaluates to `NaN` and falls back to `|| 430` at `ws-view.js#L1949`), render omitted `height` at `430px`/`540px`, and render `flowchart TD` natively.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **No `vh` resize feedback loop**: Content-sized iframes (`doc-frame.js`, `dashboard-frames.js`) auto-resize to `body.getBoundingClientRect().height`. Auto-height MUST compute a finite pixel height purely from the rendered Mermaid/Dagre graph bounding box (`worldSize.h`), `computePadding()`, and the `32px` breathing margin — never from viewport-relative `vh` units or `viewport.clientHeight`, and preserving `.doc-body .wsv-canvas-shell.wsv-has-beats { height: var(--wsv-canvas-h, 540px); }` (`ws-view.css#L1256`, commit `101f9805` invariant).
- **Single settled resize**: Applying the clamped natural height in `mountSvgGeometry()` must update `--wsv-canvas-h` only when the clamped integer height changes (and never overwrite fullscreen sizing while `focusedMode` is active), sync `lastW`/`lastH` before `rebuildMinimap()` and initial `100%` camera centering, and avoid triggering repeated `ResizeObserver`/`postMessage` oscillation.
- **Preserve active `<v:mermaid>` interactions**: Drag-pan, conditional minimap, `100%`/`Fit` toggle, fullscreen expand modal (`WsView.focusDiagram()`), `<v:beat>` scrollytelling split (`minmax(260px, 58%) minmax(180px, 42%)` at `>= 440px` narrow height), and detail side-sheet (`max-height` tracking `--wsv-canvas-h`) / `< 860px` glass popover for diagram types that use them (per `(1943)`, preserving non-flowchart native SVG details without re-introducing flowchart details retired by `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup`) must keep working without regression.
- **Package/convention sync**: Keep the canonical `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` coherent (no separate plugin-tree `ws-view.md` mirror exists; search: `rg --files agents-plugin-tool agents-plugin-wsflow | rg "ws-view\.md$"`). Verify embedded package assets with `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`; old mirror generators are retired (`ai-docs/manuals/wsflow-mirroring.md`).
- **Track coordination**: Touches `ws-view.js` / `ws-view.css` / `ws-view.md`, overlapping `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` and `261203-feat-ws-view-panel-diff-gutter` on `track/v0.55.1`; schedule sequentially after those siblings when integrating.

## Prior Decisions

- 261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup (2026-12-03, Decisions): "(06)=a: Embed full `<v:node>` 3-tier body inside flowchart cards and retire click-only flowchart popovers/side-sheets (keeping them for non-flowchart native SVG diagrams); (11)=a: Adopt visual style Option A — Tonal Inset (340px card width)" — bearing: constrains (reconciled by `(1943)`)
- 261203-feat-ws-view-panel-diff-gutter (2026-12-03, Decisions): "Keep ws-view.js edits cleanly isolated and preserve 0fef972e0 fullscreen/zoom behavior" — bearing: constrains
- 261203-feat-ws-view-prompt-default-and-whiteboard-injection (2026-12-03, Decisions): "Ship prompt adoption fixes immediately as a small standalone Track B change" — bearing: constrains
- 0b4e4a16 (2026-12-03, commit): "Apply equivalent live-DOM style filtering in the iframe while preserving range clipping, paragraph/br boundaries, and diagram exclusions" — bearing: constrains
- da1bba57 (2026-12-03, commit): "Preserves flowchart HTML tiles, native SVG diagrams, zoom-mode minimap navigation, drag/wheel zoom, Fit/Reset" — bearing: constrains
- c887d751 (2026-12-03, commit): "added rejection cleanup and parent/class restoration in WsView.focusDiagram()" — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, commit): "Capture source is byte-preserving apart from resolved wref chips and collision-free script-closing escapes; no persisted shape changes or additional per-render file operations." — bearing: constrains
- a56a0f50 (2026-12-01, commit): "Follow prototype attributes and distinguish flowchart tiles, five native target adapters, and overview-only diagrams instead of promising tiles for every Mermaid type." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js, ws-view.css; agents-plugin-tool/internal/wsdoc/conventions/ws-view.md; existing Go/JS/browser tests |
| scope.surface | cross-module | shared whiteboard/chat frame renderer and bundled authoring convention |
| scope.new_public_symbol | no | no new exported symbol proposed |
| scope.new_type_contract | yes | existing v:mermaid height attribute gains auto and omitted-height natural sizing semantics |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/ws_view_browser_test.go, testdata/ws-view.test.cjs, testdata/ws-view.browser.cjs, internal/wsdoc/ws_view_convention_test.go |
| complexity.reuse_points | confirmed | buildInteractiveCanvas, mountSvgGeometry, computePadding and existing ResizeObserver read in ws-view.js |
| complexity.side_effect_risk | high | dynamic canvas height feeds iframe height reporting and camera resize observers |
| risk.correctness | high | graph geometry, camera centering, hidden-frame reveal and beat split must settle without resize oscillation |
| risk.fit | moderate | reconciled with predecessor 3-tier cards and retired flowchart popovers via (1943); coordinates sequentially on ws-view.js/ws-view.css/ws-view.md with sibling ready/ tickets |
| risk.test | high | geometry assertions across graph sizes, beats, fullscreen, host widths and asynchronous layout need browser coverage |
| risk.security_or_contract | moderate | height auto changes authored DSL behavior; preserve explicit numeric heights and existing sandbox contracts |

## Phases

### Phase 1: Vertical `flowchart TD` convention default and clamped natural pixel height in `<v:mermaid>`

**Goals**
1. **Clamped natural pixel height in `<v:mermaid>` renderer (`ws-view.js` / `ws-view.css`)**:
   - Parse `spec.attrs.height`: treat omitted, empty, `height="auto"` (case-insensitive trimmed), or non-positive/non-numeric values as auto-height mode; honor explicit positive numeric `height` values (e.g., `"480"`, `"480px"`) verbatim.
   - In auto-height mode, initialize `--wsv-canvas-h` to a finite non-zero placeholder pixel height (`hasBeats ? 440 : 360`) before Mermaid renders so `hasUsableLayout()` passes.
   - Inside `mountSvgGeometry()`, after Mermaid/Dagre layout and node sizing settle (`!isDegenerateLayout()`), compute `naturalH = Math.ceil(worldSize.h) + pad.top + pad.bottom + 32` (`computePadding()` returns `{ x: 24, top: scenes ? 54 : 38, bottom: 56 }` at `ws-view.js#L2058-L2063`; `32px` breathing margin per `(1944)`), clamp to `[hasBeats ? 440 : 360, 720]`, and—unless `focusedMode` is active or the clamped value is unchanged—apply it to `--wsv-canvas-h`, sync `lastW`/`lastH` to the updated viewport dimensions, and run `rebuildMinimap()` and initial `100%` camera centering against the resolved height in a single settled pass (idempotent across subsequent valid re-renders such as hidden-frame reveals, font-ready retries, or post-3tier card height updates).
   - Ensure CSS fallbacks (`.wsv-canvas-main`, `.wsv-side-sheet`, `.wsv-has-beats`, `.doc-body .wsv-canvas-shell.wsv-has-beats`, `.wsv-art-root`) respect `--wsv-canvas-h` consistently without introducing `vh` feedback loops in content-sized iframes.
2. **Vertical `TD` default in bundled `ws-view.md` convention**:
   - Update the `<v:mermaid>` example in `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` from `flowchart LR` + `height="430"` to `flowchart TD` with `height` omitted (so auto-height applies by default), and verify no other shipped prompt/convention file hardcodes `flowchart LR` or `height="430"`.
   - Add concise authoring guidance in `ws-view.md`: prefer vertical `flowchart TD` by default so diagrams stay readable at `100%` zoom in narrow/medium panes (reserving `LR` for compact 2–3 node horizontal flows), and omit `height` (or pass `height="auto"`) to use automatic clamped vertical sizing (`360–720px`, `440–720px` with `<v:beat>`) unless overriding explicitly with a numeric pixel height.

**Deferred / Out of Scope**
- Rewriting authored `LR` Mermaid source into `TD` at runtime.
- Changing initial camera mode from `100%` to `Fit`.
- Re-introducing or modifying flowchart detail popovers/side-sheets owned by `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup`.

**Verification**
- Browser / DOM tests covering `<v:mermaid>`:
  1. Small 2-node `flowchart TD` with omitted `height` (and `height="auto"`) resolves `--wsv-canvas-h` to the `360px` floor (compact, no excessive blank space, `overflows === false`).
  2. Medium vertical `flowchart TD` whose natural height plus `computePadding()` top/bottom and `32px` breathing margin lies strictly between `360px` and `720px` expands `--wsv-canvas-h` to that exact settled pixel height (strictly within `(360px, 720px)`) so all ranks render centered at `100%` zoom without vertical clipping, spurious minimap overflow, or horizontal overflow.
  3. Oversized multi-rank `flowchart TD` (e.g., 15 ranks) clamps `--wsv-canvas-h` at the `720px` ceiling while preserving drag-pan, minimap, `Fit` overview, and fullscreen expand.
  4. Explicit `height="480"` (and legacy `flowchart LR`) is preserved verbatim without auto-height overwrite.
  5. `<v:beat>` diagram with omitted `height` clamps within `[440px, 720px]` inside a content-sized iframe (`doc-frame`) with a single settled height and no `vh` / `ResizeObserver` feedback oscillation.
- Go tests & asset checks: `internal/wswhiteboard/...`, `internal/wsdoc/...`, `internal/wspackage/...`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` pass cleanly; old mirror checks are retired (`ai-docs/manuals/wsflow-mirroring.md`).

### Result (2e75ccb62) - 2026-12-04

- Implemented Phase 1 in `2e75ccb628`: omitted, empty, auto, invalid and non-positive heights initialize at 360px (440px with beats), then resolve from valid SVG geometry plus chrome padding and 32px breathing space, clamped at 720px. Positive numeric and px-suffixed overrides retain their authored pixel height.
- Height writes occur only when the resolved integer changes and outside focused mode. `lastW`/`lastH` synchronize before minimap/camera work. Existing D1 three-tier growth retries and non-flowchart-only detail panels, and D2 `wsv-mount`/`wbPanelDiff.relayout(mountTarget)`, remain intact.
- Aligned canvas, detail-sheet, beat and maximized article CSS fallbacks with the new floors; beat sizing uses finite pixels rather than viewport-height caps, preserving the explicit `.doc-body` beat rule and responsive split.
- Bundled convention now demonstrates `flowchart TD` without a fixed height and explains automatic sizing and explicit overrides. Shipped convention/resource/skill search found no `flowchart LR` or `height="430"` defaults. Compatibility remains T0; no persistence, protocol, or per-action file operations changed.
- Added Node parsing/fallback coverage and Chromium fixtures for omitted/auto small graphs (360px), exact medium height (542px, centered at 100%, no overflow), 15-rank ceiling (720px with pan/Fit/expand), explicit numeric/px LR heights (480px), and content-sized beat frames (542px, stable at narrow/wide widths). Added late card-growth, theme rerender, hidden reveal and fullscreen auto-height coverage.

Verification (full command output read):

- `node agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs`: 21/21 pass.
- From `agents-plugin-tool/`, `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wswhiteboard -run 'TestWSView|TestPanelDiff'`: pass (3.835s).
- From `agents-plugin-tool/`, `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdoc ./internal/wspackage`: both pass.
- From `agents-plugin-tool/`, `env -u WS_MCP_NAMESPACE PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright go test -count=1 -v ./internal/wswhiteboard -run '^(TestWSViewBrowser|TestWSViewFullscreenBrowser|TestPanelDiffBrowser)$'`: all three pass (86.269s); includes all seven auto-height fixtures, existing four-batch D1 growth/queue coverage and D2 panel-diff acceptance.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py && python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass; regeneration produced no tracked asset changes.
- From `agents-plugin-tool/`, `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: pass.
- `git diff --check`: pass.
- Self-review complete. Fresh independent `code-review-lite`: clean, no findings, range `d7c240f88..2e75ccb628`; artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c28b770d/review-paths/1d40d1ad-01-findings.md` read in full. Reviewer inspected all ten changed paths and surrounding lifecycle contracts; independent command reruns were unavailable under its read-only execution policy. Worker ran all required checks above.

decisions: no deviations from the settled Phase 1 contract.
unresolved: none.
omitted: reviewer command reruns (read-only execution restriction); visual reference comparison not applicable because this ticket links no approved visual reference. No required worker verification omitted.
