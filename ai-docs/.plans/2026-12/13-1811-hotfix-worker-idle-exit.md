# Plan: P0 Hotfix — Prompt Subagent/Worker Process Exit on Idle (`DefaultIdleTimeout` 600s -> 10s)

## Goal
Fix the P0 Windows process-accumulation incident (38 idle subagents lingering 10 minutes -> 213 OS processes + 12.7 GB RAM) by lowering the default worker/subagent idle timeout from 10 minutes (`600s`) to 10 seconds (`10s`) so finished subagent OS processes terminate promptly while preserving safe on-demand resume via `mailbox.send` (`--resume` / `thread/resume` / `session/resume`).

## Target Checkout & Branch
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy`
- Branch: `fix/develop/hotfix-worker-idle-exit` (branched off `develop` `e8772d9a420f`)

## Required Manuals (Read Before Editing)
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/shipped-surface-boundary.md`

## Settled Design & Constraints
1. **Worker default (`internal/wsagent/profile.go`):**
   - Change `DefaultIdleTimeout` from `600 * time.Second` to `10 * time.Second`.
   - Do **NOT** set to `0` (`0` means "never stop" in `armIdle` / `profile.go:117,304` and must keep its meaning for T0 compatibility).
   - Keep `DefaultLeadIdleTimeout = 900 * time.Second` unchanged (lead sessions already have the `hosted.lead_idle_timeout_seconds` knob and must not disconnect mid-thought).
   - Keep explicit per-profile `idle_timeout_seconds` overrides unchanged.
   - Update comments / schema description text that explicitly state "ten minutes" or "600" for the worker default (check `internal/wsagent/profile.go` and any sibling docs/comments under `agents-plugin-tool/internal/`).
2. **Verify no race or unintended breakage with 10s worker idle timeout:**
   - Inspect `runner_events.go` (`armIdle`, `finishEndedTurn`), `runner_conv.go` (`idleC`), `runner_events_process.go` (`idleNow`, `stopProcess`), and `runner_park.go` (`maybePark`) to verify that lowering `DefaultIdleTimeout` to `10s` does not conflict with any hardcoded test timer, bg-grace, compaction grace, or active-child/exec-job protection.
   - Check if any other worker idle default or hardcoded 600s/10m worker linger exists in `internal/wsagent/` or `internal/mcp/` (leave holder `--idle-grace=10m0s` untouched — it only retires *empty* holders).
3. **Tests:**
   - Search across `agents-plugin-tool/` for references to `DefaultIdleTimeout`, `600 * time.Second`, or `600` in worker idle tests (including `internal/wsagent/profile_test.go`, `internal/wsagent/lead_idle_timeout_test.go`, `internal/mcp/config_hosted_idle_timeout_test.go`, `sleep_idle_test.go`, `child_sleep_test.go`, `codex_sleep_test.go`, `worker_background_idle_test.go`).
   - Update assertions expecting the old 600s worker default to `10 * time.Second` (`DefaultIdleTimeout`) and ensure there is clear unit test coverage confirming:
     - Worker profile omitting `idle_timeout_seconds` resolves to `10s` (`DefaultIdleTimeout`),
     - Lead profile omitting `idle_timeout_seconds` still resolves to `900s` (`DefaultLeadIdleTimeout`),
     - Explicit `idle_timeout_seconds: 0` still means never-stop (T0 compatibility).
4. **Compatibility Tier:** T0 transparent (internal default constant value change only; no wire/config/manifest shape change).
5. **Scope Guard:** Keep the diff tightly focused on this hotfix. Do NOT modify unrelated packages or frontend assets.

## Verification (Remote `w5090` ONLY — NEVER run `go test` locally on Windows!)
Run via `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental")`:
1. `cd agents-plugin-tool && go vet ./internal/wsagent/... ./internal/mcp/...`
2. `cd agents-plugin-tool && GOMAXPROCS=6 go test -race -p 2 -parallel 4 -count=1 -run 'Idle|Sleep|Park|Profile|Revive|Wake' ./internal/wsagent/... ./internal/mcp/...`
3. `cd agents-plugin-tool && GOOS=windows GOARCH=amd64 go build ./cmd/ws-mcp` (and remove any built binary if created inside the tree, or build with `-o /dev/null`)

## Commit & Return Boundary
- Commit on `fix/develop/hotfix-worker-idle-exit` with a clear `## AI Context` explaining the Windows 213-process / 12.7 GB pileup root cause and T0 compatibility.
- **NO `Co-Authored-By:` trailer** (non-Claude worker).
- Do NOT merge into `develop`, do NOT push, do NOT reload the daemon.
- Return exact commit SHA, changed files, test commands + output counts, and any `dogfood_surprises:` if encountered.
