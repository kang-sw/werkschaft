---
title: "화이트보드 <ws:view> 인터랙티브 패널 DSL 및 2D 공간 다이어그램 런타임"
related:
  261201-feat-ws-unified-wref-syntax: sibling <ws:...> content namespace convention
  261127-feat-ws-whiteboard-selected-topics-html-export: future static HTML export alignment
---

# Whiteboard `<ws:view>` Interactive Panel DSL & 2D Spatial Diagram Runtime

## Background

Whiteboard panels currently render Markdown, static Mermaid diagrams, and one-off HTML mockups (`wb:panel src="..."`). Explaining multi-stage architectures, stateful workflows, or dense trade-off comparisons inside a narrow panel pane either floods the panel with walls of prose or forces agents to hand-author hundreds of lines of ad-hoc HTML/CSS/JS.

We want a declarative, concise XML DSL (`<ws:view>` with `<v:...>` scoped tags) inside `<wb:panel>` that compiles in the whiteboard panel iframe into an interactive, publication-grade 2D spatial diagram and structured view runtime — keeping authored XML concise (~35 lines for interactive diagrams/tours) while delegating visual polish, 3-plane tactile depth, adaptive narrow/wide layout, and camera ergonomics to shipped CSS and JS.

The visual, CSS, and interaction contract has already been prototyped and approved by the owner at `ai-docs/assets/mockups/261201/wb-diagram-syntax/` (`index.html`, `ws-view.css`, `ws-view.js`; commit `b7df63d59`).

## Decisions

- **3-pillar `<ws:view>` scope (confirmed `(78)=c`)**: Combine (1) reactive state & conditional rendering, (2) fluid spatial layout/content primitives, and (3) interactive Mermaid (`<v:mermaid>`) with tiled node replacement (`<v:node>`), scene focus lenses (`<v:scene>`), and 2D-camera scrollytelling beats (`<v:beat>`).
  - *Rejected*: Layout/tabs-only helpers without Mermaid interactivity (too weak for architecture diagrams); Mermaid click-highlight-only without layout/state primitives (too rigid for structured views).
- **Approved prototype as final CSS/UX spec (confirmed `(79)=a`, `(84)=ok`)**: `ai-docs/assets/mockups/261201/wb-diagram-syntax/` (`index.html`, `ws-view.css`, `ws-view.js`, commit `b7df63d59`) is the authoritative visual and behavioral reference. Production `ws-view.css` and `ws-view.js` must carry forward its exact aesthetic (3-plane tactile depth, calm restrained dark Material with zero neon bloom, crisp Light hairlines, machined top-specular node tiles, frosted-glass Plane-2 overlays, animated flowing active SVG edges) rather than redesigning styles from scratch.
  - *Rejected*: Implementing Go plumbing first with placeholder styling and polishing CSS later.
- **Self-contained sandboxed panel iframe (confirmed `(80)=a`)**: Render `<ws:view>` entirely inside the existing panel iframe (`framedDoc`, `sandbox="allow-scripts"`, no `allow-same-origin`) with conditionally injected local hashed assets (`ws-view.css`, `ws-view.js`, and `mermaid.min.js` when `<v:mermaid>` is present) and zero external CDN loads. Interactive details render in-frame (narrow floating frosted-glass popover / wide docked side sheet, plus in-flow drawers). Interactive `<v:mermaid>` SVGs opt out of `doc-frame.js`'s capture-phase static image viewer click handler while keeping a dedicated `⤢ 확대` zoom modal and preserving click-to-enlarge for ordinary static SVGs.
  - *Rejected*: Parent-host DOM overlay portals that depend on live dashboard scripts and break standalone HTML export compatibility (`261127-feat-ws-whiteboard-selected-topics-html-export`).
- **Tag namespace `<ws:view>` + `<v:...>` (confirmed `(81)=a`)**: Use `<ws:view>` as the panel content root (aligning with `<ws:...>` content tags in `261201-feat-ws-unified-wref-syntax`) and `<v:...>` for all scoped child primitives.
  - *Rejected*: Flat `<ws:split>` (collides with chat-bubble `<ws:split/>`); `<ws:view:card>` (invalid under XML Namespaces 1.0 double-colon rules and verbose closing tags).
- **Spatial 2D canvas & navigation ergonomics (confirmed `(83)=b`, `(84)=ok`)**:
  - Default camera scale is **100% native scale (`k = 1`)** — never auto-shrink to unreadable ant-text on load.
  - **Zero `wheel` listeners** and **zero inline `+/-` incremental zoom buttons** so native vertical page scroll is 100% preserved; explicit zoom lives solely in the `⤢ 확대` modal.
  - When a diagram overflows its viewport, enable smooth drag-panning and display a **conditional bottom-right frosted-glass minimap** (click/drag jump + live viewport rectangle + active node highlight); hide the minimap automatically whenever the diagram fits (panel expanded or `Fit` mode).
  - Provide a **unified bottom-center frosted control dock (`< [Fit / 100%] >`)** across both node/scene and beat-tour modes: `<` / `>` step through ordered nodes or beats; center toggle smoothly switches between `100%` native scale and `Fit` bird's-eye overview (hiding the minimap and holding the overview steady while stepping in `Fit` mode, panning smoothly to active targets in `100%` mode).
  - Support **focused keyboard navigation**: focusing `.wsv-canvas-shell` (`tabindex="0"`, subtle `:focus-visible` ring only) enables `ArrowLeft` / `ArrowRight` (plus `ArrowUp` / `ArrowDown` in beat mode) to step nodes/beats, `Escape` to close detail/clear focus, and `F` to toggle `Fit` ↔ `100%`, without intercepting keys inside inputs, textareas, selects, contenteditable elements, or modals.
  - Adaptive **narrow ↔ wide layout** via `@container wsv (min-width: 860px)` and `ResizeObserver`: narrow panes use 100%-width canvas + floating frosted-glass detail popover (with active tile unobstructed above it and zero overlap against the bottom dock or minimap) / bottom beat deck; wide panes unfold a docked right detail sheet / right beat rail.
  - Soften non-active Mermaid node/tile dimming to **`opacity: 0.60–0.62`** (lifting on hover).
- **2-tier agent prompt budget & `workflow.prefer_diagram` integration (confirmed `(85)=b`)**:
  - Keep always-on playbook overhead minimal by adding a **~30-word pointer** in `agents-plugin/rsrc/whiteboard/whiteboard.md` (and regenerating the byte-identical `agents-plugin-wsflow/rsrc/` mirror) pointing to `ws/convention.read(name: "ws-view")`.
  - Ship the concise ~250-word DSL grammar reference and minimal example as bundled convention `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (registered in `conventions.go`).
  - Integrate with the existing `workflow.prefer_diagram` runtime injection (`internal/mcp/whiteboard_text.go`) so that when `workflow.prefer_diagram` is `on`, guidance also steers complex multi-step architecture/flow panels toward `<ws:view>` + `<v:mermaid>` via `ws/convention.read(name: "ws-view")`.
  - *Rejected*: Inlining the full ~110–250-word DSL grammar into every session's always-on `whiteboard` playbook prompt.
- **Compatibility tier — T1 (display-degraded, patch-safe)**:
  - `internal/wsxmlcmd/wsxmlcmd.go` retains unknown markup inside leaf `<wb:panel>` payloads (`wsxmlcmd.go:999`), and `internal/wswhiteboard/board_db_write.go:289` / `board_db_import.go:208` persist and read raw `panels.body` intact without rewriting or stripping `<ws:view>` tags.
  - An older binary renders `panels.body` via raw Markdown (`internal/wswhiteboard/panel_diff.go:194`, `render.go:787`) without `<ws:view>` compilation or assets, degrading display without modifying stored board data.
  - Adding bundled `conventions/ws-view.md` is additive; older binaries return "document not found" only if directly queried (only new-version playbooks reference it).
  - Verdict: **T1 display-degraded** (no minor bump or T3 boundary required).

## DSL & Runtime Contract (Literal Sketch)

Approved v4.1 tag surface implemented in `ai-docs/assets/mockups/261201/wb-diagram-syntax/ws-view.js`:

| Role | Tags |
|---|---|
| Root | `<ws:view>` (optional `state="k=v;..."`) |
| 2D Spatial Mermaid | `<v:mermaid>` containing Mermaid flowchart source + `<v:node for="ID" title="..." summary="..." badge?="..." tone?="...">...</v:node>`, `<v:scene label="..." focus="ID,ID" />`, `<v:beat focus="ID[,ID]" title="..." badge?="..." tone?="...">...</v:beat>` |
| Layout | `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>` |
| Tabs | `<v:tabs>` / `<v:tab>` |
| Content | `<v:card>`, `<v:callout>`, `<v:badge>`, `<v:kv>` |
| Reactive & Overlay | `<v:trigger>`, `<v:when>`, `<v:popover>`, `<v:drawer>` |

Minimal authored example (`<v:mermaid>` with `<v:node>` + `<v:scene>`):

```xml
<ws:view>
  <v:mermaid height="460">
flowchart LR
  A["A"] --> B["B"] --> C["C"]
  <v:scene label="전체" focus="" />
  <v:scene label="핵심 경로" focus="A,B" />
  <v:node for="A" title="Ingress" summary="One-line role" badge="Step 1" tone="accent">
    On-demand detail rendered in the floating glass popover (narrow) or docked side sheet (wide).
  </v:node>
  <v:node for="B" title="Router" summary="Dispatches work" tone="info">...</v:node>
  <v:node for="C" title="Sink" summary="Persists output" tone="ok">...</v:node>
  </v:mermaid>
</ws:view>
```

Minimal beat-tour example (`<v:beat>` inside `<v:mermaid>`):

```xml
<ws:view>
  <v:mermaid height="480">
flowchart LR
  A["A"] --> B["B"]
  <v:node for="A" title="Stage 1" summary="Watchdog" />
  <v:node for="B" title="Stage 2" summary="Intervention" />
  <v:beat focus="A" title="Step 1" badge="1/2" tone="accent">Narrative for A.</v:beat>
  <v:beat focus="A,B" title="Step 2" badge="2/2" tone="warn">Narrative for A -> B.</v:beat>
  </v:mermaid>
</ws:view>
```

Expression grammar supported by `<v:when>` / active state predicates (pure evaluator — strictly NO `eval` or `new Function`):
- `empty <key>` / `<key> empty` / `not-empty <key>` / `<key> not-empty`
- `<key> in a,b,c`
- `<key> == value` / `<key> != value`
- `!<key>` / `<key>` (non-empty truthiness)
- Compound `&&` and `||`

## Constraints

- **Implementation manuals to read before editing**:
  - `ai-docs/manuals/shipped-surface-boundary.md` (all shipped text under `agents-plugin/`, `agents-plugin-wsflow/`, `agents-plugin-tool/` must be downstream-first)
  - `ai-docs/manuals/skill-authoring.md` (editing `agents-plugin/rsrc/whiteboard/whiteboard.md` and `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`)
  - `ai-docs/manuals/wsflow-mirroring.md` (regenerate canonical manifest + byte-identical `agents-plugin-wsflow/rsrc/` mirror; `TestWsflowRsrcMirrorUpToDate` must pass)
  - `ai-docs/manuals/dashboard-style.md` (whiteboard asset styling & dark/light tokens)
  - `ai-docs/manuals/performance.md` (zero extra file I/O per panel render; embedded assets served from memory with content hashes)
  - `ai-docs/manuals/release-compatibility.md` (T1 verdict and old/new payload round-trip test)
- **Security hardening**: Do NOT ship the prototype's permissive `on*`-only attribute copy (`ai-docs/assets/mockups/261201/wb-diagram-syntax/ws-view.js` generic cloning path). Enforce an explicit allowlist of safe HTML tags, attributes, and URL schemes (blocking `<script>`, `<iframe>`, `<object>`, `<embed>`, `<style>`, `<link>`, `<form>`, `srcdoc`, `on*` handlers, `javascript:`/`data:`/`vbscript:` URLs, and arbitrary inline style injection) and keep expression evaluation free of `eval`/`new Function`.
- **Complete `--wb-*` semantic tokens inside `framedDoc`**: `wswhiteboard/assets/page.css` supplies base surface/font tokens, while `--wb-ok`, `--wb-fail`, `--wb-ph-think`, and `--wb-warn-ink` currently live only in `wsdashboard/assets/dashboard.css`. `ws-view.css` (or frame CSS) must declare explicit Light and Dark values for all 13 `--wb-*` tokens (`--wb-bg`, `--wb-card`, `--wb-fail`, `--wb-fg`, `--wb-mono`, `--wb-muted`, `--wb-muted-fg`, `--wb-ok`, `--wb-ph-think`, `--wb-primary`, `--wb-primary-fg`, `--wb-sans`, `--wb-warn-ink`) so sandboxed panel iframes and future standalone exports match the approved prototype with zero fallback drift.
- **Goldmark preservation & conditional injection**: `<ws:view>...</ws:view>` blocks inside `<wb:panel>` Markdown must survive Goldmark rendering without mangling nested `<v:...>` tags, blank lines, or Mermaid edge arrows (`-->`, `---`). Inject hashed local `ws-view.css` / `ws-view.js` (and `mermaid.min.js` when `<v:mermaid>` is present) ONLY when a panel contains `<ws:view>`, adding zero bytes to ordinary Markdown panels.
- **Hidden / collapsed iframe layout readiness**: Whiteboard panel iframes may initially mount inside collapsed/hidden containers (`display: none`, `0×0` box, or `visibilityState === "hidden"`), where Mermaid 11's `flowchart.htmlLabels: true` measures `0×0` placeholder rects and collapses all nodes onto `(0, 0)`. Production `ws-view.js` must gate `mermaid.render()` on a usable layout box (`viewport >= 32×32`, `window >= 32×32`, visible document), keep `.wsv-slot-layer` hidden until non-degenerate geometry lands, validate multi-node geometry (non-collapsed SVG bounds, no coincident node centers `< 14px`, no heavy tile overlap `> 35%`, bounded retry guard), and trigger deferred/pending renders via `ResizeObserver` (`0 -> >0`), `IntersectionObserver`, `visibilitychange`, and `document.fonts.ready`.
- **Mermaid post-render & viewer opt-out**: Dispatch a success-only `ws:mermaid-rendered` hook after `mermaid-init.js` binds rendered SVG (separate from error paths) and re-bind cleanly on theme-switch redraws. Opt interactive `<v:mermaid>` SVGs out of `doc-frame.js`'s capture-phase parent image-viewer click handler while preserving click-to-enlarge on static SVGs.
- **Panel-only scope**: Inline whiteboard item fields (`wb:title`, `wb:why`, `wb:option`) remain sanitized inline Markdown and do not execute `<ws:view>`.
- **Out of scope**: Implementing the standalone offline HTML export inlining pipeline itself (tracked in `261127-feat-ws-whiteboard-selected-topics-html-export`); this ticket only ensures `<ws:view>` remains 100% self-contained inside `framedDoc` with local assets so future export can inline it cleanly.
- **Routine `go test` runs on `w5090`** (do not run routine `go test` locally on Windows due to AhnLab V3).

## Phases

### Phase 1: Ship `<ws:view>` Panel Renderer, Hardened Runtime Assets, and 2-Tier Agent Guidance

Implement end-to-end `<ws:view>` support across the whiteboard renderer, embedded runtime assets, and agent documentation, matching the approved v4.1 prototype (`ai-docs/assets/mockups/261201/wb-diagram-syntax/`, commit `b7df63d59`):

1. **Go Whiteboard Rendering & Hashed Asset Serving (`internal/wswhiteboard/`, `internal/wsdashboard/`)**:
   - Detect and preserve `<ws:view>...</ws:view>` blocks across Goldmark Markdown rendering (protecting blank lines, nested `<v:...>` tags, and Mermaid edge syntax from CommonMark HTML-block termination or entity mangling) and emit safe host containers for `ws-view.js` hydration.
   - Embed production `ws-view.css` and `ws-view.js` under `internal/wswhiteboard/assets/` with content-hashed filenames following the existing `mermaid.min.js` / frame-asset pattern, expose them on the public asset route (`page_routes.go` / `access.go`), and conditionally inject them in `framedDoc` (`render.go`) ONLY for panels containing `<ws:view>` (also injecting `mermaid.min.js` + `mermaid-init.js` when `<v:mermaid>` is used).
   - Ensure `doc-frame.js` opts interactive `<v:mermaid>` SVGs out of its capture-phase parent image-viewer click handler while preserving click-to-enlarge on non-interactive SVGs, and keep existing `ResizeObserver` height syncing (`doc-frame.js` -> `dashboard-frames.js`) and `data-theme` propagation working cleanly.
   - Emit a success-only `ws:mermaid-rendered` hook in `mermaid-init.js` after SVG insertion/binding and ensure theme-switch redraws cleanly notify and re-hydrate `<v:mermaid>` overlays and animated edges.

2. **Production `ws-view.css` & Hardened `ws-view.js`**:
   - Port the approved v4.1 `ws-view.css` and `ws-view.js` from `ai-docs/assets/mockups/261201/wb-diagram-syntax/` verbatim in visual fidelity and interaction contract:
     - 3-plane tactile depth, calm dark Material (zero neon bloom), crisp Light hairlines, complete 13-token `--wb-*` definitions for both themes, flowing active SVG edges (`prefers-reduced-motion` aware), `opacity: 0.60–0.62` dimmed non-active tiles.
     - 100% native scale default, zero `wheel` listeners, zero inline `+/-` zoom buttons, conditional bottom-right frosted minimap on overflow, unified bottom-center `< [Fit/100%] >` control dock, focused `ArrowLeft`/`ArrowRight`/`ArrowUp`/`ArrowDown`/`Escape`/`F` keyboard navigation, dedicated `⤢ 확대` zoom modal, and `@container wsv (min-width: 860px)` narrow ↔ wide adaptation.
     - All supported v4.1 tags (`<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>`, `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>`, `<v:tabs>`, `<v:tab>`, `<v:card>`, `<v:callout>`, `<v:badge>`, `<v:kv>`, `<v:trigger>`, `<v:when>`, `<v:popover>`, `<v:drawer>`) and pure expression evaluator.
   - Harden `ws-view.js` DOM cloning/rendering with strict tag/attribute/URL allowlisting (blocking scripts, embeds, iframes, styles, forms, `on*` handlers, `javascript:`/`data:`/`vbscript:` URLs, and arbitrary inline style injection).

3. **2-Tier Agent Guidance, `workflow.prefer_diagram` Integration & Mirroring**:
   - Create `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (~250 words: tag catalog, minimal `<v:mermaid>` + `<v:node>`/`<v:scene>`/`<v:beat>` example, expression syntax, and narrow/wide authoring tips) and register `"ws-view"` in `internal/wsdoc/conventions.go`.
   - Add a ~30-word pointer in `agents-plugin/rsrc/whiteboard/whiteboard.md` directing agents to `ws/convention.read(name: "ws-view")` when authoring interactive diagrams or structured panels.
   - Update `internal/mcp/whiteboard_text.go` so `workflow.prefer_diagram=on` also recommends `<ws:view>` + `<v:mermaid>` (`ws/convention.read(name: "ws-view")`) for complex architecture/flow explanations.
   - Regenerate the canonical manifest and byte-identical `agents-plugin-wsflow/rsrc/` mirror per `ai-docs/manuals/wsflow-mirroring.md`.

4. **Verification**:
   - **Go unit & integration tests (on `w5090`)**:
     - `wsxmlcmd` + `wswhiteboard` round-trip tests proving `<ws:view>` panels survive XML command parsing, SQLite `panels.body` persistence/import, and Goldmark preservation (including blank lines and Mermaid `-->` arrows), plus T1 compatibility check that raw `panels.body` is preserved untouched.
     - Conditional asset injection tests: ordinary Markdown panels omit `ws-view.css`/`ws-view.js`; `<ws:view>` panels inject hashed `ws-view.css`/`ws-view.js`; `<v:mermaid>` panels additionally inject `mermaid.min.js`.
     - `wsdoc` test verifying `ReadConvention("ws-view")` returns the bundled convention, `mcp` test verifying `workflow.prefer_diagram=on` mentions `<ws:view>`/`ws-view`, and `TestWsflowRsrcMirrorUpToDate` passing.
   - **Security & JS unit tests**:
     - Verify `ws-view.js` strips/neutralizes `<script>`, `<img onerror=...>`, `<a href="javascript:...">`, `data:` URLs, `<iframe>`, `<style>`, and unsafe attributes while preserving legitimate `<ws:view>` markup and safe Markdown formatting.
     - Verify expression evaluator edge cases (`empty`, `not-empty`, `in`, `==`, `!=`, `!`, `&&`, `||`) and zero `wheel` listeners / zero neon glow rules.
   - **Real browser E2E & visual parity check (Headless Chrome / Playwright on `w5090`)**:
     - Render real `<wb:panel>` `<ws:view>` payloads inside the live whiteboard `framedDoc` iframe at both narrow (`640px`) and wide (`1280px`) viewports in Dark and Light themes.
     - Compare rendered captures side-by-side against `ai-docs/assets/mockups/261201/wb-diagram-syntax/index.html` (commit `b7df63d59`) to confirm visual parity (3-plane depth, dark/light tokens including `--wb-ok`/`--wb-fail`/`--wb-ph-think`/`--wb-warn-ink`, flowing active edges, 0.60–0.62 dimming, zero neon bloom).
     - Verify collapsed/hidden initial iframe reveal (`display: none -> 620px` and `0×0 -> 620px`): Mermaid render defers while hidden and recovers on reveal with distinct non-overlapping node tiles (`stackedCenters = 0`), flowing edges, and visible conditional minimap.
     - Verify interactive E2E: node click opens on-demand detail without triggering parent static image viewer, `ArrowLeft`/`ArrowRight`/`Escape`/`F` keyboard stepping, bottom-center `< [Fit/100%] >` toggle (minimap auto-hides in `Fit` and restores in `100%`), theme-switch redraw rebinds interactive nodes/edges cleanly, and zero bounding-box overlap between dock, minimap, and narrow popover.
