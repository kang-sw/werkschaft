---
title: "ws:view 스키마 비차단 경고 및 v:kv 장문 레이아웃 보강"
related:
  261201-feat-ws-whiteboard-view-dsl: prior ws:view DSL implementation
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 3b22924055053c18
sage-review-design-reviewed: 3b22924055053c18
---

# ws:view Non-Blocking Schema Warnings and Multi-Line `v:kv` Block Layout

## Background

During live whiteboard dogfooding, a panel authored with `<ws:view>` rendered with two unexpected visual defects:

1. **Silent content loss leaving a large blank gap:** Authoring `<v:compare left-title="..." right-title="..."><v:row label="..." left="..." right="..."/></v:compare>` silently dropped all text and rendered an empty vertical gap. In the current renderer, `<v:compare>` (`agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js:1656-1665`) builds `.wsv-compare-grid` (`ws-view.css:1966-1971`) compiling arbitrary children without validating their types and ignoring `left-title`/`right-title` (agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js#L1656-L1665). `<v:row>` (`ws-view.js:1746-1754`) is a flex layout container reading only `align`, ignoring `label`/`left`/`right`. Because five self-closing `<v:row/>` elements had no body children, they became zero-height grid cells leaving only CSS grid/stack gaps, and neither `preprocessView` (`ws_view.go:216-`) nor `wswhiteboard.Apply` emitted a schema warning; `Apply` is defined in agents-plugin-tool/internal/wswhiteboard/store.go#L633-L667 and already populates `Outcome.Warnings` with Mermaid diagnostics, surfaced by agents-plugin-tool/internal/mcp/whiteboard_tools.go#L274-L276.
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
- **(27) Linter block discovery matches renderer boundaries:** Discover `<ws:view>` blocks using the same column-0 physical line-start rule as `wsViewParser` (`ws_view.go#L49-L60`, `ws-view.md:3`) via goldmark AST rather than raw substring matching, plus `preprocessView`-style literal/diagram/article-code tracking so indented or fenced `<ws:view>` examples never produce false-positive warnings.
- **(28) Parent-sensitive tag/attribute allowlist:** Validate context-dependent tags against their enclosing parent (`v:beat` accepts `title`/`focus`/`tone`/`badge` inside `v:mermaid` and `num`/`title`/`id` outside it; `v:node` and `v:scene` are valid only inside `v:mermaid`; `v:tab` is valid only inside `v:tabs`), matching `ws-view.js` and `ws-view.md:9-10`.
- **(29) Body-form-only `.wsv-kv-block` trigger:** Attach `wsv-kv-block` strictly when `<v:kv>` uses body form (`v`/`value` resolves falsy and non-empty body children are compiled), without introducing an opt-in layout attribute. Rejected: adding a new opt-in layout attribute (unneeded DSL/allowlist surface; no existing fixture uses body-form scalar `<v:kv>`).
- **(30) Diff scope and shared warning cap:** Run `<ws:view>` linting over the same diff scope as `changedMermaidWarnings` (`mermaid_lint.go#L153-L181`: changed topic bodies and newly added panel entries in `Apply`) and share the existing 16-warning cap on `Outcome.Warnings`. Rejected: re-linting unchanged topics or adding a separate/unbounded warning cap.

## Constraints

- **Implementation conventions:** Changes touch `agents-plugin-tool/internal/wsdoc/conventions/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/`, and `agents-plugin-tool/internal/mcp/`. Follow:
  - `ai-docs/manuals/shipped-surface-boundary.md` (all warning strings and `ws-view.md` prose must stay downstream-first and project-neutral)
  - `ai-docs/manuals/skill-authoring.md` (concise, high-signal convention prose in `ws-view.md`)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification)
  - `ai-docs/manuals/dashboard-style.md` (dark tonal surface tokens, borderless Material hierarchy)
  - `ai-docs/manuals/performance.md` (in-memory lint pass during `Apply`, zero extra disk I/O)
  - `ai-docs/manuals/testing.md` (deterministic unit/JS tests, no sleeps)
- **Non-blocking lint invariant:** `<ws:view>` lint diagnostics MUST be non-blocking warnings (`warning:`), never hard refusals, so existing or experimental panels never fail to write.
- **No false positives on literal regions:** The `<ws:view>` linter must recognize only `<ws:view>` blocks the renderer actually parses (opening tag at column 0 via goldmark AST, leaving indented/fenced `<ws:view>` examples literal per `ws-view.md:3`), ignore inner literal regions (`<v:mermaid>` diagram body, fenced code blocks, inline code spans inside `<v:article>`, `<code>`, `<pre>`, `<script>`, `<style>`, `<textarea>`), and tolerate all supported aliases already accepted by `ws-view.js` (e.g., `k`/`label`, `v`/`value` where intentionally supported, or clearly warn only on genuinely ignored/dropped attributes).
- **Preserve scalar `<v:kv>`:** Single-line attribute-form `<v:kv k="..." v="..." mono/>` keeps its existing horizontal `space-between` right-aligned row layout.

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- 34df86fd1 (2026-12-02, commit): "Scoped inner Markdown and math preprocessing strictly to <v:article> descendants per ticket decision (172)=a" — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, commit 7bdd3bf3e): "Capture source is byte-preserving apart from resolved wref chips and collision-free script-closing escapes; no persisted shape changes or additional per-render file operations." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js, ws-view.css, internal/wswhiteboard/, internal/mcp/whiteboard_tools.go, internal/wsdoc/conventions/ws-view.md |
| scope.surface | cross-module | wswhiteboard.Apply returns Outcome.Warnings to the MCP whiteboard.update handler; shared renderer and shipped DSL guidance change |
| scope.new_public_symbol | no | No new exported symbol required by Phase 1; Outcome.Warnings already exists in agents-plugin-tool/internal/wswhiteboard/store.go#L369 |
| scope.new_type_contract | no | Existing Apply/Outcome warning channel; no new signature or persisted shape requested |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/ws_view_test.go, testdata/ws-view.test.cjs, mermaid_lint_test.go; agents-plugin-tool/internal/wsdoc/ws_view_convention_test.go |
| complexity.reuse_points | confirmed | Read Apply/Outcome.Warnings in store.go#L633-L667, changedMermaidWarnings in mermaid_lint.go#L153-L181, warning emission in internal/mcp/whiteboard_tools.go#L274-L276, and v:kv compiler |
| complexity.side_effect_risk | moderate | Lint runs in shared Apply path and body-form layout changes shared whiteboard/chat renderer output |
| risk.correctness | moderate | Literal-region parsing, falsy attribute fallback and tag-specific aliases must agree with renderer behavior |
| risk.fit | moderate | Advisory schema must reflect permissive renderer handlers while preserving scalar layout and literal examples |
| risk.test | moderate | Go warning/persistence assertions and JS DOM checks must cover both layouts and literal immunity; exact incident fixture is absent |
| risk.security_or_contract | moderate | Agent-visible warning text and shared DSL interpretation change; lint must preserve existing write acceptance and literal boundaries |

## Phases

### Phase 1: Add non-blocking ws:view lint warnings, v:kv block layout, and convention guidance

Implement all three coordinated changes:

1. **Non-blocking `<ws:view>` lint warnings in whiteboard apply path:**
   - Add a lightweight, zero-I/O `<ws:view>` markup linter invoked on `<ws:view>` blocks inside changed topic bodies and newly added panel entries during `wswhiteboard.Apply` (matching the diff scope of `changedMermaidWarnings` in `mermaid_lint.go#L153-L181`, sharing the 16-warning cap on `Outcome.Warnings`, and surfaced through the MCP `whiteboard.update` response alongside normal confirmation).
   - Discover `<ws:view>` blocks using the same column-0 goldmark block boundary as `wsViewParser` (`ws_view.go#L49-L60`), so indented or fenced `<ws:view>` examples in Markdown are ignored rather than linted.
   - Maintain a single authoritative, parent-sensitive allowlist of `v:*` tags and their supported attributes derived directly from `ws-view.js` handlers (including shared interactive state attributes such as `ws-set`, `ws-toggle`, `active-when`, context-dependent rules for `v:beat` inside vs outside `v:mermaid`, `v:node`/`v:scene` inside `v:mermaid`, and `v:tab` inside `v:tabs`, plus standard harmless HTML/presentation attributes if applicable).
   - Detect and emit concise, actionable non-blocking warnings for:
     - Unknown `v:*` tag names or context-misplaced tags (`v:node`/`v:scene` outside `v:mermaid`, `v:tab` outside `v:tabs`).
     - Unknown/ignored attributes on known `v:*` tags (for example `left-title`/`right-title` on `v:compare`, `label`/`left`/`right` on `v:row`, `kind` on `v:callout`, or mismatched `v:beat` attributes for its enclosing context), suggesting the canonical attribute where obvious or naming the ignored attributes.
     - Empty `<v:row>` or `<v:compare>` elements (e.g., self-closing `<v:row .../>` with no body children, or `<v:compare>` containing `<v:row>` or zero non-empty block children) that would silently render blank space.
   - Skip inner literal regions using `preprocessView`-style stack tracking (`<v:mermaid>` source text, fenced/inline code spans inside `<v:article>`, `<code>`/`<pre>`/`<script>`/`<style>`/`<textarea>`) so documentation examples of invalid tags never trigger false positives.
   - Add unit tests in `internal/wswhiteboard` (and MCP handler test if warning surfacing is wired in `internal/mcp/whiteboard_tools.go`) covering valid views including nested `v:mermaid` annotations and article `v:beat` (zero warnings), invalid attributes/context-misplaced tags/empty `<v:compare>`/`<v:row>` (non-blocking warnings returned + panel still persisted), diff scope & shared 16-warning cap, and indented/fenced/code-block literal immunity.

2. **Block/multi-line `<v:kv>` layout in `ws-view.js` and `ws-view.css`:**
   - In `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js` (around `v:kv` compilation at `:1822-1832`), when `<v:kv>` uses body form (i.e., `v`/`value` resolves to a falsy value — absent or empty — and non-empty body children are compiled per `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.js#L1828-L1829`), attach the `wsv-kv-block` modifier class to `.wsv-kv` (no new opt-in attribute).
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

## Execution checkpoint - 2026-12-03

Phase 1 implementation is retained on `impl/develop/feel-stash-stood` in
`f02cf3b6a` and `8bee9d87a`; completion is blocked on broad verification.
No phase Result is claimed and the ticket remains ready.

- Implemented goldmark-scoped advisory schema diagnostics in the Apply diff path,
  sharing the existing 16-warning budget and preserving authored source.
- Added body-form KV stacking and concise composition guidance; scalar styles
  remain unchanged. Oversized JS/CSS/store files shrink by 1/44/3 bytes.
- Independent lite review artifact:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/c2e02b4f-01-findings.md`.
  No Critical findings; both Important findings fixed in `8bee9d87a` with
  regressions (scalar descendants count as content; interactive attributes are
  accepted only on bound handlers). Lite policy permits no second review.
- Pass: `go test ./internal/wswhiteboard -run 'Test(ViewSchema|WSView|Mermaid)' -count=1`;
  33 Node tests across `ws-view.test.cjs` and `mermaid-init.test.cjs`;
  `GOOS=windows go vet ./...`; `internal/wsdoc/...` in the broad package run;
  diff whitespace, LF, file-size/net-growth, no new `:has(` or `typeof` checks.
- Fail: `go test ./internal/wswhiteboard/...`: language assertions in
  `TestRenderRegionsFollowsViewLanguage` plus Node history tests
  `TestHistoryImageStampRefreshesRetainedFramesUnderNode` and
  `TestHistoryLazyTargetAfterConcurrentPrefetchUnderNode` (async history test
  did not complete). The language failure also reproduced with base files
  restored through a Go overlay in the implementation delegate's diagnosis.
  Its repeat in the full suite triggers the worker non-convergence stop.
- Fail: `go test ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsdoc/...`:
  MCP missing embedded `generated/inventory.json`, wording golden drift, cleanup
  failures and 10-minute timeout; dashboard assembly/CSS collision, drawer,
  extension-shadow, frontend-dump failures and 10-minute timeout. Logs retained
  locally at `/tmp/view-package-tests.log` and `/tmp/view-whiteboard-tests.log`.
  Shell jobs ended with exit 0 because `cat` followed Go; the Go results are FAIL.
- Omitted: remote w5090 execution (lead requested macOS execution instead);
  ticket closure and phase Result pending a clean verification resolution.
  No visual reference was linked. No merge or push performed.
