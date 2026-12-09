# Delegate Brief: wb:reply Always Full-Visible in Chat Stream (`impl/develop/wb-reply-chat-full-visible`)

## Goal
Make `wb:reply` cards rendered inside the **chat / conversation stream** ("화이트보드 업데이트 확정됨") **always full visible** — removing the 5-line height clamp, bottom gradient fade, and `펼치기`/`접기` expand/collapse button — while keeping the 4-line clamped summary card **only for `wb:panel`**.

## Owner Directive
- `wb:reply` in chat stream: always full visible (no clamp, no fade mask, no `.wbupdate-reply-more` button).
- Preserve `.wbupdate-reply-about`, `.wbupdate-reply-prose.md`, `.wbupdate-reply-tag` (`답변` / `Reply`), `.wbupdate-reply-cut` (`…` when ring-truncated at 4096 bytes), and `.wbupdate-reply-jump` (`#eN ↗` board jump link + `.wbupdate-reply[data-wb-element]` click jump via `effectJumpClick`).
- Keep `wb:panel` (`.wbupdate-panel-wrap` / `.wbupdate-panel-body` in `dashboard-conversation.css:287-320` and its zero-JS contract) **completely unchanged**.

## Scope & Required Changes
Read `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`, and `ai-docs/manuals/testing.md` before editing.

1. **Template (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate.tmpl`):**
   - In `{{define "wbupdatereply"}}`, remove `<button type="button" class="wbupdate-reply-more" aria-expanded="false" hidden>...</button>`.
   - Preserve `.wbupdate-reply-tag`, `.wbupdate-reply-cut`, and `.wbupdate-reply-jump`.

2. **CSS (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-turns.css`):**
   - Remove `.wbupdate-reply-prose:not([data-open])`, `.wbupdate-reply-prose[data-more]:not([data-open])::after`, and `.wbupdate-reply-more*` rules (around lines 400-407).
   - Update line 410 `:focus-visible` selector to `.wbupdate-reply .wbupdate-reply-jump:focus-visible`.
   - Do **not** touch `.wbupdate-panel-body` clamp/fade rules in `dashboard-conversation.css`.

3. **Retire Obsolete `wbupdate-reply` JS/TS Asset & Route (zero-JS `wb:reply`):**
   - Confirm nothing else in the repo references `wbupdate-reply`, `WbReplyFile`, or `wbReplyAsset`.
   - Delete `agents-plugin-tool/frontend/src/wbupdate-reply.ts` and `agents-plugin-tool/frontend/src/wbupdate-reply.test.ts`.
   - Remove the `wbupdate-reply` entry from `agents-plugin-tool/frontend/build.mjs` (or wherever built) and delete `agents-plugin-tool/internal/wsdashboard/assets/generated/wbupdate-reply.mjs`.
   - Delete `agents-plugin-tool/internal/wsdashboard/wbupdate_reply_asset.go` and remove `WbReplyFile` from `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:106`, `agents-plugin-tool/internal/wsdashboard/pages.go` (`553,736,863` and struct field), and `/s/wbupdate-reply-` route in `agents-plugin-tool/internal/wsdashboard/page_routes.go:281-286`.
   - **Do NOT delete `wsi18n` keys:** `summary.expand` and `summary.collapse` are shared with `reasoningsummary` (`dashboard.tmpl:488`); `wb.stream.reply`, `entry.whiteboard.reply.about`, `entry.whiteboard.reply.cut` remain used.

4. **Tests (`conversation_reply_test.go`, `whiteboard_effects_browser_test.go`, `testdata/whiteboard-reply-browser.cjs`):**
   - Update `agents-plugin-tool/internal/wsdashboard/conversation_reply_test.go`: assert no `.wbupdate-reply-more` button, no `wbupdate-reply-open`/`close`, no 5-line `max-height` clamp or `::after` fade on `.wbupdate-reply-prose`, and preserve tag/cut/jump/markdown/budget assertions.
   - Update `agents-plugin-tool/internal/wsdashboard/whiteboard_effects_browser_test.go` (remove `/s/wbupdate-reply-` preflight check; assert it is absent) and `agents-plugin-tool/internal/wsdashboard/testdata/whiteboard-reply-browser.cjs`: assert long replies render **full visible** (`rect.height >= scrollHeight`, no fade `::after`, zero `.wbupdate-reply-more` buttons), while preserving 22px rail, no log well, no `L` badge, escaped `.wbupdate-reply-about`, `.wbupdate-reply-cut`, `#eN ↗` jump, live insert full visibility, and idle check.

## Constraints & Verification
- **Worktree / Branch:** Commit cleanly on `impl/develop/wb-reply-chat-full-visible` using `ws/git.commit` with `## AI Context`. **Do NOT add any `Co-Authored-By` trailer** (non-Claude worker policy).
- **No local `go test` / heavy local builds (Windows AhnLab V3 policy):**
  - Run frontend build + unit tests AND targeted Go + Chromium browser tests on `w5090` via:
    `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental", cmd: "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; ...")`
  - Sync back any rebuilt generated assets if needed (actually deleting `wbupdate-reply.mjs` locally + verifying `npm run build` + `npm test` produces clean tree on `w5090` — double-check `git status` is clean of untracked/modified leftovers after build).
  - Run `go test ./internal/wsdashboard -run 'TestConversationReply|TestWhiteboardReplyBrowser|TestWhiteboardPanelPreviewCSSAndJSContract|TestCSSClassesDoNotCollideAcrossModules'` and `go test ./internal/wsi18n` on `w5090` and verify PASS.
- Return commit SHA, exact changed file list, and exact test pass output in your `delegate-report`.
