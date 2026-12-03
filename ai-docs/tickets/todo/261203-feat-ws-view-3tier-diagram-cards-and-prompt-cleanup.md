---
title: "ws:view 3단 위계 다이어그램 카드 임베딩·depth-lock 제거 및 화이트보드 전용 프롬프트 주입"
related:
  261203-refactor-ws-view-js-modular-ts-bundle: coordinate on ws-view.js structure
---

# ws:view 3-Tier Embedded Flowchart Cards, `depth-lock` Removal, and WhiteboardOnly Prompt Injection

## Background

Three related `ws:view` usability and authoring gaps were identified during whiteboard dogfooding:

1. **Clipped, click-gated flowchart cards (`<v:mermaid>`):** Flowchart tiles currently bypass Mermaid SVG text and overlay real HTML DOM slots (`.wsv-slot-item`) onto empty Dagre placeholders (`prepareMermaidSource` at `ws-view.js:576-596`, `mountSvgGeometry` at `ws-view.js:2909-3004`). However, tile dimensions are capped at `min(238, max(174, estW))` width and fixed `64px`/`46px` height (`ws-view.js:413-418`), `.wsv-tile-title`/`.wsv-tile-summary` enforce single-line ellipsis (`ws-view.css:819-871`), and `<v:node>` body HTML (`detailHtml`) is hidden behind click-only popovers/side-sheets (`.wsv-glass-popover`/`.wsv-side-sheet`). As a result, reading a diagram in fullscreen still requires clicking every node and truncates titles/summaries.
2. **Unnecessary `<v:article>` sticky `depth-lock` bar:** Whenever an article includes at least one `<v:deep>`, `ws-view.js:1237-1437` injects a sticky depth-lock header bar (`선택 펼치기 / 핵심만 / 설명 펼치기 / 상세`), solely supported by scroll viewport relays (`setViewportTop`) across host frames (`dashboard-frames.js`, `cards-sheet.js`, `dashboard-companion-messenger.js`, `doc-frame.js`, plus check `stream-view.js`) and 8 i18n keys (`js.wb.view.depth.*`) across all 11 locale tables. Individual `<v:deep>` disclosure toggles already work independently without the bar.
3. **Passive `<ws:view>` prompt guidance & extra tool round-trips:** `whiteboard.md:20-26` only mentions `<ws:view>` passively, `workflow.prefer_diagram` defaults to `off` (`server_config.go:23`), and WhiteboardOnly sessions do not receive `ws-view.md` (~60 lines / ~2k tokens) in their cached system prompt prefix (`runner_instructions.go`), causing leads to under-use `<ws:view>` or pay an extra `convention.read` round-trip. Additionally, `agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/whiteboard/whiteboard.md` has drifted behind `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`.

## Decisions

- **(06)=a (Owner 2026-12-03):** Embed the full `<v:node>` 3-tier body directly inside flowchart cards using offscreen real-DOM sizing passed into Dagre, and retire click-only flowchart popovers/side-sheets (keeping popovers/side-sheets only for non-flowchart native SVG diagrams: `stateDiagram-v2`, `classDiagram`, `erDiagram`, `sequenceDiagram`, `gantt`).
- **(07)=a (Owner 2026-12-03):** Use a fixed 3-tier visual hierarchy inside every flowchart card without collapsible `<v:deep>` drawers inside cards (Tier 1: tone dot + wrappable bold title + right status badge; Tier 2: wrappable core summary; Tier 3: subdued tonal inset body for `<v:node>` details).
- **(08)=a (Owner 2026-12-03):** Fully remove the `<v:article>` sticky `depth-lock` header bar, host `setViewportTop` scroll viewport relay wiring, and all 8 `js.wb.view.depth.*` i18n keys across 11 locale tables. Keep standalone `<v:deep>` click toggling intact and ignore any authored `depth-lock="..."` attribute as a harmless no-op.
- **(09)=a (Owner 2026-12-03):** Automatically append `ws-view.md` once into the cached system prompt prefix (`runner_instructions.go`) when a session runs in WhiteboardOnly mode (not per-turn `<ws-ambient>`), tighten `whiteboard.md` (lines 20–26) wording to encourage proactive `<ws:view>` authoring, and sync the drifted `wspackage/generated/wsflow/rsrc/whiteboard/whiteboard.md` mirror.
- **(11)=a (Owner 2026-12-03):** Adopt visual style **Option A — Tonal Inset (`340px` card width)** from the approved mockup `ai-docs/assets/mockups/261203/ws-view-diagram-cards/index.html` (commit `c165262cdb85`).
- **Compatibility tier: T0 transparent.** All existing `<ws:view>` / `<v:mermaid>` / `<v:node>` / `<v:article depth-lock="...">` documents remain valid with zero store or MCP protocol changes; `depth-lock` removal is strictly client-side UI/i18n cleanup, and WhiteboardOnly prompt injection only enriches system instructions.

## Constraints

- **Implementation conventions:** Changes touch `agents-plugin-wsflow/rsrc/`, `agents-plugin-tool/internal/wspackage/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsi18n/`, and `agents-plugin-tool/internal/wsagent/` (or prompt builder). Follow:
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first wording in `whiteboard.md` and system prompt additions)
  - `ai-docs/manuals/skill-authoring.md` (tight, crisp prompt wording in `whiteboard.md`)
  - `ai-docs/manuals/wsflow-mirroring.md` (keep `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` and `agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/whiteboard/whiteboard.md` synchronized)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, dark tokens, Option A Tonal Inset styling)
  - `ai-docs/manuals/performance.md` (prompt append once at startup/restore in cached prefix, zero per-turn injection or disk I/O)
  - `ai-docs/manuals/testing.md` (deterministic Go/JS/Playwright tests)
- **Zero-overlap offscreen measurement guard:** Offscreen DOM measurement for Dagre slot sizing must run after `doc.fonts.ready` inside a laid-out measurement host with non-zero width/height floors (and re-layout via `ResizeObserver` if initially mounted in a hidden/zero-size container), preventing cards from collapsing to `(0, 0)` and stacking on top of each other (lesson verified in mockup v2 `c165262c`).
- **Coordination with concurrent `ws-view` work:** Coordinate cleanly with `todo/261203-refactor-ws-view-js-modular-ts-bundle` and any recent fullscreen UX changes on `develop` (`ws-view-diagram-fullscreen-ux`). Keep file-size constraints in mind when editing `ws-view.js` / `ws-view.css`.

## Prior Art

- Approved visual mockup: `ai-docs/assets/mockups/261203/ws-view-diagram-cards/index.html` (Option A — Tonal Inset 340px, commit `c165262cdb85`).

## Phases

### Phase 1: Implement Option A 3-tier flowchart cards, remove depth-lock bar, and wire WhiteboardOnly ws-view prompt injection

1. **Flowchart 3-tier Tonal Inset cards (`340px`) + offscreen Dagre sizing (`ws-view.js`, `ws-view.css`):**
   - Implement Option A (Tonal Inset, `340px` target card width) for `<v:mermaid>` flowchart/graph nodes:
     - **Tier 1 (Identity / status):** tone dot + wrappable bold title (no ellipsis truncation) + right-aligned status badge.
     - **Tier 2 (Summary):** wrappable clear lead sentence from `summary` (no `nowrap`/`ellipsis`).
     - **Tier 3 (Embedded detail inset):** subdued tonal inset container inside the card rendering `<v:node>` body HTML (`detailHtml` — bullet lists, `<v:kv>`, `<ws:wref>`, inline code chips) at smaller, lower-contrast typography so scanning stays fast while fullscreen reading needs zero clicks.
   - Replace fixed `min(238, ...)` / `64px`/`46px` placeholder sizing with offscreen real-DOM measurement after `doc.fonts.ready` (mounted in a hidden measurable container with `340px` card width and non-zero fallback dimensions), feeding exact measured `(W, H)` into Dagre placeholder spans so edges route cleanly with zero node overlap and zero text clipping. Add `ResizeObserver` / visibility re-measure guard when a frame starts hidden.
   - Retire click-only flowchart popovers and side-sheets for embedded flowchart cards while preserving interactive selection/highlight (for `<v:scene>`/`<v:beat>` focus and pan/zoom) and keeping popovers/side-sheets intact for non-flowchart native SVG diagrams (`stateDiagram-v2`, `classDiagram`, `erDiagram`, `sequenceDiagram`, `gantt`).
   - Ensure cards remain readable in both `100%` reading view and `Fit` overview, and verify non-overlap and readability in automated JS/Playwright tests.

2. **Full removal of `<v:article>` sticky `depth-lock` bar, viewport relay, and 8 i18n keys:**
   - Remove the sticky `.wsv-depth-sticky` header bar rendering and depth-lock state handling from `ws-view.js` and `ws-view.css`, while leaving standalone `<v:deep>` click-to-toggle behavior intact and silently ignoring any authored `depth-lock="..."` attribute on `<v:article>`.
   - Remove the `setViewportTop` / viewport-top scroll relay wiring and listeners solely serving `depth-lock` across `dashboard-frames.js`, `cards-sheet.js`, `dashboard-companion-messenger.js`, `doc-frame.js`, and check/clean any remaining references in `stream-view.js` (confirming nothing else depends on `setViewportTop`).
   - Remove the 8 `js.wb.view.depth.*` keys from all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` and update `ws-view.md` (drop `depth-lock` attribute documentation) and any affected tests.

3. **WhiteboardOnly `ws-view.md` system prompt 1-time append + `whiteboard.md` nudge + mirror sync:**
   - In the hosted lead system prompt builder (`runner_instructions.go` or verified startup/restore path), when the session runs in WhiteboardOnly mode, append the bundled `ws-view.md` convention content once into the cached system prompt prefix (NOT into per-turn `<ws-ambient>`), avoiding redundant `convention.read(name: "ws-view")` round-trips.
   - Tighten `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (around lines 20–26) so `<ws:view>` is presented as the proactive default for structured explanations, comparisons, and diagrams (keeping prose concise per `skill-authoring.md` and project-neutral per `shipped-surface-boundary.md`).
   - Synchronize `agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/whiteboard/whiteboard.md` with `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` per `wsflow-mirroring.md`.
   - Add unit tests verifying WhiteboardOnly sessions receive `ws-view.md` once in system instructions (and non-WhiteboardOnly sessions do not bloat their prompt), plus mirror parity checks.

4. **Verification:**
   - Run targeted Go tests (`wswhiteboard`, `wsdashboard`, `wsagent`, `wsi18n`, `wspackage`, `wsdoc`) and JS/Playwright tests on `w5090`, plus `GOOS=windows go vet ./...`.
