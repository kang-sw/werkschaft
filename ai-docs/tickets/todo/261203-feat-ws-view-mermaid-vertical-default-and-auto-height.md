---
title: "ws:view v:mermaid 수직(TD) 기본화 및 그래프 자연 높이 클램프 자동 배정"
related:
  261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup: sibling ws-view.js / ws-view.md work on track/v0.55.1
  261203-feat-ws-view-panel-diff-gutter: sibling ws-view work on track/v0.55.1
---

# Default `<v:mermaid>` to Vertical (`TD`) Flow and Clamped Natural Height

## Background

In `<ws:view>` panels and chat replies, `<v:mermaid>` diagrams currently render horizontally (`flowchart LR`) inside a fixed `430px` box (`540px` with `<v:beat>`). Inspection of the renderer (`ws-view.js`, `ws-view.css`) and shipped conventions (`ws-view.md`) confirmed that neither the renderer nor the iframe host requires horizontal layout: `flowchart LR` and `height="430"` appear only because the single `<v:mermaid>` example in `ws-view.md` uses them.

Because `<v:node>` tiles are wide and short (`174–238px` wide × `46–64px` tall, `rankSpacing: 64px`), `flowchart LR` consumes `~240–300px` horizontally per rank. At the default `100%` readable zoom inside narrow/medium chat bubbles, whiteboard columns, Messenger panes, or `>= 860px` panes with the `336px` side sheet open, a 3+ step `LR` diagram immediately overflows horizontally while leaving ~70% of the vertical canvas above and below empty.

Switching the default convention to vertical `flowchart TD` and sizing diagrams with omitted/`auto` height to the laid-out graph's natural pixel height clamped to `[360px, 720px]` keeps typical 4–6 step vertical diagrams completely visible at `100%` zoom without horizontal clipping, awkward vertical void, or iframe resize loops.

## Decisions

- **Default authoring direction = `flowchart TD` (vertical)** (Owner `(1942)=a`): Update `ws-view.md` and any mirrored prompt/convention surfaces so `<v:mermaid>` examples and guidance default to `flowchart TD`, reserving `flowchart LR` for compact 2–3 node horizontal pipelines.
  - *Rejected:* Silently rewriting authored `flowchart LR` into `TD` in the renderer (could break explicitly intended horizontal pipelines or timelines).
- **Omitted or `height="auto"` = clamped natural pixel height `[360px, 720px]`** (Owner `(1942)=a`): When `<v:mermaid>` omits `height` or sets `height="auto"`, compute the rendered diagram's natural pixel height (`graphBBoxHeight + computePadding().topPad + computePadding().botPad` plus breathing margin) and set `--wsv-canvas-h` to `clamp(360, Math.ceil(naturalH), 720)` (`min 440` when `<v:beat>` is present so the beat split stays usable). Explicit positive numeric `height="<px>"` continues to be honored verbatim.
  - *Rejected:* Raising the static fallback height only (`430px -> 580px`) — wastes vertical space on small 2-node graphs while still clipping 5–6 rank vertical flows; auto-starting in `Fit` zoom — owner prefers `100%` crisp readable start with vertical space sized to fit.
- **Compatibility tier: T0 transparent**: Pure client-side `<v:mermaid>` canvas height calculation and shipped `ws-view.md` prompt/example guidance. No MCP tool argument, wire format, or stored board schema changes; existing `<v:mermaid height="...">` and `flowchart LR` content continues to render normally.

## Constraints

- Read and satisfy all matching `AGENTS.md` Implementation Conventions manuals before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/skill-authoring.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **No `vh` resize feedback loop**: Content-sized iframes (`doc-frame.js`, `dashboard-frames.js`) auto-resize to `body.getBoundingClientRect().height`. Auto-height MUST compute a finite pixel height from the rendered Mermaid/Dagre graph bounding box and dock/scene padding — never viewport-relative `vh` units (preserving commit `101f9805` invariant).
- **Single settled resize**: Applying the clamped natural height must recompute initial `100%` camera centering once without triggering repeated ResizeObserver/postMessage oscillation.
- **Preserve all existing `<v:mermaid>` interactions**: Drag-pan, minimap, `100%`/`Fit` toggle, fullscreen expand modal, `>= 860px` right side-sheet (`max-height` tracks `--wsv-canvas-h`), `< 860px` glass popover, and `<v:beat>` scrollytelling split must keep working without regression.
- **Package/convention sync**: Keep embedded/mirrored copies of `ws-view.md` synchronized across `agents-plugin-tool/` and `agents-plugin-wsflow/` (verify with existing package/mirror checks).
- **Track coordination**: Touches `ws-view.js` / `ws-view.css` / `ws-view.md`, overlapping `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` and `261203-feat-ws-view-panel-diff-gutter` on `track/v0.55.1`; schedule sequentially after those siblings when integrating.

## Phases

### Phase 1: Vertical `flowchart TD` convention default and clamped natural pixel height in `<v:mermaid>`

**Goals**
1. **Clamped natural pixel height in `<v:mermaid>` renderer (`ws-view.js` / `ws-view.css`)**:
   - Treat omitted `height` attribute and `height="auto"` as auto-height mode. Honor explicit positive numeric `height` attributes verbatim.
   - After Mermaid/Dagre layout and `<v:node>` tile sizing resolve, measure the laid-out graph's natural pixel height and add the active top/bottom chrome padding (`computePadding()` — scene bar/header + bottom navigation dock + balanced vertical breathing margin).
   - Clamp the resolved pixel height to `[360px, 720px]` for standard diagrams (and `[440px, 720px]` when `<v:beat>` scrollytelling beats are present), apply it to `--wsv-canvas-h`, and run initial `100%` camera centering against the resolved height so the diagram is centered and legible immediately.
   - Ensure CSS fallbacks (`.wsv-canvas-main`, `.wsv-side-sheet`, `.wsv-has-beats`, `.wsv-art-root`) respect `--wsv-canvas-h` consistently without re-introducing `vh` feedback loops.
2. **Vertical `TD` default in `ws-view.md` convention and mirrored prompts**:
   - Update the `<v:mermaid>` example in `ws-view.md` (and any mirrored prompt/rsrc copies) from `flowchart LR` + `height="430"` to `flowchart TD` with `height` omitted (so auto-height applies by default).
   - Add concise authoring guidance: prefer vertical `flowchart TD` by default so diagrams stay readable at `100%` zoom in narrow/medium panes and alongside side sheets (reserving `LR` for compact 2–3 node horizontal flows), and omit `height` to use automatic clamped vertical sizing (`360–720px`) unless overriding explicitly.

**Deferred / Out of Scope**
- Rewriting authored `LR` Mermaid source into `TD` at runtime.
- Changing initial camera mode from `100%` to `Fit`.

**Verification**
- Browser / DOM tests covering `<v:mermaid>`:
  1. Small 2-node `flowchart TD` with omitted `height` resolves `--wsv-canvas-h` to the `360px` floor (compact, no excessive blank space).
  2. Medium 5-rank `flowchart TD` with omitted `height` expands automatically within `(360px, 720px]` so all ranks render at `100%` zoom without clipping or horizontal overflow.
  3. Oversized 15-rank `flowchart TD` clamps at the `720px` ceiling while preserving drag-pan, `Fit` overview, and fullscreen expand.
  4. Explicit `height="480"` (and legacy `flowchart LR`) is preserved verbatim.
  5. `<v:beat>` diagram with omitted `height` clamps within `[440px, 720px]` with no `vh` feedback oscillation.
- Go tests & mirror/asset checks: `internal/wswhiteboard/...`, `internal/wsdoc/...`, `internal/wspackage/...`, and `generate-package-assets` / mirror checks pass cleanly.
