# Brief: Fix 2 Flaky Tests from v0.55.7 CI Run 2 (48719886859)

## Context & Goal
`ws-mcp-ci.yml` Run 2 (`48719886859`) on `release/0.55.7` passed all 14 previously fixed tests, leaving 2 test-only concurrency/isolation flakes:
1. `TestMiniUnavailableAndStateHasZeroFileOperations` (`internal/wsagent/mini_assistant_test.go:461`: `metadata reads touched files: 2` in `ubuntu-latest, lite`).
2. `TestFileWatchNewEventWinsBlockedStat/false` (`internal/wsdashboard/fs_watch_hub_test.go:457`: `unexpected change` in `windows-latest, wsdashboard-2`).

Land clean, **test-only** fixes in ONE logical commit on `impl/develop/fix-v0557-ci-run2-flakes` so it can be merged onto `develop` and cherry-picked cleanly onto `release/0.55.7`.

## Required Manuals & Constraints
- Read `ai-docs/manuals/testing.md` BEFORE editing any Go tests.
- **Test-only scope:** Do NOT edit production code. If you discover a genuine production bug, stop and report instead of changing production files.
- **No push/merge/branch switching.** Work exclusively in `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious` on `impl/develop/fix-v0557-ci-run2-flakes`.
- **Exec lock discipline:** `ws/exec.locked` has NO `lane` parameter — never pass `lane`. Use `ws/exec.shell` for fast targeted `go test -run ...` commands.
- Keep the plan file unchanged as required by the worker contract.

## Exact Fixes Required

### 1. `TestMiniUnavailableAndStateHasZeroFileOperations` (`agents-plugin-tool/internal/wsagent/mini_assistant_test.go`)
- Inspect `mini_assistant_test.go:430-465` and compare with the exact subprocess-isolation precedent in `agents-plugin-tool/internal/mcp/whiteboard_audit_version_test.go:79-97` (`TestAlarmBoardSnapshotNoActivityIO`).
- Because `wsstate.FileIOCounters()` is process-global and cumulative, surviving/background runner goroutines from sibling `wsagent` tests can increment it during this test.
- Run the exact regression body of `TestMiniUnavailableAndStateHasZeroFileOperations` inside a fresh isolated test subprocess (propagating child failures verbatim and preserving every zero-file-I/O and state assertion intact — do NOT weaken the guard!).
- Ensure any subprocess helper passes `TestWindowsTestStaticGuards` (no raw `filepath.EvalSymlinks(t.TempDir())`, clean Windows compatibility).

### 2. `TestFileWatchNewEventWinsBlockedStat` (`agents-plugin-tool/internal/wsdashboard/fs_watch_hub_test.go`)
- Inspect `fs_watch_hub_test.go:400-470`, `fs_watch_hub.go:180-250`, and the fake clock helper (`daemon_guide_test.go:24-84`).
- In the `false` subtest, the test starts a blocked `burst` in a goroutine, polls internal `e.changed`/`e.debounce` without waiting for the fresh-stat/rescheduled-debounce completion boundary, and installs fake timers without an explicit quiescence/cleanup boundary before making negative channel assertions after advancing the fake clock. Under Windows scheduling, a superseded/rescheduled callback or event can land after the observation window and trigger `unexpected change`.
- Fix the test per `ai-docs/manuals/testing.md` (event-driven synchronization, bounded CI-aware waits, no `time.Sleep` hacks): synchronize deterministically on the fresh-stat / callback boundary and explicitly quiesce/drain pending fake timers before negative assertions, while preserving the test's exact behavioral contract for both `true` and `false` subtests (verifying that a new event winning a blocked stat emits a change when `true` and emits NO spurious change when `false`).

## Verification (Mandatory Before Commit)
Run inside `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious/agents-plugin-tool` with `CI=1`:
1. `CI=1 go test -race -count=5 -run '^TestMiniUnavailableAndStateHasZeroFileOperations$' ./internal/wsagent`
2. `CI=1 go test -race -count=20 -run '^TestFileWatchNewEventWinsBlockedStat$' ./internal/wsdashboard`
3. `CI=1 go test -count=1 -run '^TestFileWatch' ./internal/wsdashboard`
4. `CI=1 go test -count=1 ./internal/wstestutil` (verify `TestWindowsTestStaticGuards` still passes!)
5. `go vet ./internal/wsagent ./internal/wsdashboard` and `GOOS=windows go vet ./internal/wsagent ./internal/wsdashboard`
6. Commit in ONE logical commit on `impl/develop/fix-v0557-ci-run2-flakes` with `## AI Context`, verify `git status --short` is clean, and report commit SHA, changed files, and exact verification results.
