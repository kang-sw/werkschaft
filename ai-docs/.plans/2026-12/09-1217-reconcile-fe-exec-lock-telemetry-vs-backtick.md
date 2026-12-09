# Plan: Reconcile `impl/develop/fe-exec-lock-telemetry-preview` against `develop @ bc91e2a4be`

## Context & Assignment
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\flyaway-fifteen-judgingly`
- **Branch:** `impl/develop/fe-exec-lock-telemetry-preview` (current HEAD `1d810ef8d842ce5611fa7d123e00216ab935d83d`)
- **Assigned Target Branch & OID:** `develop` @ `bc91e2a4beeedb4257aa893768715b6076774472`
- **Conflict Paths (from `ws/git.merge_plan`):**
  1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js`
  2. `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs`
- **Semantic Overlap Path to Verify:**
  - `agents-plugin-tool/internal/wsdashboard/testdata/locks-timeline.browser.cjs`

## Required Outcome
1. Confirm `git rev-parse develop` equals `bc91e2a4beeedb4257aa893768715b6076774472` (if `develop` moved, stop and report the observed OID without guessing).
2. Merge `develop` (`bc91e2a4beeedb4257aa893768715b6076774472`) into `impl/develop/fe-exec-lock-telemetry-preview` and resolve both conflict files cleanly so **100% of both features are preserved**:
   - **`72a2e6fd2d` (`exec-lock-backtick-shortcut`):** backtick (`` ` ``) shortcut toggling Execution Locks modal when focus is outside editable elements, including `.centries` sandboxed iframe forwarding to shell with `convoFrameAllowed` and activation gating.
   - **`1d810ef8d8` (`exec-lock-resource-telemetry` T0 production FE):** compact slot telemetry (`35% · 0.24G · 15.2kop/s`), 2x-height 24h graph, `15m|1h|6h|24h` presets, T0 graceful `—` degradation on 404/500/empty/malformed JSON, zero mock/banner code.
3. Inspect `agents-plugin-tool/internal/wsdashboard/testdata/locks-timeline.browser.cjs` for any semantic interaction between the shortcut tests and telemetry DOM/assertions; adjust only if needed to keep both suites passing.
4. Keep edits strictly scoped to the conflict/overlap files (and any minimal test adjustment directly required by the merge).

## Verification
- **NEVER run `go test` locally on Windows** (AhnLab V3 rule).
- Run `w5090` targeted verification via `ws/exec.locked`:
  - `profile: "w5090"`, `lane: "parallel"`, `sync_dirs: ["agents-plugin-tool"]`, `sync_mode: "incremental"`
  - `cmd`:
    ```bash
    export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH
    export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright
    export PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright
    cd agents-plugin-tool && go test -count=1 -v ./internal/wsdashboard -run "Test(FrontendLocksNodeSuite|LocksTimelineBrowser|LocksTimelineShortcutBrowser|DocFrame)" && GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard/...
    ```
  - Verify `-v` output shows **0 FAIL / 0 SKIP** across all 4 test groups (`TestFrontendLocksNodeSuite`, `TestLocksTimelineBrowser`, `TestLocksTimelineShortcutBrowser`, `TestDocFrame`) and `go vet` exits 0.
- Check `git diff --check` exits 0.

## Commit & Return Boundary
- Commit the merge resolution on `impl/develop/fe-exec-lock-telemetry-preview` (NO `Co-Authored-By` trailer — Codex worker).
- Do NOT merge into `develop`, push to remote, release the worktree, or reload the daemon.
- Return to `id:eaterybotanicalsnifffreeness` with: observed `develop` OID, repaired branch HEAD SHA, brief conflict/overlap resolution summary, and exact verification commands + PASS/FAIL/SKIP counts.
