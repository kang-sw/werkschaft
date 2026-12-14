---
title: "화이트보드 <v:chart> 로컬 JSON 파일(src·data-src) 쓰기 시점 스냅샷 지원"
related:
  261214-feat-ws-view-vega-lite-chart-primitive: extends-with-local-json-snapshot
  261215-bug-sweep12-chart-expression-tickcount-and-test-hardening: shares-ws-view-lint-surface
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 18796d1f985f3870
sage-review-completeness-reviewed: 18796d1f985f3870
---

# Whiteboard `<v:chart>` Local JSON File (`src` / `data-src`) Write-Time Snapshot

## Background

`<v:chart>` (`261214-feat-ws-view-vega-lite-chart-primitive`) currently requires agents to serialize the entire Vega-Lite JSON specification and inline `data.values` directly inside `whiteboard.update` XML payloads. When charting script-generated benchmark outputs, telemetry tables, or larger datasets (hundreds to thousands of rows), hand-transcribing or embedding raw JSON into agent tool output wastes context/output tokens and increases quoting/escaping errors.

Meanwhile, `wswhiteboard` and `mcp` already implement secure write-time file snapshotting for `<wb:panel src="...">` (`agents-plugin-tool/internal/wswhiteboard/panel_src.go#L29-L136`, `agents-plugin-tool/internal/wswhiteboard/entries.go#L234-L264`, `agents-plugin-tool/internal/mcp/whiteboard_panel_source.go#L20-L107`). Extending write-time snapshotting to `<v:chart src="...">` and `<v:chart data-src="...">` lets scripts emit `.json` files in the workspace, leased worktree, or session scratchpad while the server validates and inlines standard `<v:chart>{...}</v:chart>` into the board store—preserving opaque-origin `srcdoc` isolation, Remote Chat/PWA compatibility, offline `.zip` archive durability, and T0 compatibility.

## Decisions

- **Support both `src` (whole spec) and `data-src` (data injection) (`(4275)=a`, owner):**
  - `<v:chart src="path/to/spec.json" title?="..." height?="..."/>`: server reads a local UTF-8 `.json` file containing a complete Vega-Lite JSON specification object and inlines it as `<v:chart ...>{...}</v:chart>`, stripping `src`.
  - `<v:chart data-src="path/to/rows.json" title?="..." height?="...">{...inline Vega-Lite spec...}</v:chart>`: agent writes the compact visualization specification inline and server reads a local UTF-8 `.json` file containing a JSON array (or object, matching Vega-Lite `data.values`) and injects it into `spec.data.values`, stripping `data-src`.
  - Mutually exclusive and fail-fast: reject commands where both `src` and `data-src` are set, where `src` also carries a non-empty inline body, or where `data-src` conflicts with an inline spec that already declares `data.values` or `data.url` (or non-object `data`).
  - Rejected: `(4275)=b` (`src`-only, forcing agents to write an extra wrapper script whenever a tool produces raw `rows.json`) and `(4275)=c` (`data-src`-only, preventing direct loading of complete generated Vega-Lite specs).
- **Confined path scope including calling session's scratchpad (`(4276)=a`, owner):**
  - Admit `.json` files under: (1) workspace root (`rec.Root`), (2) owned pooled worktrees of the same clone (existing `panelSourceResolver` behavior with `WorktreeReleaseLock`), and (3) the calling session's own scratchpad (`<cacheRoot>/scratch/<root-reply-id>/...` via `wsstate.ScratchRootReplyIDOf`).
  - Enforce the full `ReadPanelSource` confinement chain on every admitted root: `.json` extension allowlist, lexical containment, component-by-component `os.Lstat` rejecting symlinks/junctions/irregular files, `O_NOFOLLOW` (Unix) / `GetFinalPathNameByHandle` (Windows), `os.SameFile` TOCTOU pinning, `EvalSymlinks` double-check, and UTF-8 BOM stripping.
  - Rejected: `(4276)=b` (restricting to workspace/worktree only, which forces agents to leave temporary chart JSON artifacts inside the repository working tree).
- **Whiteboard-first write-time snapshot scope (`(4277)=a`, owner):**
  - Phase 1 applies exclusively to `whiteboard.update` write-time ingestion (`wswhiteboard.Apply` / panel body and `wb:change` replacements, stripping `src`/`data-src` before storing into the board DB).
  - Chat and Companion Messenger egress snapshotting (which would require a `wslive` turn-commit rewriter because Remote Chat renders raw `message.text` directly under `VIEW_FRAME_CSP` without `wswhiteboard.RenderTextFor` at `agents-plugin-tool/internal/wswhiteboard/markdown_text.go#L67`, invoked by `wsdashboard` via `wswhiteboard.RenderText`) is explicitly deferred to a separate follow-up ticket if needed.
  - Rejected: `(4277)=b` (coupling a new `wslive` chat/messenger egress rewriter into this ticket).
- **Write-time fail-fast validation mirroring browser runtime caps (`261214-feat-ws-view-vega-lite-chart-primitive`):**
  - Enforce `CHART_MAX_BYTES` (`256 KiB` on both raw file read and final serialized `<v:chart>` JSON payload) and `CHART_MAX_ROWS` (`10,000` rows in `data.values` / `datasets`), plus valid JSON / forbidden external URL (`data.url`, `datasets.*.url`, `image` marks; exact hard-refusal set in `(4279)`) checks **at write time** when `src` or `data-src` is used—failing the `whiteboard.update` command cleanly instead of storing a chart that will fail in the browser.
- **Chart-only scratchpad admission via a dedicated chart-source resolver (`(4278)`, technical, auto-confirmed):**
  - Add a separate chart-source resolver hook on `wswhiteboard.Env` (alongside `ResolvePanelSource`) that admits workspace root, owned same-clone pooled worktrees, and the calling session's own scratchpad. `<wb:panel src>` keeps its current `ResolvePanelSource` scope (workspace + pooled worktrees) unchanged.
  - Rejected: extending `panelSourceResolver` so `<wb:panel src>` also reads the scratchpad - `(4276)=a` admits the scratchpad for chart `.json` sources only; widening `<wb:panel src>` read scope is an unconfirmed security-surface change.
- **Hard write-time refusals limited to the decided set; other chart lint stays advisory (`(4279)`, technical, auto-confirmed):**
  - When `src`/`data-src` is expanded, fail the command on: source authorization/confinement errors, invalid JSON, non-object spec (`src` or inline `data-src` spec), non-array/non-object `data-src` payload, `> 256 KiB` raw file or final serialized spec, `> 10,000` inline rows (counted like `chart.ts` `inlineRows` over `data.values` and `datasets`), forbidden external sources (`data.url`, `datasets.*.url`, `image` marks), and close-tag breakout of either `</v:chart>` or the enclosing `</ws:view>` (`viewClose` in `ws_view.go` matches line-by-line, so a JSON string containing `</ws:view>` would end the view early).
  - Emit HTML-safe JSON for both forms: `src` bodies via `json.Compact` + `json.HTMLEscape` over the file bytes (preserving key order and number text), `data-src` via the parsed inline spec with the payload injected as `json.RawMessage` and the result HTML-escaped, so `<`, `>`, `&` become `\u003c`/`\u003e`/`\u0026` before the final byte-cap and breakout checks.
  - All other `lintChartBody` / `lintChartSpecNode` findings (`data.sequence`, `graticule`, `bin`, sampled transforms, `sequence()` expressions, Sweep-12 `tickCount`/expression rules) remain advisory `viewSchemaWarnings`, exactly as for a hand-written inline `<v:chart>`; `chart.ts`-only checks (forbidden keys, depth, `href`, `bind`) are not ported to Go here and the browser runtime stays the final guard.
  - Rejected: promoting every lint finding to a hard refusal for `src`/`data-src` - it would make file-sourced charts stricter than byte-identical inline charts and diverge the two authoring paths.
- **`data-src` conflict set and row counting (`(4280)`, technical, auto-confirmed):**
  - The inline spec's top-level `data`, when present, must be an object holding no data-source key: reject `values`, `url`, `sequence`, `graticule`, or `sphere` (Vega-Lite data sources are one-of). `name` and `format` may coexist and are preserved; an absent `data` becomes `{"values": <payload>}`. Sub-view `data` in layer/concat specs is not a conflict (Vega-Lite override semantics).
  - Row counting mirrors `chart.ts` `inlineRows` / `walkSpec` in one shared Go counter used by both forms: a JSON array counts its length, a JSON string counts its newline-separated lines, a JSON object counts 0 rows (bounded by the 256 KiB cap); rows accumulate across `data.values` and every `datasets` entry anywhere in the spec - keeping write-time and render-time caps equivalent.
  - Rejected: treating `name`/`format` as conflicts (valid `InlineData` fields) and counting an object payload as 1 row (diverges from the browser counter).
- **`data-src` + `data.name` collision rejection (`(4281)`, technical, lead-confirmed; narrows `(4280)`):**
  - Reject `data-src` when the inline `data.name` equals any `datasets` key in the spec or matches Vega-Lite's generated source-name pattern `source_<n>`; non-colliding names stay preserved. When `data.name` is absent or empty (Vega-Lite tests name truthiness; an unnamed injected source, which Vega-Lite names `source_<n>` itself), reject if any `datasets` key matches `source_<n>`. Vega-Lite 5.23.0 replaces inline values with `datasets[<name>]` on collision (`frontend/node_modules/vega-lite/build/vega-lite.js:16014-16049, 20255-20261, 20288-20293`), so an unchecked snapshot could render different data.
  - Rejected: forbidding `data.name` with `data-src` entirely - drops the valid `InlineData.name` use for no safety gain beyond collision rejection.
- **Compatibility tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`):
  - Because `src` and `data-src` are resolved and stripped before persistence, stored board entries contain identical standard inline `<v:chart>{...}</v:chart>` bytes. All `<v:chart>`-capable binaries read, render, and archive them identically; pre-`<v:chart>` binaries retain the existing T1 display-degraded behavior (`261214-feat-ws-view-vega-lite-chart-primitive`). Zero new on-disk fields, HTTP routes, or CSP relaxations.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Binding manuals: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/wsflow-mirroring.md`.
- Never weaken `doc-frame` opaque-origin sandboxing, `rejectingLoader`, `vega-interpreter` AST-only execution, or Remote Chat `VIEW_FRAME_CSP`.
- Never resolve `<v:chart src=...>` / `data-src=...` lazily at render time; persisted board text must always be self-contained inline JSON so offline `.zip` exports, LAN viewers, and deleted scratch files remain intact.
- Preserve literal code blocks, fenced code, inline code spans, and escaped `&lt;v:chart ...&gt;` examples untouched during write-time `<v:chart>` attribute expansion (matching `ws_view.go` literal/code-context rules).
- `261215-bug-sweep12-chart-expression-tickcount-and-test-hardening` (in `ready/`) also edits `ws_view_lint.go`; it is not a landing prerequisite. Whichever lands second rebases onto the other; its new lint rules stay advisory for `src`/`data-src` per `(4279)`.
- Keep Go 1.23.0 module compatibility and follow `rule.unified-test-wait-criteria` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards` — including Windows path/handle confinement parity via `panel_src_windows.go`).

## Prior Decisions

- 0dd8040213 (2026-12-15, commit): "Track per-kind mermaidClosable/chartClosable in (*wsvTree).protect so unclosed <v:mermaid>/<v:chart> tags stop scanning the remainder after the first missing closing tag, keeping protect O(N)..." — bearing: constrains
- d16f784e58 (2026-12-15, commit): "matchChartEndTag now scans </v:chart plus ASCII whitespace plus '>' directly with zero allocations and no xhtml.Tokenizer fallback, matching ws_view_diff.go wsvChartClose and frontend dsl.ts" — bearing: constrains
- e6ad812026 (2026-12-15, commit): "Added a dedicated stackChartSource check separate from v:mermaid's stackDiagramSource (which resets inside nested v:node/v:scene/v:beat children) because <v:chart> holds pure Vega-Lite JSON" — bearing: constrains
- 261214-feat-ws-view-vega-lite-chart-primitive (2026-12-15, Decisions): "Pure-JSON Vega-Lite with dedicated lazy loading ((4096)=a): Add <v:chart> backed by pure-JSON Vega-Lite delivered as a separate lazy-loaded classic script bundle (wb-vega-lite-<hash>.js)" — bearing: supports
- 261215-bug-sweep12-chart-expression-tickcount-and-test-hardening (2026-12-15, Decisions): "Add CHART_MAX_TICK_COUNT = 100 (chart.ts) and chartMaxTickCount = 100 (ws_view_lint.go) checking the tickCount key wherever it appears outside values/datasets" — bearing: constrains
- 261206-feat-housekeeping-linear-merge-git-lock-and-worktree-panel-src (2026-12-06, commit): "Implement Phase 1 of 261206-feat-housekeeping-linear-merge-git-lock-and-worktree-panel-src on the assigned implementation branch; retain it without pushing or merging." — bearing: supports
- 7a575f8222 (2026-11-22, commit): "Checked against Go 1.26.2 os/types_windows.go: loadFileId returns early only after a successful load clears fs.path; on error fs.path is kept and sameFile returns false, so SameFile(x, x) == false" — bearing: constrains
- 69d7e26251 (2026-11-22, commit): "Source-verified in Go's os/types_windows.go: fileStat.loadFileId is lazy and keyed by path; sameFile calls it on both operands." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wswhiteboard/panel_src.go`, `panel_src_windows.go`, `entries.go`, `panel_sources.go`, `ws_view.go`, `ws_view_lint.go`; `agents-plugin-tool/internal/mcp/whiteboard_panel_source.go`, `whiteboard_tools.go`; `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`, `ws_view_convention_test.go` |
| scope.surface | cross-module | `wswhiteboard.Env` / `Apply` and panel-source confinement shared across `internal/wswhiteboard`, `internal/mcp`, and `internal/wsdoc` |
| scope.new_public_symbol | yes | Confined JSON reader / chart-source resolver helper or `wswhiteboard.Env` hook across `internal/wswhiteboard` and `internal/mcp` |
| scope.new_type_contract | yes | `wswhiteboard.Env` resolver contract for `<v:chart src/data-src>` and `whiteboard.update` `<v:chart>` `src`/`data-src` authoring contract |
| scope.test_surface | existing | `agents-plugin-tool/internal/wswhiteboard/panel_src_test.go`, `ws_view_test.go`, `ws_view_lint_test.go`, `agents-plugin-tool/internal/mcp/whiteboard_panel_source_test.go`, `agents-plugin-tool/internal/wsdoc/ws_view_convention_test.go` |
| complexity.reuse_points | confirmed | `ReadPanelSource` and `panel_src_windows.go`/`panel_src_unix.go` confinement chain, `panelSourceResolver` with `wsgit.WorktreeReleaseLock`, `wsstate.ScratchRootReplyIDOf`/`wsfs.ScratchBinding`, `lintChartBody`/`lintChartSpecNode`, and `ws_view.go` literal/code scanners |
| complexity.side_effect_risk | moderate | Modifies `whiteboard.update` panel ingestion, `panelSourceResolver`/`Env` source authorization, shared `ws_view_lint.go`/`ws_view.go` chart surface, and `ws-view.md` convention text |
| risk.correctness | moderate | Must preserve literal/code/escaped `<v:chart>` contexts across creation, full update, and `wb:change` without mutating stored panels on error or allowing `</v:chart>` breakout |
| risk.fit | moderate | Must uphold T0 compatibility, prompt/convention budget in `ws-view.md`, and Go 1.23.0 + unified test-wait and Windows static guards |
| risk.test | moderate | Requires cross-platform symlink/TOCTOU/scratchpad confinement tests, `wb:change` and literal-immunity tests, and heavy `./internal/mcp/... -race -timeout 40m` verification |
| risk.security_or_contract | high | Admits local filesystem `.json` reads from workspace, leased worktrees, and session scratchpad under TOCTOU/symlink/NTFS-junction confinement plus write-time chart URL/size/row/schema validation |

## Phases

### Phase 1: Write-time `<v:chart src>` / `data-src` snapshotting, scratchpad confinement, validation, and docs

1. **Confined JSON reader & session scratchpad support (`panel_src.go`, `whiteboard_panel_source.go`, `whiteboard_tools.go`):**
   - Generalize or add a confined JSON source helper reusing `ReadPanelSource`'s exact symlink/TOCTOU/Windows-handle/UTF-8 safety guarantees with `.json` extension allowlist and `256 KiB` byte limit.
   - Provide a dedicated chart-source resolver hook on `wswhiteboard.Env` (`(4278)`; `<wb:panel src>` scope unchanged), built in `internal/mcp` from the existing workspace/pooled-worktree candidates, to admit the calling session's own scratchpad directory (`<cacheRoot>/scratch/<root-reply-id>/...`, resolved via `wsstate.ScratchRootReplyIDOf`) alongside workspace root (`rec.Root`) and owned same-clone pooled worktrees—rejecting other sessions' scratch dirs, sibling paths, symlinks, and traversal escapes on Unix and Windows.
2. **Write-time `<v:chart>` `src` / `data-src` expansion in `wswhiteboard` (`entries.go`, `ws_view.go`, `ws_view_lint.go`):**
   - During `whiteboard.update` panel creation, full update, and `wb:change` replacement (respecting literal/code/escaped contexts and `<wb:raw>`), detect `<v:chart>` tags carrying `src="..."` or `data-src="..."`.
   - For `src`: verify inline body is empty and `data-src` is absent; load confined `.json` file, validate top-level JSON object, enforce `<= 256 KiB` and `<= 10,000` rows plus the `(4279)` hard-refusal set (`data.url`, `datasets.*.url`, `image` marks; remaining lint advisory), strip `src`, and emit `<v:chart ...>\n{...}\n</v:chart>` (HTML-safe serialization per `(4279)`, then re-checking that the resulting JSON contains no raw `</v:chart>` or `</ws:view>` close-tag breakout sequence).
   - For `data-src`: verify `src` is absent and inline body is a valid JSON object without a conflicting `data` source key per `(4280)` (`values`/`url`/`sequence`/`graticule`/`sphere`, or non-object `data`) or a colliding `data.name` per `(4281)`; load confined `.json` file, validate valid JSON array/object and row count (`<= 10,000`), inject into `spec.data.values`, serialize and verify final spec `<= 256 KiB` + `(4279)` hard-refusal set + HTML-safe serialization + no `</v:chart>` / `</ws:view>` breakout, strip `data-src`, and emit inline `<v:chart ...>\n{...}\n</v:chart>`.
   - Escaped-example immunity needs source provenance: `wsxmlcmd` decodes entities before `applyPanel` sees `cmd.Body` / `wb:new` (`wsxmlcmd/literal_body.go` `collectEntityOpenings`, `LiteralBodyOpenings`). Carry the entity-origin opening offsets through dedent and `wb:change` replacement so a `<v:chart src=...>` that came from `&lt;v:chart ...&gt;` never triggers a file read, while still expanding charts inside the supported `<wb:raw>` view wrapper (raw segments are also marked as openings - distinguish them).
   - Ensure errors fail the command cleanly in `<wb:failed>` with clear diagnostics without mutating persisted panel state.
3. **Convention & prompt documentation (`ws-view.md`, `ws_view_convention_test.go`, mirroring check):**
   - Update `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md` (and `ws_view_convention_test.go`) to concisely document Whiteboard `<v:chart src="path/spec.json"/>` and `<v:chart data-src="path/rows.json">{spec}</v:chart>` (noting write-time snapshot, 256 KiB / 10k row cap, and workspace/worktree/session-scratchpad confinement). Keep `agents-plugin-wsflow/` mirrored cleanly per `wsflow-mirroring.md` if applicable.
4. **Verification:**
   - Unit tests covering: `src` whole-spec snapshot, `data-src` array/object injection, persistence verification (stored DB payload has stripped `src`/`data-src` and inline JSON; deleting source file afterwards still renders/exports cleanly), `wb:change` expansion, literal/code-block/escaped non-expansion, mutual-exclusion & conflict rejections (`src`+`data-src`, `src`+body, `data-src`+existing `data.values`/`data.url`/`data.sequence`/`data.graticule`/`data.sphere`, `data.name` colliding with a `datasets` key or `source_<n>`, unnamed (absent or empty `data.name`) injection alongside a `datasets.source_0` key, preserved non-colliding `data.name`/`data.format`), `<wb:panel src>` still rejecting scratchpad paths, `> 256 KiB` and `> 10,000` row rejections (including string-valued `data.values`/`datasets` line counts and rows accumulated across sources), `</v:chart>` and `</ws:view>` breakout safety (source JSON strings containing either sequence keep the chart and following siblings intact), entity-escaped `&lt;v:chart src=...&gt;` examples performing no file read, symlink/traversal/cross-session-scratchpad/non-`.json` rejections, and Windows/Unix confinement parity.
   - `gofmt -l`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -race -count=1 ./internal/wswhiteboard/... ./internal/wsdoc/...` and `go test -race -count=1 -timeout 40m ./internal/mcp/...` (via `ws/exec.locked`, split per `ai-docs/manuals/testing.md#L400-L404`), `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `python3 agents-plugin-tool/scripts/generate-package-assets.py` (only if `agents-plugin-wsflow/` assets are modified; `ws-view.md` is embedded directly by `internal/wsdoc`), and independent `code-review-lite` + `code-review-performance`.
