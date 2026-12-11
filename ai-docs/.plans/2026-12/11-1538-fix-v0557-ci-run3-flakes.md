# Brief: Fix 2 Flaky Tests from v0.55.7 CI Run 3 (48726591518)

## Context & Goal
`ws-mcp-ci.yml` Run 3 (`48726591518`) on `release/0.55.7` passed 28/30 jobs (all 16 prior fixes + all `wsagent`/`wsdashboard`/`mcp` shards), leaving 2 test-only timing/assertion flakes:
1. `TestRootEscalationRunnerLiveNonceAndTimeout/timeout` (`internal/wsagent/runner_approval_fold_test.go:159`: `one-shot answer mutated conversation record` in `ubuntu-latest, lite`).
2. `TestMemStoreHeldRingDoesNotStallOtherRootsOrRepeatTheWait` (`internal/wsmailbox/memstore_test.go:627`: `another root's call took 4.496667s behind the held ring's open` in `windows-latest, rest-0`).

Land clean, **test-only** fixes in ONE logical commit on `impl/develop/fix-v0557-ci-run3-flakes` so it can be merged onto `develop` and cherry-picked cleanly onto `release/0.55.7`.

## Required Manuals & Constraints
- Read `ai-docs/manuals/testing.md` BEFORE modifying any Go tests.
- **Test-only scope:** Do NOT modify production code. If you discover a genuine production bug, stop and report instead of editing production files.
- **No push/merge/branch switching.** Work exclusively in `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious` on `impl/develop/fix-v0557-ci-run3-flakes`.
- **Exec lock discipline:** `ws/exec.locked` has NO `lane` parameter — never pass `lane`. Use `ws/exec.shell` for fast targeted `go test -run ...` runs.
- Keep the plan file unchanged as required by the worker contract.

## Exact Fixes Required

### 1. `TestRootEscalationRunnerLiveNonceAndTimeout` (`agents-plugin-tool/internal/wsagent/runner_approval_fold_test.go`)
- Inspect `runner_approval_fold_test.go:100-175`, `lead_fake_test.go:1227-1242`, and `runner_events.go:794-798`.
- Currently `rootBefore`/`childBefore` are captured at lines 125–128 before async startup/idle lifecycle writes (e.g. `LastActiveAt`) have settled after `rootFoldFixture` and pending-escalation publication.
- Wait for startup/pending-escalation quiescence (or capture `rootBefore`/`childBefore` immediately before the approval answer/timeout step once startup/idle writes have settled, following `lead_fake_test.go:1227-1242`'s guidance).
- Also enhance the equality assertion at lines 158–159 so any mismatch prints the exact differing fields (`rootBefore` vs `rootAfter`, `childBefore` vs `childAfter`) instead of only a generic string.
- Preserve the full regression contract: prove that neither one-shot approval answers nor approval timeout mutate the durable root or child conversation record.

### 2. `TestMemStoreHeldRingDoesNotStallOtherRootsOrRepeatTheWait` (`agents-plugin-tool/internal/wsmailbox/memstore_test.go`)
- Inspect `memstore_test.go:595-650` and `memstore.go:206-232, 265-309`.
- Currently the test sleeps `100ms` (line 620) without proving the held root reached its blocking open state, then asserts wall-clock `time.Since < 500ms` (line 627) and `< 200ms` (line 637), which flakes under Windows CI scheduler/filesystem load (`4.496667s`).
- Replace raw `time.Sleep` and wall-clock `time.Since` thresholds with deterministic event-driven synchronization per `ai-docs/manuals/testing.md`:
  1. Wait deterministically (bounded wait) until the held root actually has an active in-flight `opening` entry whose `done` channel is still open (proving the held ring open is blocked on the file lock).
  2. While the held ring's file lock is STILL held AND its `opening.done` channel is STILL open, run `other.send` and verify it completes (and verify the held root's `opening.done` is STILL unclosed when `other.send` returns — proving `other.send` did not wait behind the held ring's open!).
  3. Similarly verify the second call on `other` (or after held open failure/retry, check exact original test intent at lines 629–645!) completes deterministically without repeating the held-ring wait, without brittle `200ms`/`500ms` wall-clock assertions.
  4. Assert the held-open error separately once released/timed out, preserving every behavioral invariant of the original test!

## Verification (Mandatory Before Commit)
Run inside `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious/agents-plugin-tool` with `CI=1`:
1. `CI=1 go test -race -count=10 -run '^TestRootEscalationRunnerLiveNonceAndTimeout$' ./internal/wsagent`
2. `CI=1 go test -race -count=10 -run '^TestMemStoreHeldRingDoesNotStallOtherRootsOrRepeatTheWait$' ./internal/wsmailbox`
3. `CI=1 go test -count=1 ./internal/wsmailbox`
4. `CI=1 go test -count=1 ./internal/wstestutil` (verify `TestWindowsTestStaticGuards` passes!)
5. `go vet ./internal/wsagent ./internal/wsmailbox` and `GOOS=windows go vet ./internal/wsagent ./internal/wsmailbox`
6. Commit in ONE logical commit on `impl/develop/fix-v0557-ci-run3-flakes` with `## AI Context`, verify `git status --short` is clean, and report the commit SHA, changed files, and verification results.
