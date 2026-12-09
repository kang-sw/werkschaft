# Delegate Plan: Whiteboard Global `noIndentedCode: true`, XML Common-Indent Dedent, and `.wb-rbody md` Overflow Fix

## Confirmed Owner Decision
- Owner approved `(3009)=a` (2026-12-09):
  - Disable 4-space indented code blocks (`noIndentedCode: true`) across whiteboard Markdown parsing/rendering (`wb:reply`, `wb:panel`, and item fields — unifying with `<v:article>` / `ws-view`).
  - Add XML common leading-indentation dedent (with exact `wsxmlcmd.LiteralBodyOpenings` byte-offset remapping) for multiline XML bodies (`wb:reply`, `wb:panel` non-`wb:change`/non-`src`, and item Markdown fields `wb:option`, `wb:why`, `wb:recommend`, checking `wb:title`/`wb:link` as appropriate).
  - Fix `<pre>` right-edge clipping in `wb:reply` by adding the `md` class to `.wb-rbody` in `page-fold.tmpl:13` (with scoped margin hygiene if `.md` adds unwanted top/bottom margin in compact reply cards).
  - Update `reply_test.go:35` and `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:53,58` to drop "indented code" from inert-code lists.
- Compatibility tier: **T0** (additive/rendering polish; no store schema or wire format breaking change; fenced code blocks ```` ``` ```` and inline code spans `` `...` `` continue working).

## Required Manuals (Read Before Editing)
Read the applicable Implementation Conventions manuals in the worktree before making edits:
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/skill-authoring.md`
- `ai-docs/manuals/wsflow-mirroring.md`
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/release-compatibility.md`

## Target Files (Expected Scope)
- `agents-plugin-tool/internal/wswhiteboard/reply.go`
- `agents-plugin-tool/internal/wswhiteboard/entries.go`
- `agents-plugin-tool/internal/wswhiteboard/store.go`
- `agents-plugin-tool/internal/wswhiteboard/markdown.go`
- `agents-plugin-tool/internal/wswhiteboard/ws_view.go` (reuse or share `dedentMarkdownRun` / `indentedParagraphParser` / `indentedRawTextHTMLBlock` cleanly; check if a helper with offset-mapping belongs in `wswhiteboard`)
- `agents-plugin-tool/internal/wswhiteboard/wact.go`, `wref.go`, `sanitize.go` (inspect `ast.KindCodeBlock` references; keep dead/defensive handling clean and consistent)
- `agents-plugin-tool/internal/wswhiteboard/assets/page-fold.tmpl`
- `agents-plugin-tool/internal/wswhiteboard/assets/page-fold.css` (only if needed to keep `.wb-rbody.md` vertical margins / spacing clean)
- `agents-plugin-tool/internal/wswhiteboard/reply_test.go`, `entries_test.go`, and new/extended unit tests in `agents-plugin-tool/internal/wswhiteboard/`
- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (and any mirrored copy / golden test if one exists — inspect first)

## Requirements & Edge Cases
1. **Common-indent dedent with literal-body opening offset remapping:**
   - Implement a clean dedent helper (modeled on `dedentMarkdownRun` at `ws_view.go:933-977`) that strips common leading spaces/tabs across non-blank lines **and** accurately remaps `[]int` byte offsets from `wsxmlcmd.LiteralBodyOpenings(cmd)` so `<wb:raw>`, CDATA, and `&lt;` literal `<` positions remain byte-exact after dedenting.
   - Apply dedent in:
     - `applyReply` (`reply.go`) **before** `replyCodeBytes(body)` / `compactReply(body)` / storage.
     - `applyPanel` (`entries.go`) for direct body panels (do **NOT** dedent `<wb:change>` `<wb:old>`/`<wb:new>` exact-match payloads or `src` snapshots). Verify `<wb:panel><wb:raw><ws:view>...</ws:view></wb:raw></wb:panel>` and HTML blocks still work identically!
     - `readItemFields` (`store.go:991-1053`) for block-Markdown fields (`wb:option`, `wb:why`, `wb:recommend`) — and check `wb:title`/`wb:link` (single-line inline fields; ensure no regression on existing item tests).
   - Verify:
     - XML-indented 4-space prose in `<wb:reply>`, `<wb:panel>`, `<wb:option>`, `<wb:why>`, `<wb:recommend>` strips common indent and renders as normal Markdown paragraphs (`<p>`), NOT `<pre><code>`.
     - XML-indented fenced code blocks (e.g., 4 spaces before ```` ```go ```` and 6 spaces inside) dedent to col 0 for the fence and preserve 2 spaces of relative inner indentation, rendering as a proper fenced `<pre><code>`.
     - XML-indented lists (`- item`), blockquotes (`> quote`), and headings (`## Heading` in panels) parse cleanly after dedent.
     - Mixed indentation (line 1 at col 0, later paragraph indented 4 spaces) renders as normal paragraph prose due to `noIndentedCode: true`.
     - Escaped `&lt;ws:view&gt;`, `<wb:raw><ws:view></wb:raw>`, and CDATA inside indented `<wb:reply>` preserve exact literal-opening offsets and pass validation.
2. **Disable indented code blocks globally in whiteboard Goldmark (`noIndentedCode: true`):**
   - Set `noIndentedCode: true` in `blockMarkdown` / `panelMarkdown` / `rawMarkdown` (`markdown.go`) and `docParser` (`store.go:72`), using `indentedParagraphParser` / `indentedRawTextHTMLBlock` just like `viewArticleMarkdown`.
   - Inspect `entries_test.go:232` (`wb:log` rejecting `"    indented code"`) and `entries.go` carefully: understand why `wb:log` rejects it and keep `wb:log` single-line validation sound (or update if it was specifically testing `KindCodeBlock` — verify and document in report).
   - Inspect `wact.go:200`, `wref.go:329`, `sanitize.go:693` for any `KindCodeBlock` assumptions; ensure fenced code blocks (`KindFencedCodeBlock`) and inline code spans (`KindCodeSpan`) remain inert for `<ws:wref>` / `<ws:wact>` / sanitization, while 4-space-indented non-fenced text is treated as normal Markdown.
   - Update `reply_test.go:35` so indented code is no longer expected to make raw `<ws:view>` / `<wb:chat>` inert (replace or add coverage confirming fenced code / inline code / escaped `&lt;` / `<wb:raw>` / CDATA stay inert, whereas 4-space-indented active `<ws:view>` is rejected and 4-space-indented prose renders as `<p>`).
3. **Fix `.wb-rbody` `<pre>` overflow in `page-fold.tmpl:13`:**
   - Change `<div class="wb-rbody">{{.ReplyHTML}}</div>` to `<div class="wb-rbody md">{{.ReplyHTML}}</div>` in `agents-plugin-tool/internal/wswhiteboard/assets/page-fold.tmpl:13`.
   - Inspect `.md` CSS rules (`page-items.css`, `page-stream.css`, `page-fold.css`) and ensure `.wb-reply .wb-rbody.md` keeps compact padding/margins and has `overflow-x: auto` on `<pre>` blocks without overflowing `.wb-rcard` or colliding with other CSS modules.
4. **Update shipped whiteboard playbook doc:**
   - Update `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` lines ~53 and ~58 to remove "indented code" from the inert-tag/wref lists (keeping code spans, fenced code, escaped/`<wb:raw>`/CDATA literals, and `code`/`pre`).
   - Check for any mirrors or golden tests referencing those exact lines and update only if required.

## Verification & Constraints
- **NEVER run `go test` locally** (Windows AhnLab V3 policy). Run all Go builds/tests on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental", cmd: "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...")`.
- Verify on `w5090`:
  1. `go test -race ./internal/wswhiteboard/... ./internal/wsxmlcmd/...`
  2. `go test ./internal/wsrsrc/... ./internal/wspackage/...`
  3. Targeted tests in `./internal/mcp/...` and `./internal/wsdashboard/...` covering whiteboard/playbook/CSS/rsrc (e.g. `TestCSSClassesDoNotCollideAcrossModules`, whiteboard/reply/view tests).
- Commit changes cleanly on branch `impl/develop/wb-no-indented-code-dedent` via `ws/git.commit` with `## AI Context`.
- **CRITICAL attribution rule:** Because this worker is non-Claude (Codex), include **NO `Co-Authored-By` trailer** and no implementer attribution marking in the commit message.
- Delete or leave uncommitted plan files out of the commit (only stage intended source/test/doc files).
- Return commit SHA, exact changed file list, summary of edge cases checked (including `entries_test.go:232` and `LiteralBodyOpenings` remapping), and verbatim `w5090` test results.
