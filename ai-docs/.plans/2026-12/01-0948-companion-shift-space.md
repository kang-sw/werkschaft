# Brief: Global `Shift+Space` Shortcut for Companion Chat

## Outcome
Implement a global `Shift+Space` keyboard shortcut across the Werkschaft dashboard (outer shell, active session iframe, whiteboard/doc-frame, settings modal iframe, and compact Companion Brain iframe) that toggles/opens the Companion chat window and focuses its composer input.

## Settled Decisions
- `(61)=a` Scope & input guards:
  - Match strictly `Shift+Space` (`(e.code === 'Space' || e.key === ' ') && e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey`).
  - Guard against `e.defaultPrevented`, `e.isComposing`, `e.keyCode === 229`, and typing/terminal targets (`<input>`, `<textarea>`, `<select>`, `contenteditable`, `.xterm`, `.tm-host`).
  - Call `e.preventDefault()` when matched so pressing `Shift+Space` does not scroll the page.
  - Ignore events from inactive/hidden session frames.
- `(62)=a` Open / Toggle / Pin behavior:
  - When Companion chat is **closed**: open it and focus its composer input (both legacy composer AND compact Brain iframe composer).
  - When Companion chat is **open and unpinned**: close it (toggling off, matching existing `Esc` behavior).
  - When Companion chat is **open and pinned**: keep it open and focus its composer input (matching `dashboard-companion-messenger-control.js:396` pin respect).
  - When Companion is disabled or unmounted: clean no-op without errors.

## Target Files (inspect & update as needed)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js`
- `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js`
- Compact Brain iframe focus receiver (e.g., `dashboard-composer-input.js` or `dashboard-shell-bridge.js`)
- Focused Node / Go tests under `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/`

## Constraints
- Read matching manuals from `AGENTS.md` (`ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`).
- Pure client-side shortcut + same-origin `postMessage` forwarding (T0 transparent).
- Preserve LF line endings in edited JS assets.
- Do NOT run local `go test` (AhnLab V3 false-positive). Run all Go/Node verification on `w5090`:
  `bash D:/sys_lock.sh remote w5090 run companion-shift-space 10 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/clergyman-lushly-election' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
- Commit ONLY your work on `impl/develop/companion-shift-space` via `ws/git.commit` (`expected_branch: "impl/develop/companion-shift-space"`), with `## AI Context` and **NO `Co-Authored-By` trailer**.
- Do NOT merge and do NOT release the worktree. Return the `delegate-report` block with commit SHA, changed files, and exact `w5090` test output.
