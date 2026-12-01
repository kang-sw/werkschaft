# Brief: Lower Companion 3D Laptop Prop Slightly

## Outcome
Slightly lower the Companion's 3D laptop prop in `dashboard-companion-vrm-props.js` so the VRM model's lower torso/jacket no longer peeks out beneath the bottom edge of the laptop lid above the dashboard footer bar.

## Visual Reference
Inspect the owner's live screenshot directly before editing:
- `C:\Users\user\.cache\ws@kang-sw-devenv\dashboard\sessions\woundcrawlingpushyrush\inbox\attachments\4657a30e079b1453-1.png`

The screenshot shows a ~6–10px strip of the dark VRM torso peeking out under the bottom hinge edge of the 3D laptop lid right above the bottom footer bar (`홈 / 메모 2 / Werkschaft 설정 / UI 설정`).

## Target Files (inspect & update as needed)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-props.js`
- Related layout/projection/VRM files only if needed (`dashboard-companion-stage-layout.js`, `dashboard-companion-vrm.js`)
- Also check commits `ef4838064` and `f5a90979d` for recent rail-window bottom anchoring context.
- Focused Node / Go tests under `agents-plugin-tool/internal/wsdashboard/`

## Settled Decisions & Constraints
- `(64)=ok`: Adjust the 3D laptop prop's vertical placement (both typing-geometry solver and `screenBottomY` fallback paths as applicable) so the laptop's bottom edge sits flush with or slightly below the bottom of the companion slot above the footer bar, preventing the VRM model from poking out underneath.
- Preserve natural hand/keyboard positioning, lid sticker placement, automatic 3D-to-2D projected click hitbox (`dashboard-companion-stage-layout.js:225`), responsive rail slot heights (152–360px), and non-interference with `roam` mode or Rig Studio preview.
- Read matching manuals from `AGENTS.md` (`ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/frontend-typescript.md`).
- Preserve LF line endings in edited JS assets.
- Do NOT run local `go test` (AhnLab V3 false-positive). Run all Go/Node verification on `w5090`:
  `bash D:/sys_lock.sh remote w5090 run companion-laptop-lower 10 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/client-error-colonial' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
- Commit ONLY your work on `impl/develop/companion-laptop-lower` via `ws/git.commit` (`expected_branch: "impl/develop/companion-laptop-lower"`), with `## AI Context`.
- Do NOT merge and do NOT release the worktree. Return the `delegate-report` block with commit SHA, changed files, exact numeric offset delta, and exact `w5090` test output.
