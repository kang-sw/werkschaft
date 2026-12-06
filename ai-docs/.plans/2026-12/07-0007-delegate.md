# Delegate Plan: Fix 2 Real-Windows R4 Job/Fence Prototype Bugs & Re-Verify 24/24 PASS on ThinkPad

## Context & Root Cause (Confirmed on Real ThinkPad Windows 10.0.26300.9974)
Real-machine verification of `impl/develop/wslock-stage2-prototype` (`3d9531102d`) on ThinkPad (`ki608@192.168.33.6`) passed all Hard Stop kernel/FS probes (NTFS 500k churn 0 misses, `Global\wslock-*` Job, `FileRenameInformationEx` 2000/2000, `QueryUnbiasedInterruptTime`, 2-way SSH contention 0 overlaps), and caught 2 real Windows-only Job/Fence race bugs in `wslock-win-test.exe` (22/24 PASS, 2 FAIL):

1. **`TestWindowsDomainLifecycleAndPeerFence` (`domain_windows_test.go:548`: `owner Probe() after Fence = 1 [Alive], want Dead`)**:
   - **Root cause:** On real Windows, `JobObjectBasicAccountingInformation.ActiveProcesses` can reach `0` (`peer.Empty() == true`, which passed at line 544) BEFORE the supervisor's kernel process object (`d.proc`) transitions to signaled (`WAIT_OBJECT_0`, checked by `Probe()` at `domain_windows.go:1080-1085`).
   - `windowsDomain.Fence()` (`domain_windows.go:1139-1170`) calls `TerminateJobObject` and waits ONLY for `Empty()` (`ActiveProcesses == 0`), never waiting for the identity-verified supervisor process handle (`d.proc`) to become signaled!
   - **Required fix:** In `windowsDomain.Fence(ctx)`, before returning `nil` on EVERY success branch (including both the normal `TerminateJobObject` path and the already-empty / access-error recovery path), require BOTH:
     1. Job drained (`Empty() == true` / `ActiveProcesses == 0`), proving all descendants have exited the Job, AND
     2. If an identity-verified supervisor process handle (`d.proc`) is open, a context-bounded wait (`WaitForSingleObject` / bounded poll respecting `ctx.Done()`) until `d.proc` is signaled (`WAIT_OBJECT_0`)!
     Do NOT set `procDead` artificially, do NOT sleep blindly, and do NOT reinterpret zero accounting as process signaling. Preserve descendant drain verification (`Empty()`).

2. **`TestMultiProcessContention` (`lock_test.go:304,371`: `wslock: domain is not proven empty`)**:
   - **Root cause:** `TestProcessFixture` (`lock_test.go:299-303`) sends `RELEASE`, runs `s.cmd.Wait()`, and immediately calls `a.Release()`. `Release()` (`lock.go:590`) checks `Empty()` ONCE and fails with `ErrDomainNotEmpty` — it neither waits nor fences.
   - On real Windows, there is a ~1–2 ms kernel job-accounting rundown lag between `cmd.Wait()` returning (`WAIT_OBJECT_0` on the supervisor process) and `JobObjectBasicAccountingInformation.ActiveProcesses` reaching `0` (empirically confirmed in Part 4: `wait_empty_polls=53` and `47`).
   - **Required fix:**
     - Do **NOT** weaken `Release()`'s `Empty()` invariant!
     - In `TestProcessFixture` (`lock_test.go:299-303`), after graceful `s.cmd.Wait()`, explicitly fence/drain the private domain (`domain.Fence(ctx)`) before calling `a.Release()` — matching the true production R4 lifecycle where the owner drains/fences the domain (reaping any stray grandchildren and awaiting Job accounting rundown) before dropping the lock.
     - Also check if any other normal-exit test helper in `internal/wslock/*_test.go` calls `Release()` right after `cmd.Wait()` without draining the domain, and verify the same invariant holds cleanly.

## Regression Coverage
Add focused unit tests in `domain_windows_test.go` (runnable via mock/seam AND on real Windows) verifying:
1. `Fence()` waits for BOTH `ActiveProcesses == 0` AND supervisor process handle signaling — if `ActiveProcesses == 0` while the supervisor handle is still `WAIT_TIMEOUT`, `Fence()` MUST NOT return `nil` prematurely; once signaled, `Fence()` returns `nil` and `Probe()` is `Dead`.
2. `Fence()` also fails/respects context cancellation if `ActiveProcesses > 0` (surviving descendant) even after the supervisor handle is signaled — a supervisor-only wait must NOT certify whole-domain emptiness!

## Verification (Both Local macOS AND Real ThinkPad Windows)
1. Local macOS:
   - `cd agents-plugin-tool && go test -race -count=3 ./internal/wslock/...`
   - `cd agents-plugin-tool && GOOS=windows go vet ./internal/wslock/...`
2. Real ThinkPad Windows (`ki608@192.168.33.6`, SSH with `BatchMode=yes`, `ConnectTimeout=10`):
   - Cross-compile `GOOS=windows GOARCH=amd64 go test -c -o /tmp/wslock-win-retest.exe ./internal/wslock`
   - Copy to ThinkPad isolated scratch folder `%TEMP%\wslock-stage2-retest` (NEVER use `taskkill /IM`!).
   - Run `wslock-win-retest.exe -test.v -test.count=5` on ThinkPad — require **100% PASS (0 FAIL, 0 SKIP across all 5 runs)**, specifically confirming `TestWindowsDomainLifecycleAndPeerFence` and `TestMultiProcessContention` pass 5/5!
   - Clean up BOTH ThinkPad `%TEMP%\wslock-stage2-retest` and Mac `/tmp/wslock-win-retest.exe` cleanly after running.
3. Commit cleanly on `impl/develop/wslock-stage2-prototype` via `ws/git.commit` with `## AI Context` (do NOT merge or push; leave working tree clean).
