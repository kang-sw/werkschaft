# Plan: Move Worktree/Plain-Folder Archive & Trash Controls to Header Icon Cluster

## Context & Owner Decisions
- Owner decisions `(2000)=a` and `(2004)=a` (2026-12-02), sequenced immediately after `closed-session-retention-30d` merged into `develop` (`00d68575c013ed2fa24ea58df839d67ded1e399e`):
  1. Remove the bottom `.rfold` button row from rail worktree / plain-folder groups (keep the hidden `.rended` container so existing popover rendering continues to work cleanly).
  2. Place an always-visible **`[archive][trash][worktree-mode .rpwt]`** icon cluster on the right side of `.wthd` (worktree group header) and the matching `[archive][trash]` icon buttons on the right side of `.rws` (plain-folder header) alongside existing header actions.
  3. **No visible count text** next to the archive/trash icons — show the count in the tooltip (`title` / `aria-label`) and inside the existing `.rfpop` popover.
  4. **Always-visible icons & Pointer DnD retargeting:** Because the archive and trash icons are always visible (even when count == 0), retarget pointer drag-and-drop (`rdLifeHit`, `rdLifeMark`, `.d-rdrop-arch`, `.d-rdrop-del` visual drop highlight and drop dispatch) onto the header archive and trash icon buttons so users can drag active/ended sessions onto either icon even when count is 0.
  5. Integrate cleanly with the newly merged `closed-session-retention-30d` (`00d68575c`) sidebar trash icon, 30-day retention popover/countdown, and i18n keys.
- Compatibility tier: T0 (dashboard UI template/CSS/JS only).

## Required Manuals
Read before editing matching paths:
- `ai-docs/manuals/dashboard-style.md` (borderless tonal Material surface system, icon button sizing/contrast/hover/focus, dark & light themes)
- `ai-docs/manuals/performance.md` (`## Frontend Minimal Updates`, avoid redundant DOM recreations or layout thrash during rail updates)
- `ai-docs/manuals/frontend-typescript.md` (if touching `agents-plugin-tool/frontend/`)
- `ai-docs/manuals/testing.md` (routine Go tests run ONLY remotely on `w5090`)

## Scope & Files to Inspect and Update
1. Inspect `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`, `dashboard-rail.js`, `dashboard-rail-dnd.js` (or wherever `rdLifeHit` / `rdLifeMark` / `.rfpop` / `.rfold` / `.rended` / `.wthd` / `.rws` / `.rpwt` live), `dashboard-rail.css` (and related CSS files), and `internal/wsdashboard/` Go templates/renderers (`rail*.go`).
2. **Template & Rail HTML (`dashboard.tmpl` / rail renderers):**
   - Remove the bottom `.rfold` button row while keeping the hidden `.rended` item store intact for `.rfpop`.
   - Render the always-visible archive and trash icon buttons (using crisp monochrome SVG icons matching `.rpwt` and existing rail header buttons, no visible count text) in `.wthd` right before `.rpwt` (`[archive][trash][.rpwt]`) and in `.rws` plain-folder headers.
   - Keep `data-*` attributes / classes needed by `.rfpop` popover open/toggle, count tooltip (`title` / `aria-label` using existing 11-locale i18n keys or updating all 11 locales if any new key is needed), empty-state handling (e.g. subtle muted opacity when count == 0 while remaining interactive for DnD and clear tooltip), and `WsRail.mergeRows` / incremental row diffing!
3. **Pointer Drag-and-Drop (`rdLifeHit` / `rdLifeMark`):**
   - Retarget drop hit-testing and highlight classes (`.d-rdrop-arch`, `.d-rdrop-del`) onto the header archive and trash icon buttons.
   - Ensure dropping a session onto the header archive/trash icon works identically when count == 0 and when count > 0, and cleans up highlight classes on drag cancel/end.
4. **Popover (`.rfpop`) Positioning & Interaction:**
   - Ensure clicking the header archive or trash icon anchors `.rfpop` cleanly to the header icon button (handling viewport edge clamping and empty state cleanly when count == 0).
   - Ensure header icon clicks do not accidentally trigger worktree group collapse/expand or unintended parent click handlers (`stopPropagation` / target guard).
5. **Styling (`dashboard-rail.css` / related CSS):**
   - Compact borderless icon buttons sized harmoniously with `.rpwt` so `.wthd` / `.rws` headers stay single-row, non-wrapping, and clean in narrow rails, in both dark and light themes.
   - Clear hover, active/popover-open, muted count=0, and `.d-rdrop-arch` / `.d-rdrop-del` drag-over states.

## Verification
1. **Frontend / Node tests:**
   - Update/add unit tests covering `.wthd`/`.rws` header archive/trash rendering (always visible, no count text, count in tooltip, `.rfold` row absent, `.rended` preserved), `.rfpop` popover opening, and `rdLifeHit`/`rdLifeMark` DnD targeting when count == 0 and count > 0.
   - Rebuild/verify `agents-plugin-tool/frontend` if touched (`npm run verify` / relevant `node --test` suites).
2. **Remote Go & Chromium verification on `w5090`** (NEVER run `go test` / `go build` locally on Windows):
   - Recipe: `bash D:/sys_lock.sh remote w5090 run <who> 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
   - Run `go test -short ./internal/wsdashboard/... ./internal/wsi18n/...` + relevant Chromium browser tests (Playwright at `/tmp/shellredesign-pw/node_modules/playwright`, `$HOME/.cache/ms-playwright`) verifying header layout, popover, and DnD onto archive/trash header icons (including count=0) in both dark & light themes + `go build ./cmd/ws-mcp`.
   - Launch remote commands asynchronously and wait for completion notices — NEVER poll `exec.tail` or `sys_lock status` in a loop.
3. **Commit & handoff:**
   - Commit all changed files + this unchanged plan file via `ws/git.commit` on `impl/develop/worktree-header-archive-trash-icons` (NO `Co-Authored-By` trailer).
   - Keep worktree clean and retained; do NOT release worktree or merge into `develop`.
