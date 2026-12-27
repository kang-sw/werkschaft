---
title: "테스트: cmd/ws-mcp 테스트가 남기는 좀비 프로세스 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 74ec802a777a5a8a
sage-review-completeness-reviewed: 74ec802a777a5a8a
promoted: 2026-12-27
completed: 2026-12-27
---

# Tests in cmd/ws-mcp leave the test binary as a child subreaper

## Background

A full `go test ./cmd/ws-mcp` run on Linux (`wsl-build`) fails on `TestThreeProcessLiveGuard` and `TestThreeProcessStandaloneSelectionRejected`. Both pass when run alone, and macOS is clean. The failure is the same at `c351addab6` and at `ed6e53ca2f` (merged as `d4169fc8cf`), so it predates the whiteboard hygiene work.

Evidence from the `c351addab6` log (read on 2026-12-27, log since deleted):

- 164 distinct leftover PIDs, all with the test binary itself as parent. They are zombies, not running processes; most are named `ws-mcp.test`, others `go`, `python3`, `rsync` and `ws-mcp`.
- The end-of-package check says the same: "post-suite zombie audit: 164 leaked direct child(ren) reaped unowned" (`cmd/ws-mcp/main_test.go:141`). That check fails the package by itself, so repairing only the two red tests would not turn it green.

Likely cause, found by reading the code and NOT reproduced yet:

- `startRemoteProbeTree` (`cmd/ws-mcp/lock_remote_probe_linux.go:21`) calls `wslock.InitializeSupervisor`, which sets `PR_SET_CHILD_SUBREAPER` on the calling process (`internal/wslock/domain_linux.go:46`). In production the caller is a separate worker process.
- Some tests call it inside the test binary through `directProbe` (`lock_remote_probe_helpers_test.go:93`), and nothing switches it off again. From then on the test binary adopts every orphaned grandchild of later tests and nobody waits for them.
- The three-process audit counts each zombie as an unexpected resident (`three_process_guard_test.go:864`).
- Tests that turn it on: `TestRemoteGuardProbeInFlightFencesImmediately` (`lock_remote_guard_probe_test.go:41`), `TestRemoteGuardGlobProbeWatcherErrorsThenMatch` (`:74`), and the `directProbe` callers at `lock_remote_probe_linux_test.go:30` and `:102`. Verified by static call-graph trace at HEAD `f5ade41063`: the in-process worker call at `lock_remote_guard_runtime_test.go#L23-L60` (`directGuardWorker`) does **not** reach `startRemoteProbeTree` / `InitializeSupervisor` (`TestRemoteGuardPreflightAllModes` sends `ModeProbe` at `:82`, but its guard matches and returns at `lock_remote_worker.go#L174-L184` before `runRemoteProbe` at `:186`; no other in-process `lockRemoteWorker*` test sends a `ModeProbe` start). On Linux, those four `directProbe` tests are the only in-process `cmd/ws-mcp` tests reaching `PR_SET_CHILD_SUBREAPER`.
- Grounded fixture constraint: `remoteProbeDeps` (`lock_remote_probe_worker.go#L22-L30`) injects in-process Go fakes (`Guard` lister/clock, `CPUClock`, `DeadlineClock`, `Sampler`) that the four tests drive directly from the test goroutine (`clock.step`, `advanceTimers`, atomic/store state). Splitting only `directProbe` across a process boundary cannot carry those Go fakes; isolating each test case (or subtest) via test-binary re-exec (`-test.run=^...$` + child-mode env marker, matching existing patterns in `lock_unix_test.go#L64`, `daemon_start_serve_test.go#L77,#L293`, `exec_locked_lifecycle_test.go#L53`) keeps `remoteProbeDeps` in-process inside the short-lived child while keeping `PR_SET_CHILD_SUBREAPER` off the parent test binary.

Paths are under `agents-plugin-tool/`.

## Decisions

Technical items settled by the lead under the Owner's standing low-risk autonomy.

- (8591) Isolate each `directProbe` test in a child test-binary subprocess (`-test.run` + child-mode env marker, keeping `remoteProbeDeps` Go fakes in-process inside the short-lived child). Matches how production calls `InitializeSupervisor` in a separate worker process and cannot leak `PR_SET_CHILD_SUBREAPER` into parallel or later tests.
  Rejected: restoring `PR_SET_CHILD_SUBREAPER` in `t.Cleanup` and reaping adopted children, because the cleanup variant still races with tests running in parallel.
- (8592) Confirm the leak cause first on Linux (a full `go test -count=1 ./cmd/ws-mcp` run with the four `directProbe` tests skipped must report far fewer leaks, or none, in `post-suite zombie audit`) before changing test isolation code, because the cause was derived from static reading and has not been reproduced yet.
  Rejected: changing code straight away without first confirming the leak source.
- Compatibility tier: **T0** (test-only isolation in `cmd/ws-mcp`; no production code, API, or store surface change).

## Constraints

- Test isolation only: production behavior of the remote probe and of `InitializeSupervisor` stays as it is.
- Do not relax the three-process audit or the post-suite zombie audit; they found a real leak in the test setup.
- **Linux host prerequisite:** Phase 1 starts only when a Linux host (`wsl-build`) is available, because the confirmation skip-run per `(8592)` comes first and only Linux can give it (note: `wsl-build` is currently closed during quiet hours by Owner order).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 6064c8085e (2026-12-19, commit): "startRemotePrune replaces Process.Release with one asynchronous cmd.Wait whose sync.WaitGroup Add precedes the goroutine launch; TestMain joins those expected waiters only after m.Run" — bearing: constrains
- 196077345b (2026-12-19, commit): "Only Darwin and Linux execute the post-suite audit. Keep the original suite status elsewhere without printing an unmeasured zero." — bearing: supports
- ead95d303f (2026-12-14, commit): "TestHolderPTYDashboardProductionWiring previously spawned coreID and tore down without waiting for coreID to finish TestMain... under a Linux PR_SET_CHILD_SUBREAPER" — bearing: supports
- 261204-bug-go-test-orphan-holders-and-tmpdir-leak (2026-12-26, ticket): "Test-binary helper re-execs skip the sweep through the inherited PID marker WSTESTUTIL_SUITE_HOME_SWEPT_BY." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/cmd/ws-mcp/{lock_remote_probe_helpers_test.go,lock_remote_guard_probe_test.go,lock_remote_probe_linux_test.go}` |
| scope.surface | internal | `cmd/ws-mcp` test files only; production `lock_remote_probe_linux.go` and `internal/wslock/domain_linux.go` stay unchanged |
| scope.new_public_symbol | no | Test-only package `main` helpers |
| scope.new_type_contract | no | No protocol, API, or durable-store contract change |
| scope.test_surface | existing | Existing four `directProbe` tests, `TestThreeProcessLiveGuard`, `TestThreeProcessStandaloneSelectionRejected`, and `main_test.go` zombie audit |
| complexity.reuse_points | confirmed | Existing `-test.run` child-reexec patterns (`lock_unix_test.go#L64`, `daemon_start_serve_test.go#L77,#L293`, `exec_locked_lifecycle_test.go#L53`, `werk_exec_replacement_test.go#L513-L525`) and `WSTESTUTIL_SUITE_HOME_SWEPT_BY` |
| complexity.side_effect_risk | low | Linux-only test-process isolation; production supervisor and probe code untouched |
| risk.correctness | moderate | Must confirm the leak cause on Linux first and preserve real probe-tree fencing inside the isolated child process without leaking unowned children |
| risk.fit | low | Follows established `-test.run` child-reexec test-isolation pattern in `cmd/ws-mcp` |
| risk.test | moderate | Linux-only reproduction and full-package verification must wait for a Linux host (`wsl-build`) |
| risk.security_or_contract | low | Test-only isolation; no production contract, credential, or compatibility surface touched |

## Phases

### Phase 1: Confirm the leak source and isolate the probe tests

1. **Confirm per (8592) on Linux first** (no isolation code changes before this check): run `go test -count=1 ./cmd/ws-mcp` on Linux with the four `directProbe` tests skipped. A sharp drop confirms the `directProbe` subreaper cause; if any leaked direct children remain in `post-suite zombie audit`, identify and record the remaining leak source in this ticket before changing isolation code.
2. **Isolate the four Linux `directProbe` tests per (8591):**
   - Re-exec each affected test case/subtest in a child test-binary subprocess (`-test.run=^...$` + child-mode env marker, keeping `remoteProbeDeps` Go fakes in-process inside the short-lived child).
   - Require positive proof that the child actually ran and passed the target test (e.g., `-test.v` with an exact `--- PASS:` line or completion marker, rejecting `"no tests to run"` / unexpected skips and printing child output on failure), and pass an explicit `-test.timeout` to the child binary (as in `werk_exec_replacement_test.go#L513-L525`).
   - Preserve Windows build parity on the shared `//go:build linux || windows` files (`lock_remote_probe_helpers_test.go`, `lock_remote_guard_probe_test.go`): keep the shared guard tests running in-process on Windows (or keep the re-exec helper portable) without introducing Linux-only symbols into shared files.

Acceptance:

- Checks that must wait for the Linux build host (`wsl-build`, closed during quiet hours) — Phase 1 cannot start until a Linux host is available:
  - Confirmation skip-run per (8592): full `go test -count=1 ./cmd/ws-mcp` on Linux with the four `directProbe` tests skipped shows a sharp drop (or zero) in `post-suite zombie audit`, with any remaining leaked PIDs identified and recorded before isolation changes.
  - Full `go test -count=1 ./cmd/ws-mcp` on Linux passes, including `TestThreeProcessLiveGuard`, `TestThreeProcessStandaloneSelectionRejected`, and the post-suite zombie audit (`0 leaked`).
  - The isolated probe tests still exercise the real probe tree and its fencing behavior on Linux, proven by the parent wrapper's positive child-execution check.
- Verification checks that can run locally on macOS once Phase 1 code changes are written (without waiting on `wsl-build` for these steps):
  - `go test -count=1 ./cmd/ws-mcp` stays green on macOS.
  - `GOOS=linux go test -c ./cmd/ws-mcp`, `GOOS=linux go vet ./cmd/ws-mcp`, `GOOS=windows go test -c ./cmd/ws-mcp`, and `GOOS=windows go vet ./cmd/ws-mcp` succeed.

### Result (f1bef0f68f) - 2026-12-27

- **(8592) confirmed** on Linux (`wsl-build`) at `84d443a31c`: full `go test -count=1 ./cmd/ws-mcp` with the four `directProbe` tests skipped exits 0 (the post-suite audit fails on any leak); unmodified it fails `TestThreeProcessLiveGuard` and `TestThreeProcessStandaloneSelectionRejected` with 171 leaked children. No other leak source.
- **Landed (8591), test files only:** `runInProbeChild` re-runs each affected test/subtest in a child test binary on Linux and requires its exact `--- PASS:` line; `directProbe` fails fast on Linux outside that child. Windows keeps running the shared guard tests in-process.
- **Verification:** Linux full package with `-v` exit 0, `post-suite zombie audit: 0 leaked direct children`, the four probe tests and both three-process tests PASS. Windows `go test -c` + `go vet`, Linux cross `go test -c` + `go vet`, and `TestTestwaitRatchet` / `TestWindowsTestStaticGuards` pass.
- **macOS limit:** the full run was not green: `TestHostedLockedStandaloneCLIContention` timed out once (0 leaked; passes alone). An earlier run exceeded the default 10m timeout. Both ran on a loaded host (load ~22); the lead also reported an accidental holder force-stop on that host. Darwin compiles none of the three edited files.
- **Review:** lead-selected `lite` over `84d443a31c..f1bef0f68f`, no findings; the performance reviewer requested large-tier escalation, pending the lead.
