# Delegate Plan: Resolve Sweep #83 Important Findings (IMP-1..IMP-7)

## Branch & Worktree
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\eastcoast-manpower-irritate`
- Branch: `impl/develop/fix-sweep-83-important` (based on `develop @ fed3cf882ee`)

## Source Findings
Read the complete Sweep #83 findings report before editing:
`C:\Users\user\.cache\ws@kang-sw-devenv\proj\de04b4ac\review-paths\a0709849-01-findings.md`

## Required Manuals (Read Before Editing Matching Paths)
- `ai-docs/manuals/frontend-typescript.md` (`frontend/src/remote-chat/ui-chat.ts`, generated assets)
- `ai-docs/manuals/config-settings-ui.md` (`internal/mcp/config_tuning_catalog.go`)
- `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/rsrc/review-config.md`)
- `ai-docs/manuals/testing.md` (Go & Chromium tests)

## Targets (All 7 Important Findings)
1. **IMP-1** (`agents-plugin-tool/frontend/src/remote-chat/ui-chat.ts:207`, followup `unreached-agreeable-thirteen`):
   - Fix focus-stealing regression: after Room Info is opened once from the More menu, DM refreshes must not keep moving focus back to the More button while the user is typing.
   - Rebuild generated frontend bundle(s) per `frontend-typescript.md` and add/update a unit test covering this exact focus regression.
2. **IMP-2** (`agents-plugin-tool/internal/wsdashboard/assets/cards-view-state.js:91`, followup `approve-lifter-passenger`):
   - Fix board-repaint terminal resize regression: stop running terminal resize / fit timer / layout measurement / activating unopened terminals on every board repaint; only refit when card/terminal visibility or geometry actually changes (matching the finding in `a0709849-01-findings.md`). Add/update a focused test.
3. **IMP-3** (`agents-plugin-tool/internal/wsdashboard/assets/hud.browser.cjs:249`, followup `scariness-onscreen-constable`):
   - Update the HUD browser test assertion to match the new 1-rect ring geometry (was expecting 3 ring rects) and verify the Chromium test passes with `-v` (0 FAIL / 0 SKIP).
4. **IMP-4** (`agents-plugin-tool/internal/mcp/config_tuning_catalog.go:377`, followup `armory-culinary-unmoving`):
   - Update the `review_phase` setting description/catalog text (and any pinned test wording + `config-settings-ui.md` mirrors/translations if affected) so it accurately describes the current review setup.
5. **IMP-5** (`agents-plugin-wsflow/rsrc/review-config.md`, followup `automatic-debtor-overrule`):
   - Remove the obsolete `## Deep Review` section prompt/template from the shipped config playbook (and check any mirrored copies / tests per `wsflow-mirroring.md`).
6. **IMP-6** (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-worktree-actions.js:327-332`):
   - Fix Sleep Idle dialog last-activity timestamps never displaying (format/register them with the new tick code per `a0709849-01-findings.md`) and add/update test coverage.
7. **IMP-7** (`agents-plugin-tool/cmd/ws-mcp/dashboard_mini.go:70`, `dashboard_mini_test.go:336,501`):
   - Fix the mini catalog's event-driven refresh filter so real runner/agent events refresh the catalog instead of being dropped, and update `dashboard_mini_test.go` to test realistic event payloads instead of fictional parentless states.

## Strict Scope Boundary (Zero Overlap with Concurrent Wave A)
- Do NOT edit any files in `internal/wswhiteboard/`, `whiteboard_stores.go`, `whiteboard_nudges.go`, `dashboard_sessions_sweep.go`, `internal/wsstate/`, `internal/wsconfig/`, `internal/wsauditstore/`, `internal/wsagent/`, `internal/wsinbox/`, `internal/wsdevassets/`, or `dev_assets*`.
- Leave `ai-docs/.plans/` untracked/uncommitted (only commit code/docs/test changes).

## Verification (w5090 Only — NEVER run `go test` locally on Windows)
- Run targeted verification on `w5090`:
  ```bash
  D:/sys_lock.sh remote w5090 parallel-run sweep83-fix 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/eastcoast-manpower-irritate' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; ...'
  ```
- Verify:
  - Frontend build (`npm run build` / esbuild) + frontend tests for `remote-chat` (`ui-chat`) + check generated assets are up to date (`go test` generated asset drift test if present).
  - `go test -v` on `agents-plugin-tool/cmd/ws-mcp` (mini catalog tests), `agents-plugin-tool/internal/mcp` (config tuning catalog + rsrc/mirroring tests), and `agents-plugin-tool/internal/wsdashboard` (HUD browser test + Sleep Idle / cards-view-state tests), confirming 0 FAIL / 0 SKIP in `-v` output.
  - Check `agents-plugin-wsflow` mirroring/schema tests (`wspackage` / `wsdoc` / `mcp` tests).

## Commit Discipline
- Commit cleanly on `impl/develop/fix-sweep-83-important` via `ws/git.commit` with:
  - `resolves`: `["unreached-agreeable-thirteen", "approve-lifter-passenger", "scariness-onscreen-constable", "armory-culinary-unmoving", "automatic-debtor-overrule"]`
  - Clear `## AI Context` explaining each of IMP-1..IMP-7 and verification results.
  - NO `Co-Authored-By` trailer.
