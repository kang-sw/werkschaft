---
title: "ws:view v:article 수식 내 XML 이스케이프(&lt;/&gt;/&amp;) 이중 이스케이프 및 KaTeX 렌더링 오류 수정"
completed: 2026-12-07
---

# Fix XML entity double-escaping in ws:view v:article LaTeX math

## Background

Inside `<ws:view><v:article>...</v:article></ws:view>` (both dashboard chat replies and whiteboard `<wb:panel>` using `<wb:raw>`), XML-escaped operators in LaTeX math—such as `$|r_t - \hat{r}_t| &gt; \max(1.5,\, 3\sigma)$`—fail to render in KaTeX with a red parse error (`&gt;` is treated as a literal `&` alignment tab outside an alignment environment).

### Verified Root Cause (`develop @ efe8cb0e16`)

- Dashboard chat (`pageview_conversation.go:49,54` -> `wswhiteboard.RenderText` `markdown_text.go:58-75` -> `wsViewRenderer.render` `ws_view.go:80-99`) and `<wb:panel>` with `<wb:raw>` (`commands.go:20`, `wsxmlcmd.go:25-30`) pass `<v:article>` bodies into `viewArticleCtx.renderMarkdownRun` (`ws_view.go:628`) without prior XML entity decoding.
- `renderMarkdownRun` skips over `$...$` (`scanInlineMath` `ws_view.go:675-680`) and `$$...$$` (`scanBlockMath` `ws_view.go:666-669`) when masking tags, then calls `decodeViewCodeEntities(masked.String(), c.child.viewArticleMarkdown().Parser())` (`ws_view.go:760`).
- `decodeViewCodeEntities` (`ws_view.go:789-849`) walks the Goldmark AST and collects only `ast.KindCodeSpan` (`ws_view.go:801-807`) and `ast.KindFencedCodeBlock` (`ws_view.go:808-812`) for single-pass `decodeViewCodeXMLEntities` (`ws_view.go:853-885`, decoding `&lt;`, `&gt;`, `&quot;`, `&amp;` while leaving bare `&` untouched). `kindMathInline` and `kindMathBlock` (`math.go:62-167`) are skipped.
- Goldmark's `mdRenderer.mathInline` (`math.go:192-201`) and `mdRenderer.mathBlock` (`math.go:203-212`) then run `util.EscapeHTML(tex)`, double-escaping `&gt;` into `&amp;gt;`. Client `DOMParser` (`compiler.ts:19-20`) decodes once to literal `&gt;`, and `math-init.js:20,24` hands literal `&gt;` to `katex.renderToString`, causing a parse error.
- `<v:term formula="...">` is unaffected (`DOMParser` decodes attribute entities before `terms.ts:70`). Plain non-`<ws:view>` Markdown is unaffected and must stay unchanged.

## Decisions

- **Compatibility Tier:** `T0` (transparent server-side rendering bugfix + 1-line convention doc sync; no wire, store, or schema change).
- **Owner Decision (`(2764)=a`, 2026-12-07):** Track B immediate fix via lightweight delegate (`ws_view.go` + `ws_view_test.go` + `ws-view.md`, `T0`). No open decisions remain.

## Constraints

- **Implementation Conventions (from `AGENTS.md`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-tool/internal/wsdoc/conventions/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- Plain non-`<ws:view>` Markdown math rendering must remain unchanged.
- Run `go test` on `w5090` (targeted `./internal/wswhiteboard/...` and `./internal/wsdoc/...`) per repo remote-build policy.

## Phases

### Phase 1: Decode XML entities in v:article inline and block math spans

Extend `v:article` XML entity decoding to cover `$...$` and `$$...$$` math spans alongside code spans and fenced code blocks.

1. `agents-plugin-tool/internal/wswhiteboard/ws_view.go`: Extend `decodeViewCodeEntities` (`ws_view.go:789-849`, renaming if helpful) so `kindMathInline` and `kindMathBlock` source segments (inspect `agents-plugin-tool/internal/wswhiteboard/math.go` for exact AST node segment/line fields) undergo the same single-pass `decodeViewCodeXMLEntities` decoding as code spans and fenced code blocks.
2. `agents-plugin-tool/internal/wswhiteboard/ws_view_test.go`: Add/extend unit tests (alongside `TestWSViewArticleCodeXMLEntityDecoding` at `ws_view_test.go:616-688`) covering inline `$...$` and block `$$...$$` with `&gt;`, `&lt;`, `&amp;` (alignment `&amp;=`, `\&amp;`, raw `&=`, `\&`), `&amp;lt;` (double-escaped literal), and raw `<`/`>` across both `<wb:raw>` panel and `RenderText` reply paths, while verifying plain non-`<ws:view>` Markdown stays unchanged (`math_test.go` / `ws_view_test.go:681-687`).
3. `agents-plugin-tool/internal/wsdoc/conventions/ws-view.md`: Update lines 28–29 to document that `$...$` / `$$...$$` math spans inside `<v:article>` share the same single-pass `&lt;` / `&gt;` / `&quot;` / `&amp;` decoding rule as code spans and fenced code blocks.

**Verification:** Run targeted Go tests on `w5090` for `./internal/wswhiteboard/...` and `./internal/wsdoc/...` and confirm all tests pass.


## Resolution (2026-12-07)

Merged into develop (d4842f3185194facd89b917fad9834f8b1d872c3) with single-pass XML entity decoding in v:article math spans, hardened independent escaped/raw/multiline/non-view regression tests, ws-view.md convention update, and clean code-review-lite (a531c0e6-01-findings.md).
