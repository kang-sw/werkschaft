# Document Unix fd-3 payload lock fencing `close_fds` limitation (S134-I2 / Decision (3027)=a)

## Outcome
Document the owner-accepted limitation of Unix fd-3 inherited payload-lock fencing in `agents-plugin-tool/cmd/ws-mcp/lock_remote_claim.go` (and in any nearby lock/exec doc if directly applicable) per Owner Decision `(3027)=a` (confirming prior Decision `(3551)`).

## Settled Constraints
- **Owner Decision `(3027)=a`:** Retain the existing Unix fd-3 inheritance fencing from Decision `(3551)` (`152e55b887` / `261211-feat-exec-locked-concurrent-incremental-ephemeral-promotion`) as a documented limitation; do NOT change locking behavior or redesign to PGID/watchdog fencing in this task.
- **Exact trap to document at the site (`agents-plugin-tool/cmd/ws-mcp/lock_remote_claim.go`):**
  - On Unix, the payload lock relies on child processes inheriting and keeping fd 3 open while running.
  - A backgrounded/daemonized or orphaned grandchild that closes inherited file descriptors (for example, Python `subprocess` default `close_fds=True`) and outlives the primary worker could continue writing to the shared incremental directory after the parent releases the payload lock.
  - Standard build/test children are reaped via process-group teardown on job exit, so this limitation only applies to detached/escaped processes that close fd 3; upgrading to PGID liveness or an independent lock watchdog is deferred to a future ticket if ever needed.
- **Scope:** Comment-only / doc-only change. Do NOT alter runtime Go behavior, function signatures, or tests (except running `go vet` / targeted `go test` on `./cmd/ws-mcp/...` to confirm compilation).
- **Commit:** Create one clean commit on `impl/develop/doc-s134-i2-close-fds-limit` (including this plan file per delegate-implementer rules, and `resolves: ["rename-prone-handstand"]` or leave `resolves` for the merge/follow-up commit—actually include `resolves: ["rename-prone-handstand"]` in `ws/git.commit` if supported, and clearly note `S134-I2` / `(3027)=a` in `## AI Context`).

## Verification
- Run `go vet ./cmd/ws-mcp/...` and `go test ./cmd/ws-mcp -run TestRemoteClaim` (or the narrowest matching test in `cmd/ws-mcp`) inside `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious`.
- Ensure `git status` is clean after committing on `impl/develop/doc-s134-i2-close-fds-limit`.

## Return Boundary
- Report the commit SHA, modified file paths, and verification output. Do not merge or release the worktree (lead owns worktree release and merge).
