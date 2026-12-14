---
title: v0.55.8 3-OS CI 테스트 하네스 경합·Windows 샤드 예산 초과 및 실패 요약 절삭 수정
review:
  design: pending
  completeness: pending
---

# Fix 3-OS CI Test Harness Races, Windows Shard Timeout Budget, and Failing-Test Log Truncation

## Background

During `v0.55.7` Pre-Final-Gate CI (`ws-mcp-ci` Run `#49178675884`), forensic diagnosis of the non-product CI failures confirmed five reproducible test-harness and CI-infrastructure defects still present on `develop` that will block `v0.55.8` from clearing `ws-mcp-ci` green on Run 1:

1. **Desktop `macos-15-intel` test harness race (`agents-plugin-tool/desktop/test/runtime-harness.cjs`):**
   - `autoClock` schedules a 24-hop `setImmediate` countdown (`hop(left)`) whenever a timer is added while `pumping === false`, but `clearTimeout(id)` deletes from `queue` without cancelling the active `hop(left)` chain or resetting `pumping`. On slower `macos-15-intel` runners where async libuv I/O (`fs.promises.rm`, `readTarGz`) resolves right as a stale `hop(0)` fires, a newly armed `daemon-starter.cjs` `740_000` ms deadline timer is prematurely fired, returning `REPLACEMENT_FAILED`.
   - When `child.kill()` runs on timeout, `fakeChild` schedules `close(null, 'SIGTERM')` without cancelling or guarding its already-queued `setImmediate(async () => ...)` body. After test teardown deletes `userData/daemon-stages/`, the orphaned async callback reads `ws-mcp.metadata.json` and raises `unhandledRejection ENOENT`.
2. **Windows `wsconfig` `%TEMP%` churn test overflow (`agents-plugin-tool/internal/wsconfig/ram_snapshot_windows_test.go`):**
   - `TestRAMSnapshotSteadyReadsWithDirectoryChurn` spins an unbounded tight loop of `os.MkdirTemp` + `os.Remove` directly in `%TEMP%` concurrently with `TestRAMSnapshotSteadyReads`, which asserts strict `ModelAliases` pointer identity across 1000 hot reads (`ram_snapshot_test.go`).
   - Under an unthrottled spin-loop on Windows CI, `ReadDirectoryChangesW`'s 4 KiB parent watcher buffer (`watch_windows.go`) overflows (`n == 0`), triggering intentional fail-safe invalidation (`d.revision++`) and tripping the strict pointer-identity check even though normal non-overflowing sibling churn is correctly ignored.
3. **Windows Wave2d nested Job Object test assertion (`agents-plugin-tool/cmd/ws-mcp/lock_remote_wave2d_lifecycle_windows_test.go`):**
   - In `ModeRun` (`TestWave2dWindowsCPUAndLinksNormalLifecycle`), `startAnchor` nests `subJob` (whose limit flags are strictly `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) under `namedJob` (which enforces `JOB_OBJECT_LIMIT_AFFINITY`) and assigns the payload process to `subJob`.
   - The payload calls `windows.QueryInformationJobObject(0, ...)`, which on Windows queries only the process's innermost Job Object (`subJob`), always seeing `LimitFlags & JOB_OBJECT_LIMIT_AFFINITY == 0` and exiting `93`. Parent job affinity limits still apply to the process and are observable via `GetProcessAffinityMask`.
4. **Unscaled Windows CI timing in `TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival` (`agents-plugin-tool/cmd/ws-mcp/mailbox_heavy_test.go`):**
   - Unlike sibling heavy tests that use `wstestutil.Deadline`, this test hardcodes `--timeout 10s` and `elapsed > 5*time.Second` across cold subprocess startup + `DefaultWaitPoll` (`500ms`), flaking on loaded 2-vCPU Windows `-race` runners.
5. **CI shard failure log truncation & Windows `mcp` 840s shard timeout (`agents-plugin-tool/scripts/ci-test-shard.sh`, `.github/workflows/ws-mcp-ci.yml`):**
   - On failing batches and watchdog timeouts, `ci-test-shard.sh` (`supervise` and `run_test_batches`) and `.github/workflows/ws-mcp-ci.yml` (`Dump shard watchdog logs on failure`) print only `tail -n 120` and the last 20 `=== RUN` lines. With `-test.v` enabled, earlier `--- FAIL:`, `FAIL\t`, and `panic:` lines are truncated out of CI logs (tracked as `dogfood-ci-shard-log-truncation`).
   - Windows `mcp` currently splits across 4 shards (`mcp-0..3`) under an 840s `shard_budget`, causing `mcp-3` batch 7 to hit `rc=124` (840s timeout) on 2-vCPU Windows runners.

*(Note: `topic-reply-bar.test.cjs` already received `win.cancelAnimationFrame` on `develop` in `05c8fd283b`, and `TestTierBadgeRealLoaderRefreshAndOldWriterDeletion` / `TestPruneCacheIdentityRecheck` already use deterministic injected clocks with no sleep/wall-clock assertions; they are verified as regression checks rather than modified.)*

## Decisions

- **2026-12-14 10:23 KST owner approval & `dogfood-ci-shard-log-truncation` — Fix all five CI test/harness/shard defects ahead of `v0.55.8`:** Bundle these pure test-harness and CI-infrastructure fixes in one ticket so `v0.55.8` clears `ws-mcp-ci` green on Run 1 without touching production runtime behavior.
  - *Rejected:* Adding ad-hoc retries or skipping tests on CI (masks real regressions and leaves `ws-mcp-ci` flaky).
- **Test-harness and CI-only scope (no production behavior changes):**
  - Keep `wsdirwatch`'s `n == 0` fail-safe invalidation intact and keep `ram_snapshot_test.go`'s strict pointer-identity invariant intact; bound/pace the Windows churn generator in `ram_snapshot_windows_test.go` so it exercises non-overflowing sibling directory churn without intentionally overflowing the 4 KiB `ReadDirectoryChangesW` buffer.
  - Keep `wslock`'s nested `namedJob` -> `subJob` design intact; update `lock_remote_wave2d_lifecycle_windows_test.go` to check the process's effective CPU affinity via `GetProcessAffinityMask` in `ModeRun` while preserving `TestWave2dWindowsProbeCPUCap` (which runs directly in the single `namedJob`).
  - Expand `windows-latest` `mcp` CI matrix shards from 4 (`mcp-0..3`, args `mcp 0..3 4`) to 6 (`mcp-0..5`, args `mcp 0..5 6`) in `.github/workflows/ws-mcp-ci.yml`.
- **Compatibility Tier (T0 — patch-allowed):** Test files, CI shard shell helper, and GitHub Actions CI matrix workflow only. Zero cross-version runtime, MCP, store, or manifest changes.

## Constraints

- **Implementation conventions:** Read and obey `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/performance.md` before editing.
- **No `TestTestwaitRatchet` regression:** Do not add banned bare `time.Sleep` testwait debt in Go tests (`go test -run TestTestwaitRatchet ./internal/wstestutil/` must pass).
- **Go 1.23.0 & macOS Bash 3.2 compatibility:** Do not introduce Go 1.24+ APIs (e.g. `t.Context()`) or bash 4+ syntax (e.g. `declare -A`, `mapfile`, `wait -n`) in `agents-plugin-tool/scripts/ci-test-shard.sh`.
- **Disjoint scope:** Do not edit `cmd/ws-mcp/lock.go`, `internal/wslock/*`, `internal/wscred/*`, `internal/wsagent/*`, or `internal/wscompact/*` (owned by sibling tickets).

## Phases

### Phase 1: Fix desktop runtime-harness, Windows wsconfig/Wave2d/mailbox_heavy tests, and CI shard summary/matrix

#### Intended Behavior

1. **Desktop `runtime-harness.cjs` (`agents-plugin-tool/desktop/test/runtime-harness.cjs`):**
   - Fix `autoClock` so clearing the last queued timer cancels/invalidates any in-flight `hop(left)` countdown (e.g., via a generation counter and clearing `pumping = false` when `queue.size === 0`), preventing stale countdowns from immediately firing newly armed timers on slower runners.
   - Fix `fakeChild` so `child.kill()` marks the fake child killed/aborted and prevents or guards the queued `setImmediate(async () => ...)` callback from executing `behave(...)` after kill/teardown (eliminating orphaned `unhandledRejection ENOENT`).
   - Add targeted unit test coverage in `agents-plugin-tool/desktop/test/` reproducing both the stale-`hop` timer race and the post-`kill` `fakeChild` cancellation.
2. **Windows `wsconfig` churn test (`agents-plugin-tool/internal/wsconfig/ram_snapshot_windows_test.go`):**
   - Pace or bound `TestRAMSnapshotSteadyReadsWithDirectoryChurn` so sibling `churn-*` directory create/remove activity exercises `wsdirwatch`'s `%TEMP%` ancestor ignore path without flooding/overflowing the 4 KiB `ReadDirectoryChangesW` buffer, while keeping `TestRAMSnapshotSteadyReads(t)`'s strict pointer-identity and zero-I/O assertions completely untouched and keeping `TestTestwaitRatchet` green.
3. **Windows Wave2d CPU affinity verification (`agents-plugin-tool/cmd/ws-mcp/lock_remote_wave2d_lifecycle_windows_test.go`):**
   - In `ModeRun` (`TestWave2dWindowsCPUAndLinksNormalLifecycle`), verify the effective CPU affinity restriction on the payload process via `GetProcessAffinityMask` (confirming the process affinity mask is a non-zero subset matching the requested capped mask rather than querying `subJob` via `QueryInformationJobObject(0, ...)`). Preserve `TestWave2dWindowsProbeCPUCap` and all existing link/lifecycle assertions.
4. **`mailbox_heavy_test.go` CI budget scaling (`agents-plugin-tool/cmd/ws-mcp/mailbox_heavy_test.go`):**
   - Replace the unscaled `--timeout 10s` and `elapsed > 5*time.Second` cap in `TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival` with `wstestutil.Deadline` / CI-scaled durations consistent with sibling tests in the same file, keeping arrival-responsiveness assertions meaningful without flaking under loaded Windows `-race` CI.
5. **CI shard failure diagnostics & Windows `mcp` shard expansion (`agents-plugin-tool/scripts/ci-test-shard.sh`, `.github/workflows/ws-mcp-ci.yml`):**
   - In `ci-test-shard.sh` (`supervise` watchdog output and `run_test_batches` failure output) and `.github/workflows/ws-mcp-ci.yml` (`Dump shard watchdog logs on failure`), print a bounded failure summary extracting matching `^--- FAIL:`, `^FAIL\t`, `^panic:`, and `^fatal error:` lines (plus brief context where useful) before `tail -n 120` so failing tests are never hidden by `-test.v` logs. Keep `ci-test-shard.sh` strictly bash 3.2 compatible (`bash -n`).
   - In `.github/workflows/ws-mcp-ci.yml`, expand `windows-latest` `mcp` shards from 4 (`mcp-0..3`, args `mcp 0..3 4`) to 6 (`mcp-0..5`, args `mcp 0..5 6`).

#### Verification

- `bash -n agents-plugin-tool/scripts/ci-test-shard.sh` passes, plus a focused smoke check confirming `ci-test-shard.sh` surfaces `--- FAIL:` / `panic:` lines even when followed by >150 trailing lines.
- `node --test agents-plugin-tool/desktop/test/runtime-manager.test.cjs agents-plugin-tool/desktop/test/shell-runtime.test.cjs` (and any new harness test) passes on macOS.
- `go test -count=1 -run 'TestTopicReplyBarContract|TestTierBadgeRealLoaderRefreshAndOldWriterDeletion' ./internal/wsdashboard/` passes on macOS.
- `go vet ./cmd/ws-mcp/... ./internal/wsconfig/...` and `GOOS=windows go vet ./cmd/ws-mcp/... ./internal/wsconfig/...` pass with 0 warnings.
- `go test -run TestTestwaitRatchet ./internal/wstestutil/` passes.
- Native Windows verification on ThinkPad (`ai-docs/manuals/local-machine-context.local.md`) passes:
  - `go test -race -count=1 -run TestRAMSnapshotSteadyReadsWithDirectoryChurn ./internal/wsconfig/`
  - `go test -race -count=1 -run 'TestWave2dWindows|TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival|TestPruneCacheIdentityRecheck' ./cmd/ws-mcp/`
