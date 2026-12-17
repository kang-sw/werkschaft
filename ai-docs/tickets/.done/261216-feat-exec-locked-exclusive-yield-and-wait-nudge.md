---
title: "ws/exec.locked 일반 exclusive 비배타 양보 스케줄링 및 대기 넛지"
related:
  261215-feat-exec-locked-per-owner-fair-queue: extends per-owner queue ordering for exclusive jobs
  261210-feat-exec-locked-adaptive-elastic-pool: elastic pool admission guard interaction
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: defines priority user ticket band
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2d074c4c8db6343f
sage-review-completeness-reviewed: 2d074c4c8db6343f
completed: 2026-12-17
---

# Yield Normal Exclusive Jobs to Non-Exclusive Work and Nudge While Queued

## Background

The original report attributed a 19-minute idle-slot drain to one owner's queued exclusive work. The trace is unavailable. Because `ownerWaiter.full` is currently set for `meta.Legacy || meta.Exclusive` (`agents-plugin-tool/internal/wslock/owner_queue.go:31`) and every preceding full waiter adds `self.Capacity` to later waiters' `ahead` demand (`owner_queue.go:57-58`), a normal-priority `exclusive: true` waiter acts as a full-capacity drain barrier that blocks every other owner's non-exclusive jobs until running slots empty.

Meanwhile, `timeout_sec` counts only post-admission execution time (`agents-plugin-tool/cmd/ws-mcp/lock.go:663,681-692`), so waiting in the queue never trips execution timeout. Normal exclusive work yields under the conditions below. A queued caller can use `ws/exec.stop` and resubmit without exclusivity if isolation is unnecessary.

## Decisions

- **(5449) Historical observation.** Reproduce the blocked slot deterministically. The reported 19 minutes is context only.
- **(5447)=a — Mixed-version fallback.** New contenders advertise yield support on every v1 lease publication with an optional boolean in the lease JSON. If any live waiter lacks the bit or reports false, use the prior ordering for the whole queue on that scan. Every exclusive or Wave 1 waiter then drains. Re-evaluate each scan and resume yield when all waiters support it. An old waiter behind a new exclusive otherwise waits on the very job yielding to it. Held records always retain existing physical exclusion.
- **(5417)=a, refined by (5448)=a — Normal exclusive yield in a capable queue.**
  - Keep exclusive and legacy waiters in FIFO filename order (`entry.less`, including UUID ties). A normal exclusive waiter contributes zero demand and no owner round or segment boundary to non-exclusive ranking. A user-priority non-exclusive still participates in its effective ticket band.
  - Admit a normal exclusive only with zero holders, no earlier exclusive or legacy waiter, and no non-exclusive waiter that can advance before the next full barrier after self. Include earlier work and later work up to that barrier across bands. If no such barrier exists, include every non-exclusive waiter. A later full barrier waits for self, so yielding to work trapped behind it would deadlock. Continuous eligible non-exclusive traffic can indefinitely postpone a normal exclusive.
  - **`priority: "user"` `exclusive: true` (`Priority == wslock.PriorityUser`, normally in the low ticket band `< normalTicketBase`, with overflow into the normal band per `agents-plugin-tool/internal/wslock/slots.go:5-9` and `internal/wslock/lock.go:729-742`) and `Legacy` waiters:**
    - Retain existing full drain-barrier semantics (`ownerWaiter.full = true`, contributing `self.Capacity` to later non-exclusive waiters' `ahead` and admitting when `occupancy.count == 0 && occupancy.ahead == 0`).
  - **Held-slot safety invariants unchanged:** Every admitted exclusive job (normal or `user`) continues to claim the full slot mask (`0..Capacity-1`), full capacity (`slots.go:100-102,110-113`), `conflicts` / `conflictsWithSmaller` (`slots.go:126-134`), elastic guard exclusion (`internal/wslock/elastic.go:65`), and SMC `EXCLUSIVE_EXCLUSION` (`internal/wslock/model_check_slots_test.go:830-880`).
  - **Remote lock profiles.** Remote workers already pass `Owner`, `Priority`, and `Exclusive` over `ControlStart` (`internal/wslockremote/control.go:186`, `cmd/ws-mcp/lock_remote_controller_options.go:258-260`, `cmd/ws-mcp/lock_remote_worker.go#L351-L352`, `cmd/ws-mcp/lock.go#L587-L594`) into the same `internal/wslock` `AcquireWithOptions` + `ownerQueue` scheduler on the remote host, so upgraded remote workers inherit the same scan rule. Older workers keep the prior ordering. No remote wire change.
- **(5418)=a — Immediate T=0s launch-return nudge + 30-minute periodic wait nudge:**
  - **T=0s launch-return nudge (`internal/mcp/server_exec_locked.go:217-245`, `internal/execjob/hosted_lock.go:279-330`, `internal/execjob/hosted.go:1538-1546`, `internal/wslockview/projector.go`):**
    - Whenever a normal (`Priority != "user"`) `exclusive: true` `exec.locked` call returns to the caller while `lock_state == "queued"` (either immediate `async: true` return at `hosted_launch.go:477-479` or sync-to-async conversion after `HostedWindow = 30s` at `hosted_launch.go:489-490`), append a concise inline yield notice in `formatHostedLock` (`server_exec_locked.go:217-245`) reporting live in-memory queue counts (`non-exclusive active`, `non-exclusive queued`, `exclusive ahead`) and explaining that normal exclusives can yield indefinitely to eligible non-exclusive work on upgraded queues, so if full-machine isolation is not strictly required the caller should run `ws/exec.stop` and re-run without `exclusive: true`.
    - **(5451)** Use the existing local launch refresh and cached remote projection. Report only attempts for the same profile and effective lane. Exclude self, count jobs once, and order exclusive waiters by local snapshot order or positive remote queue position. Report `unknown` for each unavailable count, including missing relative order. Never block launch on a remote refresh. Counts describe visible jobs, including queued work beyond the yield boundary. Do not infer admission from display counts. Restrict inline advice to launch replies.
  - **30-minute periodic nudge while queued (`internal/execjob/`, reusing `HostedSessions.Notify` at `hosted_types.go:227-244` → `cmd/ws-mcp/exec_hosted.go:191-212` → `internal/wsagent/exec_seams.go:358-460`):**
    - While a hosted normal `exclusive: true` job remains in `lock_state == "queued"` (local or remote), deliver a periodic steer notice via `HostedSessions.Notify(row.Owner, row.Gen, eventID, text)` at 30-minute multiples (`30m`, `60m`, `90m`, ...) showing elapsed wait time, live in-memory queue counts (`non-exclusive active`, `non-exclusive queued`, `exclusive ahead`), and the `ws/exec.stop` -> non-exclusive downgrade suggestion.
    - *(Auto-confirmed technical)* Use distinct logical event IDs at `HostedSessions.Notify` `"exec:" + row.ID + ":exclusive-wait-nudge:" + strconv.Itoa(step)` (`step = 1, 2, ...`), strictly decoupled from the one-shot terminal `HostedJobRow.Notice` (`exec:<id>:exit`, `exec:<id>:stopped-by-user`) so periodic nudges never suppress, overwrite, or delay completion/stop delivery.
    - *(Auto-confirmed technical)* Compute elapsed wait time from in-memory summary `LockEnqueuedAt` (`agents-plugin-tool/internal/execjob/hosted_lock_hud.go#L24-L26`), populated by `Projector.CachedEnqueuedAt` (`agents-plugin-tool/internal/wslockview/watch.go#L50-L59`) falling back to persisted `row.StartedAt` across daemon restarts, so restart recovery requires zero new persisted `HostedJobRow` columns.
    - **(auto-confirmed) Coalesce missed intervals.** On recovery or a delayed sweep, consider only the latest due positive step (elapsed whole 30-minute intervals). Reuse its logical ID and encoded storage key (5453) so `Runner.AdmitCompletion` (`internal/wsagent/exec_seams.go:408-439`) deduplicates retained events. Resume on the next original boundary. Rejected: replaying a backlog of obsolete queue snapshots would flood the conversation.
    - *(Auto-confirmed technical)* Stop nudging immediately as soon as the job transitions out of `queued` (admitted/running) or reaches any terminal state; do not emit yield nudges for `priority: "user"` exclusive jobs.
- **(auto-confirmed) Periodic eligibility.** Require affirmative, current waiting evidence for the job's domain, matching profile and effective lane after fallback. A synthetic queued default (`internal/execjob/hosted_lock_hud.go:14-27`, `internal/wslockview/remote.go:95-97`) or a prior snapshot retained on refresh error (`projector.go:345-395`) cannot authorize stop advice. Defer until a successful local observation or a matching remote wake or snapshot confirms waiting. A known admission, restored hold payload PID, stop or terminal observation overrides an older queued observation. Keep early launch advice with unknown counts under (5451).
- **(auto-confirmed) Progress assumption.** Retain (4403)=a of `261215-feat-exec-locked-per-owner-fair-queue`. Safety holds under arbitrary gate delays. Weak-fair progress after arrivals stop assumes eventual headroom and guard validation within the positive cooldown. Production imposes no gate deadline.
- **(5452)=a — Nonterminal system notices.** Reuse the daemon's steered system-notice path with `SystemNotice=true` across held inboxes, live events and replay. Say that the job is still queued. Include the real job ID, elapsed wait, the three counts (5451) and the stop-and-resubmit advice. Preserve generation checks, deduplication and ordinary system-notice rendering. Exclude reminders from worker instructions, completion accounting and exit rows.
- **(5453)=a — Wait event identity, updating (5450).** Keep `exec:<id>:exclusive-wait-nudge:<step>` at `HostedSessions.Notify`. Parse the exact suffix with a positive decimal step at trusted admission. Before checking duplicates, reversibly encode only this event as `system:exec:<id>:exclusive-wait-nudge:<step>`. Use the encoded key throughout admission, accepted-event history, inbox writes and recovery. Keep `wsinbox.Entry.ExecNotice` and terminal envelopes unchanged. Use trusted metadata for classification, never message text.
- **Compatibility tier T0 (patch-safe).** The v1 lease flag is the sole record extension. At baseline `19f17cbae121`, `internal/wslock/lock.go:130-144,338-369,519-534` writes each contender's own record and decodes peer JSON permissively. Old readers ignore the flag without rewriting peers. New readers treat absent flags as unsupported, including on reopen. No migration or recovery data is necessary. Preserve the remote feature negotiation, MCP schema, lock-store and hosted job columns. At the same baseline, `internal/wsinbox/inbox.go:221-231` and `normalize.go:65` preserve both existing fields. The `system:` prefix bypasses `ExecNotice` (`internal/wsinbox/exec.go:20-28`). Old readers therefore handle a new reminder as an ordinary system notice. New readers still process old terminal notices. On reopen, `internal/wsinbox/inbox_drain.go:92-105` and `internal/wsagent/exec_seams.go:408-439` recover retained IDs from held and drained entries or bounded accepted history. Require baseline/new/reopen tests for T0.
- **Rejected:**
  - Treating a default or stale queued status as observed waiting risks advising cancellation after admission. Unconditional progress under arbitrary gate delays contradicts the retained fair-cycle witness in `internal/wslock/model_check_slots_owner_test.go:232-246`.
  - (5452)=b Dedicated queued-reminder presentation would add unnecessary dashboard, history and localization work.
  - (5453)=b Persisting the raw `exec:` key would make baseline readers strip only the final suffix, misidentify the job and render a false exit (`internal/wsagent/exec_notice.go:24-53`, `internal/wsdashboard/pageview_inbox.go:1182-1194`).
  - (5447)=b Keeping identical lease bytes and reordering claims would complicate FIFO, cancellation and fencing.
  - (5448)=b Letting later barriers overtake normal exclusives would break FIFO.
  - (5449–5451) A timing threshold has no supporting trace. Changing the logical Notify key would break the settled event contract. Inventing zero counts or fetching remote state synchronously would mislead callers or delay launch.
  - *`(5416)=a` (same-owner self-barrier refusal + post-exclusive back-of-queue penalty + short-job drain backfill):* superseded by Owner `(5417)=a`; yielding to eligible non-exclusive work avoids head-of-line stalls in upgraded queues without ETA-based backfill edge cases.
  - *Lead permission / grant gate for `exclusive: true`:* rejected by Owner because lead approvals become rubber-stamps while adding coordination friction.
  - *Pure yield with no `priority: "user"` exception (`(5417)=b`):* rejected by Owner (`(5417)=a`) so owners/users keep an explicit drain-barrier escape hatch for urgent full-machine benchmarks or swaps.
  - *T=0s nudge only (`(5418)=b`) or 15-minute periodic nudge (`(5418)=c`):* rejected by Owner (`(5418)=a`) in favor of T=0s immediate launch-return nudge plus 30-minute periodic re-notification.
  - *Persisting wait-nudge state or `LockEnqueuedAt` as new `HostedJobRow` columns:* rejected to keep the change strictly T0 transparent without store-schema migration; persisted `row.StartedAt` already provides restart recovery.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Strict T0 surface invariance:** Do not change MCP `exec.locked` parameter schemas, persisted `HostedJobRow` columns (`internal/execjob/hosted_store.go`, `hosted_types.go`), or `wslockremote` wire structs (`internal/wslockremote/control.go`).
- **Host-neutrality:** Never hardcode machine-specific lock profile names in code, tests, comments, or docs.
- **Post-admission `timeout_sec` invariance:** Preserve `cmd/ws-mcp/lock.go:663,681-692` behavior so queue waiting never consumes `timeout_sec`.
- **Test compliance:** All new or modified Go tests must follow `ai-docs/manuals/testing.md` unified wait criteria (injectable fake clock / `ShortTimeoutContext` for 30-minute nudge tests; no real wall-clock sleeps) and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- **Out of scope:** Changing `HostedWindow` (30s) or adding early sync-to-async return before window expiry; Lock Monitor dashboard UI redesign; introducing new priority levels beyond `normal` and `user`.

## Prior Decisions

- `261215-feat-exec-locked-per-owner-fair-queue` (4420–4423) governs effective bands, ownerless FIFO, owner rounds, elastic guards and baseline barrier ordering. (5417), (5447) and (5448) supersede only the relevant waiting rules.

- 799d5d8dc4 (2026-12-15, commit): "Counting held slots and rounds over the existing sorted scan keeps admission linear without extra file reads." — bearing: constrains
- e457bc8e94 (2026-12-16, commit): "An in-memory contribution closes the gap before an overlapping notice reaches the runner without waiting on another job or adding persisted fields." — bearing: constrains
- 9c45a805e0 (2026-12-13, commit): "List, view, writeOutputTail (completion and user-stop notices), and lockView stderr (when not already populated) all route through previewTails/previewTail" — bearing: constrains
- 6e1a885239 (2026-12-11, commit): "Keep both owner-requested exclusive exceptions discoverable while trimming redundant description text to fit the 1450-byte wire cap" — bearing: supports
- b888fd09df (2026-12-10, commit): "Remove only textual lock lane output; preserve internal lane fields, legacy argument tolerance, persistence, controllers, and readonly_policy.go (T0)." — bearing: constrains
- dc0a24847f (2026-12-08, commit): "Keep defaults compatible with older remote workers; require wave2a_options before sending non-default requests and report a clear upgrade hint." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wslock, wslockview, execjob, wsagent, wsinbox, wsdashboard, mcp and controller tests. |
| scope.surface | cross-module | Scheduler, hosted view, and MCP launch formatting interact. |
| scope.new_public_symbol | yes | Phase 1 adds an exported queue breakdown helper and HostedView exposure across packages. |
| scope.new_type_contract | yes | Phase 1 adds in-memory queue counts to HostedView; exact signature remains implementation detail. |
| scope.test_surface | existing | owner_queue_test.go, model_check_slots_scenarios_test.go, server_exec_locked_test.go exist. |
| complexity.reuse_points | confirmed | ownerQueue.ahead, Projector.CachedEnqueuedAt, HostedSessions.Notify, HostedOptions.Now. |
| complexity.side_effect_risk | high | Admission ordering and periodic conversation delivery change across local and remote jobs. |
| risk.correctness | high | Exclusive isolation, FIFO ordering, and non-exclusive progress require coordinated gates. |
| risk.fit | moderate | Existing projector and notifier fit; scheduler and model must share the new split. |
| risk.test | high | SMC liveness, fake-clock timing, restart fallback, and remote propagation need coverage. |
| risk.security_or_contract | moderate | Optional v1 capability flag, mixed peer fallback and generation-bound inbox notices. |

## Phases

### Phase 1: Normal exclusive non-exclusive yield scheduler, SMC model split, and T=0s / 30m wait nudges

- **Target surfaces (locate via search):**
  - Scheduler & SMC model checker: `agents-plugin-tool/internal/wslock/` (`owner_queue.go`, `slots.go`, `lock.go`, `owner_queue_test.go`, `slots_test.go`, `elastic_admission_test.go`, `model_check_slots_test.go`, `model_check_slots_search_test.go`, `model_check_slots_owner_test.go`, `model_check_slots_scenarios_test.go`).
  - Queue snapshot counts & T=0s launch-return notice: `agents-plugin-tool/internal/wslockview/` (`projector.go`, `watch.go`), `agents-plugin-tool/internal/execjob/` (`hosted.go`, `hosted_lock.go`), `agents-plugin-tool/internal/mcp/` (`server_exec_hosted.go`, `server_exec_locked.go`, `server_exec_locked_test.go`).
  - Periodic 30m wait nudge: `agents-plugin-tool/internal/execjob/` (in-memory wait-nudge scheduler wired to `HostedSessions.Notify` with injectable clock and unit tests), `cmd/ws-mcp/exec_hosted.go`, `internal/wsagent/exec_seams.go`, and tests covering `internal/wsinbox`, `internal/wsagent` and `internal/wsdashboard`.
- **Implementation:**
  1. **Split normal vs `priority: "user"` exclusive in `internal/wslock`:**
     - Carry the optional capability from `Lease.publish` through `record`, generation-cached `slotMeta` and `ownerQueue`. Use the existing linear peer scan in `AcquireWithOptions` with no extra reads. Preserve missing-self handling, suspected-peer rules and conservative stale metadata. Apply (5447) before choosing a ranking path. An actual Wave 1 waiter is unmarked and activates baseline ordering.
     - In yield mode replace unconditional full demand (`owner_queue.go:31,57-58`) with distinct full, yielding and ordinary waiter roles. Filter yielding peers out of both demand and owner-round calculations for non-exclusives, including ownerless and same-owner peers. Preserve all held counts. For exclusive self retain FIFO against other exclusives and full barriers. Gate normal exclusive on zero occupancy and zero eligible work under (5448). User-exclusive keeps the existing full drain gate even on overflow.
     - Keep held exclusive full-mask/conflict/elastic-guard safety unchanged.
  2. **Update and expand SMC model checker & unit tests (`internal/wslock/`):**
     - Split `smcRoleExclusive` (normal yielding exclusive) vs `smcRoleUserExclusive` (drain-barrier user exclusive) in `smcAheadMask`, `smcEvalWait`, and `model_check_slots_owner_test.go` / `model_check_slots_scenarios_test.go` while keeping `EXCLUSIVE_EXCLUSION` safety invariants intact for both roles.
     - Move drain-barrier starvation-freedom (`StarvationFreedom_RecurringNormal/ExclusiveDrain`, `StarvationFreedom_DRROwners`) and `TestModelCheckSlotsNegative_OmittedExclusiveWaiterDemand` to `smcRoleUserExclusive`.
     - In fully capable queues prove recurring non-exclusive progress, legal infinite yield, FIFO after eligible work clears and user-exclusive drain. Include an overflow user barrier between an earlier normal exclusive and later ordinary work. Demonstrate that counting trapped work or restoring normal drain fails a negative control.
     - Exercise baseline/new lease readers and writers, Wave 1, false or absent capability, both arrival orders, capability changes during waiting and withdrawal, UUID ties, owner rounds and elastic admission. Check safety without timing assumptions and retain the unrestricted gate-delay counterexample. From every reachable state prove progress after arrivals cease under (4403)'s stable-gate assumption. Reject overlap, stale-cache bypass and extra steady-state peer reads. Keep `TestMultiSlotExclusiveDrainsAndBlocks` drain coverage on the user or fallback path and test normal yield separately. Reproduce the idle-slot case via causal barriers.
     - Verify remote worker (`cmd/ws-mcp/lock_remote_worker.go#L351-L352`, `cmd/ws-mcp/lock.go#L587-L594`) propagates `Priority` into `AcquireWithOptions` for both `normal` and `user` exclusive (add/update targeted test if needed).
  3. **Surface live in-memory queue counts and T=0s launch-return nudge:**
     - Add a cached breakdown helper to `wslockview` and expose the three counts and availability on the in-memory `HostedView`. Use local `Holders` and `Waiters` and remote `RemoteProfile.Attempts` with their projected state and position (`remote.go:13-31`). Apply (5451) for both notices.
     - Thread launch context from `writeHostedMetaWithOptions` into `formatHostedLock` (`internal/mcp/server_exec_hosted.go:682-693,784`). Test immediate async and converted queued launch, early unknown counts, mixed profiles and lanes, ties or missing positions, remote hold restored with payload PID, and suppression on list, tail, non-exclusive, user, admitted and terminal replies.
  4. **Add 30-minute periodic wait nudge in `internal/execjob/`:**
     - Add an injectable-clock periodic sweep/timer in `Hosted` that checks queued normal-`exclusive` hosted jobs (local and remote) using `LockEnqueuedAt` (falling back to persisted `row.StartedAt`), and at each 30-minute step (`30m`, `60m`, `90m`, ...) calls `HostedSessions.Notify` with `eventID = "exec:" + row.ID + ":exclusive-wait-nudge:" + strconv.Itoa(step)` carrying elapsed wait time, live queue counts, and the `ws/exec.stop` downgrade hint.
     - Exercise coalescing with a fake clock. A restart at 95 minutes considers step 3 once, skips steps 1 and 2, suppresses a duplicate step 3 through the existing admission path and schedules step 4 at 120 minutes. The event ID and body use the existing inbox and bounded accepted-event history. No separate persisted nudge state or unlimited deduplication guarantee.
     - Before sending, require observed waiting as defined in Decisions. Resolve the effective lane from the matching domain and wake. Test restart before wake replay, synthetic remote queues, stale state after failed refresh, fallback lanes, and recovery to both queued and admitted states. Defer the latest due step while uncertain. Drop it if no longer queued.
     - Recheck job identity, generation, lifecycle and cached queue status before notification. Avoid I/O under the hosted mutex. Bound in-flight work per job and retry deferred delivery only while still eligible. Retire timers on close and keep terminal delivery independent. Test duplicate and deferred outcomes and recovery alongside terminal events.
     - Apply (5452) and (5453) at trusted notification admission before lookup and persist the encoded key with `Steer=true` and `SystemNotice=true`. Verify positive steps, malformed suffixes, spoofed text, closed or changed generations, held and drained inboxes, live delivery, requeued steers and replay. Assert the real job ID and queued advice survive with ordinary system-notice semantics and no `background_exit`, `ended`, worker instruction or terminal accounting. Verify unchanged genuine exit and user-stop envelopes separately.
     - Simulate a crash after inbox write but before accepted-history persistence. Reopen and retry the same logical step, expecting one notice. Exercise baseline readers against new records, new readers against baseline records and new reopen after baseline read/write. Check retained keys, system metadata and terminal delivery in both directions.
     - Ensure nudging stops immediately upon admission (`running`) or termination, skips `priority: "user"` exclusive jobs, and never mutates or interferes with terminal `HostedJobRow.Notice` (`exec:<id>:exit` / `exec:<id>:stopped-by-user`).
- **Verification:** Run from `agents-plugin-tool/`:
  - `go test -race ./internal/wslock/... ./internal/wslockview/... ./internal/execjob/... ./internal/wsinbox/...` then, in a separate heavy-job lock, `go test -race -count=1 -timeout 40m ./internal/mcp/...` (including SMC model-check suites, `TestOwnerQueueAhead`, `TestMultiSlotExclusiveDrainsAndBlocks`, T=0s `formatHostedLock` nudge tests, and fake-clock 30m periodic nudge + restart fallback + terminal-notice isolation tests).
  - Run targeted `go test -race ./internal/wsagent ./internal/wsdashboard ./internal/wsinbox -run 'ExclusiveWait|ExecNotice|SystemNotice|AdmitCompletion'`. Include the new reminder regressions in this selection and check that each runs.
  - Run `go test -race ./cmd/ws-mcp -run 'TestLockRemote|ExclusiveWait'` including normal/user propagation in run and hold modes.
  - `GOOS=windows go vet ./...` and static wait/Windows guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).

### Result (1d43604cc6ca) - 2026-12-17

Normal exclusive waiters yield to eligible non-exclusive work only when every live waiter advertises support. A missing or false v1 capability restores baseline ordering for that scan. User-exclusive and Legacy waiters still drain the queue. Held exclusion, owner rounds, remote priority forwarding and post-admission timeouts remain intact.

Queued normal-exclusive launches show cached counts for the effective profile and lane. The hosted sweep requires observed waiting, coalesces missed 30-minute steps and rechecks job, generation and queue evidence before delivery. Trusted admission stores each step as `system:exec:<id>:exclusive-wait-nudge:<step>` to keep exit and user-stop accounting independent. The runbook covers launch, replay and fallback behavior. T0 tests used frozen baseline fields and classifiers plus reopen checks. No MCP schema, `HostedJobRow` column or remote control wire format changed.

**Review.** Lead full four-lens review covered `272348914f7c18e387319741ca4d5fe377e09759..1d43604cc6ca2440c187ff07af57e896130bad04` across 38 files and 15 commits. R1 (`758f98e5-01-findings.md`, through `587e9d06750e`) reproduced EXY-1 and identified EXY-2. Commit `45e4b7c13e` keeps each reporter's unchanged lane snapshot at its original sequence across phase changes and shares the slot evidence predicate. Commit `1d43604cc6` covers the real controller, identical replay, exactly one due reminder, newer omissions and reporter loss. Both regressions failed against R1. R2 (`76735b98-01-findings.md`) cleared both findings with none open. The handler also passed full `wslockview -race`, ten additional controller regression runs and both Go guards.

**Verification.** Counts below are passes/skips for overlapping selections.

- The scheduler model checked 44,406 states for drain after arrivals stop under (4403), a fair 808-state recurring component for continuous yield and a 48-state unrestricted-delay counterexample. Ten steady snapshots added no file opens or reads.
- Before the repair, `go test -race` passed for wslock, wslockview, execjob and wsinbox (2,127/6), wslockhistory and wslockremote (1,847/0), cmd/ws-mcp (1,635/13, remote and reminder selection 313/3), focused wsagent/wsdashboard/wsinbox (60/0), dashboard lock/HUD and guards (384/0), and MCP launch/lock (133/0). After an initial Git crash, cleanup failure and replay timeout, all three wsagent tests passed in isolation and the full rerun at `-parallel 4` passed (7,102/8). Each full wsagent run emitted two expected capped-audit fixture warnings. Other checks emitted zero warnings.
- On the repaired head, unmodified `-race` runs passed for full wslockview and execjob (1,176/5), targeted cmd/ws-mcp, wsagent and wstestutil (81/0, including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`), and dashboard and MCP projection consumers (327/0). Windows amd64 `go vet ./...` and `go test -c` for all eight touched packages passed. Formatting and whitespace checks passed.

**Omissions and limitations.** The full MCP race suite did not pass on this base. A pre-existing nil Runner panicked in `TestDoUnderscoreAliasParity` and in `TestDoImmutableReadOnlyExecParity` under expanded selection. A temporary Go overlay of upstream `cea8f7528a` passed the expanded exec, lock, yield, nudge, scheduling, queue and telemetry selection (834/1, Windows-only skip). Two full overlay runs of `go test -race -count=1 -timeout 40m ./internal/mcp/...` timed out in unrelated repository tests with 6,728 and 6,729 cases started and 13 skips each. Apple Git returned exit 66 from `worktree list` and crashed with SIGSEGV in `for-each-ref`. All 10 and 5 failed or unfinished top-level tests passed separately on the unmodified branch (16/0 and 7/0). The lead declined a third unfiltered overlay and requested targeted dashboard coverage and independent review in place of duplicate worker review. No overlay files were committed.
