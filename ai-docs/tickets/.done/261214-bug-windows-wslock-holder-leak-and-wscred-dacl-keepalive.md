---
title: Windows wslock 인프로세스 코어 홀더 핸들 누수·Empty() 정합성 및 wscred DACL 수명(KeepAlive) 수정
review:
  design: pending
  completeness: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6f29b7185c93e55a
sage-review-completeness-reviewed: 6f29b7185c93e55a
completed: 2026-12-14
---

# Fix Windows wslock In-Process Core Holder Handle Leak, windowsDomain.Empty() Parity, and wscred DACL KeepAlive

## Background

During `v0.55.7` Pre-Final-Gate CI (`ws-mcp-ci` Run `#49178675884`), forensic diagnosis of Windows CI failures identified a real Windows production bug plus a related Windows lifetime-hardening item (item 2; premise corrected below) that were deferred to `v0.55.8` under owner decision `(3817)=a`:

1. **In-process Core holder handle/goroutine leak & `windowsDomain.Empty()` parity (`agents-plugin-tool/cmd/ws-mcp/lock.go`, `agents-plugin-tool/internal/wslock/lock.go`, `agents-plugin-tool/internal/wslock/domain_windows.go`, `agents-plugin-tool/cmd/ws-mcp/lock_result_retained_test.go`; all paths in this ticket not starting with `agents-plugin-tool/` are relative to it):**
   - Pipe-mode lock controllers run in-process inside the long-lived Core holder (`runLockControllerCore` in `cmd/ws-mcp/lock.go`).
   - On post-`AcquireWithOptions` early failures (`fail(3, ...)` on fence/proof errors) or retained-result paths where `lease.ReleaseContext` fails or does not run, `a.released` stays `false` and `l.busy` stays `true`.
   - `defer l.Close()` then hits `if l.busy { return ErrBusy }` and skips closing `l.directory`, while `a.heartbeat()` and `a.file` remain open/running. On Windows, the leaked open directory/file handles stay pinned inside the long-lived Core holder process (and cause `TestLockControllerRetainedResult` `t.TempDir()` `RemoveAll` to fail with a Windows sharing violation across 9/10 subtests).
   - Separately, `windowsDomain.Empty()` checks `if d.closed { return false, os.ErrClosed }` first (`agents-plugin-tool/internal/wslock/domain_windows.go#L1178-L1198`). **Corrected fact:** `windowsDomain` has no `emptyProven` field at all (struct at `domain_windows.go#L898-L916`; empty search for `proven` in that file), whereas `darwinDomain` (`domain_darwin.go#L132`, `#L497`, `#L503-L516`) and `linuxDomain` (`domain_linux.go#L254`, `#L434`, `#L440-L450`) record `emptyProven = true` and short-circuit on it in `emptyContext` (darwin checks `d.uncertain` first, then `emptyProven`, and has no `closed` check). Windows `Empty()` itself returns only `os.ErrClosed` after Close; the `errors.Join(ErrDomainNotEmpty, os.ErrClosed)` shape comes from `Lease.ReleaseContext` (`agents-plugin-tool/internal/wslock/lock.go#L877-L880`) when `d.Close()` ran before a late release.

2. **Windows DACL security-descriptor lifetime (`internal/wscred/private_file_windows.go`) — defensive hardening, premise corrected:**
   - `ownerOnlyDACL` (`agents-plugin-tool/internal/wscred/private_file_windows.go#L133-L144`) builds a `*windows.SECURITY_DESCRIPTOR` (`sd`) and extracts its `*windows.ACL` (`dacl`) pointer via `sd.DACL()`, returning only `dacl` while dropping all Go references to `sd`.
   - Callers such as `RestrictPrivateFile` (`#L33-L40`) then pass `dacl` into `windows.SetNamedSecurityInfo`; the returned `*windows.ACL` points into memory owned by `sd`. The original CI diagnosis flagged this as a use-after-free hazard; the corrected fact below supersedes that.
   - **Corrected fact (design review):** in `golang.org/x/sys v0.30.0` (`go.mod`), `SecurityDescriptorFromString` `LocalFree`s the Windows allocation and returns a Go-heap copy (`copySelfRelativeSecurityDescriptor`: `make([]uintptr, ...)` backing). `sd.DACL()` returns an interior pointer into that Go allocation, which the GC keeps alive through the returned `*windows.ACL`, and the syscall keeps its argument live for the call. So no use-after-free is demonstrable today; returning `sd` and calling `runtime.KeepAlive(sd)` is explicit-lifetime hardening against future x/sys or refactor changes, not a crash fix.

## Decisions

- **(3817)=a & 2026-12-14 10:23 KST owner approval — Fix both deferred Windows production bugs ahead of `v0.55.8`:** Land both fixes together in one focused `v0.55.8` pre-cut bug ticket rather than deferring past `v0.55.8`.
  - *Rejected:* Deferring either bug past `v0.55.8` (leaves live handle/goroutine leaks in the long-lived Core holder process, keeps `TestLockControllerRetainedResult` failing on Windows CI, and leaves the `wscred` security-descriptor lifetime implicit).
- **Core holder teardown preserves lock-retention safety:** When `runLockControllerCore` exits without releasing the slot (e.g., `ProofChurnError`, `fail(3, ...)`, or retained-result fault paths), close local process resources (`l.directory`, `a.file`, and `a.heartbeat()` goroutine) cleanly without falsely declaring an unproven domain empty or prematurely removing lock ownership proof needed for safety.
  - *Rejected:* Bypassing the domain-empty proof guard during `ReleaseContext` (would weaken process-tree containment safety on active/unproven domains).
- **(3827) Teardown mechanism — exported `(*wslock.Lease).Abandon() error` (technical, auto-confirmed from fact-population gap):** `Abandon` is idempotent and a no-op on a released lease. On an unreleased lease it stops the elastic QoS monitor/sampler (`stopElasticQoS`), closes `a.stop` and waits on `a.stopped` (heartbeat goroutine exits), closes `a.file` under `a.fileMu` (counting it via `a.lock.io.closes.Add(1)`), marks the lease abandoned, and clears `l.busy` so the deferred `l.Close()` closes `l.directory` and peer domains. It never calls `domainEmpty` or `finish`: the published lock record and queue gate stay on disk for dead-holder reaping. A later `ReleaseContext` on an abandoned lease returns an error instead of double-closing `a.stop` or proving/finishing. `runLockControllerCore` defers `lease.Abandon()` immediately after a successful `AcquireWithOptions` (registered after `defer l.Close()`, so LIFO runs it first), covering every post-acquire `fail(3, ...)` exit (Hold hook, fence/join failures, unproven-without-result, release failure) and the retained-result completion point.
  - *Safety basis:* peers reap a held record only through the domain proven-dead branch; stale heartbeat mtime alone never authorizes fencing or reaping (`suspicion` type comment and `Lock.Fence` doc comment in `internal/wslock/lock.go`), so stopping the heartbeat does not release the slot.
  - *Rejected:* Letting `Lock.Close()` force-close while `busy` (changes the `ErrBusy` contract for every `Lock` caller and would close the directory under a live lease without stopping the heartbeat or closing `a.file`).
  - *Rejected:* Calling `finish()` on failure paths (removes the lock record of an unproven domain, violating the retention-safety decision above).
- **`windowsDomain.Empty()` parity with Darwin/Linux:** Add the missing `emptyProven` field to `windowsDomain` (latched only on Darwin/Linux-strength evidence — job gone or empty plus supervisor process `Dead`, never on zero job accounting alone; see Phase 1 item 2) and short-circuit on `d.emptyProven` before checking `d.closed` in `windowsDomain.Empty()` so Windows matches `darwinDomain.emptyContext` and `linuxDomain.emptyContext`.
- **`ownerOnlyDACL` explicit lifetime retention:** Return the backing `*windows.SECURITY_DESCRIPTOR` (`sd`) alongside `*windows.ACL` (`dacl`) from `ownerOnlyDACL` and call `runtime.KeepAlive(sd)` after `windows.SetNamedSecurityInfo` completes at every call site in `internal/wscred/private_file_windows.go` (`RestrictPrivateFile` via `ownerOnlyDACL`, and `RestrictPrivateDir`). This is defensive hardening (see corrected Background fact), so no test may claim to reproduce a GC hazard.
- **Compatibility Tier (T0 — patch-allowed):** Both changes are internal: a Windows handle/goroutine teardown fix and explicit Go GC liveness hardening. No MCP tool schemas, `/mcp` hello, lock directory on-disk format, credential file format, or config/rsrc manifests change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation conventions:** Read and obey `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Go 1.23.0 compatibility:** Do not introduce Go 1.24+ stdlib APIs (e.g. `t.Context()`).
- **Test hygiene:** Do not add banned bare `time.Sleep` testwait debt (`go test -run TestTestwaitRatchet ./internal/wstestutil/` must pass).
- **Bounded scope:** Touch only `cmd/ws-mcp/lock*`, `internal/wslock/*`, and `internal/wscred/*`. Do not widen into `internal/wsremote` Go 1.23 DEP investigation or unrelated CI test harness failures (tracked in 261214-bug-ci-test-harness-races-and-shard-diagnostics; wsremote Go 1.23 DEP investigation remains separate).

## Prior Decisions

- b6d04343 / e68c952a (2026-12-14, commit): "Governing constraints: surgical B1 fix only, T0-compatible (internal hook struct, no wire/store/tool surface change) ... no unconditional removal of the close that could leak fds or hang readers." (touches agents-plugin-tool/cmd/ws-mcp/lock.go: remote-worker stdio close moved to post-Admit hook) — bearing: constrains

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/lock.go, internal/wslock/lock.go, internal/wslock/domain_windows.go, internal/wscred/private_file_windows.go, tests |
| scope.surface | cross-module | cmd/ws-mcp, internal/wslock, internal/wscred; no exported MCP surface change (ownerOnlyDACL is unexported) |
| scope.new_public_symbol | yes | Decision (3827): exported `(*wslock.Lease).Abandon()` in Go-internal package `internal/wslock` (no MCP/wire surface) |
| scope.new_type_contract | yes | ownerOnlyDACL signature changes to return sd; windowsDomain gains emptyProven state |
| scope.test_surface | new-files | existing: cmd/ws-mcp/lock_result_retained_test.go, internal/wscred/private_file_windows_test.go; new regression tests planned |
| complexity.reuse_points | confirmed | darwinDomain/linuxDomain emptyProven pattern (domain_darwin.go#L497-L516) |
| complexity.side_effect_risk | high | closing directory/file/heartbeat on unproven-domain exit touches lock-retention safety in lock.go Lease/Close |
| risk.correctness | high | must close handles without declaring unproven domain released (Lock.Close busy guard at lock.go#L233) |
| risk.fit | moderate | Windows-only paths verified only on ThinkPad; darwin parity reference exists |
| risk.test | high | Windows sharing-violation behavior not reproducible on macOS; Windows verification host file absent from tree |
| risk.security_or_contract | moderate | credential DACL set and lock-ownership proof semantics; T0 internal only |

## Phases

### Phase 1: Fix Windows wslock Core holder teardown, windowsDomain.Empty() parity, and wscred ownerOnlyDACL KeepAlive

#### Intended Behavior

1. **wslock & Core holder handle/goroutine cleanup (`internal/wslock/lock.go`, `cmd/ws-mcp/lock.go`):**
   - Add `(*wslock.Lease).Abandon()` per Decision (3827) and defer it in `runLockControllerCore` right after a successful `AcquireWithOptions`, so no `l.directory` handle, `a.file` handle, or `a.heartbeat()` goroutine leaks when `runLockControllerCore` returns on a post-acquire `fail(3, ...)` or when `lease.ReleaseContext` fails/is skipped. `Lock.Close()` keeps its `ErrBusy` guard unchanged.
   - Add `internal/wslock` unit coverage: `Abandon` on an unreleased lease stops the heartbeat, closes the record handle, leaves the record file present, and lets `Lock.Close()` succeed; `Abandon` after `Release` is a no-op; `ReleaseContext` after `Abandon` returns an error without panicking.
   - Preserve the existing safety invariant: an unproven domain is never reported as cleanly released, and retained-result / proof-churn diagnostics keep their existing exit codes and error contracts.
2. **`windowsDomain.Empty()` parity (`internal/wslock/domain_windows.go`):**
   - Add an `emptyProven` field to `windowsDomain` (absent today). Latch it only on evidence as strong as the Darwin/Linux `proveEmpty()` sites (`domain_darwin.go` / `domain_linux.go`: no members and leader `Dead`): the `jobGone && probeLocked() == Dead` branch of `Empty()`, or the `fence` success branch where the job is empty and the supervisor process is proven exited — i.e. `d.proc != 0` and `WaitForSingleObject` returned `WAIT_OBJECT_0`, or `procDead` is already set. The `fence` local `exited` defaults to `true` when `d.proc == 0` (peer/unknown/closed-handle domains), so a bare `empty && exited` must not latch. `jobActiveProcesses == 0` alone must not latch it (the `fence` comment in `domain_windows.go` notes that zero accounting alone does not prove Probe is Dead). Then check it before `if d.closed { return false, os.ErrClosed }` in `windowsDomain.Empty()` (matching `darwinDomain.emptyContext` and `linuxDomain.emptyContext`), and add/update unit coverage for calling `Empty()` / `ReleaseContext()` after `d.Close()` once `emptyProven` is true. Scope this coverage to direct `internal/wslock` leases: in the controller, Decision (3827)'s deferred `Abandon` runs before `d.Close()`, so the parity latch does not change controller outcomes.
3. **`TestLockControllerRetainedResult` cleanup ordering (`cmd/ws-mcp/lock_result_retained_test.go`):**
   - Ensure all 10 table subtests (`lock_result_retained_test.go` table: `fence-pass` … `release-ambiguous`) cleanly release/close handles before `t.TempDir()` teardown on Windows. Today each subtest defers a late `lease.ReleaseContext(bounded)` after `runLockControllerCore` returns and `t.Error`s on failure. Under Decision (3827) the 9 subtests that do not release inside the controller (all but `late-proof`) end with an abandoned lease, so replace that deferred cleanup with an assertion that a late `ReleaseContext` on an abandoned lease returns the abandoned error without panicking (and succeeds/no-ops for `late-proof`). Keep the existing `held` lock-record assertion. `t.TempDir()` `RemoveAll` must succeed with the retained record still on disk because `Abandon` closed `a.file` and `l.Close()` closed `l.directory`. Do not make abandoned leases releasable again to satisfy this test.
   - Add a focused cross-platform regression test that an abnormal `runLockControllerCore` exit closes `l.directory` and stops the heartbeat goroutine. Observe it through the existing `hooks.Waiting(ctx, l)` hook, which receives the `*wslock.Lock`, and assert deterministically that a second `l.Close()` after return yields a closed-file error (the controller uses the default 5s heartbeat, so asserting that touches stop advancing would need a wall-clock wait and is out). Optionally also compare `Lock.CountFileIO()` opens vs. closes; `Abandon` must then count its `a.file` close via `a.lock.io.closes.Add(1)`, as `finish()` and `publish()` do. Add no test-only surface.
4. **`wscred` DACL security-descriptor liveness (`internal/wscred/private_file_windows.go`):**
   - Update `ownerOnlyDACL` to return `(*windows.ACL, *windows.SECURITY_DESCRIPTOR, error)` (or equivalent owned wrapper) and call `runtime.KeepAlive(sd)` after `windows.SetNamedSecurityInfo` returns in `RestrictPrivateFile` (and any other caller; `RestrictPrivateDir` at `#L50-L65` has the same `sd.DACL()` pattern without `ownerOnlyDACL` and needs the same KeepAlive).
   - Keep or extend existing-behaviour Windows coverage of `RestrictPrivateFile` and `RestrictPrivateDir` (owner-only protected DACL applied) under `-race`. Do not add a test claiming to catch a GC use-after-free.

#### Verification

- `GOOS=windows go vet ./cmd/ws-mcp/... ./internal/wslock/... ./internal/wscred/...` passes with 0 warnings.
- `go vet ./cmd/ws-mcp/... ./internal/wslock/... ./internal/wscred/...` passes on macOS.
- `go test -race -count=1 ./internal/wslock/... ./internal/wscred/...` and targeted `cmd/ws-mcp` lock tests (`-run 'TestLockControllerRetainedResult|TestLock'`) pass on macOS.
- `go test -run TestTestwaitRatchet ./internal/wstestutil/` passes.
- Windows-only regression tests (`windowsDomain` `Empty()`-after-`Close`, `RestrictPrivateFile`/`RestrictPrivateDir` ACL) live in `_windows_test.go` files; the `Abandon` tests stay platform-neutral so macOS exercises them. If the ThinkPad run below cannot be performed, report the Windows-only items as unverified in `### Result` rather than as passing.
- Native Windows verification on ThinkPad (`ai-docs/manuals/local-machine-context.local.md`, gitignored via `ai-docs/**/*.local.md`; present in the main checkout, not in pooled worktrees) passes:
  - `go test -race -count=1 -run TestLockControllerRetainedResult ./cmd/ws-mcp/`
  - `go test -race -count=1 ./internal/wslock/... ./internal/wscred/...`

### Result (7eab53702f) - 2026-12-14

**Landed** (`678858d054..7eab53702f`):

- `574b4691` — `internal/wslock/lock.go`: exported `(*Lease).Abandon() error` per Decision (3827) and sentinel `ErrLeaseAbandoned`. Abandon joins the elastic QoS monitor, stops the heartbeat, closes the sampler and `a.file` (counted via `io.closes`), marks the lease abandoned and clears `Lock.busy`. It never calls `domainEmpty` or `finish`, so the held record and queue gate stay on disk for dead-holder reaping. `ReleaseContext` on an abandoned lease returns `ErrLeaseAbandoned` before any proof. A new `stopHeartbeat` (`stopOnce`) is shared by the acquisition-failure path, `ReleaseContext` and `Abandon`, so `a.stop` is never double-closed. `cmd/ws-mcp/lock.go` defers `lease.Abandon()` right after a successful `AcquireWithOptions` (LIFO before `l.Close`). `Lock.Close`'s `ErrBusy` guard is unchanged.
- `02bc0fbb` — tests. `internal/wslock/abandon_test.go` covers: Abandon closes resources and keeps the record; `ReleaseContext` after Abandon returns `ErrLeaseAbandoned`; Abandon after Release is a no-op. `TestLockControllerRetainedResult` swaps its deferred late release for a direct assertion, using a `releasedInCore` column that is true only for `late-proof`. New `cmd/ws-mcp/lock_abandon_test.go` `TestLockControllerAbnormalExitClosesLockHandles` captures the lock through `hooks.Waiting` and asserts balanced `CountFileIO` opens/closes (4/4), a second `l.Close()` returning `os.ErrClosed`, and the late release returning `ErrLeaseAbandoned`.
- `7c9b06c3` — `internal/wslock/domain_windows.go`: `windowsDomain.emptyProven` latches only on `jobGone && probeLocked() == Dead` (in `Empty()` and in the `fence` `job == 0` branch), or on a fence success with the job empty and the supervisor proven exited (`procDead`, or `WAIT_OBJECT_0` on a real handle). It never latches on zero job accounting alone or on the `exited` default when `proc == 0`. `Empty()` checks the latch before `closed`. Windows tests: `TestWindowsDomainEmptyAfterCloseOnceProven`, `TestWindowsDomainEmptyAfterCloseUnproven`, `TestWindowsLeaseReleaseAfterDomainCloseOnceProven`, `TestWindowsFenceLatchesEmptyProvenOnlyOnProvenExit`.
- `7eab5370` — `internal/wscred/private_file_windows.go`: `ownerOnlyDACL` now returns `(dacl, sd, err)` through a shared `buildOwnerOnlyDACL(aceFlags)`; the SDDL strings are unchanged. `runtime.KeepAlive(sd)` runs after `SetNamedSecurityInfo` in both `RestrictPrivateFile` and `RestrictPrivateDir`. This is explicit-lifetime hardening, not a crash fix. Windows tests: `TestRestrictPrivateFileAppliesOwnerOnlyDACL`, and `TestRestrictPrivateDirAppliesInheritableOwnerOnlyDACL` (checks `OICI` flags and the ACE a child file inherits). `TestCredentialFileIsOwnerOnly` now uses the shared assertion helper.

**Verification:**

- macOS at `7eab53702f`, all exit 0, 0 warnings:
  - `go vet` and `GOOS=windows go vet` over `./cmd/ws-mcp/... ./internal/wslock/... ./internal/wscred/...`
  - `go test -race -count=1 ./internal/wslock/... ./internal/wscred/...` (ok 35.9s / 4.2s)
  - `go test -race -count=1 -run 'TestLockControllerRetainedResult|TestLock' ./cmd/ws-mcp/` (ok 490.0s)
  - `go test -run TestTestwaitRatchet ./internal/wstestutil/` (ok)
  - `gofmt -l` lists only the already-unformatted `internal/wscred/extensions.go` and `internal/wscred/account_slots_pirpc_test.go`, both untouched here.
- Native Windows on the ThinkPad (DESKTOP-3SUVUA9, go1.26.2 windows/amd64, `-race` through a portable WinLibs MinGW gcc 16.2.0 placed in a unique `%TEMP%` dir and used only through per-command `PATH`; the dir was removed afterwards), at `7eab53702f`:
  - `go vet` (exit 0)
  - `go test -race -count=1 ./internal/wslock/... ./internal/wscred/...` (ok 56.6s / 6.3s)
  - `go test -race -count=1 -v -run '^(TestLockControllerRetainedResult|TestLockControllerAbnormalExitClosesLockHandles|TestLockControllerReleaseAfterPayloadStopHasLiveBudget)$' ./cmd/ws-mcp/`: all 10 `TestLockControllerRetainedResult` subtests PASS, which clears the `t.TempDir()` sharing violation.
  - A verbose re-run confirmed every new Windows-only and Abandon test PASSes rather than skips.

**Decisions:**

- `ErrLeaseAbandoned` is a plain sentinel, not joined with `ErrDomainNotEmpty`, because Abandon makes no emptiness claim.
- The `fence` `job == 0` branch (`jobGone && Dead`) also latches. It is the same evidence as `Empty()`'s latch branch.
- Lite review was clean (0 Critical, 0 Important). Minors are noted but not changed:
  - `released`/`abandoned` are unsynchronized; this matches the documented single-owner contract.
  - Clearing `busy` would let the same `Lock` re-acquire while its abandoned record is still on disk. The controller closes the `Lock` right after.
  - The fake-handle fence test relies on the injected stubs; it was verified natively on Windows.
