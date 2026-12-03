---
title: "ws:view 스키마 비차단 경고 및 v:kv 장문 레이아웃 보강"
---

# ws:view Non-Blocking Schema Warnings and Multi-Line `v:kv` Block Layout

## Background

During live whiteboard dogfooding, a panel authored with `<ws:view>` rendered with two unexpected visual defects:

1. **Silent content loss leaving a large blank gap:** Authoring `<v:compare left-title="..." right-title="..."><v:row label="..." left="..." right="..."/></v:compare>` silently dropped all text and rendered an empty vertical gap. In the current renderer, `<v:compare>` (`agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js:1656-1665`) builds `.wsv-compare-grid` (`ws-view.css:1966-1971`) expecting block children such as `<v:card>`, ignoring `left-title`/`right-title`. `<v:row>` (`ws-view.js:1746-1754`) is a flex layout container reading only `align`, ignoring `label`/`left`/`right`. Because five self-closing `<v:row/>` elements had no body children, they became zero-height grid cells leaving only CSS grid/stack gaps, and neither `preprocessView` (`ws_view.go:216-`) nor `wswhiteboard.Apply` (`internal/mcp/whiteboard_tools.go:168-`) emitted any warning.
2. **Right-aligned multi-line `<v:kv>` wrapping:** `.wsv-kv` (`ws-view.css:414-419`) uses `display: flex; justify-content: space-between; align-items: baseline` with `.wsv-kv-v { text-align: right; min-width: 0; overflow-wrap: anywhere }`, designed for short 1-line scalar values (`LEO | 7.8 km/s`). However, `ws-view.js:1824,1828-1829` silently accepts an undocumented `label` attribute and inner body children (`<v:kv label="...">long paragraph</v:kv>`), causing multi-line body content to wrap with awkward right alignment across every line.

Per `AGENTS.md` dogfood policy, both the silent authoring hazard and the missing block-form `v:kv` layout should be fixed structurally rather than worked around manually.

## Decisions

- **(23)=a (Owner 2026-12-03):** Deliver all three pieces together in one `ready/` ticket:
  1. Non-blocking `<ws:view>` schema/attribute lint warnings emitted on `wswhiteboard.Apply` (writes always succeed; warnings surface unknown `v:*` attributes and empty/mismatched `v:compare` or `v:row` usage).
  2. Stacked/left-aligned layout mode (`.wsv-kv-block` or equivalent) for body-form / multi-line `<v:kv>` in `ws-view.js` + `ws-view.css`, while keeping 1-line scalar attribute-form `v="..."` right-aligned.
  3. Convention documentation updates in `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` clarifying `v:compare` valid children (`v:card`/`v:callout`/`v:figure`), `v:row` attribute set (`align`), and `v:kv` scalar vs body-form usage.
- **Compatibility tier: T0 transparent.**
  - `wswhiteboard.Apply` appends optional non-blocking warning text to tool responses without altering persisted whiteboard formats or rejecting writes; older clients ignore or display plain warning text without data loss.
  - `ws-view.js` / `ws-view.css` add an additive CSS class on body-form `<v:kv>` elements; existing `k`/`v` attribute rows retain identical markup and styling.
  - `ws-view.md` is embedded guidance documentation only.

## Constraints

- **Implementation conventions:** Changes touch `agents-plugin-tool/internal/wsdoc/conventions/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/`, and `agents-plugin-tool/internal/mcp/`. Follow:
  - `ai-docs/manuals/shipped-surface-boundary.md` (all warning strings and `ws-view.md` prose must stay downstream-first and project-neutral)
  - `ai-docs/manuals/skill-authoring.md` (concise, high-signal convention prose in `ws-view.md`)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/dashboard-style.md` (dark tonal surface tokens, borderless Material hierarchy)
  - `ai-docs/manuals/performance.md` (in-memory lint pass during `Apply`, zero extra disk I/O)
  - `ai-docs/manuals/testing.md` (deterministic unit/JS tests, no sleeps)
- **Non-blocking lint invariant:** `<ws:view>` lint diagnostics MUST be non-blocking warnings (`warning:`), never hard refusals, so existing or experimental panels never fail to write.
- **No false positives on literal regions:** The `<ws:view>` linter must ignore literal regions (`<v:mermaid>` diagram body, fenced code blocks, inline code spans, `<code>`, `<pre>`, `<script>`, `<style>`, `<textarea>`) and tolerate all supported aliases already accepted by `ws-view.js` (e.g., `k`/`label`, `v`/`value` where intentionally supported, or clearly warn only on genuinely ignored/dropped attributes).
- **Preserve scalar `<v:kv>`:** Single-line attribute-form `<v:kv k="..." v="..." mono/>` keeps its existing horizontal `space-between` right-aligned row layout.

## Phases

### Phase 1: Add non-blocking ws:view lint warnings, v:kv block layout, and convention guidance

Implement all three coordinated changes:

1. **Non-blocking `<ws:view>` lint warnings in whiteboard apply path:**
   - Add a lightweight, zero-I/O `<ws:view>` markup linter invoked on `<ws:view>` blocks inside panel payloads during `wswhiteboard.Apply` (and surfaced through the MCP `whiteboard.update` response alongside normal confirmation).
   - Maintain a single authoritative allowlist of `v:*` tags and their supported attributes derived directly from `ws-view.js` handlers (including shared interactive state attributes such as `ws-set`, `ws-toggle`, `active-when`, plus standard harmless HTML/presentation attributes if applicable).
   - Detect and emit concise, actionable non-blocking warnings for:
     - Unknown `v:*` tag names.
     - Unknown/ignored attributes on known `v:*` tags (for example `left-title`/`right-title` on `v:compare`, `label`/`left`/`right` on `v:row`, `kind` on `v:callout`), suggesting the canonical attribute where obvious or naming the ignored attributes.
     - Empty `<v:row>` or `<v:compare>` elements (e.g., self-closing `<v:row .../>` with no body children, or `<v:compare>` containing `<v:row>` or zero non-empty block children) that would silently render blank space.
   - Skip literal regions (`<v:mermaid>` source text, fenced code, inline code spans, `<code>`/`<pre>`/`<style>`/`<textarea>`) so documentation examples of invalid tags never trigger false positives.
   - Add unit tests in `internal/wswhiteboard` (and MCP handler test if warning surfacing is wired in `internal/mcp/whiteboard_tools.go`) covering valid views (zero warnings), invalid attributes/empty `<v:compare>`/`<v:row>` (non-blocking warnings returned + panel still persisted), and literal code-block immunity.

2. **Block/multi-line `<v:kv>` layout in `ws-view.js` and `ws-view.css`:**
   - In `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` (around `v:kv` compilation at `:1822-1832`), when `<v:kv>` uses body children (i.e., `v`/`value` attribute is absent and children are compiled) — or explicitly when a block/stacked layout is warranted — attach a modifier class (e.g., `wsv-kv-block`) to `.wsv-kv`.
   - In `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css` (around `:414-419`), style `.wsv-kv.wsv-kv-block` with `flex-direction: column; align-items: stretch; gap: 4px;` and `.wsv-kv.wsv-kv-block .wsv-kv-v { text-align: left; }` so multi-line body content reads cleanly left-aligned under its key label.
   - Verify `.wsv-kv` (without `wsv-kv-block`) retains exact existing single-line right-aligned styling for `k`/`v` scalar rows, and check spacing inside `<v:article>` (`.wsv-beats-stack` vs `.wsv-beat-prose-box`) so consecutive `v:kv` rows remain visually balanced.
   - Add JS/DOM unit tests verifying both attribute-form scalar `<v:kv k="LEO" v="7.8 km/s" mono/>` (no `wsv-kv-block`) and body-form `<v:kv k="...">...</v:kv>` (`wsv-kv-block` applied, children rendered).

3. **Update `ws-view.md` convention and verify tests:**
   - Update `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (and any mirrored shipped doc if applicable; keep concise per `skill-authoring.md`) to explicitly clarify:
     - `<v:compare cols="1:1">` expects block card/callout/figure children (not `<v:row>`), and `<v:row align>` is a flex layout container with no `label`/`left`/`right` attributes.
     - `<v:kv k="..." v="..." mono/>` is for compact single-line scalar values; body-form `<v:kv k="...">...</v:kv>` renders stacked and left-aligned for longer values (prefer `<v:card>` or `<v:callout>` for full prose paragraphs).
   - Ensure `internal/wsdoc/ws_view_convention_test.go` passes (and extend parity checks if helpful so the Go linter allowlist and `ws-view.js`/`ws-view.md` stay aligned).

4. **Verification:**
   - Run targeted Go tests (`internal/wswhiteboard/...`, `internal/mcp/...`, `internal/wsdoc/...`) and relevant JS frontend tests on `w5090` (plus `GOOS=windows go vet ./...`).
