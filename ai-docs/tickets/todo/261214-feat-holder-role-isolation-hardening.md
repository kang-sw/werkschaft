---
title: "홀더 역할별 입력 버퍼 분리 및 리스너 일시 오류 백오프 보강"
related:
  261213-feat-holder-daemon-lock-scope-and-socket-split: follow-up hardening
---

# Holder Role-Split Stdin Budget and Transient Listener Accept Backoff

## Background

`261213-feat-holder-daemon-lock-scope-and-socket-split` separated exec and harness traffic onto distinct authenticated TCP connections into the Core holder, but two holder-internal isolation gaps remain in `agents-plugin-tool/internal/wsholdergo/`:

1. **Single aggregate stdin buffer (`Service.stdinBytes`):** All children share one 16 MiB aggregate cap (`Limits.StdinBytes`, `types.go:105-119`, `server.go:34`). Heavy exec stdin traffic can exhaust the shared cap and cause `capacity` refusals for `lead`/`worker` children even when those children are well below their 1 MiB per-child limit (`Limits.ChildStdinBytes`).
2. **Unclassified listener `Accept()` error teardown:** The accept loop (`server.go:134-144`) treats *every* `Accept()` error (other than `s.done` already closed) as fatal and immediately launches `go s.Shutdown(...)`, retiring the holder and killing healthy children on transient OS file-descriptor exhaustion (`EMFILE`/`ENFILE` on Unix, `WSAEMFILE`/`WSAENOBUFS` on Windows).

## Decisions

- **(3838)=a (role-split stdin budget):** Partition the existing 16 MiB aggregate stdin cap into **8 MiB for `exec` children + 8 MiB for non-exec (harness) children** (preserving the 16 MiB total worst-case memory footprint and the 1 MiB per-child cap `Limits.ChildStdinBytes`).
  - Rejected: Giving each role its own independent 16 MiB cap (32 MiB worst-case memory footprint) or keeping a single unpartitioned 16 MiB aggregate with only soft sub-caps.
- **(3839)=a (transient `Accept()` backoff):** Classify listener `Accept()` errors in `server.go:134-144` mirroring `retryOwnerAttach` (`ensure.go:260-268`) and platform-specific error helpers (`ensure_unix.go`, `ensure_windows.go`):
  - `errors.Is(err, net.ErrClosed)` MUST continue mapping to the existing shutdown/retirement path (preserving `ensure_regression_test.go:155-192,277-311`, which close `s.listener` externally to trigger retirement).
  - Transient FD/buffer exhaustion (`unix.EMFILE`, `unix.ENFILE` on Unix; `windows.WSAEMFILE`, `windows.WSAENOBUFS` on Windows) MUST retry **indefinitely while the holder remains alive**, using bounded exponential backoff up to **30s** on the injected `Clock` (generation-fenced and cancellable on `s.done`/shutdown, following the `cleanupRetry` pattern in `server.go:291-307` and `cleanup_backoff_test.go:31-104`).
  - Unknown/other `Accept()` errors keep the conservative existing `Shutdown` behavior.
  - Rejected: Fixed attempt ceiling that retires a live holder carrying healthy children after N retries; adding a new `Inventory.State` wire enum value (keep `accepting`/`draining`/`closed` unchanged).
- **(3840)=ok (T0 compatibility & role source):**
  - **Compatibility tier: T0 transparent.** `Limits` is purely in-process (no JSON tags, no discovery `Record` fields, no CLI flags, no RPC wire changes, no `Status` fields); wire error code `"capacity"` (`types.go:89-95`) and `Inventory.State` (`types.go:311-315`) remain unchanged.
  - **Role source:** Derive role holder-side from the validated, immutable `SpawnSpec.Kind` stored on `child.kind` (`child.go:33,257`): `c.kind == "exec"` maps to the exec bucket; all non-exec kinds (`lead`, `worker`, PTY `terminal`/`pi-login`) map to the non-exec bucket. This agrees with daemon-side `holderhub/roles.go:11-29` & `hub.go:564-567` without requiring session-JSON parsing in `wsholdergo`, and is an inert no-op on PTY holders where all children are non-exec.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Preserve all existing `Service.mu` locking invariants: every stdin admission check (`child.go:252,536`), add (`child.go:279,542`), drain decrement (`child.go:490-492`), and release (`clearInputLocked`, `child.go:458-462`) must account to the child's stable role bucket without drifting the aggregate invariant.
- Normalize any new in-process `Limits` fields in `Limits.normalized()` (`types.go:118-137`) with zero-to-default and upper-bound checks; keep existing test callers (`Limits{ChildStdinBytes: 4, StdinBytes: 4}` in `child_limits_test.go:48-94`) coherent and explicit.
- Keep `Inventory.State` values (`accepting`, `draining`, `closed`) and error code `"capacity"` unchanged.
- Do not contradict `261213-feat-holder-daemon-lock-scope-and-socket-split` (`(3767)=b`, `(3772)=a` two-connection single-listener Core architecture).

## Phases

### Phase 1: Role-Split Stdin Accounting and Transient Accept Backoff

1. **Role-split stdin budget (`types.go`, `server.go`, `child.go`):**
   - Replace or augment the single `Service.stdinBytes` counter with per-role accounting (`exec` vs non-exec derived from immutable `c.kind == "exec"`).
   - Default to 8 MiB for `exec` and 8 MiB for non-exec within the 16 MiB aggregate cap, retaining the 1 MiB per-child cap (`ChildStdinBytes`) and 256 KiB per-call cap (`types.go:19`).
   - Update spawn admission (`child.go:252-280`), `queueInputLocked` (`child.go:536-547`), `inputLoop` drain (`child.go:479-503`), and `clearInputLocked` (`child.go:458-462`) so every add/decrement updates the child's role bucket atomically under `Service.mu`.
   - Ensure saturation of `exec` stdin rejects further `exec` input with `"capacity"` while `lead`/`worker` children continue queueing input up to their own 8 MiB bucket (and vice versa).
2. **Transient listener `Accept()` error classification and backoff (`server.go`, platform helpers):**
   - Add build-tagged classification helpers (`isTransientAcceptError` on Unix for `EMFILE`/`ENFILE`, on Windows for `WSAEMFILE`/`WSAENOBUFS`) alongside explicit `errors.Is(err, net.ErrClosed)` check.
   - On transient error, back off via the injected `Clock` (starting at a bounded base such as 250ms–1s, doubling up to a 30s cap), resetting backoff after a successful `Accept()`, and aborting immediately if `s.done` closes or `ctx` cancels.
   - Keep `net.ErrClosed` and unknown errors routing to `go s.Shutdown(...)` unchanged.
3. **Tests and verification (`w5090`):**
   - Unit tests for role-split stdin isolation (exec bucket full does not block lead/worker; lead/worker bucket full does not block exec; drain and exit release restore counters to zero; `TestPendingInputAndAggregateQueueBound` and invalid-limits validation pass).
   - Unit tests with a fake `net.Listener` (spoofing `127.0.0.1:<port>`) + `fakeClock` proving transient `EMFILE`/`ENFILE` (and Windows `WSAEMFILE`/`WSAENOBUFS` classification table) back off up to 30s without retiring the holder, recover when errors clear, exit cleanly on `s.done`/shutdown during backoff, and still retire immediately on `net.ErrClosed` (`ensure_regression_test.go`).
   - Verify on `w5090` with `go vet ./...` and `go test -race ./internal/wsholdergo ./internal/holderhub`.
