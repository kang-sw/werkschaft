---
title: v0.55.8 3-OS CI 테스트 하네스 경합·Windows 샤드 예산 초과 및 실패 요약 절삭 수정
review:
  design: pending
  completeness: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e380beadbda8abbb
sage-review-completeness-reviewed: e380beadbda8abbb
completed: 2026-12-14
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
  - Keep `wsdirwatch`'s `n == 0` fail-safe invalidation intact and keep `ram_snapshot_test.go`'s strict pointer-identity invariant intact; bound the Windows churn generator in `ram_snapshot_windows_test.go` (by count; see below) so it exercises non-overflowing sibling directory churn without intentionally overflowing the 4 KiB `ReadDirectoryChangesW` buffer.
  - Keep `wslock`'s nested `namedJob` -> `subJob` design intact; update `lock_remote_wave2d_lifecycle_windows_test.go` to check the process's effective CPU affinity via `GetProcessAffinityMask` so `ModeRun` passes while `TestWave2dWindowsProbeCPUCap` (which runs directly in the single `namedJob`) keeps passing (shared payload; see below).
  - Expand `windows-latest` `mcp` CI matrix shards from 4 (`mcp-0..3`, args `mcp 0..3 4`) to 6 (`mcp-0..5`, args `mcp 0..5 6`) in `.github/workflows/ws-mcp-ci.yml`.
- **Desktop `autoClock` fix closes the I/O race, not only the stale chain (technical, design review):** Restart the full `HOPS` countdown on every `setTimeout` (no partial in-flight chain may fire a newly armed timer) AND hold timer firing while harness-tracked `fakeChild` `behave(...)` work is still pending, over a generation-counter/`pumping`-reset fix alone — a fresh 24-hop window is microseconds of wall time, so real libuv/thread-pool I/O in `behave` (`fs.promises.rm`, `readTarGz`) can still outlast it on slow runners.
  - *Rejected:* Generation counter + `pumping = false` on empty queue only (narrows but does not close the race).
- **`fakeChild` suppresses a post-kill rejection from an in-flight `behave` (technical, design review):** Catch the rejection inside the queued async body and drop it once the child is killed/closed (report it only while the child is alive), over a pre-call `if (child.killed) return` guard — `behave` starts the turn after spawn, long before a timeout kill, so the ENOENT comes from an already-running `behave`.
- **Churn generator bounded by count, not by time (technical, design review):** Cap the total create+remove burst to a deterministic small count (about 16 pairs or fewer; each pair is ~2 records of ~44 bytes against the 4 KiB parent buffer at `wsdirwatch/watch_windows.go:233`) while keeping the `changes > 0` check, over sleep/ticker pacing — time pacing is limited by `TestTestwaitRatchet` and can still overflow when the watcher goroutine is starved under `-race` on 2 vCPUs.
- **Wave2d: one shared payload check via `GetProcessAffinityMask` (technical, completeness + design review):** The `wave2d-cpu-links-payload` `init()` (`lock_remote_wave2d_lifecycle_windows_test.go#L18-L38`) is shared by `TestWave2dWindowsCPUAndLinksNormalLifecycle` and `TestWave2dWindowsProbeCPUCap`; replace its `QueryInformationJobObject(0, ...)` check with `GetProcessAffinityMask(current process)` asserting a non-zero process mask with exactly one bit set (both tests request `MaxCPUCount = 1`) that is a subset of the system mask, over a second mode-specific payload — the job's affinity is applied to the process in both the single-job probe and the nested run shape, so one effective-affinity check covers both.
- **Compatibility Tier (T0 — patch-allowed):** Test files, CI shard shell helper, and GitHub Actions CI matrix workflow only. Zero cross-version runtime, MCP, store, or manifest changes.

## Constraints

- **Implementation conventions:** Read and obey `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/performance.md` before editing.
- **No `TestTestwaitRatchet` regression:** Do not add banned bare `time.Sleep` testwait debt in Go tests (`go test -run TestTestwaitRatchet ./internal/wstestutil/` must pass).
- **Go 1.23.0 & macOS Bash 3.2 compatibility:** Do not introduce Go 1.24+ APIs (e.g. `t.Context()`) or bash 4+ syntax (e.g. `declare -A`, `mapfile`, `wait -n`) in `agents-plugin-tool/scripts/ci-test-shard.sh`.
- **Disjoint scope:** Do not edit `cmd/ws-mcp/lock.go`, `internal/wslock/*`, `internal/wscred/*`, `internal/wsagent/*`, or `internal/wscompact/*` (owned by sibling tickets).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/wsconfig/)

## Prior Decisions

- 261213-refactor-test-cycle-wave1-quick-wins (2026-12-14, Result): "Only test files, `scripts/ci-test-shard.sh`, and two repo-local manuals changed (T0/n/a). Production code is unchanged" — bearing: supports
- 6ace277003 (2026-12-13, commit): "Step 3 now runs generate + --check once and passes CI_TEST_SHARD_PREPARED_ASSETS=1 so the shard runs only confirm the assets exist (ci-test-shard.sh:57-74). Standalone shard invocations still regenerate" — bearing: constrains
- 619af86006 (2026-12-11, commit): "test(ci): fix v0.55.7 Run 5 retention assertion and close ci-test-shard watchdog escape paths" (touches ws-mcp-ci.yml, ci-test-shard.sh, test_ci_test_shard.py, ci_contract_test.go) — bearing: constrains
- 793a3e8085 (2026-12-11, commit): "Retain shard logs through failure/cancellation and add an 18-minute step timeout plus a two-minute diagnostic dump below the 25-minute job bound." — bearing: constrains
- 3775c82b12 (2026-12-11, commit): "The plan deliberately scopes this work to the Windows permission-store replace race and wsagent CI shard resilience." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | runtime-harness.cjs, ram_snapshot_windows_test.go, lock_remote_wave2d_lifecycle_windows_test.go, mailbox_heavy_test.go, ci-test-shard.sh, ws-mcp-ci.yml, ci_contract_test.go, test_ci_test_shard.py |
| scope.surface | internal | test files, shard script, CI workflow only; no exported symbol |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | new-files | new desktop harness test under agents-plugin-tool/desktop/test/ plus existing Go tests edited; ci_contract_test.go and test_ci_test_shard.py may pin shard matrix/script text |
| complexity.reuse_points | confirmed | wstestutil.Deadline already used in mailbox_heavy_test.go:49,153 |
| complexity.side_effect_risk | moderate | shard script change affects every CI shard; matrix change affects verdict job and windows_shard input |
| risk.correctness | moderate | async timer and child-kill ordering in the fake harness is subtle |
| risk.fit | moderate | 4-way mcp split pinned in ws-mcp-ci.yml windows_shard options (L54-57), ci-test-shard.sh verify spec (L572, L598), and ci_contract_test.go:463; all named in Phase 1 item 5 |
| risk.test | high | Windows-only tests cannot be verified on macOS; only GOOS=windows vet locally |
| risk.security_or_contract | low | test and CI scripts only, no runtime surface; T0 |

## Phases

### Phase 1: Fix desktop runtime-harness, Windows wsconfig/Wave2d/mailbox_heavy tests, and CI shard summary/matrix

#### Intended Behavior

1. **Desktop `runtime-harness.cjs` (`agents-plugin-tool/desktop/test/runtime-harness.cjs`):**
   - Fix `autoClock` (`runtime-harness.cjs#L24-L48`) per Decisions: every `setTimeout` restarts the full `HOPS` countdown (a partially elapsed in-flight chain never fires a newly armed timer), and timers do not fire while harness-tracked `fakeChild` `behave(...)` work is pending (e.g., `fakeChild` registers its in-flight `behave` promise with the clock and the countdown restarts after it settles). The starter deadline is `STARTER_TIMEOUT_MS` (740 s) in `agents-plugin-tool/desktop/electron/daemon-launch.cjs#L9`, armed by `daemon-starter.cjs#L44` at launch. Any `behave` that itself awaits a fake-clock timer must not be gated (no deadlock); confirm existing `behave` callbacks before choosing the tracking scope.
   - Fix `fakeChild` (`runtime-harness.cjs#L77-L103`) per Decisions: the queued async body catches a rejection from an in-flight `behave(...)` and drops it once the child is killed or closed (still surfacing it while the child is alive), eliminating the orphaned `unhandledRejection ENOENT` after teardown.
   - Add targeted unit test coverage in `agents-plugin-tool/desktop/test/` reproducing (a) a deadline armed, then real async I/O in `behave` slower than `HOPS` immediates — the deadline must not fire first, (b) a timer armed mid-chain — it must get a full countdown, and (c) post-`kill` `behave` rejection suppression.
2. **Windows `wsconfig` churn test (`agents-plugin-tool/internal/wsconfig/ram_snapshot_windows_test.go`):**
   - Bound `TestRAMSnapshotSteadyReadsWithDirectoryChurn` (`ram_snapshot_windows_test.go#L23-L42`) by a deterministic total count of `churn-*` create/remove pairs (per Decisions, about 16 or fewer) so sibling activity in `filepath.Dir(CanonicalTempDir(t))` (the per-test parent folder, not `%TEMP%` itself) exercises `wsdirwatch`'s ancestor ignore path without overflowing the 4 KiB `ReadDirectoryChangesW` buffer, keeping the existing `changes > 0` check, while keeping `TestRAMSnapshotSteadyReads(t)`'s strict pointer-identity and zero-I/O assertions completely untouched and keeping `TestTestwaitRatchet` green.
3. **Windows Wave2d CPU affinity verification (`agents-plugin-tool/cmd/ws-mcp/lock_remote_wave2d_lifecycle_windows_test.go`):**
   - In the shared `wave2d-cpu-links-payload` `init()` (`#L18-L38`, used by both `TestWave2dWindowsCPUAndLinksNormalLifecycle` in `ModeRun` and `TestWave2dWindowsProbeCPUCap` in `ModeProbe`), replace the `QueryInformationJobObject(0, ...)` check with `GetProcessAffinityMask` on the current process: the process mask must be non-zero, have exactly one bit set (both tests request `MaxCPUCount = 1`), and be a subset of the system mask; keep exit code `93` for a missing cap. Both tests and all existing link/lifecycle assertions must keep passing.
4. **`mailbox_heavy_test.go` CI budget scaling (`agents-plugin-tool/cmd/ws-mcp/mailbox_heavy_test.go`):**
   - Replace the unscaled `--timeout 10s` and `elapsed > 5*time.Second` cap in `TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival` with `wstestutil.Deadline` / CI-scaled durations consistent with sibling tests in the same file, keeping arrival-responsiveness assertions meaningful without flaking under loaded Windows `-race` CI.
5. **CI shard failure diagnostics & Windows `mcp` shard expansion (`agents-plugin-tool/scripts/ci-test-shard.sh`, `.github/workflows/ws-mcp-ci.yml`):**
   - In `ci-test-shard.sh` (`supervise` watchdog output and `run_test_batches` failure output) and `.github/workflows/ws-mcp-ci.yml` (`Dump shard watchdog logs on failure`), print a bounded failure summary extracting matching `^--- FAIL:`, `^FAIL\t`, `^panic:`, and `^fatal error:` lines (plus brief context where useful) before `tail -n 120` so failing tests are never hidden by `-test.v` logs. Keep `ci-test-shard.sh` strictly bash 3.2 compatible (`bash -n`).
   - In `.github/workflows/ws-mcp-ci.yml`, expand `windows-latest` `mcp` shards from 4 (`mcp-0..3`, args `mcp 0..3 4`) to 6 (`mcp-0..5`, args `mcp 0..5 6`). Matrix rows live at `.github/workflows/ws-mcp-ci.yml#L96-L99`; the `windows_shard` dispatch input options list `mcp-0..mcp-3` at `.github/workflows/ws-mcp-ci.yml#L54-L57` and must be expanded to `mcp-0..mcp-5` as well.
   - Update the two contract pins of the 4-way Windows `mcp` split in the same change: the `ci-test-shard.sh` verify-mode test-partition spec `"./internal/mcp:4"` (`agents-plugin-tool/scripts/ci-test-shard.sh#L572`) and its `OK:` summary text (`mcp/4`, `#L598`) become `:6` / `mcp/6` (the contract test only checks the `OK: full:` prefix at `ci_contract_test.go#L427`, so the text change is safe); the expected Windows `full_matrix` shard list in `TestCITestShardSelection` (`agents-plugin-tool/internal/wsrsrc/ci_contract_test.go#L463`, `"mcp 0 4".."mcp 3 4"`) becomes `"mcp 0 6".."mcp 5 6"`. The selector-only `run("mcp", index, "4", ...)` cases at `ci_contract_test.go#L203,L268` exercise generic index/count selection and need no change.
   - Cover the new failure-summary output with a case in `agents-plugin-tool/scripts/test_ci_test_shard.py` (failing batch whose `--- FAIL:` / `panic:` line precedes >150 trailing lines). The existing `test_watchdog` assertion (`test_ci_test_shard.py#L156`) must still see `=== RUN TestHung` after the summary is added.

#### Verification

Run `node --test` and `python3` commands from the repository root; run `go`, `go vet`, and `bash scripts/ci-test-shard.sh` commands from `agents-plugin-tool/`.

- `bash -n agents-plugin-tool/scripts/ci-test-shard.sh` passes, and `python3 agents-plugin-tool/scripts/test_ci_test_shard.py` (including the new case confirming `--- FAIL:` / `panic:` lines surface even when followed by >150 trailing lines) passes.
- `go test -count=1 -run TestCITestShardSelection ./internal/wsrsrc/` passes with the 6-shard Windows `mcp` matrix, and `bash scripts/ci-test-shard.sh verify` (run from `agents-plugin-tool/`) reports `mcp/6` with zero gaps and zero duplicates.
- `node --test agents-plugin-tool/desktop/test/runtime-manager.test.cjs agents-plugin-tool/desktop/test/shell-runtime.test.cjs` (and any new harness test) passes on macOS.
- `go test -count=1 -run 'TestTopicReplyBarContract|TestTierBadgeRealLoaderRefreshAndOldWriterDeletion' ./internal/wsdashboard/` passes on macOS.
- `go vet ./cmd/ws-mcp/... ./internal/wsconfig/...` and `GOOS=windows go vet ./cmd/ws-mcp/... ./internal/wsconfig/...` pass with 0 warnings.
- `go test -run TestTestwaitRatchet ./internal/wstestutil/` passes.
- Native Windows verification on ThinkPad (`ai-docs/manuals/local-machine-context.local.md` — gitignored machine-local manual via `.gitignore:13` `ai-docs/**/*.local.md`; present in the main checkout, not in pooled worktrees) passes:
  - `go test -race -count=1 -run TestRAMSnapshotSteadyReadsWithDirectoryChurn ./internal/wsconfig/`
  - `go test -race -count=1 -run 'TestWave2dWindows|TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival|TestPruneCacheIdentityRecheck' ./cmd/ws-mcp/`

### Result (11208a5de5) - 2026-12-14

Landed in `678858d054..11208a5de5` (test/CI only, T0; no production code changed):

- `c8f1d7d314` desktop: `runtime-harness.cjs` `autoClock` restarts a full `HOPS` countdown on every `setTimeout` (generation counter; stale chains stop) and holds firing while module-registered `fakeChild` `behave` work is in flight (registry released on behave settle or child close; a `settledEpoch` re-check restarts the countdown when behave settles mid-chain). `fakeChild` drops a `behave` rejection once the child is killed/closed and rethrows it while alive. New `runtime-harness.test.cjs` (6 tests) covers deadline-vs-real-I/O, mid-chain full countdown, `{hang:true}` deadline kill, and post-kill rejection suppression; all failed against the old harness. Rule: a `behave` must never await a fake-clock timer (audited: no current caller does).
- `1863e27292` Go: `ram_snapshot_windows_test.go` churn bounded to 16 create/remove pairs, started only after the ancestor-parented watcher arms (channel hook on `startConfigWatch`, no sleeps); Wave2d payload uses `kernel32!GetProcessAffinityMask` (LazyDLL; `x/sys/windows` v0.30.0 lacks a wrapper) asserting a one-bit, non-zero, subset-of-system mask (exit 93 kept); `mailbox_heavy_test.go` uses `wstestutil.Deadline(t, 5s)` with `--timeout` = 2x remaining budget and a child-kill cleanup.
- `11208a5de5` CI: `ci-test-shard.sh` `print_failure_summary` (awk, 60-line cap, `--- FAIL:`/`FAIL\t`/`panic:`/`fatal error:` with 5 context lines after panics, CRLF-safe, bash 3.2) printed before `tail -n 120` in `supervise` and `run_test_batches`; same summary in the `ws-mcp-ci.yml` watchdog dump; Windows `mcp` 4->6 shards (matrix, `windows_shard` options, verify spec `:6`/`mcp/6`, `TestCITestShardSelection`, `ai-docs/manuals/ws-mcp.md` pin); 3 new `test_ci_test_shard.py` cases.

Verification:

- `node --test` runtime-harness + runtime-manager/shell-runtime/daemon-launch/runtime-fetch/daemon-lifecycle/daemon-connect/daemon-endpoint: pass 3/3 runs each.
- `bash -n` (and `/bin/bash -n`) ci-test-shard.sh: ok; `python3 agents-plugin-tool/scripts/test_ci_test_shard.py`: 18 tests OK; `bash scripts/ci-test-shard.sh verify`: `mcp/6` with zero gaps and zero duplicates; `TestCITestShardSelection` and sibling `TestCI*` contract tests in `./internal/wsrsrc/`: ok; workflow YAML parses.
- `go test -run 'TestTopicReplyBarContract|TestTierBadgeRealLoaderRefreshAndOldWriterDeletion' ./internal/wsdashboard/`: ok.
- `go vet` and `GOOS=windows go vet` (with and without `-tags heavy`) `./cmd/ws-mcp/... ./internal/wsconfig/...`: 0 warnings; `TestTestwaitRatchet`: ok.
- Native Windows (ThinkPad, go1.26.2, temporary portable MinGW for `-race`, removed afterwards): `go test -race -count=1 -run TestRAMSnapshotSteadyReadsWithDirectoryChurn ./internal/wsconfig/` PASS; `go test -tags heavy -race -count=1 -run 'TestWave2dWindows|TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival|TestPruneCacheIdentityRecheck' ./cmd/ws-mcp/`: both Wave2d tests and the mailbox test PASS; `TestPruneCacheIdentityRecheck/replacement` FAILS deterministically (also without `-race`).

Unresolved (out of scope, pre-existing, untouched here): `TestPruneCacheIdentityRecheck/replacement` fails natively on Windows (the replacement cache `data` is pruned). Likely production cause: `cmd/ws-mcp/lock_remote_prune.go:500` `os.SameFile(e.info, info)` on `Lstat` results; Go on Windows loads file IDs lazily by path at `SameFile` time, so a renamed-and-replaced directory compares equal. Needs a production fix ticket; may also affect `windows-latest` CI (CI uses the go.mod 1.23 toolchain; the host used go1.26.2).

Review (lite): code-review-lite and code-review-performance:medium both clean; Minor only (churn overlap is best-effort after the first pair; the shared 60-line cap can crowd out a late `panic:`; single-CPU hosts make the affinity check vacuous; module-global behave registry; duplicate summary on watchdog rc=124).
