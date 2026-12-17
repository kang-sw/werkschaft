---
title: "<ws:view> 통화 달러($) KaTeX 태그 침범 수정 및 차트·뷰 경고/브라우저 오류 피드백 강화"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ba7539a408d8358d
sage-review-completeness-reviewed: ba7539a408d8358d
completed: 2026-12-17
---

# Fix ws:view inline KaTeX currency boundary overflow and strengthen chart/view warning & browser error feedback

## Background

During whiteboard dogfooding, placing a currency figure such as `$1.26` inside `<v:article>` (e.g., `<v:em>$1.26</v:em> ... <v:metric value="$0.268"/> ... <v:chart>{"$schema": ...}</v:chart>`) caused the server-side `<ws:view>` pipeline to open an inline KaTeX `$...$` span at `$1.26`, skip intermediate currency amounts like `$0.268` (followed by a digit), cross closing/opening `<v:*>` tags and newlines, and close on the `"$schema"` key inside `<v:chart>`.

Code audit confirmed two compounding defects under `agents-plugin-tool/internal/wswhiteboard/`:

1. **Unbounded inline KaTeX scanning across all consumers:**
   - `articleCtx.processRange` (`ws_view.go:597-602`), `scanInlineViewElement` (`ws_view.go:1348-1352`), `renderMarkdownRun` (`ws_view.go:761-766`), `chart_expand.go:101-108`, and `ws_view_lint.go:172-180` all invoke `scanInlineMath` (`ws_view.go:1231-1262`), and `viewArticleMarkdown` (`markdown.go:213-232,262-268`) runs `mathInlineParser` (`math.go:56-111`) at priority 150 before raw HTML/inline tags (priority 400).
   - Both scanners only reject an opener followed by whitespace/`$$`/escape and a closer preceded by whitespace or followed by an ASCII digit, while allowing newlines (aborting only on blank lines) and never stopping at HTML/view tag boundaries (`<...>`).
   - As a result, `</v:em>`, `<v:grid>`, `</v:beat>`, and `<v:chart>` were swallowed and HTML-escaped inside `<span class="ws-math">`, destroying the rendered panel and chart.
   - Because `ws_view_lint.go:172-180` uses the same `scanInlineMath`, the existing write-time chart linter (`lintChartBody` / `lintChartSpecNode`, `ws_view_lint.go:402-777`) silently skipped the swallowed `<v:chart>` and emitted no warning.

2. **Missing runtime browser feedback for `<v:chart>` / `<ws:view>` errors:**
   - `ws/whiteboard.update` (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:312-315`) already surfaces write-time advisory warnings (`changedViewWarnings`, `store.go:733`) and browser Mermaid render failures via `RecordMermaidError` / `TakeMermaidErrors` (`mermaid_feedback.go:27-97`).
   - However, when a `<v:chart>` passes write-time JSON/lint checks (or hits a browser Vega-Lite compilation/sanitization/render failure in `frontend/src/ws-view/chart.ts:408-442` / `compiler.ts:66-75`), there is no browser-to-tool feedback channel to nudge the agent on subsequent `whiteboard.update` calls.

## Decisions

- **Inline KaTeX boundary rules (`(5400)=ok`):** Fix `scanInlineMath` (`ws_view.go:1231-1262`) and `mathInlineParser` (`math.go:56-111`)—sharing one canonical inline-math boundary rule so preprocessing, inline view-tag scanning, Markdown rendering, chart expansion (`chart_expand.go`), and write-time linting (`ws_view_lint.go`) cannot diverge:
  - Inline `$...$` MUST NOT cross HTML/view tag boundaries (`<[A-Za-z]` or `</`) while continuing to allow spaced mathematical inequalities such as `$0 < x < 1$`.
  - Inline `$...$` MUST NOT cross newlines (`\n`); multi-line math remains exclusively `$$...$$` block math.
  - Reject closers immediately preceded by `"` (e.g., JSON keys such as `"$schema"`) and guard against pure currency-number openers (e.g., `$1.26`, `$0.045`, `$1,000`) swallowing downstream text or markup.
- **Commit-with-strong-warning posture + browser chart/view error feedback (`(5399)=b`):**
  - Keep `ws/whiteboard.update` **non-rejecting** for inline `<v:chart>` bodies (commit the update and emit strong, actionable `warning:` nudges rather than discarding the entire update, because whiteboard payloads consume large output-token budgets and full rejection is too expensive). Hard rejection remains scoped to `src`/`data-src` snapshot expansion errors (`entries.go:339-361`, `chart_expand.go:207-215`, `chart_snapshot.go`).
  - Strengthen write-time advisory nudges in `ws_view_lint.go` so lint catches broken inline `<v:chart>` bodies reliably (no longer masked by `scanInlineMath`) and emits clear remediation guidance (including explicit warning if inline math syntax looks malformed/currency-colliding where helpful).
  - Generalize or extend the existing browser error feedback pattern (`mermaid_feedback.go:27-97` `RecordMermaidError`/`TakeMermaidErrors` + dashboard client error-report endpoint + `whiteboard_tools.go:313`) so browser-side `<v:chart>` (Vega-Lite sanitization/compilation/render) and `<ws:view>` runtime failures are reported back to the daemon and surfaced as `warning:` lines on the agent's next `whiteboard.update`.
  - *Rejected:* Hard-rejecting inline `<v:chart>` at write time (`(5399)` option `a` — rejected because discarding an entire whiteboard update wastes excessive output tokens); fixing only the KaTeX scanner without adding browser chart/view error feedback (`(5399)` option `c`).
- **Intake staging (`(5401)=ok`):** Stage in `todo/` under Drain-First (`pref.drain-first-and-dogfood-batch-triage`).
- **Compatibility Tier:** **T0 (transparent).** No MCP tool schema, `/mcp` hello, or on-disk whiteboard store format changes. `whiteboard.update` already emits `warning:` lines (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:312-315`), and browser feedback is in-memory session-scoped diagnostic state like `mermaid_feedback.go`. Old and new binaries read and write identical board payloads with no data loss.

- **Single-line regression migration (5490):** Replace the multiline inline-math expectation in `math_test.go:53-57` with a rejection regression, retaining multiline display-math coverage. This follows confirmed decision (5400); preserving that old inline expectation would contradict the single-line contract.
- **Feedback integration coverage (5491):** Extend the existing Mermaid reporting integration in `dashboard-frames.js:805-811` and include `createView` failures in `bootstrap.ts:17-29`. Include failure kind or chart identity in bounded deduplication so distinct failures in one session/panel/entry are not collapsed. Cover warning delivery on the sidecar update path, which returns before the existing drain (`whiteboard_tools.go:302-315`). Extend the current integration over a separate unconnected pipeline to retain existing session attribution and bounded transient diagnostics. Rejected: entry-only deduplication, which suppresses distinct failures.
- **Inline chart tags follow unconditional boundaries (5488), owner-confirmed 2026-12-17:** Apply (5400) to `<v:chart>` even when explicitly dollar-wrapped. Update the inline `$<v:chart src="missing.json"/>$` assertion in `TestExpandChartSourcesLiteralNoReads` (`chart_expand_test.go:28-54`): it is no longer math-masked and follows normal chart snapshot expansion/error handling. Preserve display-math (`$$...$$`) and code-block literal masking. Rejected: reopening (5400) to introduce an inline chart-literal exception.
- **Inline reference tags follow unconditional boundaries (5489), owner-confirmed 2026-12-17:** Apply (5400) to `<ws:wref>` and supersede conflicting inline reference-protection assertions (`math_test.go:194-207`, `ws_view_test.go:442-474`); exposed references follow normal chip processing. Preserve display-math and code-block literal protection. Rejected: reopening (5400) to introduce an inline reference exception.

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
  - Existing display-math/code literal masking remains honored. The inline chart-masking assertion (`chart_expand_test.go:39`) and inline reference-protection assertions are superseded by (5488)/(5489). Non-rejecting inline-body warning policy (`mermaid_lint_test.go:120-136`, `chart_panel_test.go:262-292`) remains honored; active chart `src`/`data-src` expansion errors retain existing rejection semantics.
- Do not hard-reject inline `<v:chart>` writes in `entries.go` / `chart_expand.go`; warnings must never block `Apply`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261202-feat-ws-view-readable-articles-and-math (2026-12-02, commit): "Registered mathInlineParser at priority 150 ... with Pandoc $ boundary rules to avoid currency false positives while coexisting cleanly with CJK emphasis." — bearing: supports
- 1d275cc73e (2026-12-01, commit): "T0 additive fix bundle, explicitly owner-approved. No persisted State/message schema or MCP arguments change; whiteboard.update warnings are response-only Outcome data, not board data." — bearing: constrains
- 261201-feat-ws-whiteboard-view-dsl (2026-12-01, commit): "Capture source is byte-preserving apart from resolved wref chips and collision-free script-closing escapes; no persisted shape changes or additional per-render file operations." — bearing: supports
- 14b5936852 (2026-12-02, commit): "Resolved conflict in agents-plugin-tool/internal/wswhiteboard/ws_view.go: keepSingleP selects md, and convertWith receives mdInput from decodeViewCodeEntities." — bearing: supports

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/{ws_view.go,math.go,ws_view_lint.go,chart_expand.go,markdown.go,mermaid_feedback.go}, agents-plugin-tool/internal/mcp/whiteboard_tools.go, agents-plugin-tool/frontend/src/ws-view/{chart.ts,compiler.ts} |
| scope.surface | cross-module | daemon Go packages, dashboard HTTP feedback route, and frontend ws-view module |
| scope.new_public_symbol | unknown | plan says extend/generalize feedback store and route without naming exported symbols |
| scope.new_type_contract | no | T0 transparent: no MCP tool schema, hello, or on-disk store format changes |
| scope.test_surface | existing | unit tests in agents-plugin-tool/internal/wswhiteboard/ and handleWhiteboardUpdate tests in internal/mcp/ |
| complexity.reuse_points | confirmed | scanInlineMath/mathInlineParser canonical rule and mermaid_feedback.go store pattern |
| complexity.side_effect_risk | moderate | changes write-time warning text and adds bounded in-memory browser feedback queue consumed by whiteboard.update |
| risk.correctness | moderate | shared inline-math boundary rule affects preprocessing, markdown rendering, chart expansion, and linting |
| risk.fit | low | directly extends existing math scanners and existing Mermaid feedback pattern |
| risk.test | moderate | spans Go unit suites plus frontend TypeScript build and browser render path |
| risk.security_or_contract | moderate | agent-facing warning surface ships downstream and must stay T0 compatible |

## Phases

### Phase 1: Fix inline KaTeX boundary scanners, strengthen advisory chart/view warnings, and add browser Vega-Lite/view error feedback

1. **Unify and fix inline KaTeX scanning (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Extract/share the canonical inline-math span predicate between `scanInlineMath` (`ws_view.go:1231-1262`) and `mathInlineParser` (`math.go:56-111`), ensuring all callers (`ws_view.go` article/inline-tag/markdown paths, `ws_view_lint.go:172-180`, `chart_expand.go:101-108`) enforce identical boundaries:
     - Abort scan on `\n` (single-line inline `$...$` only; `$$...$$` unchanged).
     - Abort scan on HTML/view tag boundaries (`<[A-Za-z]` or `</`) while allowing spaced math inequalities like `$0 < x < 1$`.
     - Apply tag termination to explicitly dollar-wrapped `<v:chart>` and `<ws:wref>` as well (5488, 5489); retire the conflicting inline literal-masking expectations while retaining display-math/code protection.
     - Reject closers immediately preceded by `"` (such as `"$schema"` in JSON) and prevent currency-only amounts (`$1.26`, `$0.045`, `$1,000`) from opening runaway math spans.
   - Verify `<v:em>$1.26</v:em> ... <v:metric value="$0.268"/> ... <v:chart>{"$schema": ...}</v:chart>` preserves all `<v:*>` elements and compiles the `<v:chart>` cleanly without turning it into `ws-math`.

2. **Strengthen write-time advisory nudges (`ws_view_lint.go`, `mermaid_lint.go`, `whiteboard_tools.go`):**
   - Keep `Apply` non-rejecting for inline `<v:chart>` and `<ws:view>` lint findings (`mermaid_lint_test.go:120-136`).
   - Verify `lintChartBody` / `lintChartSpecNode` fire reliably when `<v:article>` contains currency `$` before `<v:chart>`, and make warning messages clear, concise, and actionable so the agent immediately knows which panel/chart failed and why.

3. **Add browser-to-daemon `<v:chart>` / `<ws:view>` render error feedback:**
   - Inspect how Mermaid browser errors flow from frontend (`ws-view` / whiteboard JS) through the dashboard HTTP endpoint into `mermaid_feedback.go` (`RecordMermaidError`/`TakeMermaidErrors`) and `whiteboard_tools.go:313`.
   - Extend/generalize the feedback store, HTTP report route, and frontend `chart.ts` / `compiler.ts` error fallback paths (keeping bounded queue/dedup limits per `performance.md`) so Vega-Lite validation/compilation/render failures and `<ws:view>` render errors surface as `warning:` lines on the agent's next `whiteboard.update`.
   - Include dashboard frame report forwarding (`dashboard-frames.js:805-811`) and `createView` failures (`bootstrap.ts:17-29`), distinguish failure kind/chart identity in deduplication, and deliver queued warnings through the sidecar update return path as well as the ordinary path (5491).
   - Rebuild embedded frontend assets if frontend TS files change (`ai-docs/manuals/frontend-authoring.md`).

4. **Verification:**
   - Unit tests in `internal/wswhiteboard/` covering:
     - Currency `$1.26` inside `<v:em>` / `<v:article>` followed by `<v:metric value="$0.268"/>` and `<v:chart>{"$schema": ...}</v:chart>` (both rendered HTML and `viewSchemaWarnings` / `chart_expand`).
     - Valid inline math preservation (`$0 < x < 1$`, `$1 + 2 = 3$`, `$\sum_{i=1}^n x_i$`) and multi-line `$$...$$` block math.
     - Single-line enforcement, tag-boundary abort (`</v:em>`, `<v:grid>`, `<b>`), and `"$schema"` closer rejection.
     - Inline `<v:chart>` bad JSON/schema produces strong `warning:` while still committing the panel (`Apply` succeeds).
     - Browser chart/view feedback record + drain (`Take...`) deduplication, cap, and surfacing in `handleWhiteboardUpdate`.
   - Update `TestExpandChartSourcesLiteralNoReads` so its inline dollar-wrapped chart case follows normal snapshot expansion/error handling; retain display-math/code no-read cases (5488). Update inline reference assertions in `math_test.go:194-207` and `ws_view_test.go:442-474` for ordinary chip processing; retain display-math/code protection (5489).
   - Replace the obsolete multiline-inline success expectation in `math_test.go:53-57` with a single-line enforcement regression; retain multiline display-math assertions (5490).
   - Verify frontend-to-daemon forwarding, `createView` failure reporting, distinct errors within one entry, and next-update warning delivery including sidecar updates (5491).
   - Frontend build + relevant `go test` suites (`./internal/wswhiteboard/...`, `./internal/mcp/...`, and any affected dashboard route package).

### Result (c04f6af366) - 2026-12-17

- `797cede721` and `937adcc4b4` unified the Markdown and view scanners and made inline chart warnings identify the chart and remedy. Currency stays literal next to markup. Inline lint findings allow the write, while invalid active snapshot sources still reject it. The lead confirmed (5400) also covers `<ws:act>`. In `c04f6af366`, `wact_test.go` verifies normal action rendering between literal dollar signs and retains code and display-math protection, consistent with (5488) and (5489).
- `0974544fd8`, `097833db90`, `50bad2d743` and `7cd04fe591` added keyed browser feedback, bounded per-session deduplication and warning delivery on the next accepted ordinary or sidecar update. Compatibility remains T0. Older clients can omit reports and older hosts can ignore them. The Mermaid route remains available (`internal/wsdashboard/page_routes.go:78–80`). Diagnostics stay in memory (`internal/wswhiteboard/mermaid_feedback.go:93–149`) and appear only in responses (`internal/mcp/whiteboard_tools.go:305–316`). Both versions read and write the same board data. MCP schemas and hello are unchanged.
- Independent full four-lens R1 (`ac3137f9-01-findings.md`) requested repairs. `f5b7b76d24`, `c6b41988a0` and `562b85742b` preserved numeric formulas and stopped a failed price candidate from exposing a later code example to snapshot reads. `0ff8f28d3a` and `5832524d3f22` handled Vega errors even when `runAsync` fulfills and ensured bootstrap fixtures destroy every mounted view. R2 (`b9584ca1-01-findings.md`) cleared `9812df182563..5832524d3f22`, resolving F1–F3 and M1 with no Critical or Important findings left. The lead deferred optional Minor M2 to keep the reviewed head exact. The resolver spies at `chart_expand_test.go:193,210` could reuse `chartPanelSpy`.
- The full whiteboard race suite passed 1,060 tests with six opt-in skips. Targeted MCP and dashboard race runs passed 299 and 41 tests respectively, with six MCP opt-in skips. Both Go static guards passed. Frontend verification passed 6,830 tests with six unrelated skips. The source and wait contract checks also passed. The build and check covered 86 bundles. Package asset checks passed and R2 confirmed byte parity for both tested bundles. Chromium with Vega 5.33.1 showed one chart-specific warning and fallback for the invalid axis format while the valid sibling drew both bars. Final checks emitted zero warnings and two existing bundle-size notices.
