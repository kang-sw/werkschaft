---
title: "홀더 역할별 입력 버퍼 분리 및 리스너 일시 오류 백오프 보강"
related:
  261213-feat-holder-daemon-lock-scope-and-socket-split: follow-up hardening
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 85de3eb364583cbe
sage-review-completeness-reviewed: 85de3eb364583cbe
completed: 2026-12-14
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
  - Transient FD/buffer exhaustion (`unix.EMFILE`, `unix.ENFILE` on Unix; `windows.WSAEMFILE`, `windows.WSAENOBUFS` on Windows) MUST retry **indefinitely while the holder remains alive**, using bounded exponential backoff up to **30s** on the injected `Clock` via the goroutine-local `Clock.AfterFunc` timer specified in (3851) (cancellable on `s.done`; the `cleanupRetry` doubling in `server.go:291-307` and its `fakeClock` tests in `cleanup_backoff_test.go:31-104` are the reference for the doubling and test style only, not for `Service.timer`/`timerGeneration`).
  - Unknown/other `Accept()` errors keep the conservative existing `Shutdown` behavior.
  - Rejected: Fixed attempt ceiling that retires a live holder carrying healthy children after N retries; adding a new `Inventory.State` wire enum value (keep `accepting`/`draining`/`closed` unchanged).
- **(3840)=ok (T0 compatibility & role source):**
  - **Compatibility tier: T0 transparent.** `Limits` is purely in-process (no JSON tags, no discovery `Record` fields, no CLI flags, no RPC wire changes, no `Status` fields); wire error code `"capacity"` (`types.go:89-95`) and `Inventory.State` (`types.go:311-315`) remain unchanged.
  - **Role source:** Derive role holder-side from the validated, immutable `SpawnSpec.Kind` stored on `child.kind` (`child.go:33,257`): `c.kind == "exec"` maps to the exec bucket; all non-exec kinds (`lead`, `worker`, PTY `terminal`/`pi-login`) map to the non-exec bucket. This agrees with daemon-side `holderhub/roles.go:11-29` & `hub.go:564-567` without requiring session-JSON parsing in `wsholdergo`. On PTY holders every child is non-exec, so their effective stdin ceiling becomes the 8 MiB non-exec bucket (down from the 16 MiB aggregate), the same headroom reduction (3838) intends for Core harness children; reaching it needs 8+ children each holding ~1 MiB unread stdin. This is intended, not a regression.
- **(3850) Limits shape (technical, auto-confirmed):** Add two explicit in-process fields `Limits.ExecStdinBytes` and `Limits.NonExecStdinBytes` (zero selects the 8 MiB default; each must be positive and at most 8 MiB, else `invalid_limits`). Keep `Limits.StdinBytes` as the aggregate cap (default and upper bound 16 MiB) and keep the existing aggregate `Service.stdinBytes` counter: admission requires the child cap, the role cap, and the aggregate cap to all hold. `Limits{ChildStdinBytes: 4, StdinBytes: 4}` therefore keeps its current semantics (the 4-byte aggregate binds before either 8 MiB role default).
  - Rejected: Deriving the split as `StdinBytes/2` - silently halves existing small-limit test callers (`StdinBytes: 4` would admit only 2 bytes per role) and couples role caps to the aggregate field.
- **(3851) Accept backoff mechanics (technical, auto-confirmed):** The `Accept()` retry delay starts at **250ms**, doubles per consecutive transient error up to **30s**, and resets to 250ms after a successful `Accept()`. The wait uses its own `s.opts.Clock.AfterFunc` timer local to the accept goroutine (never `Service.timer`/`timerGeneration`, which `scheduleLocked` owns for idle/cleanup scheduling), stopped on exit. The wait aborts only on `s.done`; it does not stop on `ctx.Done()` or `draining`, because a draining holder keeps accepting connections (`server.go:149` refuses only in `closed`) and `Serve` already turns `ctx` cancellation into `Shutdown`, after which the closed listener yields `net.ErrClosed` on the next `Accept()`.
  - Rejected: A 1s base copied from `cleanupRetry` (`server.go:297`) - FD exhaustion is usually brief and the accept path is interactive; aborting backoff on `ctx.Done()` - would stop accepting while a partial shutdown still needs client connections.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Preserve all existing `Service.mu` locking invariants: every stdin admission check (`child.go:252,536`), add (`child.go:279,542`), drain decrement (`child.go:490-492`), and release (`clearInputLocked`, `child.go:458-462`) must account to the child's stable role bucket without drifting the aggregate invariant.
- Normalize any new in-process `Limits` fields in `Limits.normalized()` (`types.go:118-137`) with zero-to-default and upper-bound checks; keep existing test callers (`Limits{ChildStdinBytes: 4, StdinBytes: 4}` in `child_limits_test.go:48-94`) coherent and explicit.
- Keep `Inventory.State` values (`accepting`, `draining`, `closed`) and error code `"capacity"` unchanged.
- Do not contradict `261213-feat-holder-daemon-lock-scope-and-socket-split` (`(3767)=b`, `(3772)=a` two-connection single-listener Core architecture).

## Prior Decisions

- 261213-feat-holder-daemon-lock-scope-and-socket-split (2026-12-13, commit): "Completed Phase 1 (lock-scope cleanup, per-child stdin/signal FIFO, Snapshot sequence ordering, Hub.Close ordering) and Phase 2 (Core harness/exec socket split, lazy exec dial, per-role census..." — bearing: supports
- 30f00c0691 (2026-12-13, commit): "Complete Phase 2 verification without editing the ticket, changing v1 wire framing, changing child epoch plus connection ownership, or adding holder processes." — bearing: constrains
- 1ded75f87e (2026-12-13, commit): "6c02da2f1c made Hub.Close wait for in-flight admissions before close(done)/cancel and client close, so a stalled Reserve/Spawn RPC delayed daemon shutdown by its 30s call timeout." — bearing: constrains
- 261213-bug-holderhub-detached-orphan-recovery-and-full-stop (2026-12-13, commit): "Acked-elsewhere: an orphan reclaim whose fence reports Status.Acked retires the entry and requests retirement." — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, commit): "Keep construction side-effect-free and inject clock, starter, transport and lifecycle hooks so readiness/publication and guarded retirement remain discovery-owned." — bearing: constrains
- dabbde7ee4 (2026-12-02, commit): "Direct Ctrl+C writes under p.mu could block KILL/Resize and race inputLoop. Queue through the existing bounded serialized input path instead." — bearing: constrains
- 1401c7e268 (2026-12-02, commit): "Core output and audit state remain memory-only. Explicit capture files remain Type 5 with one held handle; warm adapter operations create no per-child state files." — bearing: constrains
- f0210745cd (2026-12-02, commit): "Use one ensure/serve/discovery path parameterized by kind, retaining Core defaults and wrapper entrypoints. PTY state is confined to holders-go/pty so old nonrecursive readers ignore it (T0)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsholdergo/types.go, server.go, child.go, platform accept helpers, and unit tests |
| scope.surface | internal | Unexported Service fields, Limits normalization, and accept loop in internal/wsholdergo; no wire or CLI changes |
| scope.new_public_symbol | no | (3850) adds two exported fields to `Limits` inside `internal/wsholdergo` only; no package outside the module tree can import it and no wire/JSON/CLI surface changes |
| scope.new_type_contract | no | (3850) extends the in-process `Limits` struct (no JSON tags, not serialized); wire `Error`/`Inventory` types unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsholdergo/child_limits_test.go, cleanup_backoff_test.go, ensure_regression_test.go |
| complexity.reuse_points | confirmed | Existing cleanupRetry backoff pattern in server.go, fakeClock in child_test.go, retryOwnerAttach (ensure.go:262), and platform helpers (connectionRefused in ensure_unix.go/ensure_windows.go) |
| complexity.side_effect_risk | moderate | Touches Service.mu stdin accounting on spawn/queue/drain/clear and the Serve accept goroutine lifecycle |
| risk.correctness | moderate | Per-role stdin counters must stay consistent with ChildStdinBytes and aggregate StdinBytes across drain and failure paths |
| risk.fit | moderate | Must preserve Limits{ChildStdinBytes: 4, StdinBytes: 4} test callers, Inventory.State values, and net.ErrClosed retirement |
| risk.test | moderate | Requires deterministic fake net.Listener and fakeClock tests for transient Accept errors and role-bucket isolation without sleeps |
| risk.security_or_contract | moderate | Must preserve T0 wire compatibility, 16 MiB worst-case stdin memory bound, and net.ErrClosed shutdown behavior |

## Phases

### Phase 1: Role-Split Stdin Accounting and Transient Accept Backoff

1. **Role-split stdin budget (`types.go`, `server.go`, `child.go`):**
   - Keep the aggregate `Service.stdinBytes` counter and add per-role counters (`exec` vs non-exec derived from immutable `c.kind == "exec"`).
   - Add `Limits.ExecStdinBytes` / `Limits.NonExecStdinBytes` per (3850), normalized in `Limits.normalized()` (zero → 8 MiB, range 1..8 MiB): extend the positional defaults literal at `types.go:119` (or convert it to keyed fields) and the matching `p`/`d` slices, and add the 8 MiB upper bounds to the existing protocol-bounds clause (`types.go:133`), within the 16 MiB aggregate cap, retaining the 1 MiB per-child cap (`ChildStdinBytes`) and 256 KiB per-call cap (`types.go:19`).
   - Update spawn admission (`child.go:252-280`), `queueInputLocked` (`child.go:536-547`), `inputLoop` drain (`child.go:479-503`), and `clearInputLocked` (`child.go:458-462`) so every add/decrement updates the child's role bucket atomically under `Service.mu`.
   - Ensure saturation of `exec` stdin rejects further `exec` input with `"capacity"` while `lead`/`worker` children continue queueing input up to their own 8 MiB bucket (and vice versa).
2. **Transient listener `Accept()` error classification and backoff (`server.go`, platform helpers):**
   - Add build-tagged classification helpers (`isTransientAcceptError` on Unix for `EMFILE`/`ENFILE`, on Windows for `WSAEMFILE`/`WSAENOBUFS`) alongside explicit `errors.Is(err, net.ErrClosed)` check.
   - On transient error, back off via a goroutine-local `Clock.AfterFunc` timer per (3851): 250ms base, doubling to a 30s cap, reset after a successful `Accept()`, aborting immediately (timer stopped) when `s.done` closes.
   - Keep `net.ErrClosed` and unknown errors routing to `go s.Shutdown(...)` unchanged.
3. **Tests and verification (`w5090`):**
   - Unit tests for role-split stdin isolation (exec bucket full does not block lead/worker; lead/worker bucket full does not block exec; drain and exit release restore counters to zero; `TestPendingInputAndAggregateQueueBound` and invalid-limits validation pass).
   - Shared backoff behavior tests obtain their transient error from a small per-platform test helper (e.g. `transientAcceptSample()` in `_unix_test.go` / `_windows_test.go`) so the shared test carries no errno values; the classification table stays per platform. If `golang.org/x/sys/windows` lacks `WSAEMFILE`/`WSAENOBUFS`, use `syscall.Errno(10024)` / `syscall.Errno(10055)`, following the `WSAECONNREFUSED` pattern in `ensure_windows.go`.
   - Unit tests with a fake `net.Listener` (spoofing `127.0.0.1:<port>`) + `fakeClock` proving transient `EMFILE`/`ENFILE` (and Windows `WSAEMFILE`/`WSAENOBUFS` classification table) back off up to 30s without retiring the holder, recover when errors clear, exit cleanly on `s.done`/shutdown during backoff, and still retire immediately on `net.ErrClosed` (`ensure_regression_test.go`).
   - Verify on `w5090` with `go vet ./...` and `go test -race ./internal/wsholdergo ./internal/holderhub`.
   - Cross-compile the non-host build-tagged helpers: `GOOS=linux go vet ./internal/wsholdergo` and `GOOS=darwin go vet ./internal/wsholdergo` (when w5090 is Windows; mirror with `GOOS=windows` otherwise); record any skipped target in `### Result`.

### Result (033e87260d) - 2026-12-14

- **Landed:** `c84d022b86` splits the stdin budget by role. It adds `Limits.ExecStdinBytes`/`NonExecStdinBytes` (zero gives 8 MiB; allowed range 1..8 MiB) and the `Service.execStdin`/`nonExecStdin` counters. Spawn admission, `queueInputLocked`, the `inputLoop` drain and `clearInputLocked` all go through `stdinRoleLocked`/`stdinFitsLocked`/`addStdinLocked` under `Service.mu`, so the per-child, per-role and aggregate caps are checked together and `stdinBytes == execStdin + nonExecStdin` stays true. It also adds the `isTransientAcceptError` classifiers (Unix `syscall.EMFILE`/`ENFILE`; Windows `windows.WSAEMFILE`/`WSAENOBUFS`). `9842c43552` adds the accept-loop backoff: `nextAcceptBackoff` starts at 250ms, doubles up to 30s and resets after a successful `Accept()`. `waitAcceptBackoff` uses its own `Clock.AfterFunc` timer inside the accept goroutine and stops it on `s.done`. `net.ErrClosed` and unknown errors still call `Shutdown`, and `ErrClosed` is checked before the transient check. Tests: `accept_backoff_test.go` plus Unix/Windows classification tests. `033e87260d` adds `role_stdin_test.go`, which covers normalization, exec/non-exec isolation, the aggregate cap still applying, and counters going back to zero on drain and exit.
- **Verification (macOS host):** `gofmt -l internal/wsholdergo` printed nothing. `go vet ./...` passed with no warnings. `GOOS=windows go vet ./internal/wsholdergo` and `GOOS=linux go vet ./internal/wsholdergo` passed. `go test -race -count=1 ./internal/wsholdergo ./internal/holderhub` passed (134.1s / 10.9s). `TestTestwaitRatchet` passed. `GOOS=windows go test -c ./internal/wsholdergo` compiled.
- **Skipped:** the `w5090` host. No exec profile named `w5090` is configured, so every check ran on the macOS host. The Windows code was cross-vetted and cross-compiled but not run on Windows.
- **Decisions:** Unix classifiers use `syscall.EMFILE`/`ENFILE` (same errno values as `unix.*`), matching how `connectionRefused` already does it. `x/sys/windows` v0.30.0 exports `WSAEMFILE`/`WSAENOBUFS`, so the `syscall.Errno` fallback was not needed. Spawn admission checks `spec.Kind` because `c.kind` is only set after the check.
- **Review (lite):** `code-review-lite` and `code-review-performance:medium` both found nothing.
