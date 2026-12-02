# Plan: Supervisor Stage 1 & EphemeralPool Timeout Structural Fix ((2008)=a)

## Goal
Implement owner-approved `(2008)=a` in `agents-plugin-tool/internal/wsagent/` (and any closely coupled supervisor/ephemeral pool files) to eliminate the self-reinforcing `60.0s` `supervisor-stage1` timeout spiral across all harnesses:

1. **Split pool queue/startup timeout from `runTurn` inference timeout (`ephemeral_pool.go`)**:
   - Currently `EphemeralPool.Execute` creates a single `callCtx` with `req.Timeout` (e.g., 60s from `supervisor.go:33,322`) right at entry (`ephemeral_pool.go:421,472-529`), so `slot.gate.acquire` queueing + `PureOneShot` reset + cold-start/ACP handshake consume the bulk of `req.Timeout` (e.g., 38.4s), starving `runTurn` (only 21.6s left).
   - Separate the budgets cleanly:
     - Respect caller `ctx` cancellation at all times.
     - Apply a dedicated bounded budget for queue wait + slot start/reset (`slot.gate.acquire` + `startSlot`/`resetOrRestart`), and apply `req.Timeout` specifically to `runTurn` inference once the slot is ready (`EphemeralStatusRunning`).
     - Keep observability accurate (`created_at`, `started_at`, `ended_at`, status, error attribution distinguishing queue/start timeout vs turn timeout if helpful without breaking existing schema/T0 compatibility).
2. **Preserve warm slots on `runTurn` timeout via `Interrupt()` + `Reset()` (`ephemeral_pool.go`)**:
   - Currently `runTurn` timeout (`ephemeral_pool.go:559-582`) unconditionally destroys the live warm backend process and deletes `stateDir`, forcing the next caller through cleanup wait + full cold start (30–40s).
   - On `runTurn` timeout (or cancellation while running): attempt bounded `proc.Interrupt()` followed by `resetOrRestart` / `Reset()` (or backend session reset) while holding `slot.gate` in the cleanup/reclaim path. If interrupt + reset succeeds cleanly within a short bounded timeout, retain the warm process in the slot for reuse! Fall back to `proc.Close()` + `os.RemoveAll(stateDir)` only when interrupt/reset fails, times out, or the process exited/errored.
   - Ensure no leaked goroutines, no double-release of `slot.gate`, and safe cleanup under pool shutdown (`Close()`).
3. **Eliminate the 15-minute silent blackout on Stage 1 failure/timeout (`supervisor.go`)**:
   - Currently `superviseGate` stamps `c.sup.lastCheck = now` BEFORE Stage 1 executes (`supervisor.go:264`), so a transient timeout or error logs once and silently skips supervising that worker for a full 15 minutes (`supervisor.go:301-326`).
   - Change the failure/timeout path so transient Stage 1 failures/timeouts use a short bounded retry backoff (instead of locking out supervision for the full 15m healthy-check cooldown), while preserving the full cooldown on successful checks and avoiding tight retry loops if a backend is persistently down (e.g., short exponential or bounded backoff capped at the normal cooldown, reset on success).
4. **Prevent `superviseTick` thundering-herd fanout (`supervisor.go`)**:
   - Currently `superviseTick` (5m cadence, `supervisor.go:196-218`) fans out Stage 1 goroutines simultaneously for all overdue workers, piling them behind the single per-key FIFO `slot.gate`.
   - Serialize or stagger Stage 1 dispatches cleanly (e.g., bounded concurrency / single-flight queue or staggered dispatch per tick) so multiple overdue workers do not stampede the same ephemeral slot simultaneously while still progressing all due workers promptly and respecting daemon shutdown context.

## Constraints & Conventions
- Read `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/release-compatibility.md` before editing Go code/tests.
- Compatibility tier: **T0** (internal pool/supervisor timing & lifecycle behavior; no wire/MCP/store schema breaks).
- Follow `ai-docs/manuals/testing.md`: event-driven synchronization (channels/fakes), NO `time.Sleep` for synchronization in tests, bounded waits.
- **Remote verification ONLY on w5090** (never run `go test` locally — local fake binaries trip AhnLab V3):
  `bash D:/sys_lock.sh remote w5090 run supervisor-stage1-timeout 25 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\degrease-unadvised-nutcase' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
- Do NOT poll `ws/exec.tail` or `sys_lock status` in a loop — wait passively for completion notices.
- Non-Claude worker (`codex.large`): NO `Co-Authored-By` trailer in commits.
- Keep scope strictly to `(2008)=a` — do NOT implement `agy` custom `--agent` / `excludeDefaultComponents` stripping (that was option (b), explicitly not chosen).

## Verification
- Targeted unit & race tests on w5090 covering:
  1. Queue/startup delay consuming >50% of `req.Timeout` does NOT starve `runTurn` of its full `req.Timeout` budget; queue/start timeout still bounds hung startup/queueing.
  2. `runTurn` timeout attempts `Interrupt()` + `Reset()` and reuses the warm process on success; falls back to full teardown (`Close()` + `stateDir` removal) when `Interrupt()` or `Reset()` fails/times out.
  3. Stage 1 transient timeout/error does NOT impose the full 15m `lastCheck` blackout; retries after short bounded backoff and resets backoff on success.
  4. `superviseTick` with multiple overdue workers serializes/staggers Stage 1 calls instead of stampeding the slot concurrently.
- Run `go test -race ./internal/wsagent/...` and `go test -short ./internal/wsagent/... ./internal/mcp/...` (after regenerating embedded assets if needed) + `go build ./...` on w5090.
- Commit cleanly on `impl/develop/supervisor-stage1-timeout` via `ws/git.commit` (`expected_branch: "impl/develop/supervisor-stage1-timeout"`). Do NOT release the worktree and do NOT merge into `develop`.
