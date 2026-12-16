---
title: "ws/exec.locked 일반 exclusive 비배타 양보 스케줄링 및 대기 넛지"
related:
  261215-feat-exec-locked-per-owner-fair-queue: extends per-owner queue ordering for exclusive jobs
  261210-feat-exec-locked-adaptive-elastic-pool: elastic pool admission guard interaction
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: defines priority user ticket band
---

# Yield Normal Exclusive Jobs to Non-Exclusive Work and Nudge While Queued

## Background

Lock Monitor traces showed a 19-minute idle-slot head-of-line (HoL) drain freeze caused by a single owner queueing `exclusive: true` jobs alongside long-running non-exclusive runs. Because `ownerWaiter.full` is currently set for `meta.Legacy || meta.Exclusive` (`agents-plugin-tool/internal/wslock/owner_queue.go:31`) and every preceding full waiter adds `self.Capacity` to later waiters' `ahead` demand (`owner_queue.go:57-58`), a normal-priority `exclusive: true` waiter acts as a full-capacity drain barrier that blocks every other owner's non-exclusive jobs until running slots empty.

Meanwhile, `timeout_sec` counts only post-admission execution time (`agents-plugin-tool/cmd/ws-mcp/lock.go:663,681-692`), so waiting in the queue never trips execution timeout. Rather than adding a lead-approval permission gate (which degrades to rubber-stamping) or fragile ETA backfill heuristics, we move the cost of `exclusive: true` onto the normal `exclusive` caller itself: normal `exclusive` yields to all non-exclusive work while `priority: "user"` retains the explicit drain barrier, and queued normal `exclusive` callers receive an immediate T=0s launch-return nudge plus a 30-minute periodic nudge so they can cancel (`ws/exec.stop`) and downgrade to non-exclusive when full-machine isolation is unnecessary.

## Decisions

- **(5417)=a — Yield normal `exclusive: true` to all non-exclusive work; retain drain barrier only for `priority: "user"` (and legacy):**
  - **Normal `exclusive: true` (`Priority != wslock.PriorityUser`):**
    - Must **not** act as a drain barrier (`ownerWaiter.full = false`). Exclude normal-exclusive waiters completely from non-exclusive waiters' `ahead` slot-demand calculation in `ownerQueue.ahead` (`agents-plugin-tool/internal/wslock/owner_queue.go`) so a queued normal `exclusive` job never consumes even one slot of demand ahead of non-exclusive waiters.
    - Admit a normal `exclusive` waiter **only** when `occupancy.count == 0` (no active holders of any kind), `nonExclusiveQueued == 0` (no queued non-exclusive waiters in any band), and no earlier `exclusive`, `legacy`, or `priority: "user"` waiter ranks ahead of it (strict FIFO ticket order among exclusive/legacy waiters).
    - Infinite yield under continuous non-exclusive load is intentional; callers that genuinely need a drain barrier use `priority: "user"`, or downgrade to non-exclusive.
  - **`priority: "user"` `exclusive: true` (`Priority == wslock.PriorityUser`, low ticket band `< normalTicketBase` in `internal/wslock/slots.go:5-9`, `lock.go:729-742`) and `Legacy` waiters:**
    - Retain existing full drain-barrier semantics (`ownerWaiter.full = true`, contributing `self.Capacity` to later non-exclusive waiters' `ahead` and admitting when `occupancy.count == 0 && occupancy.ahead == 0`).
  - **Held-slot safety invariants unchanged:** Every admitted exclusive job (normal or `user`) continues to claim the full slot mask (`0..Capacity-1`), full capacity (`slots.go:100-102,110-113`), `conflicts` / `conflictsWithSmaller` (`slots.go:126-134`), elastic guard exclusion (`internal/wslock/elastic.go:65`), and SMC `EXCLUSIVE_EXCLUSION` (`internal/wslock/model_check_slots_test.go:830-880`).
  - **Remote lock profiles inherit identically:** Remote workers already pass `Owner`, `Priority`, and `Exclusive` over `ControlStart` (`internal/wslockremote/control.go:186`, `cmd/ws-mcp/lock_remote_controller_options.go:258-260`, `cmd/ws-mcp/lock_remote_worker.go:351,432`) into the same `internal/wslock` `AcquireWithOptions` + `ownerQueue` scheduler on the remote host, so remote profiles inherit the split with zero wire-protocol changes.
- **(5418)=a — Immediate T=0s launch-return nudge + 30-minute periodic wait nudge:**
  - **T=0s launch-return nudge (`internal/mcp/server_exec_locked.go:217-245`, `internal/execjob/hosted_lock.go:279-330`, `internal/execjob/hosted.go:1538-1546`, `internal/wslockview/projector.go`):**
    - Whenever a normal (`Priority != "user"`) `exclusive: true` `exec.locked` call returns to the caller while `lock_state == "queued"` (either immediate `async: true` return at `hosted_launch.go:477-479` or sync-to-async conversion after `HostedWindow = 30s` at `hosted_launch.go:489-490`), append a concise inline yield notice in `formatHostedLock` (`server_exec_locked.go:217-245`) reporting live in-memory queue counts (`non-exclusive active`, `non-exclusive queued`, `exclusive ahead`) and advising that normal `exclusive: true` waits until all non-exclusive jobs finish, so if full-machine isolation is not strictly required the caller should run `ws/exec.stop` and re-run without `exclusive: true`.
    - Compute `(nonExclusiveActive, nonExclusiveQueued, exclusiveAhead)` purely in memory from `wslockview` (`Holders` / `Waiters` `Phase`, `Exclusive`, `Position`, `Ticket` derived from `wslock.Snapshot`), using the existing local snapshot refresh on local lanes and the cached remote snapshot on remote lanes without blocking `async: true` launch on a remote round trip.
  - **30-minute periodic nudge while queued (`internal/execjob/`, reusing `HostedSessions.Notify` at `hosted_types.go:227-244` → `cmd/ws-mcp/exec_hosted.go:191-212` → `internal/wsagent/exec_seams.go:358-460`):**
    - While a hosted normal `exclusive: true` job remains in `lock_state == "queued"` (local or remote), deliver a periodic steer notice via `HostedSessions.Notify(row.SessionID, row.SessionGen, eventID, text)` at 30-minute multiples (`30m`, `60m`, `90m`, ...) showing elapsed wait time, live in-memory queue counts (`non-exclusive active`, `non-exclusive queued`, `exclusive ahead`), and the `ws/exec.stop` -> non-exclusive downgrade suggestion.
    - *(Auto-confirmed technical)* Use distinct dedupe event IDs `"exec:" + row.ID + ":exclusive-wait-nudge:" + strconv.Itoa(step)` (`step = 1, 2, ...`), strictly decoupled from the one-shot terminal `NoticeState` (`exec:<id>:exit`, `exec:<id>:stopped-by-user`) so periodic nudges never suppress, overwrite, or delay completion/stop delivery.
    - *(Auto-confirmed technical)* Compute elapsed wait time from in-memory `LockEnqueuedAt` (`internal/wslockview/watch.go:50-59`) falling back to persisted `row.StartedAt` across daemon restarts, so restart recovery requires zero new persisted `HostedJobRow` columns.
    - *(Auto-confirmed technical)* Stop nudging immediately as soon as the job transitions out of `queued` (admitted/running) or reaches any terminal state; do not emit yield nudges for `priority: "user"` exclusive jobs.
- **Compatibility Tier — strictly T0 transparent (patch-safe):**
  - Per `ai-docs/manuals/release-compatibility.md` (`:60-66, 76-88, 93-97`), this change adds no new MCP tool arguments or schema fields, no new persisted `HostedJobRow` or lock-store columns, and no `wslockremote` wire fields. In-daemon scheduler ordering, inline launch-return notice lines, and in-memory `HostedSessions.Notify` messages leave all on-disk and wire formats unchanged; old and new binaries remain mutually transparent.
- **Rejected:**
  - *`(5416)=a` (same-owner self-barrier refusal + post-exclusive back-of-queue penalty + short-job drain backfill):* superseded by Owner `(5417)=a`; yielding normal `exclusive` to all non-exclusive work gives a simpler scheduler invariant with zero HoL cost on non-exclusive callers and no ETA-based backfill edge cases.
  - *Lead permission / grant gate for `exclusive: true`:* rejected by Owner because lead approvals become rubber-stamps while adding coordination friction.
  - *Pure yield with no `priority: "user"` exception (`(5417)=b`):* rejected by Owner (`(5417)=a`) so owners/users keep an explicit drain-barrier escape hatch for urgent full-machine benchmarks or swaps.
  - *T=0s nudge only (`(5418)=b`) or 15-minute periodic nudge (`(5418)=c`):* rejected by Owner (`(5418)=a`) in favor of T=0s immediate launch-return nudge plus 30-minute periodic re-notification.
  - *Persisting wait-nudge state or `LockEnqueuedAt` as new `HostedJobRow` columns:* rejected to keep the change strictly T0 transparent without store-schema migration; persisted `row.StartedAt` already provides restart recovery.

## Constraints

- **Required manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Strict T0 surface invariance:** Do not change MCP `exec.locked` parameter schemas, persisted `HostedJobRow` columns (`internal/execjob/hosted_store.go`, `hosted_types.go`), or `wslockremote` wire structs (`internal/wslockremote/control.go`).
- **Host-neutrality:** Never hardcode machine-specific lock profile names in code, tests, comments, or docs.
- **Post-admission `timeout_sec` invariance:** Preserve `cmd/ws-mcp/lock.go:663,681-692` behavior so queue waiting never consumes `timeout_sec`.
- **Test compliance:** All new or modified Go tests must follow `ai-docs/manuals/testing.md` unified wait criteria (injectable fake clock / `ShortTimeoutContext` for 30-minute nudge tests; no real wall-clock sleeps) and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- **Out of scope:** Changing `HostedWindow` (30s) or adding early sync-to-async return before window expiry; Lock Monitor dashboard UI redesign; introducing new priority levels beyond `normal` and `user`.

## Phases

### Phase 1: Normal exclusive non-exclusive yield scheduler, SMC model split, and T=0s / 30m wait nudges

- **Target surfaces (locate via search):**
  - Scheduler & SMC model checker: `agents-plugin-tool/internal/wslock/` (`owner_queue.go`, `slots.go`, `lock.go`, `owner_queue_test.go`, `slots_test.go`, `elastic_admission_test.go`, `model_check_slots_test.go`, `model_check_slots_search_test.go`, `model_check_slots_owner_test.go`, `model_check_slots_scenarios_test.go`).
  - Queue snapshot counts & T=0s launch-return notice: `agents-plugin-tool/internal/wslockview/` (`projector.go`, `watch.go`), `agents-plugin-tool/internal/execjob/` (`hosted.go`, `hosted_lock.go`), `agents-plugin-tool/internal/mcp/` (`server_exec_locked.go`, `server_exec_locked_test.go`).
  - Periodic 30m wait nudge: `agents-plugin-tool/internal/execjob/` (in-memory wait-nudge scheduler wired to `HostedSessions.Notify` with injectable clock and unit tests).
- **Implementation:**
  1. **Split normal vs `priority: "user"` exclusive in `internal/wslock`:**
     - Update `ownerWaiter` / `ownerQueue` (`owner_queue.go:17-81`) so `full` is `meta.Legacy || (meta.Exclusive && meta.Priority == PriorityUser)` and normal-exclusive waiters (`meta.Exclusive && meta.Priority != PriorityUser`) are excluded from non-exclusive waiters' `ahead` count, while exclusive/legacy waiters retain FIFO ticket ordering among themselves.
     - Track `nonExclusiveQueued` (non-exclusive waiters in any band) during the waiting scan in `AcquireWithOptions` (`lock.go:794-866`).
     - Gate normal `exclusive` admission on `occupancy.count == 0 && nonExclusiveQueued == 0 && occupancy.ahead == 0` (where `ahead` counts earlier exclusive/legacy/user waiters), while `priority: "user"` exclusive keeps `occupancy.count == 0 && occupancy.ahead == 0` with full drain-barrier precedence.
     - Keep held exclusive full-mask/conflict/elastic-guard safety unchanged.
  2. **Update and expand SMC model checker & unit tests (`internal/wslock/`):**
     - Split `smcRoleExclusive` (normal yielding exclusive) vs `smcRoleUserExclusive` (drain-barrier user exclusive) in `smcAheadMask`, `smcEvalWait`, and `model_check_slots_owner_test.go` / `model_check_slots_scenarios_test.go` while keeping `EXCLUSIVE_EXCLUSION` safety invariants intact for both roles.
     - Move drain-barrier starvation-freedom (`StarvationFreedom_RecurringNormal/ExclusiveDrain`, `StarvationFreedom_DRROwners`) and `TestModelCheckSlotsNegative_OmittedExclusiveWaiterDemand` to `smcRoleUserExclusive`.
     - Add SMC scenarios & unit tests proving: (a) normal `exclusive` never blocks or starves recurring non-exclusive work (yields infinitely when non-exclusive stays busy), (b) normal `exclusive` admits in FIFO ticket order once non-exclusive active+queued drops to 0, (c) `priority: "user"` exclusive still drains and admits ahead of later normal non-exclusive arrivals, and (d) a negative control rejecting normal-exclusive drain-barrier regression.
     - Verify remote worker (`cmd/ws-mcp/lock_remote_worker.go:351,432`) propagates `Priority` into `AcquireWithOptions` for both `normal` and `user` exclusive (add/update targeted test if needed).
  3. **Surface live in-memory queue counts and T=0s launch-return nudge:**
     - Add an in-memory queue breakdown helper on `wslockview` (`nonExclusiveActive`, `nonExclusiveQueued`, `exclusiveAhead` derived from `Holders`/`Waiters` `Phase`, `Exclusive`, `Position`, `Ticket`) and expose it on `HostedView` (in-memory view struct only — no persisted store fields).
     - In `formatHostedLock` (`internal/mcp/server_exec_locked.go:217-245`), when `exclusive` is true, `priority != "user"`, and `lock_state == "queued"`, render the T=0s yield nudge line with counts and the `ws/exec.stop` -> non-exclusive downgrade guidance.
  4. **Add 30-minute periodic wait nudge in `internal/execjob/`:**
     - Add an injectable-clock periodic sweep/timer in `Hosted` that checks queued normal-`exclusive` hosted jobs (local and remote) using `LockEnqueuedAt` (falling back to persisted `row.StartedAt`), and at each 30-minute step (`30m`, `60m`, `90m`, ...) calls `HostedSessions.Notify` with `eventID = "exec:" + row.ID + ":exclusive-wait-nudge:" + strconv.Itoa(step)` carrying elapsed wait time, live queue counts, and the `ws/exec.stop` downgrade hint.
     - Ensure nudging stops immediately upon admission (`running`) or termination, skips `priority: "user"` exclusive jobs, and never mutates or interferes with terminal `NoticeState` (`exec:<id>:exit` / `exec:<id>:stopped-by-user`).
- **Verification:** Run from `agents-plugin-tool/`:
  - `go test -race ./internal/wslock/... ./internal/wslockview/... ./internal/execjob/... ./internal/mcp/...` (including SMC model-check suites, `TestOwnerQueueAhead`, `TestMultiSlotExclusiveDrainsAndBlocks`, T=0s `formatHostedLock` nudge tests, and fake-clock 30m periodic nudge + restart fallback + terminal-notice isolation tests).
  - `GOOS=windows go vet ./...` and static wait/Windows guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
