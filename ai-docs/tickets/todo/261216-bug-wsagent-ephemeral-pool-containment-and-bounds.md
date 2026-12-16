---
title: "EphemeralPool Windows 프로세스 트리 격리, 웜 슬롯 LRU 상한, 크래시 디렉터리 정리 및 복구 바운드"
---

# Harden wsagent EphemeralPool Against Orphaned Grandchildren, Unbounded Warm Slots, Crash Scratch Leaks, and Unbounded Recovery Waits

## Background

During the `holder-process-leak-audit` on 2026-12-16, three real leak/orphan failure modes were identified in daemon-side `agents-plugin-tool/internal/wsagent/` ephemeral execution (which bypasses `wsholdergo` holders at `stream.go:128`):

1. **Windows grandchild orphans and stdout-wait deadlock (`stream.go:128, 245, 266, 392`, `backend.go:769`):** Daemon-direct ephemeral child processes launch via plain `cmd.Start()`, and `execChild.kill()` / `stopChild()` terminate only the root process. On Windows, force-killing the root leaves orphaned grandchildren (`codex.exe`, `powershell.exe`). Moreover, `stream.go:266` waits for stdout reading to finish **before** calling `cmd.Wait()`, so a grandchild retaining the inherited stdout handle can stall `exited` indefinitely even when the root exits naturally.
2. **Unbounded warm-slot map (`ephemeral_pool.go:36, 319, 950`):** `EphemeralPool` relies solely on its 5-minute idle TTL (`:36`) and has no warm-slot count cap (`MaxStateSessions` at `:163, :836` only bounds artifacts inside a single slot). Bursts of distinct ephemeral keys can hold many idle warm processes simultaneously until TTL expiry.
3. **Stale crash directories (`ephemeral_pool.go:406`, `ephemeral_pool_start.go:47, 121`):** Ephemeral scratch cwd (`ws-ephemeral-cwd-*`) and isolated state (`ws-ephemeral-state-*`) directories use random names without recorded pool-owner leases. If the daemon crashes, those directories are never swept on restart; naive prefix/age/PID deletion is unsafe across concurrent daemons, multiple pools, PID reuse, and late-start cleanup goroutines.
4. **Unbounded recovery waits (`ephemeral_pool.go:850, 897, 987`, `backend.go:787`):** `reclaimTurn` calls `Close()` (which can block on `stopChild`'s unbounded exit wait at `backend.go:787`) and then performs an unbounded `<-slot.pendingSend` (and the alternate recovery branch unconditionally joins its control goroutine at `:897`), blocking pool shutdown at `:987`. Clearing `pendingSend` early without retiring the old process generation would violate the ownership invariant at `ephemeral_pool.go:275` and `ephemeral_pool_test.go:1746, 1820`.

## Decisions

- **Owner approval (`holder-process-leak-audit` Proposal C narrowed to C1 ONLY, 2026-12-16 20:05–20:06 KST):**
  - Proceed strictly with **C1 (`EphemeralPool` real leak/orphan hardening)** inside daemon `internal/wsagent` (zero `wsholdergo` or PTY edits).
  - **Rejected (by design):** Proposal C2 (viewer-less/detached PTY terminal idle TTL) is explicitly rejected — terminals must stay alive indefinitely until the Owner explicitly closes them.
  - **Deferred / Held:** Proposal C3 (read-only holder summary MCP tool) is held and out of scope here.

## Open Decision Queue

Last ID: (5357)

- (5353) [open] [announced] Standalone bug ticket stem `261216-bug-wsagent-ephemeral-pool-containment-and-bounds` (`todo/` -> `ready/` on settle) with T0 transparent compatibility tier and zero `wsholdergo` or persisted config-schema changes.
  Citation: `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md` — all hardening stays internal to daemon `internal/wsagent` process launch, in-memory warm-slot eviction, temp-dir lease cleanup, and turn reclamation, with no shared store, holder protocol, or persisted config format changes.
- (5354) [open] [policy] Warm-slot cap policy for `EphemeralPool`: cap **idle warm slots only** (`inUse == 0`) with LRU eviction vs enforce a hard cap on total concurrent slots?
  Context: `EphemeralPool` currently allows unbounded warm slots until the 5-minute idle TTL fires (`ephemeral_pool.go:36, 319, 950`). Existing locking tracks `inUse` before the per-slot gate and updates `lastUsed` on release (`ephemeral_pool.go:423, 453`), so evicting oldest `inUse == 0` entries on release, acquisition, and sweep follows `SweepIdle` (`:954`) cleanly without starving active callers.
  Options:
  - a: Cap **idle retained warm slots** (`inUse == 0`) at a fixed internal default (e.g., `DefaultMaxIdleWarmSlots = 8`, configurable via pool option in Go/tests) and trim oldest idle slots on release, acquisition, and sweep (never stalling or rejecting active in-use calls). (Recommended)
  - b: Enforce a strict hard cap on **total** (busy + idle) slots, queueing or rejecting new ephemeral calls when all slots are busy.
  Recommendation: a — prevents unbounded idle process retention after bursts while keeping burst concurrency deadlock-free and requiring no new queue/rejection policy or persisted config knob.
- (5355) [open] [technical] Use start-suspended Windows Job Object containment (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`, reusing `wslock`'s suspended-start/assign-before-resume pattern without unwanted CPU/QoS throttling) and fence the process tree before awaiting stdout EOF on both `stopChild` and natural root exit.
  Suspended-start Job Object + pre-stdout-EOF fencing over post-`cmd.Start()` job assignment (`wsext/proc_windows.go:53`) or relying only on last-handle close after `cmd.Wait()` - post-start assignment has a spawn-before-assign race, and `stream.go:266` awaits stdout EOF before `cmd.Wait()` so a grandchild holding stdout would deadlock `exited` unless tree fencing runs proactively when stopping or once the root exits.
- (5356) [open] [technical] Introduce a per-pool owned temp namespace with an OS file lock/lease held for the lifetime of the pool (including processes and late-start cleanup goroutines) and sweep only namespaces whose lock is conclusively acquired at startup, leaving unmarked legacy directories untouched.
  Locked per-pool owned namespace over prefix/age/PID-based temp-dir deletion - prefix, age, or PID heuristics cannot prove safety across concurrent daemons, multiple pools in one host, PID reuse, or late-start cleanup goroutines (`ephemeral_pool_start.go:121`).
- (5357) [open] [technical] Bound BOTH `Close()`/`stopChild` termination and recovery goroutine join (`<-slot.pendingSend` and control-goroutine join at `ephemeral_pool.go:850, 897`) with deterministic generation retirement on timeout (blocking reuse or state deletion of the timed-out generation while its old Send is still running, detaching the slot onto a fresh generation or erroring cleanly).
  Bounded close + generation retirement over bounding only `<-slot.pendingSend` or clearing `pendingSend` early - `stopChild` (`backend.go:787`) can itself block indefinitely, and clearing `pendingSend` while the old Send still runs violates the ownership invariant at `ephemeral_pool.go:275` and regression `ephemeral_pool_test.go:1746, 1820`.

## Constraints

- Follow `ai-docs/manuals/performance.md` (bounded warm residency and cleanup without adding hot-path file I/O).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`: condition-based `wstestutil` waits or `ShortTimeoutContext`/`ShortTimeoutTimer` for intentional timeout-error tests; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- Follow `ai-docs/manuals/release-compatibility.md` (T0 transparent; no persisted config or wire/store contract change).
- Follow `ai-docs/manuals/shipped-surface-boundary.md` (applicable to `agents-plugin-tool/`).
- Strictly daemon `internal/wsagent` (plus any clean exported option/helper in `internal/wslock` if reused without regressing `wslock`). Zero `wsholdergo` edits and zero PTY terminal reaper edits. Preserve Go 1.23.0 module compatibility.

## Phases

### Phase 1: EphemeralPool Containment, Warm-Slot LRU Cap, Owned Crash-Dir Sweep, and Bounded Recovery

#### Goals

1. **Windows process-tree containment and pre-stdout-EOF fencing (`stream.go`, `backend.go`):**
   - Contain daemon-direct ephemeral child processes (`stream.go:128`) in a Windows Job Object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` using suspended-start / assign-before-resume (reusing `wslock`'s tested Windows job-object machinery without introducing unwanted QoS/CPU throttling or named-domain side effects).
   - Explicitly fence/terminate the process tree during `execChild.kill()` / `stopChild()` AND when the root process exits so an inherited-stdout grandchild cannot deadlock `stream.go:266` before `cmd.Wait()`.
   - Keep non-Windows platforms clean and compiling with matching process-group termination behavior.
2. **Bounded warm-slot LRU eviction (`ephemeral_pool.go`):**
   - Apply the settled warm-slot cap (`(5354)`): select oldest `inUse == 0` entries under `p.mu`, remove them under lock, and close them outside `p.mu` (following `SweepIdle`, `:954`), trimming on release as well as acquisition and periodic sweep so bursts settle immediately back to the cap without evicting active slots.
3. **Owned crash-directory startup sweep (`ephemeral_pool.go`, `ephemeral_pool_start.go`):**
   - Place each pool's `ws-ephemeral-cwd-*` and `ws-ephemeral-state-*` directories under a per-pool owned namespace guarded by a non-blocking OS lock/lease file held until pool shutdown finishes all processes and late-start cleanup goroutines.
   - On pool initialization, sweep sibling owned namespaces only when their lease lock can be conclusively acquired (never deleting active pools, concurrent daemons' namespaces, or unmarked legacy temp directories).
4. **Bounded `reclaimTurn` / `Close` recovery (`ephemeral_pool.go`, `backend.go`):**
   - Bound both `stopChild()` / `Close()` exit waiting (`backend.go:787`) and `<-slot.pendingSend` / control-goroutine joins (`ephemeral_pool.go:850, 897`) so neither turn reclamation nor pool shutdown (`:987`) can wedge indefinitely.
   - Preserve the `ephemeral_pool.go:275` ownership invariant and `ephemeral_pool_test.go:1746, 1820` regression: on recovery timeout, retire the old process generation without reusing it or deleting its state directory while its Send goroutine is still active.
5. **Regression tests:**
   - Unit tests for warm-slot LRU cap trimming on release/acquisition/sweep without evicting `inUse > 0` slots.
   - Unit tests for per-pool owned namespace startup sweep (sweeps unlocked crashed namespaces, strictly skips live-locked sibling pool namespaces and unmarked directories).
   - Unit tests for bounded `reclaimTurn` / pool shutdown with a wedged Send / stuck close, verifying generation retirement and preserving `ephemeral_pool_test.go:1746`.
   - Windows build/unit tests (`_windows_test.go` + cross-compile `GOOS=windows GOARCH=amd64 go test -c ./internal/wsagent`) verifying suspended-start Job Object containment and grandchild-holding-stdout termination.

#### Verification

- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wsagent -run 'TestEphemeral|TestStream|TestStopChild'`
  - `go test -race -count=1 ./internal/wsagent`
  - `GOOS=windows GOARCH=amd64 go test -c ./internal/wsagent` (remove compiled `.test.exe` after check)
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
