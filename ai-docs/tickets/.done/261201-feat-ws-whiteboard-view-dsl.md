---
title: "화이트보드 <ws:view> 인터랙티브 패널 DSL 및 2D 공간 다이어그램 런타임"
blocked-by: 261201-feat-ws-unified-wref-syntax#2
related:
  261201-feat-ws-unified-wref-syntax: prerequisite (shared <ws:wref> resolver, panel chips, doc-frame topic/eN forwarding; Phases 1-2 land together per its (1919)); sibling <ws:...> content namespace convention
  261127-feat-ws-whiteboard-selected-topics-html-export: future static HTML export alignment
  261130-refactor-drop-ws-plugin-unify-wsflow: may retire the dual-tree rsrc mirror this ticket edits
  261201-feat-ws-chat-view-dsl: follow-up extending <ws:view> rendering to normal dashboard chat and Companion Brain Messenger
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f055ade2f93219c7
sage-review-completeness-reviewed: f055ade2f93219c7
completed: 2026-12-01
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
- **Self-contained sandboxed panel iframe (confirmed `(80)=a`)**: Render `<ws:view>` entirely inside the existing panel iframe (`framedDoc`, `sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"` (the `frameSandbox` constant, `agents-plugin-tool/internal/wswhiteboard/render.go#L787`), no `allow-same-origin`) with conditionally injected local hashed assets (`ws-view.css`, `ws-view.js`, and `mermaid.min.js` when `<v:mermaid>` is present) and zero external CDN loads. Interactive details render in-frame (narrow floating frosted-glass popover / wide docked side sheet, plus in-flow drawers). Interactive `<v:mermaid>` SVGs opt out of `doc-frame.js`'s capture-phase static image viewer click handler while keeping a dedicated `⤢ 확대` zoom modal and preserving click-to-enlarge for ordinary static SVGs.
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
  - An older binary renders `panels.body` via raw Markdown (`internal/wswhiteboard/panel_diff.go:194`, `render.go#L658-L660`: `renderPanel` then `framedDoc`; `render.go:787` is the `frameSandbox` constant, not the render call) without `<ws:view>` compilation or assets, degrading display without modifying stored board data.
  - Adding bundled `conventions/ws-view.md` is additive; older binaries return "document not found" only if directly queried (only new-version playbooks reference it).
  - Verdict: **T1 display-degraded** (no minor bump or T3 boundary required).
- **Multi-diagram `<v:mermaid>` stage with native SVG target adapters (confirmed `(86)=a`)**:
  - Every Mermaid 11.17.2 diagram type (`flowchart`, `stateDiagram-v2`, `classDiagram`, `erDiagram`, `sequenceDiagram`, `gantt`, `timeline`, `gitGraph`, `mindmap`, `architecture`, `C4`, `xyChart`, `sankey`, `pie`, …) renders inside the shared `<v:mermaid>` 2D stage with the same chrome: 100% native scale default, drag-pan, conditional bottom-right minimap, bottom-center `< [Fit/100%] >` dock, and `⤢ 확대` modal.
  - Type-aware preprocessing: `<v:node>` HTML tile placeholders (`ID["<span data-wsv-node='ID' ...>"]`, prototype `ws-view.js` search `data-wsv-node`) and flowing active edge animation (`L_<FROM>_<TO>_<n>` edge ids) apply only when the source header is `flowchart` or `graph`. Non-flowchart sources are never given flowchart placeholder syntax; their native syntax reaches Mermaid intact.
  - Phase 1 ships native SVG target adapters for `stateDiagram-v2`, `classDiagram`, `erDiagram`, `sequenceDiagram`, and `gantt`. They resolve `<v:node for>`, `<v:scene focus>`, and `<v:beat focus>` IDs to Mermaid's emitted elements (expected shapes: `state-*`, `classId-<name>-*`, `entity-<id>-*`, `g[data-et="participant"][data-id="<name>"]`, `<renderId>-<taskId>`; the exact selectors are confirmed against browser fixtures during implementation). Matched targets keep their native notation (no HTML tile replacement) and get the calm `.wsv-node-active` (`1.5px` accent stroke + subtle tint, zero glow) / `.wsv-node-dim` (`opacity: 0.60–0.62`) styling, click-to-open of the same detail popover/side sheet, camera pan at 100% scale, and `←`/`→` / `< [Fit/100%] >` stepping.
  - Non-indexed types (`timeline`, `gitGraph`, `pie`, `mindmap`, …) render in the shared stage, and `<v:beat>` stepping falls back to a full-diagram overview, without failing or raising degenerate-layout errors.
  - No separate mockup: the stage chrome, detail, dock and minimap reuse the approved v4.1 `ws-view.css`.
- **Per-type degenerate-layout validation (92)**: The tile checks (coincident node centers `< 14px`, tile overlap `> 35%`) run only for `flowchart`/`graph`; every other type validates non-collapsed SVG bounds only. Known limit: a collapsed native layout that still has non-zero SVG bounds goes undetected; the layout-readiness gate (usable box, visible document) remains the main defense.
  - *Rejected*: Applying tile checks to native targets - they legitimately coincide or overlap (a sequence participant renders at top and bottom, gantt bars share rows, ER/class labels nest), raising the false positives `(86)=a` forbids.
- **Unresolved targets fall back to overview (93)**: A `<v:node>` / `<v:scene>` / `<v:beat>` whose ID matches no element (non-indexed type, or an ID missing on an indexed type) stays in the `<`/`>` step order, opens its detail or narrative on the full-diagram overview with no highlight, and logs one console warning; rendering never fails.
  - *Rejected*: Dropping the entry (silently loses authored content); a render error (one typo blanks the diagram).
- **Flowchart placeholders only for declared IDs (96)**: The `flowchart`/`graph` preprocessor appends the `ID["<span data-wsv-node='ID' ...>"]` tile placeholder only for a `<v:node for>` ID that occurs as a node token in the authored diagram source; an undeclared ID is unresolved per (93). This deviates from the prototype, which appends a placeholder for every `<v:node>` (`ws-view.js` search `data-wsv-node`) and so turns a typo into a stray disconnected tile.
  - *Rejected*: Keeping the prototype's append-every-node behavior and scoping (93) to non-flowchart types - it contradicts confirmed (93) for flowchart node IDs and silently draws a stray tile.
- **Non-flowchart theme from `mermaid-init.js` (94)**: `ws-view.js` initializes non-flowchart `<v:mermaid>` sources with `mermaid-init.js`'s existing theme config, which `mermaid-init.js` exposes as a shared function on `window.__wbMermaid`; `mermaid-init.js` is therefore injected whenever `<v:mermaid>` is present. The function resolves the frame palette itself (today `configure()` takes the palette `pass()` resolves internally) and is defined at script evaluation time, outside the deferred `wbDocMermaid` body, so it exists while the frame is still collapsed (see (88)). `flowchart`/`graph` keep the prototype config.
  - *Rejected*: The prototype config for all types - it only tunes flowchart nodes and edges, and `(86)=a`'s "no separate mockup" premise rests on native notation using the `mermaid-init.js` tokens static Mermaid panels already use.
- **`<ws:wref>` resolves inside `<ws:view>` (confirmed `(90)=c`)**: References inside a `<ws:view>` body render with the board-rendering contract of `261201-feat-ws-unified-wref-syntax` (resolved `.wbref` jump chips, muted non-clickable unresolved labels, canonical/custom labels), in this ticket. Owner: wait for that ticket if it must land first, so this ticket is `blocked-by: 261201-feat-ws-unified-wref-syntax#2` (Phase 1 supplies the shared resolver and panel chips, Phase 2 the `doc-frame.js` topic/`eN` forwarding, and the two land together per its (1919)). The mechanism is decision (95).
  - *Rejected*: (a) literal source text and (b) generic unwrap, both deferring resolution to a follow-up.
- **`<ws:wref>` mechanism inside the inert capture (95)**: While capturing a `<ws:view>` block (decision (91)), Go runs the shared `<ws:wref>` resolver from `261201-feat-ws-unified-wref-syntax` (same in-memory board lookup and invalidation as Markdown panel chips) over the captured source and replaces each complete `<ws:wref>` token with the resolver's generated chip markup (resolved `.wbref` chip with `data-wb-nav`/`data-wb-topic`, or the muted unresolved label); all other source stays byte-identical. Tokens stay literal inside `<code>`/`<pre>` (the wref ticket's literal-boundary rule) and inside the raw Mermaid diagram text of `<v:mermaid>` outside its `<v:node>`/`<v:scene>`/`<v:beat>` children (a chip there would break Mermaid parsing). The `ws-view.js` allowlist admits exactly the chip shape the wref resolver actually emits (its element, `wbref` classes, `data-wb-nav` matching the canonical anchor grammar `item-N` / `pN` / `topic-<hex>` / `eN`, `data-wb-topic`, `role`, `tabindex`, and an `href="#<anchor>"` validated against the same grammar if the resolver emits one, so a resolved chip never loses navigation) and strips those attributes from any other element. `ws-view.js` does not handle chip clicks itself: node/beat/popover handlers let `.wbref` activation reach `doc-frame.js` forwarding, and the click opens neither the image viewer nor a node step.
  - *Rejected*: Resolving in `ws-view.js` - the sandboxed frame has no board lookup; a per-render nonce trust marker over shape-validated admission - a panel body's raw HTML outside `<ws:view>` can already carry the same chip markup unsanitized, so a nonce adds no isolation in the panel frame (decision (89)).
- **Inert source capture, not Goldmark preservation (91)**: CommonMark/goldmark tag names exclude `:` (goldmark v1.8.7 `parser/html_block.go` type-7 pattern, `parser/raw_html.go` tag-name pattern; `htmlblock.go`'s depth regex likewise), so `<ws:view>` / `<v:...>` never open an HTML block or inline raw HTML and today render as escaped, hard-wrapped paragraph text. Add a dedicated block parser to the panel render pipeline that claims `<ws:view>` … `</ws:view>` starting at line start and outside code fences/spans, before any other Markdown processing, and emits the captured source verbatim (apart from the `<ws:wref>` substitution of `(90)=c`) inside an inert container matching the prototype (`<script type="text/ws-view">`, `index.html` search `text/ws-view`; any `</script` sequence in the source escaped), which `ws-view.js` reads as text and parses with `DOMParser`. The same parser sets the per-panel injection flags (has `<ws:view>`, has `<v:mermaid>`) from the parsed AST, not by substring match. `<v:node>` / `<v:card>` / `<v:beat>` bodies are HTML fragments, not Markdown, following the prototype.
  - *Rejected*: Relying on goldmark's HTML block parser or `newRawTextHTMLBlockParser` (they never open on `:` tag names); emitting the `<ws:view>` subtree as live markup (the browser parses it first, so inline scripts and `onerror` fire before the `ws-view.js` allowlist sees them).
- **Panel-only compilation (87)**: The new block parser runs only for `<wb:panel>` frame bodies (confirmed `(81)=a`: `<ws:view>` is the panel content root; Panel-only scope constraint). Topic bodies, item block fields, finished lead replies (the other `rawMarkdown` callers, `markdown.go` search `rawMarkdown`), inline item fields, server-side panel previews, and panel-diff snapshots keep today's display of the source text and never receive `ws-view` assets. On a panel's diff path (`panel_diff.go`, `renderPanel`) the current body gets the capture parser while the old-body units stay source text; a change mark placed at a `<ws:view>` block lands outside the inert container, never inside it.
- **`ws-view.js` owns `<v:mermaid>` rendering (88)**: `ws-view.js` calls `mermaid.initialize` (with the prototype's config for `flowchart`/`graph` and `mermaid-init.js`'s config for other types, decision (94)) and `mermaid.render` behind its layout-readiness gate, serializes those calls with `mermaid-init.js`'s renders because `mermaid.initialize` is global. Today's `window.__wbMermaid` (`mermaid-init.js` search `__wbMermaid`) is created only inside the deferred draw body that `framedDoc` wraps in `wbDocMermaid(...)` (runs once `window.innerWidth > 0`, `doc-frame.js` search `wbDocMermaid`) and its `{running, waiting, pass}` protocol coalesces passes rather than locking, so both scripts instead share a promise-chain lock created at script evaluation time, outside the deferred body: whichever of `mermaid-init.js` / `ws-view.js` evaluates first creates `window.__wbMermaid` with the agreed shape (lock plus config function) and the other joins it; every `mermaid.initialize` + `mermaid.render` pair from either script runs inside that lock, and re-renders on `data-theme` changes itself (prototype `ws-view.js` observes `data-theme`). `mermaid-init.js` keeps rendering only `pre.mermaid` fences (it additionally exposes its theme config per (94)); no `ws:mermaid-rendered` hook is added.
  - *Rejected*: Rendering `<v:mermaid>` through `mermaid-init.js` plus a success-only `ws:mermaid-rendered` hook - `mermaid-init.js` has no layout-readiness gate (reintroducing the collapsed-iframe bug, `b7df63d59`) and applies a different theme config (losing visual parity), and the hook has no consumer once `ws-view.js` owns rendering.
- **Allowlist is renderer-level defense in depth (89)**: The isolation boundary is `frameSandbox` (opaque origin, no `allow-same-origin`); panel bodies already pass raw HTML, including inline scripts, through the raw pipeline (`markdown.go` `renderDoc`, `html.WithUnsafe`), and that guarantee stays. The `ws-view.js` allowlist keeps view rendering consistent and stops `<ws:view>` source from executing markup: dangerous elements (`<script>`, `<iframe>`, `<object>`, `<embed>`, `<style>`, `<link>`, `<form>`) are removed with their content; other non-allowlisted elements are unwrapped to their children; disallowed attributes (`on*`, `srcdoc`, `style`) and unsafe URLs (`javascript:`, `data:`, `vbscript:`) are removed. Add no frame CSP and no Go-side sanitizer for panel bodies.
  - *Rejected*: Escaping disallowed markup as visible text or showing an error placeholder over removing/unwrapping it - removal and unwrapping keep legitimate prose readable, matching common sanitizer behavior; a frame CSP or Go-side sanitizer - breaks the existing guarantee that a body's inline scripts run (`render.go` `framedDoc` comment).

## DSL & Runtime Contract (Literal Sketch)

Approved v4.1 tag surface implemented in `ai-docs/assets/mockups/261201/wb-diagram-syntax/ws-view.js`:

| Role | Tags |
|---|---|
| Root | `<ws:view>` (optional `state="k=v;..."`) |
| 2D Spatial Mermaid | `<v:mermaid>` containing any Mermaid 11.17.2 diagram source (HTML tiles for `flowchart`/`graph`, native-target adapters for `stateDiagram-v2`/`classDiagram`/`erDiagram`/`sequenceDiagram`/`gantt`, overview-only for other types; decision `(86)=a`) + `<v:node for="ID" title="..." summary="..." badge?="..." tone?="...">...</v:node>`, `<v:scene label="..." focus="ID,ID" />`, `<v:beat focus="ID[,ID]" title="..." badge?="..." tone?="...">...</v:beat>` |
| Layout | `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>` |
| Tabs | `<v:tabs>` / `<v:tab>` |
| Content | `<v:card>`, `<v:callout>`, `<v:badge>`, `<v:kv>` |
| Reactive & Overlay | `<v:trigger>`, `<v:when>`, `<v:popover>`, `<v:drawer>` |

Attribute names and semantics of the layout, tabs, content, reactive and overlay tags are those the prototype `ws-view.js` reads (authoritative per decision `(79)`); the `ws-view` convention documents them alongside the `<v:mermaid>` family.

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
- **Security hardening** (renderer-level defense in depth inside the already script-capable sandboxed frame, see decision (89)): Do NOT ship the prototype's permissive `on*`-only attribute copy (`ai-docs/assets/mockups/261201/wb-diagram-syntax/ws-view.js` generic cloning path, search `/^on/i`). Enforce an explicit allowlist of safe HTML tags, attributes, and URL schemes (blocking `<script>`, `<iframe>`, `<object>`, `<embed>`, `<style>`, `<link>`, `<form>`, `srcdoc`, `on*` handlers, `javascript:`/`data:`/`vbscript:` URLs, and arbitrary inline style injection) and keep expression evaluation free of `eval`/`new Function`.
- **Complete `--wb-*` semantic tokens inside `framedDoc`**: `wswhiteboard/assets/page.css` supplies base surface/font tokens, while `--wb-ok`, `--wb-fail`, `--wb-ph-think`, and `--wb-warn-ink` currently live only in `wsdashboard/assets/` stylesheets (`dashboard.css`, plus `--wb-ok`/`--wb-fail`/`--wb-warn-ink` in `dashboard-settings.css`, `dashboard-companion-rig-studio.css`, `login-gate.css`) and none in `wswhiteboard/assets/page.css` (search `--wb-(ok|fail|ph-think|warn-ink):` over `agents-plugin-tool/internal/**/*.css`). `ws-view.css` (or frame CSS) must declare explicit Light and Dark values for all 13 `--wb-*` tokens (`--wb-bg`, `--wb-card`, `--wb-fail`, `--wb-fg`, `--wb-mono`, `--wb-muted`, `--wb-muted-fg`, `--wb-ok`, `--wb-ph-think`, `--wb-primary`, `--wb-primary-fg`, `--wb-sans`, `--wb-warn-ink`) so sandboxed panel iframes and future standalone exports match the approved prototype with zero fallback drift. The prototype's Light/Dark values for these tokens live in the inline `<style>` of `ai-docs/assets/mockups/261201/wb-diagram-syntax/index.html` (search `--wb-ph-think:`), not in the prototype `ws-view.css`, so a verbatim `ws-view.css` port alone does not carry them.
- **Inert capture & conditional injection**: `<ws:view>...</ws:view>` blocks inside `<wb:panel>` Markdown reach `ws-view.js` byte-identical apart from `<ws:wref>` chip substitution (nested `<v:...>` tags, blank lines, Mermaid edge arrows `-->` / `---`, no hard-wrap `<br>` or entity mangling) through the inert capture of decision (91). Inject hashed local `ws-view.css` / `ws-view.js` (and `mermaid.min.js` when `<v:mermaid>` is present) ONLY when a panel contains `<ws:view>`, adding zero bytes to ordinary Markdown panels.
- **Hidden / collapsed iframe layout readiness**: Whiteboard panel iframes may initially mount inside collapsed/hidden containers (`display: none`, `0×0` box, or `visibilityState === "hidden"`), where Mermaid 11's `flowchart.htmlLabels: true` measures `0×0` placeholder rects and collapses all nodes onto `(0, 0)`. Production `ws-view.js` must gate `mermaid.render()` on a usable layout box (`viewport >= 32×32`, `window >= 32×32`, visible document), keep `.wsv-slot-layer` hidden until non-degenerate geometry lands, validate multi-node geometry (non-collapsed SVG bounds, no coincident node centers `< 14px`, no heavy tile overlap `> 35%`, bounded retry guard; tile checks for `flowchart`/`graph` only per decision (92)), and trigger deferred/pending renders via `ResizeObserver` (`0 -> >0`), `IntersectionObserver`, `visibilitychange`, and `document.fonts.ready`.
- **Mermaid ownership & viewer opt-out**: `ws-view.js` renders `<v:mermaid>` and re-binds cleanly on theme-switch redraws, serialized with `mermaid-init.js` (decision (88)). Opt interactive `<v:mermaid>` SVGs out of `doc-frame.js`'s capture-phase parent image-viewer click handler while preserving click-to-enlarge on static SVGs.
- **Panel-only scope**: Inline whiteboard item fields (`wb:title`, `wb:why`, `wb:option`) remain sanitized inline Markdown and do not execute `<ws:view>`; topic bodies, item block fields, lead replies, panel previews and panel-diff snapshots also keep showing source text (decision (87)).
- **Out of scope**: Implementing the standalone offline HTML export inlining pipeline itself (tracked in `261127-feat-ws-whiteboard-selected-topics-html-export`); this ticket only ensures `<ws:view>` remains 100% self-contained inside `framedDoc` with local assets so future export can inline it cleanly.
- **Routine `go test` runs on `w5090`** (do not run routine `go test` locally on Windows due to AhnLab V3).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/rsrc/whiteboard/whiteboard.md, agents-plugin-wsflow/rsrc/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/whiteboard/whiteboard.md, agents-plugin-wsflow/rsrc/, agents-plugin-tool/internal/wsdoc/conventions/ws-view.md)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/whiteboard/whiteboard.md, agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/whiteboard_text.go)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/261201/wb-diagram-syntax/)

## Prior Decisions

- 261113-feat-ws-tracker-wiki-html-pages (2026-11-13, b698db89): "Sandbox tokens moved to one constant read by framedDoc and SandboxedPage; SandboxedPage injects nothing into the author's document (no CSP meta, base, stylesheet, or script)." — bearing: constrains
- a068fb9f (2026-11-07, commit): "Mermaid in Now: the frame loads the shared mermaid script itself... lanGuard exempts GET/HEAD of exactly /s/<wb-mermaid-hash>.js: the vendored public library under a content-hash name and reveals nothing about any session." — bearing: constrains
- d60d331a (2026-11-08, commit): "Topic bodies live in sandboxed opaque-origin iframes, so the frame posts {wbDoc:\"view\"} and the host opens the overlay. A frame-sent diagram is never injected into the host DOM: wbFlattenSvg writes the computed presentation inline" — bearing: constrains
- 261106-feat-whiteboard-rich-items (2026-11-06, 390a5c34): "Worker landed goldmark block/inline pipelines with raw HTML off, scheme checks after entity resolution, vendored mermaid 11.17.2 themed from --wb-* with securityLevel strict" — bearing: constrains
- 38f7da2f (2026-11-30, commit): "Prompt injection is scoped strictly to whiteboard-only surfaces (standalone whiteboard playbook and embedded workflow_manual whiteboard section when enabled) using fence-aware complete-line heading matching" — bearing: constrains
- 261114-bug-ws-dashboard-panel-frames-reload-on-topic-update (2026-11-15, 353df3cab): "`frameGraftable` now accepts only an actual `topic:` body frame, leaving the first panel on the existing `frameKeep` / `frameKept` pa..." — bearing: constrains
- b7df63d5 (2026-12-01, commit): "Root cause: mermaid.render() with htmlLabels=true ran while the panel iframe was initially collapsed/0x0 (display:none or zero layout box), causing Dagre to collapse all nodes to (0,0)." — bearing: supports
- a33e0e0f (2026-12-01, commit): "Owner approved v4.1 interactive prototype (7584b37fe, item 84=ok) and 2-tier prompt placement (item 85=b) for the whiteboard <ws:view> interactive panel DSL." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard/render.go, wswhiteboard/assets/{ws-view.css,ws-view.js,doc-frame.js,mermaid-init.js}, wsdashboard/{page_routes.go,access.go}, mcp/whiteboard_text.go, wsdoc/{conventions.go,conventions/ws-view.md}, agents-plugin/rsrc/whiteboard/whiteboard.md and its wsflow mirror |
| scope.surface | cross-module | spans wswhiteboard, wsdashboard, mcp, wsdoc and shipped agents-plugin text; the public asset route in access.go serves unauthenticated assets |
| scope.new_public_symbol | unknown | ticket names no Go symbol; wsdashboard access.go reaches wswhiteboard only through exported MermaidAsset and FrameAsset (render.go#L690, markdown.go#L62), so serving ws-view assets may need a new export or a FrameAsset extension, unsettled |
| scope.new_type_contract | no | the DSL is a markup contract; no new Go type or signature is named |
| scope.test_surface | new-files | existing render_test.go, workflow_prefer_diagram_test.go, wsxmlcmd_test.go, wsrsrc/wsflow_mirror_test.go cover neighbors; Phase 1 item 4 needs new JS unit tests, injection tests and browser E2E |
| complexity.reuse_points | confirmed | framedDoc and frame asset serving (render.go#L690-L777), MermaidAsset, mermaid-init.js, injectDiagramRule (whiteboard_text.go#L204); approved mockup ws-view.js (on*-only attribute copy at `ws-view.js#L759`) and ws-view.css; prototype inert `<script type="text/ws-view">` + DOMParser source path; `window.__wbMermaid` pass queue (mermaid-init.js); the shared `<ws:wref>` resolver and `.wbref` chip path delivered by prerequisite `261201-feat-ws-unified-wref-syntax` Phases 1-2. Not reusable: goldmark's HTML block parser and `htmlblock.go` `newRawTextHTMLBlockParser` (tag names exclude `:`), so `<ws:view>` capture needs a new block parser |
| complexity.side_effect_risk | moderate | framedDoc and the public asset allowlist (access.go#L274-L292) are shared by every panel and topic frame |
| risk.correctness | high | native-target adapter selectors depend on Mermaid 11.17.2's emitted DOM per diagram type; new line-start block parser must claim `<ws:view>` spans verbatim ahead of the raw pipeline (markdown.go#L139-L141, hard wraps at #L131) and only for panels; Mermaid geometry in hidden iframes; global `mermaid.initialize` shared with mermaid-init.js |
| risk.fit | moderate | follows frame asset and hashed-name patterns but adds conditional injection and a doc-frame.js click opt-out |
| risk.test | high | browser E2E and visual parity run only on w5090 and no JS test harness for ws-view exists in the tree |
| risk.security_or_contract | high | allowlist sanitizer for author markup inside the sandboxed frame, new unauthenticated asset route entries, T1 stored-body compatibility |

## Phases

### Phase 1: Ship `<ws:view>` Panel Renderer, Hardened Runtime Assets, and 2-Tier Agent Guidance

Implement end-to-end `<ws:view>` support across the whiteboard renderer, embedded runtime assets, and agent documentation, matching the approved v4.1 prototype (`ai-docs/assets/mockups/261201/wb-diagram-syntax/`, commit `b7df63d59`):

1. **Go Whiteboard Rendering & Hashed Asset Serving (`internal/wswhiteboard/`, `internal/wsdashboard/`)**:
   - Add the panel-only `<ws:view>` block parser of decisions (91)/(87): capture the source verbatim at line start outside fences, emit it in the inert `<script type="text/ws-view">` container (escaping `</script`), and derive the injection flags from the AST.
   - Resolve `<ws:wref>` tokens in the captured source with the shared resolver from `261201-feat-ws-unified-wref-syntax` before inert emission (decision `(90)=c`, mechanism per decision (95)).
   - Embed production `ws-view.css` and `ws-view.js` under `internal/wswhiteboard/assets/` with content-hashed filenames following the existing `mermaid.min.js` / frame-asset pattern, expose them on the public asset route (`page_routes.go` / `access.go`), and conditionally inject them in `framedDoc` (`render.go`) ONLY for panels containing `<ws:view>` (also injecting `mermaid.min.js` and `mermaid-init.js` when `<v:mermaid>` is used, decision (94); `mermaid-init.js` exposes its theme config on `window.__wbMermaid` for `ws-view.js`).
   - Ensure `doc-frame.js` opts interactive `<v:mermaid>` SVGs out of its capture-phase parent image-viewer click handler while preserving click-to-enlarge on non-interactive SVGs, and keep existing `ResizeObserver` height syncing (`doc-frame.js` -> `dashboard-frames.js`) and `data-theme` propagation working cleanly.
   - Make `ws-view.js` and `mermaid-init.js` share the evaluation-time `window.__wbMermaid` promise-chain lock and palette-resolving config function (decisions (88)/(94)) so a panel holding both a ```` ```mermaid ```` fence and a `<v:mermaid>` renders each with its own config. `framedDoc` inlines the whole `mermaid-init.js` source inside the deferred `wbDocMermaid(function () { ... })` wrapper (`render.go:768`), so restructure that emission (an eager prologue or separate script that creates or joins `window.__wbMermaid`, plus the deferred draw call); splitting inside `mermaid-init.js` alone is not enough. The create-or-join logic must be idempotent across the `doc-frame.js` theme path, which re-invokes the deferred body (`doc-frame.js:70`).

2. **Production `ws-view.css` & Hardened `ws-view.js`**:
   - Port the approved v4.1 `ws-view.css` and `ws-view.js` from `ai-docs/assets/mockups/261201/wb-diagram-syntax/` verbatim in visual fidelity and interaction contract:
     - 3-plane tactile depth, calm dark Material (zero neon bloom), crisp Light hairlines, complete 13-token `--wb-*` definitions for both themes, flowing active SVG edges (`prefers-reduced-motion` aware), `opacity: 0.60–0.62` dimmed non-active tiles.
     - 100% native scale default, zero `wheel` listeners, zero inline `+/-` zoom buttons, conditional bottom-right frosted minimap on overflow, unified bottom-center `< [Fit/100%] >` control dock, focused `ArrowLeft`/`ArrowRight`/`ArrowUp`/`ArrowDown`/`Escape`/`F` keyboard navigation, dedicated `⤢ 확대` zoom modal, and `@container wsv (min-width: 860px)` narrow ↔ wide adaptation.
     - Type-aware `<v:mermaid>` preprocessing and the five native SVG target adapters (`stateDiagram-v2`, `classDiagram`, `erDiagram`, `sequenceDiagram`, `gantt`) with overview fallback for non-indexed types, per decision `(86)=a` and (92)/(93)/(96). Give `.wsv-node-active` / `.wsv-node-dim` enough specificity (or `!important`) to win over `mermaid-init.js`'s SVG-id-scoped `themeCSS`, which sets class/ER/state strokes with `!important`. The (96) declared-ID check follows flowchart token rules: IDs in edges (`A --> B`, `A & B --> C`), shaped nodes (`A[...]`, `A(...)`, `A{...}`), `A:::cls`, and subgraph IDs count; `click`, `style`, `classDef`, `class`, and `linkStyle` lines do not.
     - All supported v4.1 tags (`<v:mermaid>`, `<v:node>`, `<v:scene>`, `<v:beat>`, `<v:split>`, `<v:grid>`, `<v:stack>`, `<v:row>`, `<v:tabs>`, `<v:tab>`, `<v:card>`, `<v:callout>`, `<v:badge>`, `<v:kv>`, `<v:trigger>`, `<v:when>`, `<v:popover>`, `<v:drawer>`) and pure expression evaluator.
   - Harden `ws-view.js` DOM cloning/rendering with strict tag/attribute/URL allowlisting (blocking scripts, embeds, iframes, styles, forms, `on*` handlers, `javascript:`/`data:`/`vbscript:` URLs, and arbitrary inline style injection), with the remove/unwrap semantics of decision (89), admitting the generated `.wbref` chip shape and letting chip activation reach `doc-frame.js` (decision (95)).
   - Carry the 13 `--wb-*` Light/Dark token values from the prototype `index.html` inline `<style>` into `ws-view.css` (or frame CSS).

3. **2-Tier Agent Guidance, `workflow.prefer_diagram` Integration & Mirroring**:
   - Create `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (~250 words, approximate; prefer compact tables over prose to fit: tag catalog, minimal `<v:mermaid>` + `<v:node>`/`<v:scene>`/`<v:beat>` example, which diagram types get tiles, native-target highlighting, or overview only, that `<ws:wref>` works in node/card/beat bodies, expression syntax, and narrow/wide authoring tips) and register `"ws-view"` in `internal/wsdoc/conventions.go`.
   - Add a ~30-word pointer in `agents-plugin/rsrc/whiteboard/whiteboard.md` directing agents to `ws/convention.read(name: "ws-view")` when authoring interactive diagrams or structured panels.
   - Update `internal/mcp/whiteboard_text.go` so `workflow.prefer_diagram=on` also recommends `<ws:view>` + `<v:mermaid>` (`ws/convention.read(name: "ws-view")`) for complex architecture/flow explanations.
   - Regenerate the canonical manifest and byte-identical `agents-plugin-wsflow/rsrc/` mirror per `ai-docs/manuals/wsflow-mirroring.md`. If `261130-refactor-drop-ws-plugin-unify-wsflow` has retired the dual tree by implementation time, edit the canonical `whiteboard.md` under whichever mirroring manual is then current, and the mirror-regeneration and `TestWsflowRsrcMirrorUpToDate` steps follow that manual.

4. **Verification**:
   - **Go unit & integration tests (on `w5090`)**:
     - `wsxmlcmd` + `wswhiteboard` round-trip tests proving `<ws:view>` panels survive XML command parsing and SQLite `panels.body` persistence/import, plus T1 compatibility check that raw `panels.body` is preserved untouched (render-side preservation is the capture test below).
     - Capture tests: a `<ws:view>` panel body reaches the frame byte-identical inside the inert container (blank lines, `-->`, nested `<v:...>`, an embedded `</script` sequence escaped), and a `<ws:view>` inside a code fence stays code. A panel-diff render of a changed `<ws:view>` panel (`panel_diff.go`, `renderPanel`) places any change mark outside the inert container, never inside it (decision (87)).
     - Conditional asset injection tests: ordinary Markdown panels omit `ws-view.css`/`ws-view.js`; `<ws:view>` panels inject hashed `ws-view.css`/`ws-view.js`; `<v:mermaid>` panels additionally inject `mermaid.min.js` and `mermaid-init.js` (decision (94)); topic bodies, item block fields and lead replies holding `<ws:view>` inject nothing and keep showing source text.
     - `wsdoc` test verifying `ReadConvention("ws-view")` returns the bundled convention, `mcp` test verifying `workflow.prefer_diagram=on` mentions `<ws:view>`/`ws-view`, and `TestWsflowRsrcMirrorUpToDate` passing.
   - **Security & JS unit tests** (follow the existing harness convention: Node `*.test.cjs` and real-browser `*.browser.cjs` files under `agents-plugin-tool/internal/wswhiteboard/testdata/`, e.g. `mermaid-init.test.cjs`):
     - Verify `ws-view.js` strips/neutralizes `<script>`, `<img onerror=...>`, `<a href="javascript:...">`, `data:` URLs, `<iframe>`, `<style>`, and unsafe attributes (dangerous elements removed with content, other non-allowlisted elements unwrapped) while preserving legitimate `<ws:view>` markup and allowlisted HTML formatting inside node/card/beat bodies.
     - Frame-level test: an `<img src=x onerror=...>` inside `<ws:view>` in a real panel frame never fires (proves the source reaches `ws-view.js` inert).
     - `<ws:wref>` inside `<ws:view>`: Go tests show q/p/topic/e references in `<v:node>`/`<v:card>`/`<v:beat>` bodies become the shared resolver's chips (paired custom label, self-closing canonical label, unknown target muted without navigation), while tokens inside `<code>`/`<pre>` and in raw `<v:mermaid>` diagram text stay literal; JS tests show the allowlist keeps the generated chip shape and strips `data-wb-nav` from an authored element whose value breaks the anchor grammar or that lacks the chip shape.
     - (96) declared-ID unit cases: each counting token form above is detected, an ID that appears only on `click`/`style`/`classDef`/`class`/`linkStyle` lines is undeclared, and a flowchart `<v:node for>` typo yields no stray tile, keeps its step order, opens on the overview with no highlight, and logs one console warning. The same (93) outcome holds for an ID that matches nothing on an indexed native type (e.g. a `classDiagram` `<v:node for>`), without failing the render.
     - Lock idempotency: re-invoking the deferred `mermaid-init.js` body (as the `doc-frame.js` theme path does) in either evaluation order of `mermaid-init.js` / `ws-view.js` keeps a single `window.__wbMermaid` lock and config function and never replaces a pending chain.
     - Verify expression evaluator edge cases (`empty`, `not-empty`, `in`, `==`, `!=`, `!`, `&&`, `||`) and zero `wheel` listeners / zero neon glow rules.
   - **Real browser E2E & visual parity check (Headless Chrome / Playwright on `w5090`)**:
     - Render real `<wb:panel>` `<ws:view>` payloads inside the live whiteboard `framedDoc` iframe at both narrow (`640px`) and wide (`1280px`) viewports in Dark and Light themes.
     - Compare rendered captures side-by-side against `ai-docs/assets/mockups/261201/wb-diagram-syntax/index.html` (commit `b7df63d59`; it loads `./mermaid.min.js`, which is not tracked, so serve the tracked mockup files from a temporary directory with the embedded `agents-plugin-tool/internal/wswhiteboard/assets/mermaid/mermaid.min.js` copied beside them, never adding a Mermaid build to the mockup folder) to confirm visual parity (3-plane depth, dark/light tokens including `--wb-ok`/`--wb-fail`/`--wb-ph-think`/`--wb-warn-ink`, flowing active edges, 0.60–0.62 dimming, zero neon bloom).
     - Multi-diagram fixtures: `classDiagram`, `sequenceDiagram`, `stateDiagram-v2`, `erDiagram`, and `gantt` sources parse cleanly with no flowchart placeholder corruption, match their declared `<v:node>`/`<v:beat>` targets, and highlight/dim/pan/open detail on click and `←`/`→`; a `timeline`, `gitGraph`, `pie`, and `mindmap` source each render in the stage with beat stepping on the full-diagram overview; none of them trips a false-positive degenerate-layout failure.
     - Verify collapsed/hidden initial iframe reveal (`display: none -> 620px` and `0×0 -> 620px`): Mermaid render defers while hidden and recovers on reveal with distinct non-overlapping node tiles (`stackedCenters = 0`), flowing edges, and visible conditional minimap; repeat once with a non-flowchart `<v:mermaid>` (e.g. `classDiagram`) beside a ```` ```mermaid ```` fence, which must render with the `mermaid-init.js` config and serialize through the shared lock.
     - Verify interactive E2E: node click opens on-demand detail without triggering parent static image viewer, `ArrowLeft`/`ArrowRight`/`Escape`/`F` keyboard stepping, bottom-center `< [Fit/100%] >` toggle (minimap auto-hides in `Fit` and restores in `100%`), theme-switch redraw rebinds interactive nodes/edges cleanly, a panel holding both a ```` ```mermaid ```` fence and a `<v:mermaid>` renders each with its own config, clicking and keyboard-activating a resolved `<ws:wref>` chip inside a node popover/side sheet, a card and a beat narrative jumps to its q/p/topic/e target in the host board (no image viewer, no node step) while an unresolved one does nothing, and zero bounding-box overlap between dock, minimap, and narrow popover.

Phase 1 is complete when every item 4 check passes. Suggested commit order: Go capture and injection, then `ws-view.css`/`ws-view.js` (flowchart first, then the native-target adapters), then agent guidance and mirroring, then the browser E2E and parity evidence.

### Result (9c87fd75f) - 2026-12-01

Implemented the panel-only capture, hardened runtime, guidance, and tests in
a56a0f50f, 7bdd3bf3e, 8803a0613, 101f980527, and 9c87fd75f.

- Panel Markdown captures original lines into an inert payload, resolves
  visible references, and derives conditional local assets from its AST.
  Ordinary panels receive no view assets; other Markdown surfaces and old diff
  snapshots keep source. Script-close escaping preserves authored bytes.
  FrameAsset already reaches both dashboard route guards, so page_routes.go
  and access.go need no new public interface.
- The runtime implements eighteen tags, pure expressions, validated chips,
  and safe HTML while retaining the approved three-plane surfaces. Static
  and interactive Mermaid share an evaluation-time queue/configuration.
  Actual emitted SVG IDs drive five native adapters; other types retain
  overview beats. Only declared flow endpoints receive tiles, including
  numeric/Unicode IDs; edge-label words never fabricate disconnected tiles.
- Hidden frames defer rendering and recover on reveal. Detail DOM is cached
  per node; hidden motion pauses. Authored beat height avoids vh feedback in
  content-sized frames. Narrow popovers shift sideways where possible to
  clear the minimap while preserving the active tile. Wheel propagation and
  static SVG viewing remain intact.
- Convention, prefer_diagram guidance, manifests and wsflow mirror are
  updated. No persisted shape/migration was added. Raw panel bodies retain
  storage type 4; embedded assets use type 5. Additional file operations per
  panel render: zero.

Verification (all Go, Node and Chromium on w5090; full output read):

- Job 318acedbcb7b488ba90d92ee7b40c26b:
  `go test ./internal/wswhiteboard -run "TestWSViewRuntime|TestMermaidInitNode|TestMarkdownMermaidBlock|TestWSViewBrowser" -count=1 -v`
  passed (68.120s), including sixteen Node cases and real iframe Chromium.
  It covers native five/overview four diagrams, numeric endpoints/unresolved
  edge labels, missing targets, q/p/topic/e chips via click/Enter/Space in
  cards/popovers/side sheets/beats, keyboard/camera/minimap/viewer, security,
  theme redraw, stable detail DOM, and hidden display/zero-size reveal beside
  a static Mermaid fence.
- Exact-name public asset GET/HEAD test passed (0.207s), including LAN access
  and refusal of altered names/methods/nested paths.
- Historical job 299c12cc49944a4e88c4535ee83108f3 passed (4.594s, no skips):
  XML CDATA/unwrapped source, SQLite fresh/legacy import/update/reopen/raw
  column equality, and actual aabd332e8 old/new-origin round trips. The old
  binary edited/restored the panel and made an unrelated write; the new
  binary recovered raw source, inert capture and chips. This supports T1.
- Focused short race checks passed for wswhiteboard, wsdashboard, mcp, wsdoc
  and wsrsrc (job 84f8abeea2c74ad0a7269ae2064aac2a).
- Final job 5e127d3dcc3943ef8d397110092b63b2 passed:
  `go test -race -short ./internal/wswhiteboard -skip "^TestCodeBlocksScriptReachesEveryPageAndFrame$" -count=1` (158.435s);
  `go test -short ./internal/wsdashboard -skip "^Test(PersonaPresetsHaveReplyBubbleTraits|CompanionStageWindowBrowser|CSSClassesDoNotCollideAcrossModules)$" -count=1` (54.141s);
  focused mcp TestPreferDiagram and complete short wsdoc/wsrsrc passed.
- Guidance regeneration/convention/mirror checks passed; wsflow Python suite
  passed 22 tests with two existing skips. `git diff --check` passed.

Visual comparison: captures against tracked
`ai-docs/assets/mockups/261201/wb-diagram-syntax/index.html` at b7df63d59,
served with embedded Mermaid bytes. Reference frame decoration was excluded
from width matching. These temporary paths identify captures inspected side
by side; artifacts were cleaned after inspection.

- compared D:/Temp/wsview-shots/production-s1-dark-640.png vs D:/Temp/wsview-shots/reference-s1-dark-640.png: match.
- compared D:/Temp/wsview-shots/production-s1-light-640.png vs D:/Temp/wsview-shots/reference-s1-light-640.png: match.
- compared D:/Temp/wsview-shots/production-s1-dark-1280.png vs D:/Temp/wsview-shots/reference-s1-dark-1280.png: match.
- compared D:/Temp/wsview-shots/production-s1-light-1280.png vs D:/Temp/wsview-shots/reference-s1-light-1280.png: match.
- compared D:/Temp/wsview-shots/production-s2-dark-640.png vs D:/Temp/wsview-shots/reference-s2-dark-640.png: match.
- compared D:/Temp/wsview-shots/production-s2-light-640.png vs D:/Temp/wsview-shots/reference-s2-light-640.png: match.
- compared D:/Temp/wsview-shots/production-s2-dark-1280.png vs D:/Temp/wsview-shots/reference-s2-dark-1280.png: match.
- compared D:/Temp/wsview-shots/production-s2-light-1280.png vs D:/Temp/wsview-shots/reference-s2-light-1280.png: match.
- compared D:/Temp/wsview-shots/production-s3-dark-640.png vs D:/Temp/wsview-shots/reference-s3-dark-640.png: mismatch.
- compared D:/Temp/wsview-shots/production-s3-light-640.png vs D:/Temp/wsview-shots/reference-s3-light-640.png: mismatch.
- compared D:/Temp/wsview-shots/production-s3-dark-1280.png vs D:/Temp/wsview-shots/reference-s3-dark-1280.png: mismatch.
- compared D:/Temp/wsview-shots/production-s3-light-1280.png vs D:/Temp/wsview-shots/reference-s3-light-1280.png: mismatch.

The s1/s2 comparisons match the three-plane styling, palettes, depth, dimming
and layout, with intentional minimap-clearance placement. The s3 demonstration
headings differ cosmetically because the required sanitizer strips arbitrary
authored inline styles; its seven tile surfaces retain semantic colors and
depth. This expected cosmetic mismatch is retained.

Fresh Lite review 35e2c4c4 (61c4ae6c2..101f980527) found no Critical and two
Important findings. Both were fixed in 9c87fd75f: endpoint/edge-label
recognition, and a stale source-string assertion replaced by queue/config
checks plus executable absent-library behavior. No second review was run,
per Lite policy.

Limitations and operational observations:

- `bash scripts/ci-test-shard.sh lite all` failed; no full-suite pass is
  claimed. Beyond the now-fixed Mermaid assertion it reported failures in
  untouched Explore/SpawnIdiom goldens, agent prompt/stall/compaction/harness
  checks, dashboard persona budgets, a missing generated TypeScript browser
  asset, CSS collisions, and the whiteboard form/code adjacency sentinel.
  Relevant tests/underlying files were compared to the base. These unrelated
  failures remain for the lead; final scoped runs exclude the named sentinel
  and three dashboard failures, not feature tests.
- Ticket ownership acquisition's remote index push was rejected (informational).
- Dogfood surprises outside this ticket: exec.shell heredocs collapsed
  backslashes during authoring (safe exec.run Python stdin used afterward);
  sys_lock's delta manifest assumed a moved/deleted remote fixture survived
  (fresh transport key recovered it). One concurrent-authoring sync SHA
  mismatch recovered after freezing writes during synchronization. The parent
  explicitly classified the authoring-tool issue as proceed.
- Standalone offline export remains outside this ticket.

