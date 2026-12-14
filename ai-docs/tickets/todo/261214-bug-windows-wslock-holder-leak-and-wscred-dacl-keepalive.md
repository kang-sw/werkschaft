---
title: Windows wslock 인프로세스 코어 홀더 핸들 누수·Empty() 정합성 및 wscred DACL 수명(KeepAlive) 수정
review:
  design: pending
  completeness: pending
---

# Fix Windows wslock In-Process Core Holder Handle Leak, windowsDomain.Empty() Parity, and wscred DACL KeepAlive

## Background

During `v0.55.7` Pre-Final-Gate CI (`ws-mcp-ci` Run `#49178675884`), forensic diagnosis of Windows CI failures identified two real Windows production bugs that were deferred to `v0.55.8` under owner decision `(3817)=a`:

1. **In-process Core holder handle/goroutine leak & `windowsDomain.Empty()` parity (`cmd/ws-mcp/lock.go`, `internal/wslock/lock.go`, `internal/wslock/domain_windows.go`, `cmd/ws-mcp/lock_result_retained_test.go`):**
   - Pipe-mode lock controllers run in-process inside the long-lived Core holder (`runLockControllerCore` in `cmd/ws-mcp/lock.go`).
   - On post-`AcquireWithOptions` early failures (`fail(3, ...)` on fence/proof errors) or retained-result paths where `lease.ReleaseContext` fails or does not run, `a.released` stays `false` and `l.busy` stays `true`.
   - `defer l.Close()` then hits `if l.busy { return ErrBusy }` and skips closing `l.directory`, while `a.heartbeat()` and `a.file` remain open/running. On Windows, the leaked open directory/file handles stay pinned inside the long-lived Core holder process (and cause `TestLockControllerRetainedResult` `t.TempDir()` `RemoveAll` to fail with a Windows sharing violation across 9/10 subtests).
   - Separately, `windowsDomain.Empty()` checks `if d.closed { return false, os.ErrClosed }` before checking `d.emptyProven`—unlike `darwinDomain.emptyContext` and `linuxDomain.emptyContext`, which short-circuit on `d.emptyProven` first. When `d.Close()` runs before a late `ReleaseContext`, Windows returns `errors.Join(ErrDomainNotEmpty, os.ErrClosed)` even when the domain was already proven empty.

2. **Windows DACL use-after-free (`internal/wscred/private_file_windows.go`):**
   - `ownerOnlyDACL` builds a `*windows.SECURITY_DESCRIPTOR` (`sd`) and extracts its `*windows.ACL` (`dacl`) pointer via `sd.DACL()`, returning only `dacl` while dropping all Go references to `sd`.
   - Callers such as `RestrictPrivateFile` then pass `dacl` into `windows.SetNamedSecurityInfo`. Because the returned `*windows.ACL` points into memory owned by `sd` (allocated via Windows `LocalAlloc` or Go-finalized security descriptor memory), GC/finalization of `sd` before `SetNamedSecurityInfo` finishes creates a Windows use-after-free hazard.

## Decisions

- **(3817)=a & 2026-12-14 10:23 KST owner approval — Fix both deferred Windows production bugs ahead of `v0.55.8`:** Land both fixes together in one focused `v0.55.8` pre-cut bug ticket rather than deferring past `v0.55.8`.
  - *Rejected:* Deferring either bug past `v0.55.8` (leaves live handle/goroutine leaks in the long-lived Core holder process, keeps `TestLockControllerRetainedResult` failing on Windows CI, and leaves a GC use-after-free hazard in `wscred.RestrictPrivateFile`).
- **Core holder teardown preserves lock-retention safety:** When `runLockControllerCore` exits without releasing the slot (e.g., `ProofChurnError`, `fail(3, ...)`, or retained-result fault paths), close local process resources (`l.directory`, `a.file`, and `a.heartbeat()` goroutine) cleanly without falsely declaring an unproven domain empty or prematurely removing lock ownership proof needed for safety.
  - *Rejected:* Bypassing the domain-empty proof guard during `ReleaseContext` (would weaken process-tree containment safety on active/unproven domains).
- **`windowsDomain.Empty()` parity with Darwin/Linux:** Short-circuit on `d.emptyProven` before checking `d.closed` in `windowsDomain.Empty()` so Windows matches `darwinDomain.emptyContext` and `linuxDomain.emptyContext`.
- **`ownerOnlyDACL` explicit lifetime retention:** Return the backing `*windows.SECURITY_DESCRIPTOR` (`sd`) alongside `*windows.ACL` (`dacl`) from `ownerOnlyDACL` and call `runtime.KeepAlive(sd)` after `windows.SetNamedSecurityInfo` completes at every call site in `internal/wscred/private_file_windows.go`.
- **Compatibility Tier (T0 — patch-allowed):** Both changes are internal Windows handle/goroutine teardown and Go GC liveness fixes. No MCP tool schemas, `/mcp` hello, lock directory on-disk format, credential file format, or config/rsrc manifests change.

## Constraints

- **Implementation conventions:** Read and obey `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Go 1.23.0 compatibility:** Do not introduce Go 1.24+ stdlib APIs (e.g. `t.Context()`).
- **Test hygiene:** Do not add banned bare `time.Sleep` testwait debt (`go test -run TestTestwaitRatchet ./internal/wstestutil/` must pass).
- **Bounded scope:** Touch only `cmd/ws-mcp/lock*`, `internal/wslock/*`, and `internal/wscred/*`. Do not widen into `internal/wsremote` Go 1.23 DEP investigation or unrelated CI test harness failures (tracked in a separate ticket).

## Phases

### Phase 1: Fix Windows wslock Core holder teardown, windowsDomain.Empty() parity, and wscred ownerOnlyDACL KeepAlive

#### Intended Behavior

1. **wslock & Core holder handle/goroutine cleanup (`internal/wslock/lock.go`, `cmd/ws-mcp/lock.go`):**
   - Provide a safe teardown path (e.g., force-closing local handles / stopping heartbeat on holder exit without falsely marking an unproven domain released, or ensuring `Close()` / abort teardown always closes `a.stop`, `a.file`, and `l.directory` once the controller exits) so no `l.directory` handle, `a.file` handle, or `a.heartbeat()` goroutine leaks when `runLockControllerCore` returns on `fail(3, ...)` or when `lease.ReleaseContext` fails/is skipped.
   - Preserve the existing safety invariant: an unproven domain is never reported as cleanly released, and retained-result / proof-churn diagnostics keep their existing exit codes and error contracts.
2. **`windowsDomain.Empty()` parity (`internal/wslock/domain_windows.go`):**
   - Check `d.emptyProven` before `if d.closed { return false, os.ErrClosed }` in `windowsDomain.Empty()` (matching `darwinDomain.emptyContext` and `linuxDomain.emptyContext`), and add/update unit coverage for calling `Empty()` / `ReleaseContext()` after `d.Close()` once `emptyProven` is true.
3. **`TestLockControllerRetainedResult` cleanup ordering (`cmd/ws-mcp/lock_result_retained_test.go`):**
   - Ensure all 10 subtests cleanly release/close handles before `t.TempDir()` teardown on Windows, and add a focused regression test verifying that abnormal `runLockControllerCore` exit closes `l.directory` and stops the heartbeat goroutine without leaking handles.
4. **`wscred` DACL security-descriptor liveness (`internal/wscred/private_file_windows.go`):**
   - Update `ownerOnlyDACL` to return `(*windows.ACL, *windows.SECURITY_DESCRIPTOR, error)` (or equivalent owned wrapper) and call `runtime.KeepAlive(sd)` after `windows.SetNamedSecurityInfo` returns in `RestrictPrivateFile` (and any other caller).
   - Add/verify Windows test coverage for `RestrictPrivateFile` confirming private ACL enforcement succeeds cleanly under `-race`.

#### Verification

- `GOOS=windows go vet ./cmd/ws-mcp/... ./internal/wslock/... ./internal/wscred/...` passes with 0 warnings.
- `go vet ./cmd/ws-mcp/... ./internal/wslock/... ./internal/wscred/...` passes on macOS.
- `go test -race -count=1 ./internal/wslock/... ./internal/wscred/...` and targeted `cmd/ws-mcp` lock tests (`-run 'TestLockControllerRetainedResult|TestLock'`) pass on macOS.
- `go test -run TestTestwaitRatchet ./internal/wstestutil/` passes.
- Native Windows verification on ThinkPad (`ai-docs/manuals/local-machine-context.local.md`) passes:
  - `go test -race -count=1 -run TestLockControllerRetainedResult ./cmd/ws-mcp/`
  - `go test -race -count=1 ./internal/wslock/... ./internal/wscred/...`
