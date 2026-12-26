---
title: "테스트: cmd/ws-mcp 테스트가 남기는 좀비 프로세스 정리"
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
- Tests that turn it on: `TestRemoteGuardProbeInFlightFencesImmediately` (`lock_remote_guard_probe_test.go:41`), `TestRemoteGuardGlobProbeWatcherErrorsThenMatch` (`:74`), and the `directProbe` callers at `lock_remote_probe_linux_test.go:30` and `:102`. Whether the in-process worker call at `lock_remote_guard_runtime_test.go:50` also reaches it was not checked.

Paths are under `agents-plugin-tool/`.

## Constraints

- Test isolation only: production behavior of the remote probe and of `InitializeSupervisor` stays as it is.
- Do not relax the three-process audit or the post-suite zombie audit; they found a real leak in the test setup.
- Linux-only symptom, so verification runs on a Linux host.

## Open Decision Queue

Last ID: (8592)

- (8591) [open] [technical] Run `directProbe` in a child process over restoring the subreaper flag in `t.Cleanup` and reaping what was adopted - a child process matches how production calls it and cannot leak into later tests; the cleanup variant still races with tests that run in parallel.
- (8592) [open] [technical] Confirm the cause first (full package on Linux with the `directProbe` tests skipped must report far fewer leaks, or none) over fixing straight away - the cause was read from the code, not reproduced.

## Phases

### Phase 1: Confirm the leak source and isolate the probe tests

Confirm per (8592), then isolate the probe tests per (8591). If the skip run still leaks, stop and record the remaining source here before changing code.

Acceptance:

- A full `go test -count=1 ./cmd/ws-mcp` on Linux passes, including `TestThreeProcessLiveGuard`, `TestThreeProcessStandaloneSelectionRejected` and the post-suite zombie audit.
- The probe tests still exercise the real probe tree and its fencing behavior.
- The package stays green on macOS.
