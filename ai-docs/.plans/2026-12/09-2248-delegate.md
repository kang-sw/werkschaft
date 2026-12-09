# Plan: Fix `exec.list` Remote `TerminalWake` -> `"queued"` Regression, Post-`ControlStart` SSH-Loss Wake, and Remote-Status Disk Refresh (`performance.md` Rule 6)

## Goal
Fix three closely related in-memory lock-status reconciliation bugs on `exec.list` for remote `exec.locked` jobs (pure T0 internal fix; zero wire/schema/per-call-SSH changes):

1. **Prevent post-`TerminalWake` regression to `"queued"` during controller teardown** (`agents-plugin-tool/internal/wslockview/projector.go` + `agents-plugin-tool/internal/execjob/hosted_lock.go`):
   - **Root cause:** When a remote controller sends a terminal wake (`"released"` or `"canceled"`), `wslockview` excludes the attempt from `RemoteProfile.Attempts` (`if !TerminalWake(w.Event)` at `internal/wslockview/remote.go:147-149`), causing `Projector.Status` / `Projector.CachedStatus` (`internal/wslockview/projector.go:304-310`) to return `"", 0`. While `ws-mcp lock` finishes draining pipes/transfers before `wsholder` delivers `exit`, `v.Terminal()` is still `false`, so `Hosted.lockView` (`internal/execjob/hosted_lock.go:292-298`) falls back to `v.LockState = "queued"` (`queue_position: 0`).
   - **Required fix:**
     - Keep `RemoteProfile.Attempts` in `Snapshot` clean (do NOT re-introduce finished attempts into active `Attempts` lists shown in lock modals/HUD).
     - In `Projector.cachedStatus` / `Status` (or `remoteState` lookup when `domain` is still tracked in `p.own` and has a terminal wake in `p.wakes`), return `"done", 0` for `"released"` and `"stopped", 0` for `"canceled"` (check all `TerminalWake` event values in `internal/wslockview/` so none are missed!) instead of returning `"", 0`.
     - Verify `Hosted.lockView` (`hosted_lock.go:292-304`) preserves `"done"` / `"stopped"` cleanly without resetting to `"queued"`.

2. **Emit terminal wake on post-`ControlStart` SSH loss / `ControlError`** (`agents-plugin-tool/cmd/ws-mcp/lock_remote_controller.go`):
   - **Root cause:** The deferred terminal wake (`lock_remote_controller.go:83-95`) only runs `if !remoteStarted && !cleanupReported`. If SSH drops (`lost()`) or `ControlError` fires after `ControlStart` (`*deps.RemoteStarted = true`), `wakes.close()` closes without sending `"canceled"`, leaving the last non-terminal wake (`queued`/`syncing`/`running`/`fetching`) stuck in `Projector` until `ws-mcp lock` finishes pipe/transfer teardown and exits.
   - **Required fix:**
     - Read `lock_remote_controller.go` carefully around `wakes`, `cleanupReported`, `remoteStarted`, `lost()`, and `ControlError` / exit handling.
     - Ensure that on post-`ControlStart` SSH drop (`lost()`) or `ControlError` teardown paths, `wakes.finish("canceled", ...)` (or the controller's idempotent terminal-wake helper) is emitted before `wakes.close()`, without duplicating or overwriting an already-sent terminal wake (`"released"` or `"canceled"`).

3. **Eliminate redundant local disk `p.refresh()` on `exec.list` for remote jobs (`performance.md` Rule 6)** (`agents-plugin-tool/internal/wslockview/projector.go` and/or `agents-plugin-tool/internal/execjob/hosted_lock.go`):
   - **Root cause:** `Hosted.lockView` (`hosted_lock.go:294`) calls `Projector.Status(domain)`, which unconditionally runs `p.refresh()` (`Seek` + `ReadDir` on `p.root` and `l.Snapshot` on every local lane dir at `projector.go:292-297, 370-403`) on every `exec.list` call with a non-terminal locked job — even when the job is remote (state lives purely in `p.own` + `p.wakes` in RAM!).
   - **Required fix:**
     - Check whether `Hosted.lockView` can safely use `CachedStatus` (matching `summaryLockView` in `hosted_lock_hud.go:16-19`) across existing `internal/execjob` and `internal/wslockview` tests, OR if local lock tests rely on `Status` refreshing local lanes on demand, make `Projector.Status(domain)` check under lock whether `domain` is a remote tracked entry (`p.own[domain].Profile != ""`) and return its in-memory status WITHOUT calling `p.refresh()`! (Prefer whichever keeps 100% of existing local lock tests deterministic while guaranteeing zero disk `refresh()` / zero SSH for remote jobs on `exec.list`.)
     - Add focused unit tests proving:
       - A tracked remote job that receives terminal wake `"released"` reports `"done"` (never `"queued"`), and `"canceled"` reports `"stopped"` (never `"queued"`), while `Snapshot().Remote` active `Attempts` still excludes finished attempts.
       - `Projector.Status` for a remote domain performs zero `refresh()` / local lane disk scans.
       - Post-`ControlStart` SSH drop / `ControlError` in `lock_remote_controller.go` emits a `"canceled"` wake idempotently before closing `wakes` (and does not overwrite an earlier `"released"` wake).

## Constraints & Guardrails
- Read `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md` before editing.
- **NEVER run `go test` locally on Windows** (AhnLab V3 rule). Run ALL Go vet/test commands remotely on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite"|"parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
  `export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
- Work strictly inside `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment` on branch `impl/develop/fix-exec-list-terminal-wake-and-remote-status-io`.
- Keep this plan file immutable once written.
- **Zero edits after final gate passes.**
- Commit via `ws/git.commit` with `## AI Context` and **NO `Co-Authored-By` trailer** (non-Claude worker rule).

## Final Verification Gate (w5090 `lite` or `parallel`, zero edits after)
1. `go vet ./internal/wslockview/... ./internal/execjob/... ./cmd/ws-mcp/...`
2. `GOOS=windows go vet ./internal/wslockview/... ./internal/execjob/... ./cmd/ws-mcp/...`
3. `go test -race -count=1 ./internal/wslockview/...`
4. `go test -race -count=1 ./internal/execjob/...`
5. `go test -race -count=1 -run 'TestLockRemoteController|TestRemoteController|TestLockRemote' ./cmd/ws-mcp` (plus any new test names added in `cmd/ws-mcp`)

## Return Format
Report `status: done` (or `blocked`), commit SHA(s), changed files, verbatim final gate output, and any `dogfood_surprises:`.
