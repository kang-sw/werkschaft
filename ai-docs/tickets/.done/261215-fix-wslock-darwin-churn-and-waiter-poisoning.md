---
title: "wslock Darwin 프로세스 테이블 천 패리티 보완 및 데드홀더 ProofChurnError 대기자 오염 수정"
related:
  261212-bug-wslock-domain-proc-churn-and-payload-result-isolation: "predecessor — introduced Linux nonmembers cache and RetainResult; Darwin parity and queued waiter handling remained incomplete"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: de91863e1e14901e
sage-review-completeness-reviewed: de91863e1e14901e
completed: 2026-12-15
---

# Fix wslock Darwin Process Table Churn Parity and Queued Waiter Poisoning

## Background

During a live 11-way parallel `ws/exec.locked` dogfood run on Darwin, a queued job at queue position 11 failed after 59.6s with exit code 3 and zero payload output:

```text
ws-mcp lock: wslock: process table churn prevented stable emptiness proof (supervisor dead; no domain member observed in 16 attempts)
```

The same Darwin `wslock` exit 3 recurred across further dogfood sessions: Home Main sweeps 5 and 7 right after a daemon swap, Home Main sweep 4 on a heavy-load narrow `-run` test, a Sub worker twice under lock contention (one after roughly 9 minutes queued), and another Sub worker twice on a plain `go build ./...` under multi-worker contention. These runs reported the failure in lead/worker sessions; no transcript is stored in the repository.

(`cmd/ws-mcp/lock.go:257-261,589-606`; `internal/wslock/proof.go:11,26-33`; `internal/wslock/domain_darwin.go:25` where `darwinMaxEmptySnapshotRetries = 16`.)

Source inspection verified two compounding root causes:

1. **Incomplete Darwin/Linux parity in `darwinSessionWindow` (`agents-plugin-tool/internal/wslock/domain_darwin.go:548-911` vs `agents-plugin-tool/internal/wslock/domain_linux.go:485-776` from commit `9211916d` / `261212-bug-wslock-domain-proc-churn-and-payload-result-isolation`):**
   - **`sawVanished` discards S1 work (`domain_darwin.go:735-738`):** When `sawVanished` is true, `darwinSessionWindow` restarts before S2 and discards all `checkedStarts` returned by `scanDarwinSnapshot` without populating `nonmembers`.
   - **S2 survival check rejects clean exits (`domain_darwin.go:799-806`):** The post-S2 loop sets `stable = false` on any clean exit (`!ok`) of an unrelated same-UID process between S1 and S2 instead of rejecting only PID reuse (`ok && start2 != start1`).
   - **S2 newcomer `ESRCH` lacks `sameUID` guard, skips `start == 0`, and skips nonmember caching (`domain_darwin.go:784-797`):**
     - Line `:784` checks `checkedStarts[pid] != start && nonmembers[pid] != start`; when `start == 0`, absent map lookups return `0`, so `0 != 0` evaluates to `false` and silently skips S2 `getsid` verification.
     - Line `:790` retries on `unix.ESRCH` without checking `sameUID`, unlike S1 (`:880-883`) and S2 `EPERM` (`:794`).
     - Verified S2 newcomers and foreign-UID processes whose `getsid` succeeded (`err == nil && sid != targetSID`) are never cached in `nonmembers` (S1 `:906-908` only inserts `sameUID` processes into `checkedSameUID`), so every retry re-queries `getsid` on them.
   - **Outer `Fence` retries discard `nonmembers` (`domain_darwin.go:562-598,698`):** `Fence` calls `d.scanWindow(ctx, w)` on every attempt (`:564`), and `darwinSessionWindow` allocates a fresh `nonmembers := make(map[int]uint64)` on every call (`:698`), throwing away all verified `(pid, start)` nonmembers across outer `Fence` retries and repeated `inspect` calls. Line `:704` also contains a minor dead store (`started := now()`), immediately overwritten at `:718`.

2. **Dead-holder `*ProofChurnError` poisons innocent queued waiters (`agents-plugin-tool/internal/wslock/lock.go:421-464,705-729`; `agents-plugin-tool/cmd/ws-mcp/lock.go:265-283,589-606,608-612,683-689,742-752`):**
   - `RetainResult` (`cmd/ws-mcp/lock.go:683-689,742-752`) combined with `defer func() { _ = lease.Abandon() }()` (`:612`, `internal/wslock/lock.go:915-936`) intentionally retains a dead-holder lock record on disk when post-payload cleanup hits `*wslock.ProofChurnError`.
   - Any queued waiter polling peers in `Lock.AcquireWithOptions` (`internal/wslock/lock.go:701-729`) calls `l.inspect(ctx, other)` (`:705`), receives `*ProofChurnError` (from `p.domain.Fence(ctx)` at `:432-433`, or `errors.Join(ErrDomainNotEmpty, err)` from `domainEmpty(ctx, p.domain)` at `:435-437`), and immediately aborts acquisition (`if inspectErr != nil { return nil, inspectErr }` at `:706-708`).
   - `cmd/ws-mcp/lock.go:589-606` propagates that error (`errors.Is(err, wslock.ErrDomainNotEmpty)` at `:597` or `fail(3, err)` at `:606`) and exits with code 3 and zero payload output without ever admitting the queued job.

## Decisions

- **Compatibility tier: `T0` transparent (`ai-docs/manuals/release-compatibility.md`).**
  - Changes stay internal to `internal/wslock` containment proof and wait-loop handling.
  - Zero changes to `wslock.Identity` (`internal/wslock/platform.go:15-21`), lock record JSON/filename schema (`internal/wslock/lock.go:3,127-145,150-152`), `wslockremote` `ProtocolVersion = 1` frames (`internal/wslockremote/frame.go:18`), `FeatureResultRetained` / `StateResultRetained` (`internal/wslockremote/control.go:67,76`), `ProofChurnError` type (`internal/wslock/proof.go:26-35`), or controller exit-3 / `RetainResult` contracts for a job's own containment failures (`cmd/ws-mcp/lock.go:589-606,683-689,742-752`).
  - Older and newer binaries share the exact same on-disk lock records and remote wire protocol with no data loss or compatibility boundary.

- **Bug 1 — Darwin `darwinSessionWindow` soundness and Linux parity (`agents-plugin-tool/internal/wslock/domain_darwin.go`):**
  - **(a) `sawVanished` + S2 identity confirmation:** When `sawVanished` is true and `len(checkedStarts) > 0`, still run S2 to confirm surviving `(pid, start)` nonmembers into `nonmembers` (only when `start1 != 0 && ok && start2 == start1`) while still forcing a retry because of `sawVanished`. Skip S2 when `sawVanished && len(checkedStarts) == 0` (preserving `TestDarwinSnapshotDrainBudget`'s `Attempts == 4` fake-clock expectation at `domain_darwin_test.go:311-327`).
    - *Rejected:* Blindly committing `checkedStarts` into `nonmembers` without S2 — unsound if an S1 session member exited and its PID was reused before `getsid`.
  - **(b) S2 clean exit (`!ok`) vs PID reuse (`ok && start2 != start1`):** In S2 verification (`:799-806`), treat only PID reuse (`ok && start2 != start1`) as `stable = false`. Clean disappearance (`!ok`) of a verified S1 nonmember no longer invalidates stability, and `nonmembers[pid] = start1` is cached only when `ok && start2 == start1 && start1 != 0`. Soundness matches Linux's accepted vanish-after-reuse bound (`domain_linux.go:658-659`, XNU `PID_MAX=99999`). Update `TestDarwinEmptySnapshotRetriesBackOffAndRemainBounded` (`domain_darwin_test.go:147-183`) and `TestDarwinEmptySnapshotCancellationAtRetryAdmission` (`:185-215`) to trigger retry churn via `ESRCH` or `start2 != start1` PID reuse instead of S2 `!ok`. `TestDarwinVerifiedNonmembersConverge` "reuse" mode (`domain_darwin_test.go:262-266`, `wantCalls=6` / `wantQueries=4`) also relies on S2 `!ok` forcing a retry; recompute its expectations under (b). Every direct `darwinSessionWindow` test call site (including the `d.scan` injection near `:319`) gains the persisted-nonmembers argument from (d).
  - **(c) S2 newcomer `ESRCH`, `start == 0` guard, and nonmember caching:** Guard S2 newcomer `ESRCH` (`:790`) with `sameUID` (matching S1 `:880-883` and S2 `EPERM` `:794`). Fix `:784` to check explicit map presence (`cStart, cOK := checkedStarts[pid]; nmStart, nmOK := nonmembers[pid]`) and always verify when `start == 0` (never cache `start == 0`). Record the soundness argument for the S2 foreign-UID `ESRCH` exemption in a code comment rather than relying on S1 parity: S2 has no later snapshot to backstop a vanished foreign process, but a target-session S2 newcomer requires an S1 ancestor member that slipped through, which without a same-UID S1 vanish must itself be a foreign-UID `ESRCH`/`EPERM` slip already inside the existing foreign-UID exemption. Remove the dead store `started := now()` at `:704`.
    - (4188) Nonmember caching keeps the `9211916d` rule: only `(pid, start)` identities verified nonmember by `getsid` in S1 (`err == nil && sid != targetSID && start != 0`) and present unchanged in S2 enter `nonmembers`. S2 newcomers verified at S2 are NOT cached in that window; they are re-verified on the next pass and cached through the normal S1→S2 path. Foreign-UID S1 identities whose `getsid` succeeded are cached on the same S1→S2 confirmation, but tracked in a set separate from `checkedStarts` so their exit or PID reuse never affects `stable` (no new churn source).
      - *Rejected:* Caching S2 newcomers and foreign-UID `getsid` successes immediately after one `getsid` — reverses `9211916d` and contradicts 1(a)'s rejection of the same shortcut for S1 entries, for a saving of one `getsid` per newcomer per window.
  - **(d) Persist `nonmembers` across outer `Fence` retries and repeated `inspect` calls:** Persist `nonmembers map[int]uint64` (keyed by `start != 0`) on `*darwinDomain` guarded by `mu`, pass it into `darwinSessionWindow` by copy-in/merge-out (copy under `mu` before the window; after it, under `mu`, delete from `d.nonmembers` every PID absent from the window's last S1, then add the newly verified entries — a plain union would resurrect pruned entries and defeat the memory bound; adding concurrently verified entries is sound because a live `(pid, start)` never reverts to membership) so `d.mu` is never held across a proof window that `Probe` (`domain_darwin.go:449-450`), `snapshotDescendants` (`:349`) and `trackedCopy` (`:394`) would otherwise stall on, and prune stale PIDs absent from S1 on each scan so resident memory stays bounded to the live process count. This is sound because `(pid, start)` session non-membership is closed under fork for a fixed `targetSID` (unlike Linux's start-less `map[int]bool`, which stays window-scoped).

- **Bug 2 — Isolate queued waiters from dead-holder `*ProofChurnError` (`agents-plugin-tool/internal/wslock/lock.go`):**
  - Keep `l.inspect(ctx, e)` (`lock.go:421-464`) returning `(false, false, err)` unchanged so `ReapIfDead` (`reap.go:37`, `reap_test.go:59-77`, `internal/wslockview/projector.go:204,520`) preserves its exact one-shot contract.
    - *Rejected:* Swallowing `*ProofChurnError` inside `l.inspect` — would break `ReapIfDead` error reporting.
  - Handle `*ProofChurnError` inside `Lock.AcquireWithOptions` (`lock.go:705-729`): when `errors.As(inspectErr, &churn)` is true, do NOT abort acquisition and do NOT delete the dead-holder record (`removed = false`, `suspected = false`). Fall through to `l.loadPeer(other)` (`:712`) so the unverified dead peer's slots and queue position remain counted in occupancy (`:720-728`): conflicting or exclusive waiters stay blocked until a subsequent poll or another peer/`ReapIfDead` reaps it, while non-conflicting multi-slot peers can still acquire free slots safely.
  - **Context cancellation vs deadline semantics (critical `lockCanceledCleanly` invariant at `cmd/ws-mcp/lock.go:265-283,600`):** When `ctx` is canceled (`context.Canceled`), `AcquireWithOptions` MUST NOT join any peer churn error onto `ctx.Err()` (the existing deferred `errors.Join(err, a.finish())` at `lock.go:676-688` may still wrap it; `lockCanceledCleanly` unwraps single-child joins) so `lockCanceledCleanly` returns `true` and user cancellation does not turn into exit 3. Only join peer churn errors on `context.DeadlineExceeded` (scope per (4187)) so wait timeouts surface clear churn diagnostics. The `ws-mcp lock` controller (`cmd/ws-mcp/lock.go:581`) acquires with a cancel-only context, so today this join serves deadline-bearing callers and tests only; note this in a code comment.
  - **Bounded per-peer inspect cooldown under parallel churn:** Track per-peer next-inspect time (using `l.options.Now()` and scaled from `l.options.Poll`) so 10 queued waiters do not simultaneously hammer `kern.proc.all` every 50ms while still calling `l.list()` + `l.loadPeer(other)` every `Poll` tick so external reaping wakes waiters within one `Poll` interval on ticks where every churning peer is cooling down. A tick that does inspect a churning Dead peer runs one full proof window before `*ProofChurnError` returns, so its wake latency is bounded by that window, not by `Poll`; tests must not assert one-`Poll` wake on an inspect tick.
    - (4186) Cooldown schedule and scope: state is local to one `AcquireWithOptions` call, keyed by peer `entry.id`; after a peer `*ProofChurnError` the next `inspect` of that peer waits `2×Poll`, doubling per consecutive churn result, capped at 1s; the state resets when the peer disappears from `l.list()` or `inspect` returns without error. While cooling down, the peer is counted via `l.loadPeer` exactly as an un-removed, non-suspected peer.
      - *Rejected:* Cooldown state shared across `Lock` instances or persisted on disk — adds cross-instance coordination with no benefit, since each queued controller process owns its own `Lock`; a 2s cap — doubles worst-case wake latency after a peer's churn clears with no measurable scan savings at 11-way load.
  - (4187) Churn diagnostic scope on deadline: each peer's cooldown state holds that peer's latest `*ProofChurnError` and clears with the cooldown reset. On `context.DeadlineExceeded`, `AcquireWithOptions` joins `ctx.Err()` with the churn errors of peers still in churn state at that tick (ordered by entry id); peers that vanished or recovered contribute nothing.
    - *Rejected:* Keeping the last observed churn error across the whole wait — would blame a peer that already cleared when the wait actually timed out behind a live holder.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation Conventions:**
  - `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`): all new or modified tests MUST use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `ShortTimeoutContext` / fake clocks; zero new `time.Sleep`, `time.After`, or positive-budget `WaitFor`/`Deadline`; do NOT touch or add baseline rows in `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wslock-2612-01.tsv`; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
  - `ai-docs/manuals/release-compatibility.md`: `T0` transparent contract.
  - `ai-docs/manuals/performance.md`: bounded `nonmembers` memory pruned to live S1 PIDs; bounded per-peer `inspect` cooldown to avoid redundant process-table scans under parallel wait load.
- **Host-neutral lock/profile discipline (`(3909)=a`):** Never hardcode any machine-specific profile name in code, tests, or documentation.
- **Cross-platform preservation:** Preserve Windows and Linux builds/tests without regressing `internal/wslock/domain_linux.go` or `internal/wslock/domain_windows.go`.
- **Existing contract preservation:** Preserve `ReapIfDead` (`internal/wslock/reap_test.go`) and controller own-cleanup `RetainResult`/exit-3 tests (`cmd/ws-mcp/lock_result_retained_test.go`, `cmd/ws-mcp/lock_remote_result_retained_test.go`).

## Prior Decisions

- 261214-refactor-hot-package-test-wait-migration (2026-12-15, Result): "**What landed** (7 commits, `2fe23578e1..9db1d51d03`, 126 files changed, T0 test-only + baseline TSV shrinkage with zero production code/binary/wire/store changes):" — bearing: constrains
- 02bc0fbb (2026-12-14, commit): "TestLockControllerRetainedResult replaces the deferred late ReleaseContext cleanup with a direct non-deferred assertion after runLockControllerCore returns" — bearing: constrains
- 261212-bug-wslock-domain-proc-churn-and-payload-result-isolation (2026-12-13, commit): "261212-bug-wslock-domain-proc-churn-and-payload-result-isolation completed, reviewed clean (code+perf), closed to .done/, worktree released; unblocks Home Mac 261209." — bearing: supports
- 31412262 (2026-12-12, commit): "ProofChurnError is the ONLY signal cmd/ws-mcp may branch on to preserve a payload result after teardown failure (ticket decision 3569)" — bearing: constrains
- 9211916d (2026-12-12, commit): "Darwin caches only exact pid/start identities verified nonmember by getsid in S1 and present unchanged in S2; reused identities are fresh candidates. Existing foreign-UID policy is retained." — bearing: constrains (retained by (4188))
- 92e3bf0d (2026-12-10, commit): "Keep the established exported spine and type-5 atomic publication protocol: acquired_at and tier land in the same write as every tentative held claim, including static lanes." — bearing: constrains
- fc8b2c82 (2026-12-08, commit): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/domain_darwin.go, domain_darwin_test.go, lock.go, lock_test.go |
| scope.surface | public-interface | Lock.AcquireWithOptions wait-loop error and retry behavior; domain_darwin internals are unexported |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wslock/domain_darwin_test.go, lock_test.go |
| complexity.reuse_points | confirmed | scanDarwinSnapshot, unixProofWindow, unixFenceBackoff, l.inspect, l.loadPeer, l.options.Now, l.options.Poll |
| complexity.side_effect_risk | high | Darwin session-membership caching soundness, slot occupancy accounting, and queued waiter wake or cancellation behavior |
| risk.correctness | high | S1/S2 snapshot race windows, S2 newcomer caching vs PID reuse, persistent nonmembers pruning, and DeadlineExceeded vs Canceled error composition |
| risk.fit | moderate | extends darwinDomain and Lock peer tracking while preserving ReapIfDead, lockCanceledCleanly, and T0 compatibility |
| risk.test | high | deterministic Darwin snapshot/getsid injection and fake-clock waiter churn, cooldown, and cancellation tests under Darwin build tag and testwait ratchet |
| risk.security_or_contract | high | containment proof soundness against PID reuse and preserving lockCanceledCleanly so user cancellation never exits 3 or orphans descendants |

## Phases

### Phase 1: Fix Darwin darwinSessionWindow churn parity and isolate AcquireWithOptions from peer ProofChurnError

Implement both fixes per `## Decisions` and cover them with the following deterministic test matrix and verification gates:

1. **Darwin unit tests (`agents-plugin-tool/internal/wslock/domain_darwin_test.go`):**
   - S2 clean exit (`!ok`) of a verified nonmember stays stable without forcing a retry.
   - S2 PID reuse (`ok && start2 != start1`) forces a retry and does not cache the reused identity.
   - `sawVanished` with non-empty `checkedStarts` runs S2 and populates `nonmembers` for surviving `(pid, start)` nonmembers while still forcing a retry.
   - `sawVanished` with empty `checkedStarts` skips S2 and preserves `TestDarwinSnapshotDrainBudget` (`Attempts == 4`).
   - S2 newcomer foreign-UID `ESRCH` is ignored, whereas same-UID `ESRCH` forces a retry.
   - `start == 0` is never skipped at S2 newcomer check and never cached in `nonmembers`.
   - (4188) An S2 newcomer verified nonmember is not cached in that window and is cached only after the next pass confirms it S1→S2; a foreign-UID identity whose `getsid` succeeded is cached after S1→S2 confirmation, and its exit or PID reuse between S1 and S2 does not clear `stable`.
   - Persisted `nonmembers` survives across outer `Fence` retries and repeated `inspect` calls, and prunes dead PIDs absent from S1.
   - Updated `TestDarwinEmptySnapshotRetriesBackOffAndRemainBounded` and `TestDarwinEmptySnapshotCancellationAtRetryAdmission` trigger retry churn via `ESRCH` or `start2 != start1` PID reuse rather than S2 `!ok`.

2. **Waiter isolation tests (`agents-plugin-tool/internal/wslock/lock_test.go`):**
   - Use fake domain/clock or `wstestutil` primitives (zero new legacy `testContext` or positive-budget `Deadline` calls).
   - Peer `*ProofChurnError` does not abort `AcquireWithOptions`, keeps the unverified dead lock record and slot occupancy intact, honors the bounded per-peer inspect cooldown, retries after cooldown, and acquires once the peer clears or is reaped.
   - Non-conflicting multi-slot waiter acquires a free slot while another peer is churning.
   - `context.Canceled` during peer churn returns an error with no churn error joined in: assert `lockCanceledCleanly`-equivalent unwrapping (every joined child is `context.Canceled`) and `!errors.As(err, &churn)`, not `err == context.Canceled`.
   - `context.DeadlineExceeded` during peer churn joins `ctx.Err()` with the latest `*ProofChurnError` of each peer still in churn state, in entry-id order, and omits peers that vanished or recovered ((4187)).
   - `ReapIfDead` still returns `*ProofChurnError` unchanged.

3. **Verification commands:**
   - `go test -race ./internal/wslock/... ./cmd/ws-mcp/...`
   - `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil/...`
   - `GOOS=linux go vet ./internal/wslock/...`
   - `GOOS=windows go vet ./internal/wslock/... ./cmd/ws-mcp/...`

### Result (0202382638) - 2026-12-15

Darwin now confirms exact, nonzero process identities across both snapshots and retains verified nonmembers between scans. The last live S1 bounds the cache. A verified exit no longer costs another pass. A changed start still forces a retry even if the replacement has already exited. The lead’s Important review finding on zombie PID reuse was reproduced before the fix and covered in `0202382638` by matching and changed-start tests. Both cases leave the cache empty.

Waiters count unproven peers while delaying repeat inspections from twice the poll interval up to one second. The failed-acquisition defer adds the current peer diagnostics in ID order only on deadlines, including a lost queue gate, before handling the waiter's own cleanup. Cancellation, one-shot reaping and retained-result tests passed. The routed lite and performance reviews were clean on `7089365e68..459010caef`.

T0 remains transparent in both directions. Neither cache is serialized. Both versions read and publish the same version-1 records (`internal/wslock/lock.go:127-152,317-368,514-540`) and use the same protocol and retained-result controls (`internal/wslockremote/frame.go:18`, `control.go:62-76`). Reopening needs no reconstruction.

Verification on Darwin at `0202382638` produced zero warnings.

- Both unfiltered package race suites passed on the same code, with `GORACE=atexit_sleep_ms=0 go test -count=1 -race -timeout 35m`. The combined run passed `./internal/wslock/...` in 26.126s (166 top-level passes, one Linux-only skip). The standalone rerun passed `./cmd/ws-mcp/...` in 870.176s (701 top-level passes, nine top-level and four nested skips for platform, Python, rsync and opt-in fixtures).
- The first attempt hit Go’s default 10-minute package limit. A queued retry hit the installed runner's own exit 3 before payload start. Earlier runs saw intermittent composer output, remote startup and cleanup failures and a Git subprocess crash. Every affected test passed twice in isolation under the race detector and again in the full standalone controller run.
- `GOMAXPROCS=2 go test -race -count=5 ./internal/wslock` passed in 251.759s including both new zombie cases five times. Each run skipped only Linux binfmt. The 1,000-acquisition fixture measured 20 wrapper file operations per acquisition both before and after the waiter change. Five known-peer inspections reopened zero records.
- Both listed cross-platform vet commands, the test wait ratchet and Windows static guards passed. No baseline files changed. Formatting and whitespace checks passed.
