---
title: "<ws:view> 통화 달러($) KaTeX 태그 침범 수정 및 차트·뷰 경고/브라우저 오류 피드백 강화"
---

# Fix ws:view inline KaTeX currency boundary overflow and strengthen chart/view warning & browser error feedback

## Background

During whiteboard dogfooding, placing a currency figure such as `$1.26` inside `<v:article>` (e.g., `<v:em>$1.26</v:em> ... <v:metric value="$0.268"/> ... <v:chart>{"$schema": ...}</v:chart>`) caused the server-side `<ws:view>` pipeline to open an inline KaTeX `$...$` span at `$1.26`, skip intermediate currency amounts like `$0.268` (followed by a digit), cross closing/opening `<v:*>` tags and newlines, and close on the `"$schema"` key inside `<v:chart>`.

Code audit confirmed two compounding defects under `agents-plugin-tool/internal/wswhiteboard/`:

1. **Unbounded inline KaTeX scanning across all consumers:**
   - `articleCtx.processRange` (`ws_view.go:597-602`), `scanInlineViewElement` (`ws_view.go:1348-1352`), `renderMarkdownRun` (`ws_view.go:761-766`), `chart_expand.go:101-108`, and `ws_view_lint.go:172-180` all invoke `scanInlineMath` (`ws_view.go:1231-1262`), and `viewArticleMarkdown` (`markdown.go:213-232,262-268`) runs `mathInlineParser` (`math.go:56-111`) at priority 150 before raw HTML/inline tags (priority 400).
   - Both scanners only reject an opener followed by whitespace/`$$`/escape and a closer preceded by whitespace or followed by an ASCII digit, while allowing newlines (aborting only on blank lines) and never stopping at HTML/view tag boundaries (`<...>`).
   - As a result, `</v:em>`, `<v:grid>`, `</v:beat>`, and `<v:chart>` were swallowed and HTML-escaped inside `<span class="ws-math">`, destroying the rendered panel and chart.
   - Because `ws_view_lint.go:172-180` uses the same `scanInlineMath`, the existing write-time chart linter (`lintChartBody` / `lintChartSpecNode`, `ws_view_lint.go:402-760`) silently skipped the swallowed `<v:chart>` and emitted no warning.

2. **Missing runtime browser feedback for `<v:chart>` / `<ws:view>` errors:**
   - `ws/whiteboard.update` (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:287-290`) already surfaces write-time advisory warnings (`changedViewWarnings`, `store.go:733`) and browser Mermaid render failures via `RecordMermaidError` / `TakeMermaidErrors` (`mermaid_feedback.go:27-97`).
   - However, when a `<v:chart>` passes write-time JSON/lint checks (or hits a browser Vega-Lite compilation/sanitization/render failure in `frontend/src/ws-view/chart.ts:408-442` / `compiler.ts:66-75`), there is no browser-to-tool feedback channel to nudge the agent on subsequent `whiteboard.update` calls.

## Decisions

- **Inline KaTeX boundary rules (`(5400)=ok`):** Fix `scanInlineMath` (`ws_view.go:1231-1262`) and `mathInlineParser` (`math.go:56-111`)—sharing one canonical inline-math boundary rule so preprocessing, inline view-tag scanning, Markdown rendering, chart expansion (`chart_expand.go`), and write-time linting (`ws_view_lint.go`) cannot diverge:
  - Inline `$...$` MUST NOT cross HTML/view tag boundaries (`<[A-Za-z]` or `</`) while continuing to allow spaced mathematical inequalities such as `$0 < x < 1$`.
  - Inline `$...$` MUST NOT cross newlines (`\n`); multi-line math remains exclusively `$$...$$` block math.
  - Reject closers immediately preceded by `"` (e.g., JSON keys such as `"$schema"`) and guard against pure currency-number openers (e.g., `$1.26`, `$0.045`, `$1,000`) swallowing downstream text or markup.
- **Commit-with-strong-warning posture + browser chart/view error feedback (`(5399)=b`):**
  - Keep `ws/whiteboard.update` **non-rejecting** for inline `<v:chart>` bodies (commit the update and emit strong, actionable `warning:` nudges rather than discarding the entire update, because whiteboard payloads consume large output-token budgets and full rejection is too expensive). Hard rejection remains scoped to `src`/`data-src` snapshot expansion errors (`entries.go:339-361`, `chart_expand.go:207-215`, `chart_snapshot.go`).
  - Strengthen write-time advisory nudges in `ws_view_lint.go` so lint catches broken inline `<v:chart>` bodies reliably (no longer masked by `scanInlineMath`) and emits clear remediation guidance (including explicit warning if inline math syntax looks malformed/currency-colliding where helpful).
  - Generalize or extend the existing browser error feedback pattern (`mermaid_feedback.go:27-97` `RecordMermaidError`/`TakeMermaidErrors` + dashboard client error-report endpoint + `whiteboard_tools.go:288`) so browser-side `<v:chart>` (Vega-Lite sanitization/compilation/render) and `<ws:view>` runtime failures are reported back to the daemon and surfaced as `warning:` lines on the agent's next `whiteboard.update`.
  - *Rejected:* Hard-rejecting inline `<v:chart>` at write time (`(5399)` option `a` — rejected because discarding an entire whiteboard update wastes excessive output tokens); fixing only the KaTeX scanner without adding browser chart/view error feedback (`(5399)` option `c`).
- **Intake staging (`(5401)=ok`):** Stage in `todo/` under Drain-First (`pref.drain-first-and-dogfood-batch-triage`).
- **Compatibility Tier:** **T0 (transparent).** No MCP tool schema, `/mcp` hello, or on-disk whiteboard store format changes. `whiteboard.update` already emits `warning:` lines (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:287-290`), and browser feedback is in-memory session-scoped diagnostic state like `mermaid_feedback.go`. Old and new binaries read and write identical board payloads with no data loss.

## Constraints

- Follow all matching repository manuals before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (warnings emitted by `ws/whiteboard.update` ship to downstream agents; keep messages downstream-first and host-neutral)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — keep inline math scanning O(n) single-pass with no catastrophic backtracking; bound in-memory browser error queues per session like `mermaid_feedback.go`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — unified test wait criteria)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/` — TypeScript build/bundle and lifecycle rules)
- Preserve existing valid math behavior:
  - Single-line inline math (`$x^2 + y^2 = z^2$`, `$0 < x < 1$`, `$1 + 2 = 3$`, `$\alpha$`) continues to render as `ws-math`.
  - Multi-line `$$...$$` display math continues to render as block math.
  - Existing math-masking tests (`chart_expand_test.go:39-41`) and non-rejecting warning policy (`mermaid_lint_test.go:120-136`, `chart_panel_test.go:262-292`) remain honored.
- Do not hard-reject inline `<v:chart>` writes in `entries.go` / `chart_expand.go`; warnings must never block `Apply`.

## Phases

### Phase 1: Fix inline KaTeX boundary scanners, strengthen advisory chart/view warnings, and add browser Vega-Lite/view error feedback

1. **Unify and fix inline KaTeX scanning (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Extract/share the canonical inline-math span predicate between `scanInlineMath` (`ws_view.go:1231-1262`) and `mathInlineParser` (`math.go:56-111`), ensuring all callers (`ws_view.go` article/inline-tag/markdown paths, `ws_view_lint.go:172-180`, `chart_expand.go:101-108`) enforce identical boundaries:
     - Abort scan on `\n` (single-line inline `$...$` only; `$$...$$` unchanged).
     - Abort scan on HTML/view tag boundaries (`<[A-Za-z]` or `</`) while allowing spaced math inequalities like `$0 < x < 1$`.
     - Reject closers immediately preceded by `"` (such as `"$schema"` in JSON) and prevent currency-only amounts (`$1.26`, `$0.045`, `$1,000`) from opening runaway math spans.
   - Verify `<v:em>$1.26</v:em> ... <v:metric value="$0.268"/> ... <v:chart>{"$schema": ...}</v:chart>` preserves all `<v:*>` elements and compiles the `<v:chart>` cleanly without turning it into `ws-math`.

2. **Strengthen write-time advisory nudges (`ws_view_lint.go`, `mermaid_lint.go`, `whiteboard_tools.go`):**
   - Keep `Apply` non-rejecting for inline `<v:chart>` and `<ws:view>` lint findings (`mermaid_lint_test.go:120-136`).
   - Verify `lintChartBody` / `lintChartSpecNode` fire reliably when `<v:article>` contains currency `$` before `<v:chart>`, and make warning messages clear, concise, and actionable so the agent immediately knows which panel/chart failed and why.

3. **Add browser-to-daemon `<v:chart>` / `<ws:view>` render error feedback:**
   - Inspect how Mermaid browser errors flow from frontend (`ws-view` / whiteboard JS) through the dashboard HTTP endpoint into `mermaid_feedback.go` (`RecordMermaidError`/`TakeMermaidErrors`) and `whiteboard_tools.go:288`.
   - Extend/generalize the feedback store, HTTP report route, and frontend `chart.ts` / `compiler.ts` error fallback paths (keeping bounded queue/dedup limits per `performance.md`) so Vega-Lite validation/compilation/render failures and `<ws:view>` render errors surface as `warning:` lines on the agent's next `whiteboard.update`.
   - Rebuild embedded frontend assets if frontend TS files change (`ai-docs/manuals/frontend-authoring.md`).

4. **Verification:**
   - Unit tests in `internal/wswhiteboard/` covering:
     - Currency `$1.26` inside `<v:em>` / `<v:article>` followed by `<v:metric value="$0.268"/>` and `<v:chart>{"$schema": ...}</v:chart>` (both rendered HTML and `viewSchemaWarnings` / `chart_expand`).
     - Valid inline math preservation (`$0 < x < 1$`, `$1 + 2 = 3$`, `$\sum_{i=1}^n x_i$`) and multi-line `$$...$$` block math.
     - Single-line enforcement, tag-boundary abort (`</v:em>`, `<v:grid>`, `<b>`), and `"$schema"` closer rejection.
     - Inline `<v:chart>` bad JSON/schema produces strong `warning:` while still committing the panel (`Apply` succeeds).
     - Browser chart/view feedback record + drain (`Take...`) deduplication, cap, and surfacing in `handleWhiteboardUpdate`.
   - Frontend build + relevant `go test` suites (`./internal/wswhiteboard/...`, `./internal/mcp/...`, and any affected dashboard route package).
