---
title: "파킹 자식 maybePark vs CheckoutReleased·DeleteIdleWorktree 및 형제 호출부 동시성 경합 수정"
related:
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: removes deliver()/PendingReports; the deliver() item here is conditional per (4197)
  261214-bug-bound-parked-convs-eval-symlinks-cache: O(1) EvalSymlinks invariant for boundConvs/boundParkedConvs to preserve
  261121-bug-ws-dogfood-tool-surprises: released-checkout launch/wake refusal invariants
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5112b2d762c13c2d
sage-review-completeness-reviewed: 5112b2d762c13c2d
completed: 2026-12-15
---

# Fix Concurrency Races Between Child Parking (`maybePark`) and Worktree Release, Idle Deletion, and Sibling Callers

## Background

In `agents-plugin-tool/internal/wsagent/`, `maybePark()` (`runner_park.go:394-454`) evicts idle waiting child conversations from memory: it registers `parkedOwnerSentinel` in `Runner.liveOwners`, sets `c.parkedOut = true` and `c.closedOrParked.Store(true)` via `c.syncStateLocked()`, removes `rec.ReplyID` from `r.convs`, and terminates `c.loop()`.

Multiple callers snapshot or rehydrate `*conv` pointers (via `boundConvs`, `conv`, `convKnown`, or `r.convs`) and then perform work under `c.mu` or `c.do(...)` without holding `r.mu` across the lookup-to-execution boundary. When `maybePark()` wins that window, those callers observe a parked-out `*conv` (`c.parkedOut == true`, `c.closedOrParked.Load() == true`, `owner == parkedOwnerSentinel`, or `c.do(...) == false`) and either silently skip closure/delivery or fail spuriously, whereas `Runner.act` (`runner_operations.go:1184-1195`) already detects `c.isParkedOut()` and retries:

1. **`CheckoutReleased` (`worktree_release.go:423-473`; `boundConvs` at `:478-496`):**
   - `parkEligibleLocked()` (`runner_park.go:368-390`) does not reject conversations whose checkout was released (`c.releasedCheckout != ""` or `c.releasedLocked() != ""`).
   - If `c` parks between `r.boundConvs(target)` and `c.do(...)`, `c.do(...)` returns `ran == false`; `CheckoutReleased` skips `c.closeDeadBinding(...)`, reads `c.memoryState()` (returning `StatusIdle` rather than `StatusClosed`), and leaves the released parked child unclosed in `r.parked` and on disk. Conversely, if a concurrent close wins before `c.do(...)` (`!ran && c.isClosed()`), `c.memoryState()` reflects `StatusClosed` (`AgentClosed`).
2. **`DeleteIdleWorktree` (`worktree_delete.go:32-136`; `waitForWorktreeClose` at `:141-160`):**
   - **Window 1 (before `remove()`):** `boundConvs(target)` snapshots/unparks candidates, `ids` skips `c.closedOrParked.Load()` before `r.fenceExec(ids)`, and the lock loop checks `if owner, ok := r.liveOwners.Load(c.rec.ReplyID); !c.closed && (!ok || owner != c) { return true, nil }`. If `c` parks between `boundConvs` and locking `c.mu`, `ids` may have missed fencing `id` and `owner == parkedOwnerSentinel` (`!= c`) with `!c.closed` causes `DeleteIdleWorktree` to return `busy = true, nil` instead of unparking and proceeding. Nor is `c.noPark` pinned under `c.mu` while other conversations are locked or retried.
   - **Window 2 (after `unlock()`):** after `remove()` succeeds, `DeleteIdleWorktree` releases `c.mu` and skips entries where `c.closedOrParked.Load()` is true (`worktree_delete.go:113`), conflating `c.closed` with `c.parkedOut`. If `c` parked before `c.releasedCheckout = target` prevented it (or `waitForWorktreeClose` returns `!accepted` on `<-c.done` because `maybePark` ended `c.loop()`), `DeleteIdleWorktree` silently skips closing the parked child. Simply deleting the guard would break `TestDeleteIdleWorktreeClosingNotification` (`worktree_delete_test.go:172-213`), which requires truly closed loops (`c.closed == true`) publishing notifications to be skipped without fencing or waiting.
3. **Audited sibling callers with the same `isParkedOut()` / `parked_out` gap:**
   - **`CloseIdleWorktreeChildren` (`worktree_release_idle.go:13-118`):** Phase 1 resolves `c := r.conv(id)` and checks `quiet(c)` (which requires `!c.parkedOut`). If `c` parks between `r.conv(id)` and `c.mu.Lock()`, Phase 1 appends `"parked_out"` and returns `worktree.release: occupant <id> is active (parked_out)` instead of re-unparking and retrying (Phase 2 delegates to `r.closeOneWhen` -> `r.act`).
   - **`compactSession` (`compaction.go:410-533`):** unparks matching `r.parkedRecords()`, snapshots `r.convs` for `own`/`dest`, and invokes `dest.do(...)` with default `out := CompactResult{"error", "session closed"}`. If `dest` parks after unpark before the snapshot (`dest == nil`) or between snapshot and `dest.do(...)` (`!ran && dest.isParkedOut()`), `compactSession` erroneously fails with `"target is not an open hosted session"` or `"session closed"`.
   - **`deliver` (`children.go:462-501`):** resolves `child` and `parent` via `r.convKnown` and runs `child.do(...)` -> `parent.do(...)`. If `parent` (a waiting sub-lead whose child finished/closed) or `child` parks between `r.convKnown` and `do(...)`, `do(...)` returns `false` and pending reports are silently dropped until a later wake or restart.
   - **`deliverSupervisorAlert` (`supervisor.go:762-778`):** for `ParentConversation`, resolves `t := r.convKnown(parent.ReplyID)` and runs `t.do(...)`. If `t` parks between `r.convKnown` and `t.do(...)`, `delivered` stays `false` and the alert is logged as `"supervisor: parent %s is gone; dropped an alert"`.

## Decisions

- **`(4193)=a` (settled owner decision):** Single **T0** bugfix ticket covering BOTH the 3 worktree lifecycle paths (`CheckoutReleased`, `DeleteIdleWorktree`, `CloseIdleWorktreeChildren`) AND the audited sibling callers with the same `isParkedOut()` retry gap (`compactSession`, `deliver`, `deliverSupervisorAlert`), plus deterministic hook/seam regression tests obeying `rule.unified-test-wait-criteria`.
  - *Rejected:* `(4193)` Option B (fixing the 3 worktree paths only and deferring sibling callers).
- **Compatibility tier: T0 (transparent)** per `ai-docs/manuals/release-compatibility.md`. Changes are purely in-memory `Runner` / `*conv` concurrency and state synchronization (`noPark`, `closedMirror`, `parkEligibleLocked` guards, bounded `isParkedOut()` re-unpark/retry loops). Zero changes to `agent.json`, `registration.json`, release markers, SQLite schemas, or MCP wire contracts; old and new binaries remain mutually transparent.
- **Parking eligibility & release/pin guards (`runner_park.go`, `runner_conv.go`):**
  - Add `noPark int` (guarded by `c.mu`) on `conv`.
  - In `parkEligibleLocked()`, reject parking when `c.releasedCheckout != ""`, `c.releasedLocked() != ""`, or `c.noPark > 0`.
  - Source check verified: `c.releasedLocked()` -> `r.releasedFrom` -> `r.knownCheckoutRelease` (`worktree_release.go:111-116,149-151,324-329`) only acquires leaf lock `r.relMu` and performs zero file I/O. Update the `runner.go:590` comment on `relMu` ("never held with mu") to accurately state its leaf-lock rule (acquired under `r.mu`/`c.mu`; never acquires `r.mu` or `c.mu`).
- **Separate `closedMirror` from `closedOrParked` (`runner_conv.go`, `agent_admission.go`):**
  - Keep `c.closedOrParked` (`c.closed || c.parkedOut`) for lock-free `OwnsLive` (`runner_park.go:346`) and `isAwake` (`agent_admission.go:184`) so `live <-> parked` transitions preserve zero false negatives.
  - Add `closedMirror atomic.Bool` on `conv` and update `c.closedMirror.Store(c.closed)` inside `syncStateLocked()` (`agent_admission.go:171-180`) so `DeleteIdleWorktree` Window 2 distinguishes truly closed loops (`c.closed == true`) from `parkedOut` loops (`c.closed == false && c.parkedOut == true`).
  - **(4198) [technical]** Lock-free `closedMirror` over `c.isClosed()` in Window 2 - `c.isClosed()` takes `c.mu`, while 343e03236d made the closed-incarnation skip non-blocking so a loop still publishing registration cannot hold the delete request; the bounded 5s `waitForWorktreeClose` covers only the close path, not the skip check. With the release guard below, `parkedOut` is unreachable in Window 2, so `closedMirror` is chiefly the precise, lock-free replacement for the conflated `closedOrParked` read.
    - *Rejected:* `c.isClosed()` under `c.mu` (reviewer-suggested; legal under `resumeMu -> c.mu` but reintroduces a lock acquisition on the skip path).
- **Bounded `isParkedOut()` re-unpark/retry contract:**
  - All retry loops (`CheckoutReleased`, `DeleteIdleWorktree`, `CloseIdleWorktreeChildren`, `compactSession`, `deliver`, `deliverSupervisorAlert`) must be bounded and stop cleanly when `r.closing` (or `r.quit` is closed), `c.quitting` (observed on-loop), or `r.unpark(...)` returns `nil`, so `Runner.Close()` never spins.
  - Note from source check: `r.unpark` is a `*Runner` method (`func (r *Runner) unpark(id string) *conv`, `runner_park.go:207`), not a function field; it returns `nil` when `r.closing`, `<-r.quit`, or `id` is neither live nor parked.
- **`CheckoutReleased` retry & concurrent-close handling (`worktree_release.go`):**
  - When `c.isParkedOut()` before `c.do(...)` or `c.do(...)` returns `ran == false && c.isParkedOut()`, re-unpark `rec.ReplyID` via `r.unpark(rec.ReplyID)` (stopping cleanly if `nil` or `r.closing`), re-note `target`, and retry closing boundedly.
  - When `!ran && c.isClosed()`, re-read `c.memoryState()` so `entry.State` reports `AgentClosed`. This is already current behavior (`worktree_release.go:465` reads `c.memoryState()` after `c.do(...)` regardless of `ran`); keep it as the final read after the new retry loop and cover it with a regression assertion, not a new code path.
- **(4199) [technical] Release-guarded retries are defense-in-depth; tests assert refusal:** once `parkEligibleLocked()` rejects released checkouts, `CheckoutReleased` and `DeleteIdleWorktree` Window 2 cannot observe a newly parked child in production: `CheckoutReleased` calls `r.noteCheckoutRelease(target, ...)` before `r.boundConvs(target)` (`worktree_release.go:435-437`), so any later `maybePark` critical section sees the release via `releasedFrom`, and a child parked earlier is unparked by `boundConvs`; `DeleteIdleWorktree` sets `c.releasedCheckout = target` under the `c.mu` held continuously since the Window 1 checks (`worktree_delete.go:96-108`). Keep the bounded parked-out retries on those two paths as defense-in-depth, but their regression tests drive `maybePark` at the race seam and assert it is refused and closure completes, rather than bypassing the production guard to force a parked-out retry. `DeleteIdleWorktree` Window 1 (before any release is noted) remains a genuinely reachable race and keeps the `noPark` pin plus re-unpark/retry test.
  - *Rejected:* A test-only seam that bypasses `parkEligibleLocked()` to force the parked-out retry (tests an unreachable state and couples tests to guard internals); dropping the retries (loses protection if a future change reorders release noting).
- **`DeleteIdleWorktree` Window 1 & Window 2 (`worktree_delete.go`):**
  - *Window 1 (before `remove()`):* Under `c.mu`, pin `c.noPark++` (tracking pinned `*conv` instances to decrement `c.noPark--` under `c.mu` in cleanup if `!removed` or when unlocking/replacing a `*conv`). If `c.parkedOut` or `owner == parkedOwnerSentinel` (from `owner, ok := r.liveOwners.Load(id)`), unlock any locked convs, call `c2 := r.unpark(id)` (stopping cleanly if `nil`), re-fence `id` via `r.fenceExec` if not already in `ids` (adding to `ids` for `!removed` unfence and re-checking `RunningOwners()[id]` / `execLive(id)`), replace the slot with `c2`, and retry locking `convs`. Refuse `busy = true` ONLY for a genuinely different live `*conv` wake (`!c.closed && (!ok || (owner != c && owner != parkedOwnerSentinel))`), active execution/turn/process/holder, or live exec.
  - *Window 2 (after `unlock()`):* Check `c.closedMirror.Load()` instead of `c.closedOrParked.Load()`. If `waitForWorktreeClose` returns `!accepted` and `c.isParkedOut()`, re-unpark `id` via `r.unpark(id)` and close (bounded, stopping cleanly on `r.closing` / `r.unpark(...) == nil`) rather than silently skipping.
- **(4197) [technical] `deliver()` item is conditional on landing order with `261214-refactor-retire-turn-done-report-contract-and-unify-mail`:** that `ready/` ticket removes `deliver()` and `PendingReports` and routes `ParentConversation` turn-end reports through the parent's mailbox (`Deliver` -> `r.open`, which already retries across `parkedOut` per f37ca659de). If it has landed when this ticket is implemented, skip the `deliver()` fix and its regression test, and instead confirm (by source reading, citing the call path in the Result) that the replacement child-mail poster path has no lookup-to-`do(...)` parked-out drop; otherwise fix `deliver()` as specified. Neither ticket blocks the other.
  - *Rejected:* `blocked-by` on the refactor ticket (serializes an independent T0 race fix behind a large refactor); unconditionally fixing `deliver()` (wasted work and a guaranteed rebase conflict if the refactor lands first).
- **Sibling callers (`worktree_release_idle.go`, `compaction.go`, `children.go`, `supervisor.go`):**
  - Adopt the bounded `isParkedOut()` re-unpark/retry pattern modeled on `Runner.act` (`runner_operations.go:1184-1195`), preserving existing lock and loop-nesting rules (in `deliver`, return from `child.do(...)` and perform `r.unpark` + retry in `deliver`'s outer loop rather than unparking from inside `child.loop`).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Lock ordering:** Preserve `c.wmu -> r.mu -> c.mu` and `r.resumeMu -> r.mu -> c.mu`. `r.relMu` remains a leaf lock (zero file I/O, never acquires `r.mu` or `c.mu`). In `DeleteIdleWorktree`, unlock all held `c.mu` locks before calling `r.unpark`. In `deliver`, never call `r.unpark` inside `child.do(...)`.
- **Preserved invariants:**
  - `OwnsLive` (`runner_park.go:332-358`): zero false negatives across `live <-> parked`.
  - `boundConvs` / `boundParkedConvs` (`worktree_release.go:478-496`, `runner_park.go:525-564`): O(1) `EvalSymlinks` (`TestParkedOccupancyRepeatedQueriesEvalSymlinksO1`).
  - `DeleteIdleWorktree`: 5s bounded `waitForWorktreeClose` and `TestDeleteIdleWorktreeClosingNotification`.
  - `Runner.Close()`: bounded retries must terminate cleanly without spinning when `r.closing`, `c.quitting`, or `r.unpark(...) == nil`.
- **Test wait criteria (`rule.unified-test-wait-criteria`):** New deterministic hook/seam regression tests must follow `ai-docs/manuals/testing.md` (use `Options` hooks + `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; zero raw `time.Sleep`, raw timers, or positive-budget `WaitFor`/`Deadline`). `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.

## Prior Art

- `Runner.act` (`agents-plugin-tool/internal/wsagent/runner_operations.go:1179-1195`) — checks `c.isParkedOut()` when `!c.do(...)` and retries via `r.open(id)` -> `r.unpark(id)`.
- `TestAdmitCompletionRetriesAcrossMaybePark` (`agents-plugin-tool/internal/wsagent/park_race_regression_test.go:104+`) and `TestWorktreeReleaseQuietCloseRaces` (`worktree_release_idle_test.go:177-222`) — deterministic `Options` test seams (`admitCompletionAdmitting`, `beforeWorktreeIdleClose`) paired with `wstestutil` barriers.

## Prior Decisions

- 261214-bug-bound-parked-convs-eval-symlinks-cache (2026-12-14, Result): "O(1) eval_symlinks: N=5 and N=40 give 0 for boundParkedConvs and 1 per query for ActiveChildrenInWorktree on non-matching targets." — bearing: constrains
- f37ca659de (2026-12-13, commit): "sendFrom is Deliver-only and Deliver always calls r.open first; the parkedOut retry inside sendAdmitted also reuses the admission. send/sendUser keep admitting through r.open." — bearing: supports
- ca9bc2cf56 (2026-12-13, commit): "A completed concurrent self-close satisfies release only after closed-index bookkeeping confirms the conversation is absent and not parked; an active turn still fails atomic quiet admission." — bearing: constrains
- 343e03236d (2026-12-09, commit): "Skip already closed incarnations because their loop may still be publishing registration; retain release and exec fences after successful removal, including closure timeout." — bearing: constrains
- dc0b3c4993 (2026-12-09, commit): "Include execLive in preview; fence bound open owners and read fresh RunningOwners after fencing, since notification counts may lag admissions." — bearing: constrains
- 48ef4fcb52 (2026-12-09, commit): "OwnsLive includes parked ownership and must keep its heartbeat/index contract. SessionExecution provides a separate memory-only execution lookup, including leads, without rehydrating parked sessions" — bearing: constrains
- 508014e4c2 (2026-11-27, commit): "maybePark now rejects r.unparking[c.rec.ReplyID] != nil under r.mu so an idle rehydrating child cannot re-park while unparkWithGen still holds the unparking marker" — bearing: supports
- 261121-bug-ws-dogfood-tool-surprises (2026-11-22, Result): "Launch/wake/resume refusal: startProcess, a live-process kick, Deliver, mailbox claims (mailChanged/steer) and Pi resume refuse a conversation bound before its root's or cwd's checkout release." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{runner_park,runner_conv,agent_admission,runner,worktree_release,worktree_delete,worktree_release_idle,compaction,children,supervisor}.go and *_test.go |
| scope.surface | public-interface | exported Runner.CheckoutReleased, Runner.DeleteIdleWorktree, Runner.CloseIdleWorktreeChildren, and Runner.CompactWithSummary keep signatures while fixing parked-out race behavior |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/{worktree_release_test,worktree_delete_test,worktree_release_idle_test,park_race_regression_test,park_test,compaction_test,children_test,supervisor_test}.go |
| complexity.reuse_points | confirmed | Runner.act at runner_operations.go:1179-1195, Runner.unpark at runner_park.go:207, conv.syncStateLocked at agent_admission.go:171-180, conv.releasedLocked at worktree_release.go:324-329 |
| complexity.side_effect_risk | high | touches Runner.mu, c.mu, c.wmu, and r.resumeMu lock boundaries, exec fences, parking eviction, and worktree deletion across 6 callers |
| risk.correctness | high | subtle lock-ordering, c.noPark pin/unpin balance, liveOwners/closedMirror transitions, and bounded retry exit on Runner.Close races |
| risk.fit | moderate | must preserve OwnsLive zero-false-negative invariant, O(1) EvalSymlinks in boundParkedConvs, and TestDeleteIdleWorktreeClosingNotification |
| risk.test | moderate | requires deterministic Options/conv seam hooks under -race -count=10 and compliance with TestTestwaitRatchet and TestWindowsTestStaticGuards |
| risk.security_or_contract | moderate | T0 compatibility tier preserves on-disk JSON/markers and MCP wire schemas while fixing worktree release/deletion closure contracts |

## Phases

### Phase 1: Fix `maybePark` Races Across Worktree Lifecycle and Sibling Callers

1. **Parking eligibility & state mirrors (`runner_park.go`, `runner_conv.go`, `agent_admission.go`, `runner.go`):**
   - Add `noPark int` and `closedMirror atomic.Bool` to `conv` (`runner_conv.go`), updating `c.closedMirror.Store(c.closed)` in `syncStateLocked()` (`agent_admission.go`) while keeping `c.closedOrParked` for `OwnsLive` and `isAwake`.
   - Update `parkEligibleLocked()` (`runner_park.go`) to return `false` when `c.releasedCheckout != ""`, `c.releasedLocked() != ""`, or `c.noPark > 0`. Clarify the `relMu` leaf-lock comment in `runner.go`.
2. **`CheckoutReleased` (`worktree_release.go`):**
   - Wrap the per-candidate `c.do(...)` close path in a bounded retry loop: when `c.isParkedOut()` or `!ran && c.isParkedOut()`, stop cleanly if closing/`r.unpark(rec.ReplyID) == nil`, otherwise re-unpark, re-note `target`, and retry closing. When `!ran && c.isClosed()`, re-read `c.memoryState()` so `entry.State` reports `AgentClosed`.
3. **`DeleteIdleWorktree` (`worktree_delete.go`):**
   - Window 1: Pin `c.noPark++` under `c.mu` (decrementing `c.noPark--` in cleanup if `!removed`, and before unlocking on retry/replacement). When `c.parkedOut` or `owner == parkedOwnerSentinel`, unlock held `c.mu` locks, re-unpark via `r.unpark(id)`, re-fence `id` via `r.fenceExec` if not yet in `ids` (and re-check `RunningOwners()[id]` / `execLive(id)`), and retry locking `convs`. Return `busy = true` only for a genuinely different live `*conv` wake (`!c.closed && (!ok || (owner != c && owner != parkedOwnerSentinel))`), active execution state, or live exec.
   - Window 2: Replace `if c.closedOrParked.Load()` with `if c.closedMirror.Load()`, preserving `TestDeleteIdleWorktreeClosingNotification`. When `waitForWorktreeClose` returns `!accepted` and `c.isParkedOut()`, re-unpark and close boundedly (stopping cleanly on shutdown/`r.unpark(...) == nil`) instead of skipping.
4. **Sibling callers (`worktree_release_idle.go`, `compaction.go`, `children.go`, `supervisor.go`):**
   - `CloseIdleWorktreeChildren`: in Phase 1, when `c.parkedOut` (instead of immediately failing with `active (parked_out)`), re-unpark via `r.unpark(id)` and retry quiet validation boundedly (stopping cleanly on closing/`nil`).
   - `compactSession`: when `dest == nil` (target parked between unpark and snapshot) or `!ran && dest.isParkedOut()`, re-unpark target and retry boundedly (stopping cleanly on closing/`nil`). Expected outcome: a parked target is process-less (`parkEligibleLocked()` requires `c.proc == nil`) and a rehydrated one stays so, so after the retry `dest.do(...)` reaches the accurate `"compaction requires a running harness"` (`compaction.go:480-482`) or `"unsupported"` result instead of the misleading `"target is not an open hosted session"` / `"session closed"`; compaction itself still does not succeed, and the regression test asserts exactly this error.
   - `deliver` (conditional per `(4197)`; skip if `deliver()` was already removed by `261214-refactor-retire-turn-done-report-contract-and-unify-mail`, recording the replacement-path check in the Result): if `!childRan && child.isParkedOut()` or `!parentRan && parent.isParkedOut()`, exit `child.do` cleanly and re-unpark/retry boundedly in `deliver`'s outer loop (never calling `r.unpark` inside `child.do`).
   - `deliverSupervisorAlert`: when `!ran && t.isParkedOut()`, re-unpark `parent.ReplyID` and retry `t.do(...)` boundedly (stopping cleanly on closing/`nil`).
5. **Deterministic seam/hook regression tests (`internal/wsagent/`):**
   - Add deterministic test hooks (e.g., on `Options` or `conv`, nil in production) to pause at the exact race boundaries and cover:
     - `maybePark` racing `CheckoutReleased`: per `(4199)`, `maybePark` at the seam after release noting is refused and the child is closed; concurrent-close still reports `AgentClosed`; clean exit when `Runner.Close()` runs.
     - `DeleteIdleWorktree` Window 1 (child parks between `boundConvs` and lock loop -> re-unpark/re-fence/retry succeeds; `noPark` pin is load-bearing only across the retry gap: after `unlock()`, while a sibling conv is being re-unparked, drive `maybePark` on an already-pinned conv and assert it is refused (while `c.mu` is held, `maybePark` already fails on `c.mu.TryLock`, so that state cannot isolate the pin); a genuinely different live wake still returns `busy = true`) and Window 2 (per `(4199)`, `maybePark` after `remove()`/`unlock()` is refused and closure completes), while preserving `TestDeleteIdleWorktreeClosingNotification`.
     - `CloseIdleWorktreeChildren`, `compactSession`, `deliver` (only while `deliver()` exists, per `(4197)`), and `deliverSupervisorAlert` racing `maybePark`.
   - All new tests strictly obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`).
6. **Verification:**
   - Run `gofmt -l` on touched files, `go vet ./...`, `GOOS=windows go vet ./...`, and `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` (from `agents-plugin-tool/`).
   - Run targeted `-race -count=10` on new regression tests plus `TestDeleteIdleWorktreeClosingNotification`, `TestDeleteIdleWorktreeParkedChild`, `TestParkedOccupancyRepeatedQueriesEvalSymlinksO1`, and `TestWorktreeReleaseQuietCloseRaces`.
   - Run full `go test -race -count=1 -timeout 20m ./internal/wsagent/...` via `ws/exec.locked` (no `lane`, no `exclusive: true`).

### Result (154ee904a8) - 2026-12-15

The reviewed implementation ends at `154ee904a89678c7452b1444261ca534a95fdcf0`. Checkout release snapshots resident and parked bindings together. Release markers and temporary deletion pins prevent parking across unlocked gaps. A separate closed-state mirror preserves close notifications. Quiet close, compaction, report delivery and supervisor alerts retry stale admissions outside conversation locks, with at most three retries. The process-less compaction fixture reaches the harness's `unsupported` result. Under (4197), `deliver` was still live on this branch, so its repair and tests are isolated in `e20687119f` and `e88d5d9373`. These T0 changes affect only in-memory state and leave stored records and wire formats unchanged.

Lead performance review `1f1cc68b` was clean. Lite review `8fc871a8` found two Important deletion races. Commits `8cc0b3b29d` and `fb996735a0` retain each loop's parked generation and claim it through `unparkIfGen`. Deletion returns busy if another caller wins, even across a wake and repark. Deletion checks hosted and web research owners directly after each fence, including jobs admitted before count publication. Tests in `154ee904a8` exercise both races and verify pin and fence cleanup. Lead delta lite review `0cd56ac8` was clean.

- Formatting, whitespace checks, native and Windows `go vet ./...` passed. The initial `wstestutil` and `frontendcontract` suites passed. On the reviewed SHA, `wstestutil` passed again, including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`, with no baseline changes.
- The initial focused race suite passed ten times. On the reviewed SHA, the expanded suite passed three times with `GOMAXPROCS=2` (87.057s), including the new regressions and the existing close notification, parked child, occupancy and quiet close cases. These checks emitted zero warnings.
- The full locked `go test -race -count=1 -timeout 20m ./internal/wsagent/...` on the reviewed SHA exited 1 after 1134.338s. Its only failure was `TestLeadShutdownFinishesTheLineItStandsIn` at `lead_lifecycle_test.go:200` (six of seven records). The unchanged shutdown path has a one-second timer. The test passed 10/10 isolated under `-race` in 3.130s, consistent with a load-sensitive failure. There was no race or sanitizer report. The log contained 33 fixture warning lines (two audit-cap and 31 compaction context or floor messages). The lead accepted this evidence and directed cancellation of the redundant `-parallel=2` rerun. `ws/exec.stop` confirmed the lock stopped.
- The earlier full run at `e88d5d9373` hit a macOS ThreadSanitizer internal check while starting Git in `TestRestartRestorePrecedesQueuedInputAndExcludesScanSpawn`. That test passed twice in isolation and did not fail on the reviewed SHA.
