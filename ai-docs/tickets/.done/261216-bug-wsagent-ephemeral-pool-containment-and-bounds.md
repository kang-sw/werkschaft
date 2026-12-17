---
title: "EphemeralPool Windows 프로세스 트리 격리, 웜 슬롯 LRU 상한, 크래시 디렉터리 정리 및 복구 바운드"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 6206b8bc66e2a6aa
sage-review-design-reviewed: 6206b8bc66e2a6aa
completed: 2026-12-17
---

# Harden wsagent EphemeralPool Against Orphaned Grandchildren, Unbounded Warm Slots, Crash Scratch Leaks, and Unbounded Recovery Waits

## Background

During the `holder-process-leak-audit` on 2026-12-16, four real leak/orphan failure modes were identified in daemon-side `agents-plugin-tool/internal/wsagent/` ephemeral execution (which bypasses `wsholdergo` holders at `agents-plugin-tool/internal/wsagent/stream.go#L128-L137`):

1. **Windows grandchild orphans and stdout-wait deadlock (`agents-plugin-tool/internal/wsagent/stream.go#L245-L274`, `agents-plugin-tool/internal/wsagent/stream.go#L392-L394`, `backend.go:769`):** Daemon-direct ephemeral child processes launch via plain `cmd.Start()`, and `execChild.kill()` / `stopChild()` terminate only the root process. On Windows, force-killing the root leaves orphaned grandchildren (`codex.exe`, `powershell.exe`). Moreover, `stream.go:266` waits for stdout reading to finish **before** calling `cmd.Wait()`, so a grandchild retaining the inherited stdout handle can stall `exited` indefinitely even when the root exits naturally.
2. **Unbounded warm-slot map (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L36-L42`, `agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L318-L324`, `agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L950-L966`):** `EphemeralPool` relies solely on its 5-minute idle TTL (`:36`) and has no warm-slot count cap (`MaxStateSessions` at `:163-L165, :836-L842` only bounds artifacts inside a single slot). Bursts of distinct ephemeral keys can hold many idle warm processes simultaneously until TTL expiry.
3. **Stale crash directories (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L405-L420`, `agents-plugin-tool/internal/wsagent/ephemeral_pool_start.go#L47-L54`, `agents-plugin-tool/internal/wsagent/ephemeral_pool_start.go#L121-L138`):** Ephemeral scratch cwd (`ws-ephemeral-cwd-*`) and isolated state (`ws-ephemeral-state-*`) directories use random names without recorded pool-owner leases. If the daemon crashes, those directories are never swept on restart; naive prefix/age/PID deletion is unsafe across concurrent daemons, multiple pools, PID reuse, and late-start cleanup goroutines.
4. **Unbounded recovery waits (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L850-L907`, `agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L971-L990`, `backend.go:787`):** `reclaimTurn` calls `Close()` (which can block on `stopChild`'s unbounded exit wait at `backend.go:787`) and then performs an unbounded `<-slot.pendingSend` (and the alternate recovery branch unconditionally joins its control goroutine at `:899-L901`), blocking pool shutdown at `:987-L988`. Clearing `pendingSend` early without retiring the old process generation would violate the ownership invariant at `ephemeral_pool.go:275` and `ephemeral_pool_test.go:1746, 1820`.

## Decisions

- **Owner approval (`holder-process-leak-audit` Proposal C narrowed to C1 ONLY, 2026-12-16 20:05–20:06 KST; ODQ `(5353)`–`(5357)` confirmed 2026-12-16 20:53 KST):**
  - Proceed strictly with **C1 (`EphemeralPool` real leak/orphan hardening)** as standalone bug ticket `261216-bug-wsagent-ephemeral-pool-containment-and-bounds` inside daemon `internal/wsagent` (zero `wsholdergo`, PTY, or persisted config-schema edits).
  - **Compatibility tier (`(5353)`):** **T0 transparent** — all hardening stays internal to daemon `internal/wsagent` process launch, in-memory warm-slot eviction, temp-dir lease cleanup, and turn reclamation; old and new binaries remain fully compatible with no shared store, holder protocol, or persisted config format changes.
  - **Warm-slot cap policy (`(5354)=a`):** Cap **idle retained warm slots only** (`inUse == 0`) at a fixed internal default (`DefaultMaxIdleWarmSlots = 8`, configurable via pool option in Go/tests) and trim oldest idle slots on release, acquisition, and periodic sweep without ever stalling or rejecting active in-use calls.
    - *Rejected:* Hard cap on total (busy + idle) concurrent slots with queueing or rejection (`(5354)` option b — unnecessary burst-concurrency stall/deadlock risk and new queue/config surface).
  - **Windows process-tree containment and pre-stdout-EOF fencing (`(5355)`):** Use start-suspended Windows Job Object containment (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, reusing `wslock`'s suspended-start/assign-before-resume pattern without unwanted CPU/QoS throttling) and fence the process tree before awaiting stdout EOF on both `stopChild` and natural root exit.
    - *Rejected:* Post-`cmd.Start()` job assignment (`wsext/proc_windows.go:53`) or relying solely on last-handle close after `cmd.Wait()` (spawn-before-assign race and stdout-holding grandchild deadlock at `stream.go:266`).
  - **Owned crash-directory startup sweep (`(5356)`):** Introduce a per-pool owned temp namespace guarded by an OS file lock/lease held for the pool's lifetime (including processes and late-start cleanup goroutines) and sweep only sibling namespaces whose lock is conclusively acquired at startup, leaving unmarked legacy directories untouched.
    - *Rejected:* Prefix, age, or PID-based temp-dir deletion (unsafe across concurrent daemons, multiple pools, PID reuse, and late-start cleanup goroutines at `ephemeral_pool_start.go:121`).
  - **Bounded close & recovery with generation retirement (`(5357)`):** Bound both `Close()`/`stopChild` termination (`backend.go:787`) and recovery goroutine joins (`<-slot.pendingSend` and control-goroutine join at `ephemeral_pool.go:850, 897`) with deterministic generation retirement on timeout (never reusing or deleting state of the timed-out generation while its old Send is still running; detaching the slot onto a fresh generation or erroring cleanly).
    - *Rejected:* Bounding only `<-slot.pendingSend` or clearing `pendingSend` early without retiring the timed-out generation (violates `ephemeral_pool.go:275` ownership invariant and `ephemeral_pool_test.go:1746, 1820`).
  - **Windows package boundary (`(5363)=a`, Owner confirmed).** Implement the suspended-start sequence in `internal/wsagent` using `internal/wslock/domain_windows.go:1018-1088` as a reference only. Preserve the wslock API and supervisor priority and QoS behavior.
    - *Rejected:* Exporting a shared wslock helper would extend C1 beyond the approved package boundary.
  - **Lease lifetime after shutdown (`(5364)`).** Decisions `(5356)` and `(5357)` require a bounded return and exclusive ownership through cleanup. If a generation or late start outlives `Close`, its cleanup work retains the pool lease until all processes, Send/control operations and late-start cleanup have finished. An indefinitely stuck owner retains the lock until process exit. A later startup must still acquire that lock before sweeping.
  - **Single-phase shutdown (`(5365)`).** Apply the bounded shutdown and lease guarantees of `(5357)` and `(5364)` to both Send paths. The synchronous call in `ephemeral_pool_turn.go:79` can hold `p.wg.Wait()` before recovery starts.
    - *Rejected:* Testing only two-phase `pendingSend` recovery leaves the synchronous path unprotected.
  - **Rejected (by design):** Proposal C2 (viewer-less/detached PTY terminal idle TTL) is explicitly rejected — terminals must stay alive indefinitely until the Owner explicitly closes them.
  - **Deferred / Held:** Proposal C3 (read-only holder summary MCP tool) is held and out of scope here.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Follow `ai-docs/manuals/performance.md` (bounded warm residency and cleanup without adding hot-path file I/O).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`: condition-based `wstestutil` waits or `ShortTimeoutContext`/`ShortTimeoutTimer` for intentional timeout-error tests; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- Follow `ai-docs/manuals/release-compatibility.md` (T0 transparent; no persisted config or wire/store contract change).
- Follow `ai-docs/manuals/shipped-surface-boundary.md` (applicable to `agents-plugin-tool/`).
- Limit all edits to daemon `internal/wsagent` including tests. Leave `internal/wslock` unchanged per `(5363)=a`. Zero `wsholdergo` edits and zero PTY terminal reaper edits. Preserve Go 1.23.0 module compatibility.

## Prior Decisions

- 261204-feat-pooled-compaction-self-fallback-2phase-timeout-and-default (2026-12-04, commit): "Retain gate ownership across timeout recovery." — bearing: constrains
- 1a8e5bf8fa (2026-12-02, commit): "Land owner-approved (2008)=a EphemeralPool and Supervisor Stage 1 timeout hardening" — bearing: supports
- e25f2f69e2 (2026-12-02, commit): "Recovery retains the gate and slot reference while bounded Interrupt, interrupted TurnEnd consumption, and Reset complete." — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit): "Passed pool lifetime context (p.ctx) to backend.Start while honoring per-call Timeout cancellation so in-process backends like werkLoop survive across warm turns." — bearing: constrains
- 755dab3d61 (2026-12-13, commit): "T0 compatibility: internal Windows process-creation attributes only; no protocol, schema, store or cross-version surface changes." — bearing: constrains
- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, commit): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/stream.go, backend.go, ephemeral_pool.go, ephemeral_pool_turn.go, ephemeral_pool_start.go and tests |
| scope.surface | internal | Daemon internal/wsagent only per (5363)=a. No wslock, persisted config or protocol edits. |
| scope.new_public_symbol | yes | Phase 1 proposes exported DefaultMaxIdleWarmSlots |
| scope.new_type_contract | yes | Phase 1 adds a configurable idle-slot cap to EphemeralPoolOptions; current options: agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L145-L168 |
| scope.test_surface | new-files | Phase 1 explicitly requires _windows_test.go coverage plus existing ephemeral_pool_test.go regressions |
| complexity.reuse_points | confirmed | Reference pattern only for suspended launch/assign/resume in wsagent — agents-plugin-tool/internal/wslock/domain_windows.go#L1018-L1088; SweepIdle unlock-before-close: agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L951-L966 |
| complexity.side_effect_risk | high | Process-tree termination and lease-based recursive deletion must preserve active generations and sibling pools |
| risk.correctness | high | Recovery must bound shutdown while retaining state and ownership until old Send exits |
| risk.fit | moderate | Adapting suspended launch inside wsagent must preserve pipe ownership and omit wslock supervisor priority, QoS and named domains. |
| risk.test | high | Windows grandchild stdout inheritance requires native execution; cross-compilation alone cannot verify containment |
| risk.security_or_contract | high | Namespace ownership and Job Object fencing determine which directories and processes may be destroyed |

## Phases

### Phase 1: EphemeralPool Containment, Warm-Slot LRU Cap, Owned Crash-Dir Sweep, and Bounded Recovery

#### Goals

1. **Windows process-tree containment and pre-stdout-EOF fencing (`stream.go`, `backend.go`):**
   - Contain daemon-direct ephemeral child processes (`stream.go:128`) in a Windows Job Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` using suspended-start / assign-before-resume (following the `wslock` pattern locally in `wsagent` per `(5363)=a` without introducing unwanted QoS/CPU throttling or named-domain side effects).
   - Explicitly fence/terminate the process tree during `execChild.kill()` / `stopChild()` AND when the root process exits so an inherited-stdout grandchild cannot deadlock `stream.go:266` before `cmd.Wait()`.
   - Keep non-Windows platforms clean and compiling with matching process-group termination behavior.
2. **Bounded warm-slot LRU eviction (`ephemeral_pool.go`):**
   - Cap **idle warm slots only** (`inUse == 0`, default `DefaultMaxIdleWarmSlots = 8`, configurable via pool option in Go/tests, per `(5354)=a`): select oldest `inUse == 0` entries under `p.mu`, remove them under lock, and close them outside `p.mu` (following `SweepIdle`, `agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L951-L966`), trimming on release as well as acquisition and periodic sweep so bursts settle immediately back to the cap without ever evicting or stalling active `inUse > 0` slots.
3. **Owned crash-directory startup sweep (`ephemeral_pool.go`, `ephemeral_pool_start.go`):**
   - Place each pool's `ws-ephemeral-cwd-*` and `ws-ephemeral-state-*` directories under a per-pool owned namespace guarded by a non-blocking OS lock/lease file held through the last process, retired generation and late-start cleanup, even after bounded shutdown returns (decision `(5364)`).
   - On pool initialization, sweep sibling owned namespaces only when their lease lock can be conclusively acquired (never deleting active pools, concurrent daemons' namespaces, or unmarked legacy temp directories).
4. **Bounded `reclaimTurn` / `Close` recovery (`ephemeral_pool.go`, `backend.go`):**
   - Bound both `stopChild()` / `Close()` exit waiting (`backend.go:787`) and `<-slot.pendingSend` / control-goroutine joins (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L850-L907`) so neither turn reclamation nor pool shutdown (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L987-L988`) can wedge indefinitely.
   - Cover the single-phase path in `ephemeral_pool_turn.go:69-81` as well. A blocked synchronous Send must allow bounded pool shutdown even when it has yet to enter `reclaimTurn`. Retain the retired generation's state and lease until cleanup completes.
   - Preserve the `ephemeral_pool.go:275` ownership invariant and `ephemeral_pool_test.go:1746, 1820` regression: on recovery timeout, retire the old process generation without reusing it or deleting its state directory while its Send goroutine is still active.
5. **Regression tests:**
   - Unit tests for warm-slot LRU cap trimming on release/acquisition/sweep without evicting `inUse > 0` slots.
   - Unit tests for per-pool owned namespace startup sweep (sweeps unlocked crashed namespaces, strictly skips live-locked sibling pool namespaces and unmarked directories).
   - Unit tests for bounded `reclaimTurn` / pool shutdown with separate wedged single-phase Send, two-phase `pendingSend` and stuck Close cases, verifying generation retirement and preserving `ephemeral_pool_test.go:1746`. Hold a late start or retired generation past shutdown, verify another pool cannot sweep its namespace, then release the barrier and verify cleanup and lease release.
   - Windows build/unit tests (`_windows_test.go` + cross-compile `GOOS=windows GOARCH=amd64 go test -c ./internal/wsagent`) verifying suspended-start Job Object containment and grandchild-holding-stdout termination.

#### Verification

- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wsagent -run 'TestEphemeral|TestStream|TestStopChild'`
  - `go test -race -count=1 ./internal/wsagent`
  - Run the Windows containment tests on native Windows for both explicit stop and natural root exit with a grandchild holding stdout. Record the native result separately from the build check.
  - `GOOS=windows GOARCH=amd64 go test -c ./internal/wsagent` (remove compiled `.test.exe` after check)
  - `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (definitions: `agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98`, `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206`).

### Result (5e2ac886d9) - 2026-12-17

Ephemeral streams now launch in a private Windows kill-on-close job with assignment before resume, or a Unix process group. The root waiter fences descendants before draining inherited output. A shutdown timeout leaves exit publication with the waiter. Each retired generation keeps its state until Send, control, Close and actual child exit complete, including failed handshakes and late starts. Pool shutdown shares one nine-second budget across slots.

The pool indexes idle slots by final release and keeps eight by default. Active and queued references stay outside the index. Startup sweeps only namespaces with a matching versioned marker, directory and lock identities, and a successfully acquired OS lease. Creation stays lazy for backends that use no scratch files. This remains T0. The new paths are private temporary files, and the old top-level scratch directories are ignored (base `ephemeral_pool.go:415` and `ephemeral_pool_start.go:48`, new `ephemeral_pool_namespace.go:119-201`). No holder, config, protocol or shared store changed.

#### Verification on macOS arm64

- Focused `go test -race -count=1 ./internal/wsagent -run 'TestEphemeral|TestStream|TestStopChild'` passed with 194 tests and subtests, two skips and zero warnings.
- Full `GOTOOLCHAIN=go1.23.12 go test -race -count=1 -parallel 8 -timeout 25m ./internal/wsagent` passed with 6,783 tests and subtests, eight helper, probe or real-holder skips and 33 existing fixture warning lines. The default Go 1.26.2 attempt hit the ten-minute timeout under load. Five sample failures passed twice in isolation. The first Go 1.23.12 run had one transient capability-grant snapshot failure. It passed ten isolated race runs and the unchanged full rerun. No race was reported.
- `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, Windows amd64 `go test -c -o <temporary-directory>/ ./internal/wsagent/...` and `GOOS=windows GOARCH=amd64 go vet ./internal/wsagent/...` passed with zero warnings. The PE32+ test executable was removed.
- Native Windows execution remains pending before integration. Run `go test -count=1 -v ./internal/wsagent -run '^(TestEphemeralWindowsJobExplicitStop|TestEphemeralWindowsJobNaturalExit|TestStopChildBoundsBlockedInputAndMissingExit)$'` on Windows.

#### Review and residual risk

Full correctness, fit, test and performance review covered `19f17cbae1..5e2ac886d9`. No outstanding Critical or Important findings. Fit noted that the subprocess and full-grace fixtures also run under `-short`.

Under (5364) the lead accepted the Unix hard-crash window. If the daemon is killed abruptly, its lease is released and a child ignoring EOF may survive into a later startup sweep. The daemon keeps the lease private and holds it across bounded Close and all deferred cleanup while it is alive.
