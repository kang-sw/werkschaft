---
title: "ws:view용 순수 JSON Vega-Lite 차트 프리미티브(<v:chart>) 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c00ea27c9f7c6d55
sage-review-completeness-reviewed: c00ea27c9f7c6d55
completed: 2026-12-15
---

# Add `<v:chart>` Vega-Lite Chart Primitive to `ws:view`

## Background

`<ws:view>` currently supports editorial articles (`<v:article>`, `<v:beat>`), structured layout/cards/metrics/tabs, KaTeX math (`<v:term formula="...">`, `$...$`/`$$...$$`), and interactive diagrams (`<v:mermaid>`). Agents explaining metrics, latency distributions, token breakdowns, time series, or comparisons have no native chart primitive and must fall back to ASCII tables, static metric tiles, or awkward Mermaid workarounds.

Adding `<v:chart>` backed by declarative pure-JSON Vega-Lite gives Whiteboard panels, Dashboard Chat replies, and Companion Messenger (`?frame=1&compact=1`) crisp, responsive, theme-aware SVG charts while preserving zero parse/memory overhead for views that contain no charts, CSP-independent runtime safety (Vega never invokes `eval()` / `new Function()` and never fetches, so charts stay safe in live `srcdoc` frames whose host CSP sets no `script-src`/`connect-src`, and keep working under stricter CSPs), and clean degradation in strict inline-only Remote Chat frames and older daemon binaries.

## Decisions

- **Pure-JSON Vega-Lite with dedicated lazy loading (`(4096)=a`):** Add `<v:chart>` backed by pure-JSON Vega-Lite delivered as a separate lazy-loaded classic script bundle (`wb-vega-lite-<hash>.js`) so non-chart `<ws:view>` frames incur zero bundle parse, network, or memory cost.
  - *Rejected alternatives:* a Chart.js subset (less expressive declarative grammar for layered/statistical charts), unlocking Mermaid-only chart types (limited visual/statistical fidelity and still forces full Mermaid parse), and deferring chart support.
- **Surface matrix & Remote Chat fallback (`(4152)=a`):** Lazy-load the Vega-Lite bundle in Whiteboard panels, Dashboard Chat replies, and Companion Messenger (`?frame=1&compact=1`, ~300–360px responsive container width with compact margins/fonts/legend placement). In Remote Chat (`agents-plugin-tool/frontend/src/remote-chat/view-fallbacks.ts`, strict inline-only `VIEW_FRAME_CSP`), render a collapsed `<details>` fallback card matching `<v:mermaid>` (`Fallback` / `폴백` badge + note + escaped `<pre><code>` JSON spec).
  - *Deferred:* server/daemon-side SVG prerendering for Remote Chat.
- **Vega-Lite major version pin (`(4159)=ok`):** Pin the latest compatible `vega-lite@5.x` release alongside matching `vega` and `vega-interpreter` devDependencies (keeping `$schema` acceptance for `v[456]` so both v4/v5 and v6 schema tags compile cleanly).
  - *Rejected:* pinning `vega-lite@6.x` — `vega-lite@5.x` has stronger LLM syntax fidelity in existing training data and battle-tested `vega-interpreter` compatibility.
- **Interactive `params` selections enabled (`(4160)=ok`):** Keep interactive Vega-Lite `params` selections (such as brush and legend filters) enabled by default under `vega-interpreter` + rejecting stub loader.
  - *Rejected:* stripping interactive `params` in favor of static + hover-tooltip-only charts — unnecessary because `vega-interpreter` executes pure ASTs with zero `eval()`/`new Function()` or network risk.
- **Phase 1 inline responsive only (`(4161)=a`):** Scope Phase 1 `<v:chart>` to inline responsive rendering across Whiteboard, Dashboard Chat, and Companion Messenger (~300–360px), deferring any fullscreen/zoom modal overlay (`wbDocExpandDiagram` equivalent) to a follow-up ticket.
  - *Rejected:* option b (adding a fullscreen/zoom modal in Phase 1).
- **Host-neutral verification & lock profiles (`(3909)=a`):** Never hardcode machine-local `exec.lock_profiles` names (such as `w5090`) in tickets, scripts, or verification commands; run heavy commands through host-neutral `ws/exec.locked` or runtime-discovered `ws/config.get(key: "exec.lock_profiles")`.
- **(4847) Harness-imposed CSP for sandbox verification (technical, review-raised, auto-confirmed):** The targeted browser test injects its own CSP into the chart frame under test (a `script-src` that admits exactly the frame's own script sources — the served `/s/` asset origin and any inline bootstrap the frame needs — but omits `'unsafe-eval'`, plus `connect-src 'none'`; frames are opaque-origin, so do not rely on `'self'`) and additionally stubs `Function`/`eval` to throw, over adding a production CSP `<meta>` to `frameDocument` — live `<ws:view>` frames inherit only `sessionPageCSP(true)` (`frame-src 'self'; frame-ancestors 'self'`, `wsdashboard/page_history_routes.go:286-291`) and `frameDocument` (`reply_view.go:29-56`) emits no CSP meta, so without a harness CSP the assertions pass vacuously; changing the production frame CSP affects every `<ws:view>` frame (Mermaid, KaTeX) and is outside Phase 1. Uncertainty: production frames therefore rely solely on `vega-interpreter`, the rejecting loader, and the pre-compile sanitizer.
  - *Rejected:* adding a production CSP `<meta>` to `frameDocument` in Phase 1 (out of scope).
- **(4848) `height` attribute precedence (technical, review-raised, auto-confirmed):** An explicit numeric `height` attribute overrides any numeric `height` in the spec; the spec's numeric `height` (clamped `120..1200`) applies only when the attribute is `"auto"` or omitted, over letting the spec win — the attribute is the author's explicit container control and the only knob Remote Chat/preview surfaces can read without parsing JSON.
- **(4849) Field-bound `href` sanitization at the loader choke point (technical, review-raised, auto-confirmed):** `rejectingLoader.sanitize(uri, options)` returns `{ href }` only when `safeURL(uri)` accepts it and rejects otherwise, covering both literal and field-bound (`encoding.href.field`) hrefs at click time, while the pre-compile sanitizer still rejects unsafe literal `href` strings — over pre-scanning every inline data value, because Vega resolves every link through `loader.sanitize` and data-bound values are only known per datum.
- **(4850) Generated-script reader wiring (technical, review-raised, auto-confirmed):** Replace `buildAssets`'s `readViewJS func() ([]byte, error)` parameter with a small `generatedScripts` struct (`view`, `chart func() ([]byte, error)`) used by both the live dev-root and embedded paths in `loadAssetsFor`, over reading the chart provider directly inside `buildAssets` — keeps the live-root (`readLiveGenerated`) and embedded paths symmetric in one call path; the ~9 `buildAssets(` call sites (tests in `board_json_test`, `layout_phase_test`, `render_units_test`, `residency_ledger_test`, `ws_view_test`, etc.) update mechanically.
- **(4851) Dark-mode categorical range (technical, review-raised, auto-confirmed):** The chart categorical range uses foreground-weight tokens only (`p.primary, p.ok, p.warn, p.fail, p.hot, p.onPhThink` in dark mode; `p.phThink` is acceptable in light mode where it is `#6a4fc4`), over `p.phThink` in both themes — dark `phThink` is the `#3d2f6b` fill (`i18n-theme.ts:43`) with poor contrast on `--wb-card`.
- **Compatibility tier — T1 display-degraded (patch-safe):** `<v:chart>` introduces an additive `<ws:view>` tag stored inside existing Markdown/whiteboard/reply text with no new wire protocol, MCP tool/argument, or store schema change.
  - *Backward (new content -> older daemon/client):* Older `ws_view.go` (`preprocessViewActions`, `agents-plugin-tool/internal/wswhiteboard/ws_view.go:238-389`) preserves unknown `<v:*>` tags untouched outside `<v:article>` and treats unknown block `<v:*>` tags as Markdown run boundaries (`isBlockViewTag`, `ws_view.go:136`); older `ws_view_lint.go:244-247` emits an advisory `unknown <v:chart>` warning without rejecting storage; older `compiler.ts:951-955` unwraps unknown non-dangerous tags into a `DocumentFragment` and renders the inner raw JSON as plain text without crashing or mutating stored data. Reopening on the new binary renders the chart cleanly from the unchanged stored bytes.
  - *Forward (old content -> new daemon/client):* Content without `<v:chart>` sets `viewChart = false`, injects no Vega-Lite `<script>`, and renders byte-identically to before.
  - *Verdict:* **T1 display-degraded** (patch release allowed; no minor bump or T3 boundary).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Implementation convention manuals (binding for edited paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — shipped text (`internal/wsdoc/conventions/ws-view.md`, `runner_instructions.go`, `mini_assistant.go`, `companion_brain_prompt.go`, emitted strings) must remain downstream-neutral (never cite devenv tickets, commits, repo layout, or machine-local profiles).
  - `ai-docs/manuals/skill-authoring.md` — keep convention/prompt additions crisp, falsifiable, non-redundant, and within prompt budget (1-line addition to compact injected guidance).
  - `ai-docs/manuals/wsflow-mirroring.md` — keep canonical `agents-plugin-wsflow/` untouched unless required; if any shipped manifest inputs change, verify via `generate-package-assets.py --check`.
  - `ai-docs/manuals/release-compatibility.md` — uphold the T1 display-degraded contract above and cite verified source lines.
  - `ai-docs/manuals/testing.md` — every new or modified Go test MUST obey the unified wait criteria (`wstestutil.Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline`; no raw `time.Sleep`/`time.After`/`time.NewTimer`/positive-budget `WaitFor`/`Deadline`; never add rows to `testwait-baseline/*.tsv`), pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` (no Node/npm outside `//go:build browser`, Go 1.23 API compatibility), and follow routine fast-verification-first (`(3807)=a`, no unfiltered `-tags browser` sweeps; do not modify `scripts/ci-test-shard.sh` or `ci_contract_test.go` shard contracts).
  - `ai-docs/manuals/frontend-authoring.md` — author new modules in strict TypeScript (`strict: true`, `erasableSyntaxOnly`, `.ts` relative imports) under `frontend/src/`; never commit generated outputs under `assets/generated/` (except `PLACEHOLDER`); keep Node build-time only (clean checkout without frontend build must still compile Go and degrade gracefully); obey the Read -> Compute -> Write scheduler contract, `internal/frontendcontract` static source contract, bounded DOM/residency cleanup (`view.finalize()`, `ResizeObserver.disconnect()`), hidden/disposed zero-work teardown, and the mandatory JS/TS/Playwright wait/timeout rule (`(3961)`/`(3963)`: no hardcoded per-test timeout literals or unannotated `page.waitForTimeout`).
  - `ai-docs/manuals/dashboard-style.md` — style `.wsv-chart-*` containers, headers, tooltips, and `.wsv-chart-err` error cards using borderless Material tonal surfaces (`--wb-card`, `--wb-muted`, `--wb-fg`, `--wb-muted-fg`, `--wb-shadow`, `--wb-radius`, `color-mix()` hairlines, `tabular-nums`); no high-contrast boxy borders or pure `#fff` ink in dark mode.
  - `ai-docs/manuals/live-ui-workflow.md` — use live-source dev root (`readLiveGenerated` + `node build.mjs --watch`) for visual verification on the live daemon when inspecting UI, and keep non-live Go/route changes paired with a rebuild.
- **Strict CSP & pure-JSON security sandbox:**
  - Live `<ws:view>` `srcdoc` frames carry no `script-src`/`connect-src` CSP (see `(4847)`), so `vega-interpreter`, the rejecting loader, and the pre-compile sanitizer are the ONLY runtime barriers; each must hold independently of any host CSP.
  - `vega-interpreter` (`expressionInterpreter`) MUST be used for every chart (`vega.parse(vgSpec, config, { ast: true })` + `new vega.View(runtime, { renderer: "svg", expr: expressionInterpreter, ... })`) so Vega never invokes `new Function()` or `eval()`.
  - Inline data ONLY (`data.values` / `datasets`): reject any external URL load (`data.url`, remote `image` mark or background URLs) both in the pre-compile sanitizer AND at runtime via a rejecting stub Vega `loader`.
  - Compile strictly as Vega-Lite (`vegaLite.compile`); reject raw Vega `$schema` URLs.
  - Sanitize any `href` literal/field values with `safeURL` (`frontend/src/ws-view/sanitize.ts:31-35`); reject prototype-pollution keys (`__proto__`, `constructor`, `prototype`); enforce finite bounds on JSON byte size, inline data row count, nesting depth, and chart dimensions.
- **Zero overhead for non-chart views & Remote Chat:**
  - `frameDocument` MUST emit `<script src="wb-vega-lite-<hash>.js">` ONLY when `viewChart == true`.
  - `dashboard-frame-inline.js` (`FRAME_ASSET_RE`) MUST NOT inline `wb-vega-lite-*.js` into host `data-srcdoc` strings.
  - Remote Chat (`site/remote/app.mjs` and `view-frame-assets.ts`) MUST NOT import or bundle any `vega` / `vega-lite` / `vega-interpreter` code.
- **Prompt budget discipline:** Keep the compact injected `# Interactive views` guidance addition (`runner_instructions.go`, `mini_assistant.go`, `ws-view.md`) to 1 crisp line covering `<v:chart title? height?="auto|360">{Vega-Lite JSON}</v:chart>` and inline `data.values` only.

## Prior Art

- **Lazy classic bundle & asset registration:** `ws-view-classic.mjs` in `agents-plugin-tool/frontend/build.mjs:82,268-272`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go:30-42` (`RegisterGeneratedViewScript`), `agents-plugin-tool/internal/wswhiteboard/render_assets.go:121,152-190,294-302` (`viewJSFile` + `readLiveGenerated`), `agents-plugin-tool/internal/wswhiteboard/render.go:410-434` (`FrameAssetFor`), `agents-plugin-tool/internal/wsdashboard/access.go:306` (`publicAsset`), and `agents-plugin-tool/internal/wsdashboard/page_routes.go:215-218` (`serveFrameAsset`). Note: standalone `file://` whiteboard HTML output is retired (`internal/mcp/whiteboard_no_pages_test.go:38-43`), and board export (`board_export_route.go` / `BoardDB.ExportArchive`) archives raw board state + `_mockups/`, so `FrameAsset` serving beside `/s/` covers every live surface (Whiteboard, Dashboard Chat, Companion Messenger).
- **Raw literal `<v:*>` body preservation & diffing:** `<v:mermaid>` in `ws_view.go:195-208,344-346,432-500,588-598`, `ws_view_lint.go:27,48,219-222`, `ws_view_diff.go:34,50,148,330-335,371,403`, `panel_diff.go:218-219`, `reply_view.go:13-58,80`, `frontend/src/ws-view/dsl.ts:248-328`, `sanitize.ts:9`, and `compiler.ts:937-940,1071,1111-1113`.
- **Theme token resolution & error fallback styling:** `resolvePalette` / `isDarkTheme` (`frontend/src/ws-view/i18n-theme.ts:83-112`), `.wsv-mmd-err` (`internal/wswhiteboard/assets/ws-view.css:1417-1423`), and `@container wsv (max-width: 380px)` responsive rules (`ws-view.css:2328-2344`).
- **Remote Chat fallback rewriting:** `mermaidCard` in `agents-plugin-tool/frontend/src/remote-chat/view-fallbacks.ts:59-64,95-101`.

## Prior Decisions

- 261214-feat-remote-chat-pwa-readability-and-ws-view (2026-12-14, Decisions): "rendering `<v:mermaid>` and `<v:term formula>` (KaTeX) as clean formatted code/text fallbacks so the mobile PWA bundle and Service Worker precache remain lightweight." — bearing: constrains
- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, commit): "Owner auto-merge standing directive (3788)=a active; owner fast-verification policy (3807)=a applied." — bearing: constrains
- 261203-refactor-ws-view-js-modular-ts-bundle (2026-12-04, Resolution): "Go `RegisterGeneratedViewScript` provider hook, `wsdashboard` `init()` registration, dev-root live loading, clean-checkout absent-bundle degradation" — bearing: supports
- 531aaef948 (2026-12-04, commit): "Expose explicit initialization for shared Mermaid state and lazy DOM setup rather than performing browser work at module import; preserve static/view script-order queue identity and pending work." — bearing: constrains
- 261203-feat-ws-view-mermaid-vertical-default-and-auto-height (2026-12-04, commit): "feat(wswhiteboard,wsdoc): Mermaid flowchart TD default and clamped natural auto-height (261203-feat-ws-view-mermaid-vertical-default-and-auto-height)" — bearing: supports
- 261203-feat-ws-chat-wb-receipt-view-preview (2026-12-03, Resolution): "Implemented bounded `<ws:view>` semantic summary extraction in `whiteboardPanelPreview` (pre-slice metadata extraction for `<v:article>`, `<v:lead>`, and `<v:mermaid title=\"...\">`, single-pass" — bearing: supports
- 261202-feat-ws-view-readable-articles-and-math (2026-12-02, commit): "added lazy hydrateMath + Pandoc-boundary $...$/$$...$$ DOM-only parsing in Companion Messenger so pages without .ws-math nodes perform zero KaTeX network fetches and never touch innerHTML." — bearing: supports
- 34df86fd10 (2026-12-02, commit): "Scoped inner Markdown and math preprocessing strictly to <v:article> descendants per ticket decision (172)=a, keeping views without <v:article> byte-identical" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `frontend/package.json`, `frontend/build.mjs`, `frontend/src/ws-view/*`, `frontend/src/remote-chat/view-fallbacks.ts`, `internal/wswhiteboard/*`, `internal/wsdashboard/*`, `internal/wsdoc/*`, `internal/wsagent/*`, `scripts/build-release-assets.sh` |
| scope.surface | cross-module | `wswhiteboard`/`wsdashboard`/`wsdoc`/`wsagent` Go packages, `ws-view`/`remote-chat` TS bundles, `RegisterGeneratedChartScript` hook, and `/s/` frame asset routes |
| scope.new_public_symbol | yes | `RegisterGeneratedChartScript`, `VegaLiteBridge`, `validateAndSanitizeChartSpec`, `buildVegaThemeConfig`, `window.__wbVegaLite` |
| scope.new_type_contract | yes | `VegaLiteBridge`, `ChartBlockSpec`, `PreprocessResult.chartBlocks`, `frameDocument(..., chart bool, ...)` |
| scope.test_surface | new-files | New `frontend/src/ws-view/chart.test.ts` and `internal/wswhiteboard/ws_view_chart_browser_test.go`, plus updates to existing Go and TS unit/contract tests |
| complexity.reuse_points | confirmed | `RegisterGeneratedViewScript`/`loadGeneratedViewScript`/`readLiveGenerated` in `render_assets.go`, `FrameAssetFor` in `render.go`, `publicAsset` in `access.go`, `safeURL`/`EMBED_BLOCK_TAGS` in `sanitize.ts`, `resolvePalette`/`isDarkTheme` in `i18n-theme.ts`, `mermaidCard` in `view-fallbacks.ts` |
| complexity.side_effect_risk | moderate | Modifies shared `<ws:view>` preprocess/lint/diff, `frameDocument` asset injection, `ws-view` bundle, and Companion/Mini prompts, gated on `viewChart == true` |
| risk.correctness | moderate | Must preserve raw JSON `<v:chart>` bodies across Goldmark/lint/diff, avoid `ResizeObserver` feedback loops, and finalize Vega views on theme switch/destroy |
| risk.fit | moderate | Must satisfy `internal/frontendcontract` static source checks, `dashboard-style.md` Material tonal surfaces, ~300px compact Messenger layout, and 1-line prompt budget |
| risk.test | moderate | Requires Go unit tests for parser/lint/diff/asset serving, TS unit tests for sandbox/theme/fallback, and targeted `//go:build browser` Playwright CSP/layout checks |
| risk.security_or_contract | high | Executes untrusted agent-authored JSON specs inside sandboxed frames: requires `vega-interpreter` AST runtime, URL/loader rejection, prototype-pollution guards, `safeURL`, and zero Vega bytes in Remote Chat `VIEW_FRAME_CSP` |

## Phases

### Phase 1: Dedicated Lazy Vega-Lite Bundle, `<v:chart>` Server/Frontend Runtime, Remote Chat Fallback, and Compact Docs

#### Authoring Contract (Literal Syntax)

```xml
<v:chart title?="Latency by Phase" height?="auto|360">
{
  "$schema": "https://vega.github.io/schema/vega-lite/v5.json",
  "data": { "values": [{ "phase": "Parse", "ms": 12 }, { "phase": "Render", "ms": 28 }] },
  "mark": "bar",
  "encoding": {
    "x": { "field": "phase", "type": "nominal" },
    "y": { "field": "ms", "type": "quantitative" }
  }
}
</v:chart>
```

- Attributes:
  - `title` (optional): rendered in a clean borderless `.wsv-chart-head` header above the SVG stage (also used as `aria-label` on the chart region and as the Remote Chat `<summary>` title).
  - `height` (optional): `"auto"` (default when omitted) or positive integer pixels clamped to `120..1200` (e.g., `"360"`). When `"auto"`/omitted, default plot height adapts to container width (compact ~220px for `<400px` Messenger bubbles, ~280px for wider chat/whiteboard panes, unless the Vega-Lite spec itself specifies a valid numeric `height` within bounds).
- Body: raw pure-JSON Vega-Lite specification (no nested `<v:*>` annotation children, unlike `<v:mermaid>`).

#### 1. Dedicated Lazy Classic IIFE Bundle & Delivery Pipeline

1. **Dependencies (`agents-plugin-tool/frontend/package.json` & `package-lock.json`):**
   - Pin exact devDependencies for `vega`, `vega-lite` (`5.x` latest compatible release per `(4159)=ok`), and `vega-interpreter` verified clean under esbuild browser bundle + `npm ci` + `build.mjs --install` content stamp.
   - Do not add runtime Node dependencies or bloat `ws-view-classic.mjs` / `ws-view.mjs` / `site/remote/app.mjs`.
2. **Build (`agents-plugin-tool/frontend/build.mjs`):**
   - Add `src/ws-view/vega-lite-classic.ts` as a separate classic IIFE build (`ws-view-vega-lite-classic.mjs`, `format: "iife"`, `minify: true`, NOT listed in `inlined`).
   - Add `"ws-view-vega-lite-classic.mjs"` to `pruneStale`'s `keep` set and wire the build into both `--watch` and `secondaryBuilds`.
   - Expose a minimal global bridge from `vega-lite-classic.ts` on `window.__wbVegaLite`:
     ```ts
     export interface VegaLiteBridge {
       compile: typeof vegaLiteCompile;
       parse: typeof vegaParse;
       View: typeof VegaView;
       expressionInterpreter: typeof expressionInterpreter;
       warnLogLevel: number;
     }
     ```
3. **Go Embedding, Registration, and Immutable Serving:**
   - `agents-plugin-tool/internal/wsdashboard/generated_assets.go`: add `const wsViewVegaLiteClassicModule = "ws-view-vega-lite-classic.mjs"` and register `wswhiteboard.RegisterGeneratedChartScript(...)` in `init()`.
   - `agents-plugin-tool/internal/wswhiteboard/render_assets.go`: mirror `devGeneratedViewScript` / `RegisterGeneratedViewScript` / `loadGeneratedViewScript` / `a.viewJSFile` for `devGeneratedChartScript` (`internal/wsdashboard/assets/generated/ws-view-vega-lite-classic.mjs`), `RegisterGeneratedChartScript`, `loadGeneratedChartScript`, and `a.chartJSFile` (named `wb-vega-lite-<12hex>.js`). `newFrameFile` names files `wb-frame-<hash>`, so `a.chartJSFile.name` MUST apply `strings.Replace(..., "wb-frame-", "wb-vega-lite-", 1)` exactly as `a.viewJSFile` does (`render_assets.go:298`); otherwise `dashboard-frame-inline.js`'s `FRAME_ASSET_RE` (`wb-frame-[0-9a-f]{12}\.js`) would inline the bundle into host `data-srcdoc`. Wire the reader through the `generatedScripts` struct per `(4850)`. Missing file (`fs.ErrNotExist`) degrades cleanly on unbuilt checkouts; live-source dev root errors surface just like `ws-view-classic.mjs`.
   - `agents-plugin-tool/internal/wswhiteboard/render.go`: serve `a.chartJSFile` from `FrameAssetFor` (`text/javascript; charset=utf-8`), which automatically inherits `/s/wb-vega-lite-<12hex>.js` routing (`page_routes.go:215-218`, `Cache-Control: public, max-age=31536000, immutable`, `X-Content-Type-Options: nosniff`) and LAN opaque-origin exemption (`access.go:306`).
   - `agents-plugin-tool/scripts/build-release-assets.sh`: add `test -s "$tool_dir/internal/wsdashboard/assets/generated/ws-view-vega-lite-classic.mjs"` beside `ws-view-classic.mjs`.

#### 2. Server-Side `<v:chart>` Parsing, Preservation, Flagging, Lint, and Diff

1. **`agents-plugin-tool/internal/wswhiteboard/ws_view.go`:**
   - Track `chart bool` through `preprocessViewActions`, `viewArticleCtx`, `pageData.viewChart` (`render.go:252`), `replyView.chart` (`reply_view.go:13-17`), and reset `p.viewChart = false` in `panel_diff.go:218-219`.
   - Preserve `<v:chart>...</v:chart>` body verbatim both outside and inside `<v:article>` (dedicated raw-chart stack check separate from `v:mermaid`'s nested `<v:node>`/`<v:scene>`/`<v:beat>` openings, so JSON strings containing `<v:node>` or Markdown characters `*`, `_`, `$`, `` ` ``, `<ws:wref>`, `<ws:act>` are never altered or tokenized as Markdown).
   - `reply_view.go` `frameDocument`: accept `chart bool` (passed from `framedDoc` as `entry != "" && p.viewChart` and from `expandReplyViews` as `v.chart`) and inject `<script src="` + a.chartJSFile.name + `"></script>` BEFORE `a.viewJSFile.name` ONLY when `chart && a.chartJSFile.name != ""`.
2. **`agents-plugin-tool/internal/wswhiteboard/ws_view_lint.go`:**
   - Add `"v:chart": "title height"` to `viewSchema` and include `"v:chart"` in `viewVisibleContent` (`"", true`).
   - Gate the code/math scanner (`ws_view_lint.go:124`, currently `!stackHasLiteral(ns) && !stackDiagramSource(ns)`) with a `stackChartSource(ns)` check so backticks and `$` inside chart JSON are never scanned as code spans or math.
   - Treat self-closing `<v:chart/>` and an empty `<v:chart></v:chart>` as the empty-body advisory below (no stack corruption).
   - Capture `<v:chart>` raw body verbatim in `lintViewMarkup` (without letting `<` inside JSON strings corrupt the tag stack) and emit advisory warnings (never blocking storage) for:
     - empty body or invalid JSON (`json.Unmarshal`),
     - non-object top-level JSON,
     - raw Vega `$schema` (non-Vega-Lite),
     - forbidden external `data.url` / remote URL fields,
     - invalid `height` attribute (neither `"auto"` nor positive integer).
3. **`agents-plugin-tool/internal/wswhiteboard/ws_view_diff.go`:**
   - Add `"v:chart"` to `wsvAtomic` and mirror `v:mermaid` raw-body extraction/restoration (`wsvChart`) so panel diffs never HTML-parse JSON bodies and always treat `<v:chart>` as an atomic diff block.
   - Strip `data-wsv-chart-idx` alongside the existing Mermaid index attribute in `wsvAttrs` and source reconstruction (`ws_view_diff.go:235,326`) so render-time indices never surface as attribute diffs.
4. **`agents-plugin-tool/internal/wsdashboard/whiteboard_preview.go` (`previewViewSummary`, `:282-373`):**
   - Mirror the `v:mermaid` handling for `v:chart`: skip the raw JSON body (never leak it into `<v:lead>` preview text; add a lead space like Mermaid), capture the first chart `title` as the diagram title, and reuse the existing `diagram` badge when a titled chart is the only summary content.

#### 3. Frontend `<v:chart>` Compiler, Pure-JSON Sandbox, Theme Sync, Responsive Layout & CSS

1. **DSL extraction & sanitizer (`frontend/src/ws-view/dsl.ts`, `sanitize.ts`, `types.ts`):**
   - Extract `<v:chart ...>...</v:chart>` raw JSON bodies in `preprocessDsl` before `extractTermBodies` / `expandSelfClosing` / `DOMParser`, emitting `<v:chart ... data-wsv-chart-idx="N"></v:chart>` and populating `prep.chartBlocks: ChartBlockSpec[]`.
   - Add `"v:chart"` to `EMBED_BLOCK_TAGS` in `sanitize.ts:9` so charts break cleanly out of `.wsv-beat-prose-box` inside `<v:beat>` / `<v:step>`.
2. **Chart module (`frontend/src/ws-view/chart.ts`):**
   - **Pure-JSON validation & sanitization (`validateAndSanitizeChartSpec`):**
     - Enforce raw UTF-8 JSON byte limit (`<= 256 KiB`).
     - Parse via `JSON.parse`; require a plain JSON object root.
     - Recursive walk (max depth `32`):
       - Reject own properties `__proto__`, `constructor`, `prototype`.
       - Reject any `url` key on a `data` object or inside `datasets` entries (inline `values` only).
       - Reject `mark: "image"` / `{ type: "image" }` and any remote URL in `background` or `image` configs.
       - Reject raw Vega `$schema` (permit absent `$schema` or `^https://vega\.github\.io/schema/vega-lite/v[456](?:\.\d+)*\.json$`).
       - Validate any `href` literal/value strings through `safeURL`.
       - Cap total inline data rows across `data.values` and `datasets` (`<= 10_000` rows) to prevent browser freezes.
     - Clamp explicit `height` attribute or numeric spec `height`/`width` to safe finite bounds (`120..1200px`).
     - `height` precedence per `(4848)`: explicit numeric attribute wins; numeric spec `height` applies only under `"auto"`/omitted.
   - **CSP-safe Vega-Lite compilation & runtime:**
     - Always compile through `bridge.compile(sanitizedSpec, { config: themeConfig })` -> `bridge.parse(compiled.spec, undefined, { ast: true })` -> `new bridge.View(runtime, { renderer: "svg", expr: bridge.expressionInterpreter, loader: rejectingLoader, logLevel: bridge.warnLogLevel })`.
     - `rejectingLoader` rejects `load`, `http`, and `file` unconditionally so no external network request can ever leave the sandboxed frame; its `sanitize(uri, options)` resolves `{ href }` only for `safeURL`-accepted URIs and rejects otherwise, covering field-bound `href` encodings per `(4849)`.
     - Install a lightweight built-in DOM tooltip handler via `view.tooltip(...)` styled with `--wb-*` CSS tokens (`.wsv-chart-tip`) so interactive hover tooltips work cleanly without injecting third-party `<style>` tags or violating CSP.
   - **Live `--wb-*` theme mapping (`buildVegaThemeConfig`):**
     - Derive Vega `config` from `resolvePalette(isDarkTheme(doc), doc)` (`i18n-theme.ts`): transparent canvas `background`, `view.stroke: "transparent"`, axis domain/tick/grid strokes using `alpha(p.fg, dark ? 0.12 : 0.14)`, axis/legend/title labels using `p.mutedFg` / `p.fg`, `--wb-sans` font family, and a balanced categorical color range anchored on foreground-weight Werkschaft tokens per `(4851)` (dark: `[p.primary, p.ok, p.warn, p.fail, p.hot, p.onPhThink, ...]`; light may use `p.phThink`).
     - Hook every `ChartController` into `ViewInstance` (`compiler.ts`) so `refreshTheme()` re-renders all charts cleanly when `data-theme` toggles between dark and light.
   - **Responsive container & Messenger compact mode (~300–360px):**
     - Observe the `.wsv-chart-stage` width with `ResizeObserver` (`entry.contentRect.width`, no layout-thrashing loops; re-render/resize only when integer width changes by `>= 2px`).
     - For single-view specs (no `facet`/`hconcat`/`vconcat`/`concat`/`repeat`), inject `width: "container"` and `autosize: { type: "fit-x", contains: "padding" }` unless the author explicitly constrained width smaller than the container. For multi-view specs, allow graceful horizontal scrolling inside `.wsv-chart-stage` without blowing out the bubble width.
     - When `containerWidth < 400` (Companion Messenger `?frame=1&compact=1` ~300–360px), apply compact config (`padding: 6`, `axis.labelFontSize: 10`, `axis.titleFontSize: 10.5`, `axis.labelLimit: 80`, `legend.orient: "bottom"`, `legend.labelFontSize: 10`, `legend.columns: 2`, compact default height `220px` when `height="auto"`).
   - **Hidden/off-screen zero-work gating (`frontend-authoring.md` hidden/disposed rules; precedent `canvas.ts:1085-1091,1399-1415`):**
     - Defer the first compile/render until the `.wsv-chart-stage` `ResizeObserver` reports a non-zero width (covers `display:none` and 0x0 frames); while `document.hidden` or width is 0, perform no compile/render/resize work and coalesce pending theme/width changes into one render on the next visible, non-zero observation.
     - `frameDocument` does not load `layout-phase.js`, so `chart.ts` cannot use `wsReadPhase`/`wsWritePhase`; drive renders from `ResizeObserver`/`visibilitychange` callbacks and never call raw `requestAnimationFrame` (`internal/frontendcontract` `raf` rule).
     - `vega-lite-classic.ts` performs no browser work at import beyond assigning `window.__wbVegaLite` (per the explicit-initialization precedent in `## Prior Decisions`).
   - **Lifecycle & error card:**
     - Call `activeView.finalize()` before every re-render and on `instance.destroy()`, disconnect `ResizeObserver`, and remove tooltip DOM.
     - On missing `window.__wbVegaLite`, parse failure, sandbox rejection, or Vega compile/render error, render `.wsv-chart-err` (title + concise reason + collapsed `<details>` raw JSON preview) without throwing or aborting sibling view components.
3. **Styles (`agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css`):**
   - Add `.wsv-chart-shell`, `.wsv-chart-head`, `.wsv-chart-title`, `.wsv-chart-stage`, `.wsv-chart-tip`, `.wsv-chart-err`, `.wsv-chart-err-title` matching `dashboard-style.md` (borderless `--wb-card` tonal surface, `--wb-shadow`, `--wb-radius`, `tabular-nums`, `@container wsv (max-width: 380px)` compact padding, `.pdg-b` diff gutter inclusion alongside `.wsv-canvas-shell`).

#### 4. Remote Chat Fallback (`agents-plugin-tool/frontend/src/remote-chat/view-fallbacks.ts`)

- Rewrite `<v:chart ...>JSON</v:chart>` (mirroring `mermaidCard` at `view-fallbacks.ts:59-64,95-101`):
  ```html
  <details><summary><span>{title || s.chart}</span> <v:badge tone="purple">{s.badge}</v:badge></summary><p class="wsv-muted">{s.chartNote}</p><pre><code>{escapeHtml(dedent(body))}</code></pre></details>
  ```
  - `en`: `chart: "Chart"`, `badge: "Fallback"`, `chartNote: "Chart renderer is unavailable here; showing the Vega-Lite spec."`
  - `ko`: `chart: "차트"`, `badge: "폴백"`, `chartNote: "여기서는 차트 렌더러를 사용할 수 없어 Vega-Lite 스펙을 보여줘요."`
- Add a `chartClosable` guard mirroring `mermaidClosable` (`view-fallbacks.ts:79,95-97`) so an unclosed `<v:chart>` stops further close-tag searches and the rewrite stays linear-time.
- Keep `VIEW_FRAME_CSP` (`view-frame.ts:118`) and `view-frame-assets.ts` untouched — zero Vega-Lite bytes in Remote Chat / PWA.

#### 5. Compact Convention & Prompt Updates

- `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`: add 1 crisp line for `<v:chart title? height?="auto|360">{Vega-Lite JSON}</v:chart>` (inline `data.values` only, no `data.url`; literal body like `v:mermaid`) and update `internal/wsdoc/ws_view_convention_test.go`.
- `agents-plugin-tool/internal/wsagent/runner_instructions.go:178`: extend the compact `# Interactive views` hint with `<v:chart>` (1 crisp addition) and update `companion_lead_instructions_test.go` and `companion_prompt_source_test.go`.
- `agents-plugin-tool/internal/wsagent/mini_assistant.go:274` & `mini_assistant_test.go`: add `<v:chart>` to the allowed compact `<ws:view>` summary tags.
- `agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go:44`: update Remote Chat fallback note to `(Mermaid, charts, and KaTeX show as code/text fallbacks)`.

#### Deliberately Untouched / Deferred Scope

- Server/daemon-side SVG prerendering for Remote Chat (deferred per `(4152)=a`).
- Interactive fullscreen/zoom modal overlay for `<v:chart>` (inline rendering only in Phase 1, deferred per `(4161)=a`; Mermaid's `wbDocExpandDiagram` remains Mermaid-specific).
- Standalone `file://` whiteboard HTML export (retired; see `whiteboard_no_pages_test.go`).
- `scripts/ci-test-shard.sh` and `internal/wsrsrc/ci_contract_test.go` shard contracts (left untouched per `testing.md`).

#### Verification

Run from `agents-plugin-tool/` (using host-neutral `ws/exec.locked` for heavy builds/multi-package tests per `(3909)=a` and `policy.exec-locked-discipline`):

1. **Frontend build, typecheck, unit tests, and static source contract:**
   - `node frontend/build.mjs --install` (verify `internal/wsdashboard/assets/generated/ws-view-vega-lite-classic.mjs` exists and is non-empty; also verify `node frontend/build.mjs --target=site --check` succeeds and `site/remote` / `ws-view-classic.mjs` contain zero Vega-Lite code).
   - `npm run --prefix frontend verify` (runs `tsc -p tsconfig.json`, `tsc -p tsconfig.test.json`, `node --test "src/**/*.test.ts"` including new `ws-view/chart.test.ts` for sanitizer/CSP/theme/error-card/compact-config and `remote-chat/view-fallbacks.test.ts` for `<v:chart>` EN/KO fallback, plus `go test -count=1 -run TestFrontendSourceContract ./internal/frontendcontract`).
2. **Generated package asset parity:**
   - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
3. **Go unit & contract tests (untagged, plus unified wait & Windows parity guards):**
   - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wswhiteboard ./internal/wsdoc ./internal/wsagent ./internal/wstestutil`
   - `env -u WS_MCP_NAMESPACE go test -count=1 -run 'TestGenerated|TestWSView|TestMermaid|TestKaTeX|TestFrameAsset|TestFramedSessionAssets|TestCompanionBrainPrompt|TestMiniChat|TestMiniColdSnapshot' ./internal/wsdashboard` (verified test prefixes in `internal/wsdashboard/`: `pages_routes_test.go:398` `TestWSViewAssetsArePublicExactNames`, `frame_assets_test.go:44` `TestFramedSessionAssets`, `mini_chat_routes_test.go:181,388`; `internal/wsagent/mini_assistant_test.go:88` `TestMiniSystemPromptWsViewPreference` is covered by `./internal/wsagent` above)
   - Verify `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new baseline rows, and `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` passes.
   - Unit test coverage MUST explicitly assert:
     - `frameDocument` injects `wb-vega-lite-<hash>.js` ONLY when `<v:chart>` is present (absent for plain views, Mermaid-only views, and math-only views).
     - `ws_view.go` preserves `<v:chart>` JSON verbatim inside `<v:article>` (including `*`, `$`, `<ws:wref>`, `<v:node>` inside JSON strings).
     - `ws_view_lint.go` validates attributes and flags invalid JSON / `data.url` / raw Vega `$schema` advisories without blocking storage.
     - `ws_view_diff.go` diffs `<v:chart>` atomically without HTML-parsing JSON.
     - `FrameAssetFor` + `publicAsset` serve `wb-vega-lite-<hash>.js` with immutable cache headers and LAN public access, and `generatedAssetFrom` works with a temp dev root and degrades cleanly when absent; extend `TestGeneratedAssetsMissingLiveBrokerAndView` (`snapshot_assets_test.go:48-74`) and `TestWSViewModuleDevRoot` (`generated_assets_test.go:517-576`) to cover `ws-view-vega-lite-classic.mjs`.
     - The chart bundle file name starts with `wb-vega-lite-` (never `wb-frame-`), so `FRAME_ASSET_RE` never inlines it.
     - `ws_view_lint.go` does not flag backticks/`$` inside chart JSON as code/math, and `<v:chart/>` yields only the empty-body advisory.
     - `ws_view_diff.go` output never contains `data-wsv-chart-idx`.
     - `previewViewSummary` excludes chart JSON from lead text and uses a chart `title` as the diagram title/badge.
4. **Targeted Playwright browser & visual verification (opt-in targeted `-run` only, no unfiltered browser sweeps):**
   - Add and run a targeted `//go:build browser` Playwright test (`ws_view_chart_browser_test.go`, using unified harness timeouts and condition-based waits per `(3961)`/`(3963)`) verifying:
     - Crisp SVG rendering of `<v:chart>` (bar/line/layered specs) in Whiteboard/Dashboard Chat (`>= 700px`) AND Companion Messenger compact width (`300px–340px`, no horizontal overflow, bottom compact legend).
     - Live dark <-> light theme toggle updates SVG ink/grid/axis colors cleanly with zero console errors.
     - Under the harness-imposed CSP of `(4847)` (`script-src` admitting the frame's own sources without `'unsafe-eval'`, `connect-src 'none'`, plus throwing `Function`/`eval` stubs installed only AFTER `wb-vega-lite-*.js` has loaded so benign bundle-import idioms cannot false-fail; the CSP + `securitypolicyviolation` listener is the primary signal — never relying on the live frame CSP, which has no `script-src`), charts render via `vega-interpreter` with zero `EvalError` / CSP violation events (`securitypolicyviolation` listener) and a positive-control assertion that the harness CSP is active.
     - Malformed JSON and forbidden `data.url` specs render `.wsv-chart-err` cleanly with zero outbound network requests (`page.on('request')` assertion), and a field-bound `href` with a `javascript:` value is refused by `loader.sanitize`.
     - A chart inside an initially `display:none` container performs no render until shown.
     - Non-chart `<ws:view>` frames load zero `wb-vega-lite-*.js` requests.
     - Remote Chat renders `<v:chart>` as a collapsed `<details>` card with `Fallback` badge and raw JSON `<pre><code>` under `VIEW_FRAME_CSP`.
   - Inspect live-rendered dark/light and compact-300px screenshots via the live-source visual check (`ai-docs/manuals/live-ui-workflow.md`) to confirm Material tonal visual alignment.

### Result (0dd8040213) - 2026-12-15

Landed on `impl/develop/shame-evict-cause` (`ef969d79097c..0dd8040213`):

- **Lazy bundle spine (`ded045a`):** pinned `vega@5.33.1`, `vega-lite@5.23.0`, `vega-interpreter@1.2.1` (the 1.x line pairs with `vega-util` 1.x / vega 5; 2.x targets vega 6). `src/ws-view/vega-lite-classic.ts` builds as the separate minified IIFE `ws-view-vega-lite-classic.mjs` (not in `inlined`, kept by `pruneStale`, wired into `--watch` and `secondaryBuilds`) and publishes `window.__wbVegaLite`.
- **Go asset pipeline (`d206477`):** `generatedScripts{view, chart}` replaces `readViewJS` per `(4850)`; `RegisterGeneratedChartScript` / `loadGeneratedChartScript` / `a.chartJSFile` named `wb-vega-lite-<12hex>.js`; served via `FrameAssetFor`; `pageData.viewChart` / `replyView.chart` plumbing; `frameDocument(..., chart, ...)` injects the chart script before the ws-view script only when a view contains `<v:chart>`; `panel_diff.go` resets the flag; `build-release-assets.sh` checks the bundle.
- **Server parse/lint/diff/preview (`e6ad812`, `0dd8040`):** verbatim `<v:chart>` bodies inside and outside `<v:article>` (`stackChartSource`, zero-allocation `</v:chart` fast-path `matchChartEndTag`); advisory lint (attrs, empty/invalid/non-object JSON, non-Vega-Lite `$schema`, `data.url`/`datasets.*.url`, remote image/background, bad `height`) that never blocks storage; atomic diff with a linear quote-aware opaque scanner (per-kind closable flags) and `data-wsv-chart-idx` stripping; preview skips chart JSON and uses the chart title as the diagram title/badge.
- **Frontend runtime (`f5aac51`, `3c5d008`, `ef61e24`, `5a31e29`):** `dsl.ts` raw-body extraction (`chartBlocks`, `data-wsv-chart-idx`), `v:chart` in `EMBED_BLOCK_TAGS`; `chart.ts` sanitizer (256 KiB, depth 32, proto keys, `data.url`/datasets URL, image marks, remote image/background, Vega-Lite-only `$schema`, `safeURL` hrefs, 10k-row cap, size clamps, `(4848)` height precedence, and an allowlist for `params[].bind` / selection binds: input types, binding keys, `element` rejected at any depth); render path always `compile` -> `parse({ast:true})` -> `View({renderer:"svg", expr: expressionInterpreter, loader: rejectingLoader})`; `rejectingLoader.sanitize` admits only `safeURL` hrefs `(4849)`; `buildVegaThemeConfig` from live `--wb-*` tokens with the `(4851)` dark categorical range, themed rule/tick ink, and compact (<400px) config; ResizeObserver/visibility gating with coalesced one-task deferral (avoids RO loop errors), finalize on re-render/destroy; `.wsv-chart-*` styles; `.wsv-chart-err` card.
- **Remote Chat & prompts (`e746752`, `d25d7c1`):** collapsed `<details>` fallback card (EN/KO, `Fallback`/`폴백` badge, escaped JSON) with a `chartClosable` linear guard; one-line `<v:chart>` additions in `ws-view.md`, `runner_instructions.go`, `mini_assistant.go`, and the `companion_brain_prompt.go` fallback note.
- **Browser acceptance (`d062b48`):** `ws_view_chart_browser_test.go` + `testdata/ws-view-chart.browser.cjs` cover bar/line/layered at 760px and 300/340px, the dark<->light toggle, the `(4847)` harness CSP (no `'unsafe-eval'`, `connect-src 'none'`, throwing `Function`/`eval` stubs after the bundle loads, positive control), error cards with zero outbound requests, a refused `javascript:` field-bound href, a hostile bind rejection, `display:none` deferral, zero chart-bundle requests from non-chart frames, and the Remote Chat fallback under `VIEW_FRAME_CSP`.

Verification (integrated, after the final commit):
- `node frontend/build.mjs --install`, `node frontend/build.mjs --target=site --check`: pass (0 warnings; existing `app.mjs 1.1mb` size note).
- `npm run --prefix frontend verify`: pass (tsc both configs, node --test, `TestFrontendSourceContract`; 0 warnings, matched "warning" lines are test names).
- `python3 scripts/generate-package-assets.py && --check`, clean tree: pass.
- `go build ./...`, `GOOS=windows go vet ./...`: pass (0 warnings).
- `go test -count=1 -timeout 40m ./internal/wswhiteboard`: ok (323s); `./internal/wsdoc`, `./internal/wstestutil` (incl. `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`): ok. The first run without `-timeout` hit Go's 10m default under load.
- `go test -run 'TestGenerated|TestWSView|TestMermaid|TestKaTeX|TestFrameAsset|TestFramedSessionAssets|TestCompanionBrainPrompt|TestMiniChat|TestMiniColdSnapshot|TestWhiteboardPanelPreview' ./internal/wsdashboard`: ok.
- `go test -tags browser -run TestWSViewChartBrowser ./internal/wswhiteboard` (Playwright module set): PASS (not skipped).
- `go test ./internal/wsagent`: only `TestPooledSummaryActionIODelta` fails (expects `record.go:530`, observes `:532`); `record.go` and the test are unchanged from the base commit, so it is pre-existing and unrelated.
- Bundle sizes: `ws-view-classic.mjs` 165,178 -> 169,436 bytes (extraction + fallback card only); `ws-view-vega-lite-classic.mjs` 850,511 bytes, loaded only by chart frames; Remote Chat bundles carry no Vega or chart-runtime code.
- Visual: harness screenshots (dark/light 760px, compact 300px) show borderless tonal `--wb-card` surfaces, muted dark ink (no pure `#fff`), readable hairline grids, and a bottom legend in compact mode.

Decisions:
- The chart runtime (`chart.ts`) ships inside the lazy bundle and is exposed as `window.__wbVegaLite.mountChart`; `compiler.ts` keeps only the placeholder and a missing-renderer card. This extends the ticket's minimal `VegaLiteBridge` so non-chart frames and Remote Chat parse no chart code.
- Bind allowlist added beyond the ticket's sanitizer list: Vega's generic `form()` binding writes every bind key as an `<input>` attribute, which allowed `onerror`/`src` injection in frames without `script-src` CSP.
- Chart error-card text is plain English, because adding `js.*` i18n keys requires every locale.

Known minor follow-ups (not fixed): Vega's default temporal tick format can repeat labels (`12 PM`) on narrow time axes; rotated nominal labels can touch the axis title at 300px because the SVG renderer estimates text width without canvas.

#### Edition (d16f784e58) - 2026-12-15

Lead review fixes (1 Important, 3 Minor), commits `20b72c2`, `d16f784`:
- **Generator bounds (Important):** `chart.ts` `walkSpec` counts `data.sequence` and `impute.keyvals` sequences into the 10k row cap and rejects non-finite, zero, or never-terminating steps. It bounds `data.graticule` steps, precision and extents (estimated coordinates <= 10x the cap); `density`/`loess`/`regression` `steps`/`minsteps`/`maxsteps` (per group; groupby products stay data-dependent); `regression.order <= 20`; and `bin.maxbins`/`bin.step` with literal extents. Vega `sequence(...)` calls in expression-bearing strings (`calculate`, `expr`, `filter`, `test`, `labelExpr`, `toggle`, `signal`, `update`, predicate compositions) are rejected. Inline data rows stay inert. `ws_view_lint.go` mirrors each bound as an advisory.
- **Size clamps:** step-based `width`/`height` and `config.view.step` clamp to `2..200`. `config.view.{continuous,discrete}{Width,Height}` clamp to `120..1200`. Non-finite numbers are rejected.
- **Go/TS scanner parity:** `matchChartEndTag` is a zero-allocation byte scan for exactly `</v:chart\s*>`, linear on repeated unclosed fragments; `</v:chart foo>` and `</v:chart/>` no longer close. `dsl.ts` `extractChartBodies` uses one linear tag-stack pass that matches Go: charts inside `code`/`pre`/`script`/`style`/`textarea`, raw `v:mermaid` source, or comments are not extracted. Go and TS parity tests cover both.
- Known residual (not bounded): data-dependent products (groupby x steps, keyvals x groups, step x category count).
