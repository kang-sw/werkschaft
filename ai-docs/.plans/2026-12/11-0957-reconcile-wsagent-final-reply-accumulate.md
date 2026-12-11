# Plan: Reconcile `impl/develop/fix-wsagent-final-reply-accumulate` with `develop`

## Objective
Resolve the single-file merge conflict between `impl/develop/fix-wsagent-final-reply-accumulate` (`5cdc478c596d5797a5c839a3abcf573d9e7ef834`) and `develop` (assigned target OID: `d8ab761734dade104c7ebb24b336b32a33c4200f`).

- **Branch:** `impl/develop/fix-wsagent-final-reply-accumulate`
- **Target branch:** `develop`
- **Assigned target OID:** `d8ab761734dade104c7ebb24b336b32a33c4200f`
- **Conflict file:** `agents-plugin-tool/internal/wsagent/runner_events.go`

## Instructions
1. Merge `develop` (`d8ab761734dade104c7ebb24b336b32a33c4200f`) into `impl/develop/fix-wsagent-final-reply-accumulate` inside `/Users/kang-sw/.ws-worktrees/devenv/agent-zesty-refocus`.
   - Before merging, confirm `git rev-parse develop` matches `d8ab761734dade104c7ebb24b336b32a33c4200f`. If it moved, report the observed OID and stop without guessing.
2. Resolve the conflict in `agents-plugin-tool/internal/wsagent/runner_events.go`, preserving BOTH:
   - `develop`'s recent telemetry / context-bar event changes (from `bulge-nacho-front` / `261210-feat-context-bar-morph-and-scoped-telemetry`), AND
   - This branch's `(3529)=a` multi-Final `c.reply` accumulation fix (`conv.accumulateFinalReply`).
3. Verify carefully from `agents-plugin-tool/`:
   - `go test -race -count=1 ./internal/wsagent -run 'TestFinalReply|TestAccumulateFinalReply|TestRunnerEvent|TestContextUsage|TestTelemetry'` (plus check all test names in `runner_final_reply_test.go` and run them explicitly with `-race -count=3`).
   - Run `go test -race ./internal/wsagent/...` via `ws/exec.locked` (without `lane`) if quick, or run all relevant `runner_events` / `runner_final_reply` / telemetry tests + `go test -c ./internal/wsagent`.
   - Verify `git diff --check` is clean and `git -c merge.directoryRenames=false merge-tree --write-tree d8ab761734dade104c7ebb24b336b32a33c4200f HEAD` succeeds cleanly.
4. Remove this plan file (keep working tree clean) and commit the merge resolution on `impl/develop/fix-wsagent-final-reply-accumulate` (standard git merge commit with `## AI Context` explaining both sides preserved).
5. Report: repaired branch tip SHA, verified target OID (`d8ab761734dade104c7ebb24b336b32a33c4200f`), conflict resolution summary, and verification results.
