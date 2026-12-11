# Plan: Fix Run 3 Test & Lifecycle Races (3 CI Failures)

## Objective
Fix the 3 intermittent CI test/lifecycle race failures observed in GHA Run `48680588029` (`release/0.55.6`):

1. **`agents-plugin-tool/internal/wsagent/codex_model_probe_test.go:463`** (`TestCodexModelProbeHandshakeAndWireContract`, `ubuntu-latest, lite`):
   - CI failure: `handshake methods = [initialize model/list initialized], want [initialize initialized model/list]`
   - Root cause: Production `codex_model_probe.go:378-420` sends `initialize` -> waits response -> `initialized` -> `model/list` strictly sequentially, and the child fake reads stdin sequentially (`codex_model_probe_test.go:80-152`). However, the fake event recorder opens a separate TCP connection per notification (`codex_model_probe_test.go:46-60`) and the test server accepts/records connections concurrently (`codex_model_probe_test.go:180-207`), allowing `model/list` to append to `events` before `initialized`.
   - Fix: Make the fake event recorder preserve strict child-side emission order (e.g., single persistent connection or child-side monotonic sequence number / serialized delivery). Do NOT alter production handshake code unless a real production bug is found.

2. **`agents-plugin-tool/internal/wsagent/agy_same_harness_test.go:296`** (`TestAgyParentedWorkerRecordWakesWithOrWithoutStamp`, `ubuntu-latest, mcp-wsagent-rest`):
   - CI failure: `agy_same_harness_test.go:296: no turn was sent` (after `15.08s`)
   - Root cause investigation & fix: Inspect `agents-plugin-tool/internal/wsagent/agy_same_harness_test.go:250-330`, `agents-plugin-tool/internal/wsagent/fake_test.go:300-350`, and related `wsagent` wakeup code in full. Check BOTH:
     - Whether `cp.reply("child done")` can race with child startup/event subscription or parent mail delivery barrier (see `conv.do` quiescence pattern in `lead_fake_test.go:1233-1242`).
     - Whether `pp.nextSent(t)` uses a fixed timeout that is too tight under `-race` + `t.Parallel()` or lacks an explicit delivery/turn barrier.
   - Fix the underlying synchronization race cleanly per `ai-docs/manuals/testing.md`.

3. **`agents-plugin-tool/cmd/ws-mcp/exec_locked_lifecycle_test.go:301`** (`TestHostedLockedStopAllDomains`, `windows-latest, ws-mcp-1`):
   - CI failure:
     `exec_locked_lifecycle_test.go:301: waiting for released lock lane: effective budget 15s (CI scale 3); last observed: {0 {  0 0 0 [] [] false} { <nil> 02354502-32c3-4400-8c06-1e5493e36979 1000000000000 held {9156 134414222928110090 6019ac8a-debe-11f1-aef6-3833c5d5ecc5 0 02354502-32c3-4400-8c06-1e5493e36979} 2 false 0 1 0 [0] false normal} 02354502-32c3-4400-8c06-1e5493e36979 1796948692831  unknown external build    true []}`
   - Root cause investigation & fix: Read `agents-plugin-tool/cmd/ws-mcp/exec_locked_lifecycle_test.go` around lines 180-320, `agents-plugin-tool/internal/wslockview/projector.go`, and `agents-plugin-tool/internal/wslock/domain_windows.go` (and `cmd/ws-mcp` lock stop / fencing paths) in full.
   - Note the observed state still shows `held` (holder PID `9156`) and `unknown external build`! Determine why after `StopAll` on Windows the lock/projector stays `held` with `unknown external build` for >15s:
     - Is `Untrack`/reaping not retried once the Windows Job drains or once the process exits, leaving a stale tracked/projected entry?
     - Or is `StopAll` / holder exit / `wslock` Windows fence release missing a cleanup or stale-owner reap step?
   - Fix the root cause cleanly (production cleanup/projector reap path if production-side, and/or deterministic barrier if test-side). Do NOT mask a real race by merely bumping the timeout!

## Required Manuals & Constraints
- Read before editing:
  - `ai-docs/manuals/testing.md` (event-driven sync, CI-aware bounded waits, AST timer debt)
  - `ai-docs/manuals/release-compatibility.md` (keep strictly T0 transparent)
- Keep all edits strictly within this pooled worktree on branch `impl/develop/fix-run3-test-lifecycle-races`.
- Do NOT touch files owned by the parallel Windows SQLite delegate (`commit_provenance*`, `wsdostate/*`, `wsmeta/*`, `runner_durable.go`, `pi_history_purge_test.go`, `quota_continuation_test.go`).
- Never pass `lane` to `ws/exec.locked`.

## Verification
- Targeted `go test -race -count=10` on:
  - `./internal/wsagent -run 'TestCodexModelProbeHandshakeAndWireContract|TestAgyParentedWorkerRecordWakesWithOrWithoutStamp'`
  - `./cmd/ws-mcp -run TestHostedLockedStopAllDomains`
  - `./internal/wslockview` and `./internal/wslock` (if touched)
- Cross-compile check for Windows (`GOOS=windows GOARCH=amd64 go test -c ./internal/wsagent ./cmd/ws-mcp ./internal/wslock ./internal/wslockview`, removing generated `.test.exe` binaries afterward).
- Commit cleanly on `impl/develop/fix-run3-test-lifecycle-races` using `ws/git.commit` with `## AI Context` (delete this plan file before committing / leave no untracked artifacts).
- Report commit SHA, changed files, root-cause/fix summary, and exact verification commands + pass/fail output.
