---
title: "worktree.release granter-closed 각성 차단·역순 종료 및 Codex TurnRunning 정직 판정 수정"
related:
  261205-feat-agent-dynamic-capability-grant: capability-grant lifecycle and cascade lineage
  261222-feat-v056-codex-mux-default-on: v0.56.0 pre-cut companion context
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 02fa966f1b5e0bd5
completed: 2026-12-22
---

# Prevent granter-closed wake during worktree.release and fix Codex TurnRunning probe

## Background

Source facts below were checked at `7eb0e098bf59` in the read-only source checkout `/Users/kang-sw/devenv` on 2026-12-22; live incident timestamps and ring records are supplied observations, not reproduced by this tree audit.

During `v0.56.0` pre-release dogfooding (`#275` on `astonish-spray-bonehead`), non-forced `worktree.release` failed deterministically after all four read-only Codex `:large` reviewers had been idle for 13-17 minutes:

```text
worktree.release: occupant barrelcopecopiousnutshell became active or could not close: expiry aborted: conversation active
```

Calling `worktree.release(force: true)` 500ms later reported `cancelled the running turn of id:...` for all four reviewers. Live ring-record timestamps and code audit identified two distinct defects:

1. **Bug 1 (actual `#275` trigger, harness-agnostic):**
   - `CloseIdleWorktreeChildren` (`agents-plugin-tool/internal/wsagent/worktree_release_idle.go:22-34,136-158`) closes occupants in `ActiveChildrenInWorktree` order (`agents-plugin-tool/internal/wsagent/agent_spawn.go:522,573-578` — oldest-first), so the older granter worker (`id:eastwardprogrampummelbonded`) closed before its younger reviewer descendants.
   - Closing the granter triggered `finishClose` (`runner_finish_close.go:144`) -> `cascadeGrantsLater` (`capability_grant_lifecycle.go:246-261`) -> `revalidateGrants` (`:264-298`) -> `grantDropNotices` (`:225-240`) -> `capabilityGrantNotice` (`capability_grant.go:540-548`) -> `Deliver(..., SystemNotice: true)` -> `enqueueInputLocked` (`runner_operations.go:352-404`) -> unconditional `signalInbox()` -> `inboxChanged()` -> `kick()` (`runner_conv_input.go:325`).
   - That delivered `Capability grant g1: removed (granter-closed) ...` as a waking `<ws:user>` prompt to all four finished reviewers mid-release, starting four brand-new LLM turns (`turn/started`) and causing `closeOneWhen`'s `quiet(c)` check (`worktree_release_idle.go:38-42,146-155`) to abort with `errExpiryAborted`.
2. **Bug 2 (latent reattach/probe/release defects uncovered during audit):**
   - `codexProcess.TurnRunning()` (`agents-plugin-tool/internal/wsagent/codex.go:859-865`) calls `thread/read` (`includeTurns: true`), discards the JSON result (`_, err := ...`), and unconditionally returns `(true, err)`. During reattach `wrapHold` / recovery probes (`runner_reattach.go:745-747,794-815`), the probe callback itself cannot report idle. However, the `recover` response is also mapped by `codex_mapper.go#L485-L486`; `codexMapper.recover` already emits `TurnEnd` for idle empty/terminal history (`codex_mapper.go#L742-L771`). Therefore the unconditional return alone does not establish an indefinitely stranded hold. The current comment explicitly protects recovered final-answer-before-TurnEnd ordering (`codex.go#L859-L861`); preserve that ordering when implementing the confirmed honest probe.
   - `probeWrapHold` (`runner_reattach.go:786-790`) returns early without clearing `wrapHold` / `c.turn` when `c.proc == nil` (`controlsFor(nil)` has `turns == nil`).
   - `worktree_release_idle.go` Gate 2 (`:38-42,43-135`) does not check or wait for `!c.replaying`, and Gate 3 (`:149-155`) wraps bare `errExpiryAborted` without surfacing which `quiet(c)` predicate(s) failed.

Note on `#269` (`id:thusfrequentdivisionstylized`): live audit timestamps confirmed it was a separate genuine 5m39s long/stalled Codex model turn after `mailbox.send` (which interrupted and emitted `turn/completed` cleanly in 7ms on `force: true`), not a `granter-closed` wake or lost `turn/completed`. Silent-explore stall watchdogs are out of scope for this ticket.

## Decisions

- **Compatibility tier: T0 transparent.** Pure internal Go state-machine, close-ordering, and RPC-response-parsing fixes inside `agents-plugin-tool/internal/wsagent/`. Zero changes to MCP tool schemas, `/mcp` hello, on-disk conversation/grant/inbox record shapes, tracker events, or config/rsrc manifests.
- **Non-waking capability-grant removal notices (Bug 1A):**
  - This confirmed removal-only choice supersedes D8’s "Revoke and cascade notify the same way" idle-wake rule in `261205-feat-agent-dynamic-capability-grant` (`ai-docs/tickets/.done/261205-feat-agent-dynamic-capability-grant.md#L454-L464`); grant-added wake and running-turn steering remain intact.
  - Scope is capability-grant **removal/drop** notices only (`removed (...)` — `granter-closed`, `revoked`, `expired`, etc., emitted by `grantDropNotices` at `capability_grant_lifecycle.go:225-240` and `agent.revoke` in `capability_grant.go`). Grant *added* notices keep their existing wake semantics (`capability_grant_lifecycle_test.go:80-150`, comment `:122-124`).
  - Native and persisted grant revocation remains immediate and independent of notice delivery (`capability_grant_lifecycle.go:280-286`, `grantLevelChanged` `:146-155`, live Layer-1 filter `liveCapabilityGrants` at `capability_grant.go:558,242-245`).
  - **Running grantee (`c.turn == true`):** keep existing live-steer delivery (`Steer: true, SystemNotice: true`), preserving `TestCapabilityGrantNoticeSteersRunningWorkerWithoutInstruction` (`capability_grant_notice_test.go:41-72`), `capability_grant_test.go:262-290`, and `capability_grant_lifecycle_test.go:411-440`.
  - **Non-running grantee (`!c.turn` — idle, waiting, parked, or closing):** MUST NOT wake or start a process or LLM turn, MUST NOT unpark a parked grantee, and MUST NOT increment `c.sends`, `held`, or pending inbox queue entries in any way that defeats `quiet(c)` (`worktree_release_idle.go:38-42`) or `recordParkable` (`runner_park.go:50-64`). If the grantee closes without another turn (including during `worktree.release`), no turn starts and close/release succeeds cleanly. If an idle/parked live grantee later starts a genuine turn, it receives the removal notice passively (e.g., via existing passive-input staging in `passive_input.go` / `ambient.go:92-106` or equivalent non-waking staged notice that leaves `quiet(c)` and `recordParkable` satisfied).
  - *Rejected:* Calling `enqueueInputLocked` while suppressing only `signalInbox()` — rejected because `enqueueInputLocked` (`runner_operations.go:369-370`) still increments `held` and `sends`, which fails `worktree_release_idle.go:39-41` (`c.sends <= max(settled.mark, voided) && held == 0`) and `runner_park.go:59-63` (`recordParkable`).
  - *Rejected:* Suppressing idle wake for all `SystemNotice` deliveries including grant *added* — rejected because grant *added* intentionally wakes idle children (`capability_grant_lifecycle_test.go:122-124`).
- **Bottom-up close ordering and replay/diagnostic hardening in `worktree_release_idle.go` (Bug 1B):**
  - Before the close loop (`worktree_release_idle.go:136`), sort validated occupant `ids` bottom-up by descending subtree depth from `r.Subtree(callerReplyID)` (`exec_lifecycle.go:336-345,558-563`, with deterministic tie-breaking preserving existing order or address) so deeper descendants/grantees close before their parents/granters.
  - During Gate 2 validation (`worktree_release_idle.go:43-135`), wait for `!c.replaying` (unlocking and barriering on the conversation loop via `c.do(func(){})` while `c.replaying` is true, mirroring the `parkedOut` loop at `:59-64` and respecting context cancellation) and include `!c.replaying` in `quiet(c)` (`:38-42`) as defense-in-depth.
  - When Gate 3 `closeOneWhen` returns `errExpiryAborted` (`worktree_release_idle.go:149-155`), capture and include the exact `quiet` failure reason(s) (reusing the Gate 2 reason builder at `:84-125`) alongside `errExpiryAborted` in the returned error.
- **Honest `codexProcess.TurnRunning()` and proc-less `probeWrapHold` guard (Bug 2):**
  - `codexProcess.TurnRunning()` (`agents-plugin-tool/internal/wsagent/codex.go:859-865`) MUST parse the `thread/read` JSON response (`{thread: codexThread}`, reusing the schema and status semantics of `codexMapper.recover` at `codex_mapper.go:742-771` and `codexHarnessState` at `:408-419`):
    - Mismatched thread ID (`thread.id != "" && thread.id != sessionID`) -> fail-safe `(true, err)`.
    - `status.type == "idle"` with empty turns or terminal last turn (`completed`, `interrupted`, or `failed`) -> `(false, nil)`.
    - `status.type == "active"` (e.g., an `inProgress` turn or `waitingOnApproval`) -> `(true, nil)`.
    - RPC error, JSON parse error, or unknown status -> fail-safe `(true, err)` (preserving existing `wrapProbed` hold-on-error and `probeWorkerRecovery` failure handling).
    - Applies automatically to both dedicated Codex and `codexshard` multiplexed Codex via shared `codexProcess`.
  - Confirmed `(6529)` [technical] (auto-confirmed from fact-populator decision gap): preserve recovered final-answer-before-settlement ordering when returning a parsed idle result. Use an ordering barrier between recovery event consumption and probe settlement over an independent RPC-completion callback, because `codex.go:859-861` and `codex_mapper.go:740-771` require recovered output to precede `TurnEnd`. Rejected: returning `(false, nil)` directly on RPC completion without coordinating mapped-event consumption, which can let queued input overtake recovered output. The worker may select the internal barrier mechanism, retaining the existing stream contract.
  - `probeWrapHold` (`runner_reattach.go:786-819`): when `c.proc == nil` (no live process attached and no attach in flight), clear/settle `wrapHold` and `c.turn` cleanly instead of returning early and leaving them stranded indefinitely.
  - *Rejected:* Skipping `wrapHold` / `beginTurn(false)` in `runner_reattach.go:587-595` unconditionally whenever `!rec.TurnOpen` — rejected because persisted `rec.TurnOpen` is legitimately `false` while a turn can be live in four cases (leads, silent router in-memory `TurnOpen`, durable/held-AGY workers, and the pre-checkpoint crash window at `runner_conv_input.go:1203`). Honest `TurnRunning()` resolves Codex reattach recovery cleanly without weakening crash recovery.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions manuals** (required reading before editing):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md` (unified wait criteria `wstestutil.Wait*`, zero new `time.Sleep`/`time.After`/raw timers, Windows static parity guards `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- **File-size discipline:** `runner_conv.go` (57,217 bytes, ~55.9 KiB), `runner_events.go` (47,595 bytes, ~46.5 KiB), and `runner_operations.go` (45,176 bytes, ~44.1 KiB) exceed 40 KiB; keep changes localized in smaller target files (`capability_grant.go`, `capability_grant_lifecycle.go`, `passive_input.go`, `worktree_release_idle.go`, `codex.go`, `codex_mapper.go`, `runner_reattach.go`) rather than growing large files unnecessarily.
- **Out of scope:** `#269` silent-explore long/stalled model turn timeout (`router_silent.go`), AGY `#254` MCP tool alias prefix rotation (deferred to `v0.56.1`), and any live daemon/config toggle changes.
- **Global decision ID floor:** `6528` (any auto-confirmed IDs start at `>= 6529`).

## Relations

| stem | declared as | status | evidence |
|---|---|---|---|
| 261205-feat-agent-dynamic-capability-grant | related | done | ai-docs/tickets/.done/261205-feat-agent-dynamic-capability-grant.md; removal notice rule superseded narrowly above |
| 261222-feat-v056-codex-mux-default-on | related | done | ai-docs/tickets/.done/261222-feat-v056-codex-mux-default-on.md; shared Codex recovery applies with multiplexer default on |

## Prior Decisions

- 261222-bug-wsagent-loop-closed-hidden-race (2026-12-22, commit): "Adds atomic hiddenMirror alongside closedMirror" — bearing: constrains
- 261216-bug-worktree-release-settlement-barrier (2026-12-16, Decisions): "Synchronize `worktree.release` idle closure with in-flight child turn settlement" — bearing: constrains
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "Genuine post-abort input lifts the fence and kickInput delivers everything, so stale items ride along with the recovery turn." — bearing: constrains
- 261205-feat-agent-dynamic-capability-grant (2026-12-05, commit): "added event-driven lifecycle, recursive write reach, holder reattach, legacy/SQLite recovery and concurrent grant/revoke/lower" — bearing: constrains
- 9fb335499f (2026-12-05, commit): "Keep mutations on the target conv loop and acquire target admission write lock before ancestor read locks, preserving the existing lowering lock order." — bearing: constrains
- 261115-feat-ws-hosted-codex-adapter-contract (2026-11-18, commit): "Use the existing streamProcess, holder, runner queues and binary approval boundary." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names capability_grant.go, worktree_release_idle.go, codex.go and runner_reattach.go under agents-plugin-tool/internal/wsagent/ |
| scope.surface | internal | Existing Runner.CloseIdleWorktreeChildren and codexProcess.TurnRunning; no new external API |
| scope.new_public_symbol | no | Phase 1 changes existing methods only |
| scope.new_type_contract | no | Existing Delivery, codexThread and turnProber signatures retained by plan |
| scope.test_surface | existing | capability_grant_notice_test.go, capability_grant_lifecycle_test.go, worktree_release_idle_test.go, codex_shard_recovery_test.go under agents-plugin-tool/internal/wsagent/ |
| complexity.reuse_points | confirmed | SubtreeNode.Depth, codexMapper.recover, passive staging and settlement barriers exist |
| complexity.side_effect_risk | high | Grant removal, parking and release closure interact with asynchronous turn state |
| risk.correctness | high | Premature probe settlement can lose recovered output; release must fence fresh work |
| risk.fit | moderate | Confirmed removal-only supersession must preserve added-notice wake and stream ordering |
| risk.test | high | Regression assertions need causal barriers across replay, grant cascade and close races |
| risk.security_or_contract | high | Immediate permission narrowing must remain independent of passive notice delivery |

## Phases

### Phase 1: Suppress idle granter-closed wakes, order worktree release bottom-up, and make Codex TurnRunning honest

#### Goals
1. **Non-waking capability-grant removal notices (`capability_grant.go`, `capability_grant_lifecycle.go`, `passive_input.go` / delivery helpers):**
   - Route capability-grant removal/drop notices (`removed (...)` from `grantDropNotices` and `agent.revoke`) so that running grantees (`c.turn == true`) continue receiving immediate live steer (`SystemNotice: true`), while non-running grantees (idle, waiting, parked, or closing) do NOT wake, do NOT unpark, do NOT start a process/turn, and do NOT mutate `c.sends`/`held` in a way that fails `quiet(c)` or `recordParkable`.
   - Preserve immediate native/persisted grant revocation and passive delivery if an idle/parked live grantee later receives a genuine wake turn.
   - Preserve grant *added* idle-wake semantics (`capability_grant_lifecycle_test.go:80-150`).
2. **Bottom-up close ordering, `!c.replaying` barrier, and `quiet` diagnostic reasons (`worktree_release_idle.go`):**
   - Sort validated occupants in `CloseIdleWorktreeChildren` by descending subtree depth from `r.Subtree(callerReplyID)` before closing so descendants/grantees close before parents/granters.
   - Wait for `!c.replaying` via `c.do(func(){})` in Gate 2 and include `!c.replaying` in `quiet(c)`.
   - Capture and include concrete `quiet` failure reason(s) in the `worktree.release` error when Gate 3 `closeOneWhen` returns `errExpiryAborted`.
3. **Honest `codexProcess.TurnRunning()` and proc-less `probeWrapHold` guard (`codex.go`, `codex_mapper.go`, `runner_reattach.go`):**
   - Parse the `thread/read` response body in `codexProcess.TurnRunning()` using the `codexThread` status rules (`idle` + empty/terminal last turn -> `(false, nil)`; `active` / `inProgress` / `waitingOnApproval` -> `(true, nil)`; mismatched thread ID / RPC error / parse error / unknown status -> fail-safe `(true, err)`).
   - Coordinate the parsed idle probe with recovery-event consumption so recovered output is applied before exactly one turn settlement; queued genuine input must not overtake the recovered reply (6529).
   - Guard `probeWrapHold` (`runner_reattach.go:786-819`) when `c.proc == nil` so `wrapHold` / `c.turn` cannot stay stranded when no live process is attached.

#### Verification
1. **New regression tests in `agents-plugin-tool/internal/wsagent/`** (using unified wait criteria per `ai-docs/manuals/testing.md`):
   - Idle/waiting and parked grantee with active grant + granter closes -> grant removal is persisted immediately (`granter-closed` in history, live grants empty), no new turn/process starts on grantee, parked grantee remains parked, `quiet`/`recordParkable` stay satisfied, and a subsequent genuine wake turn delivers the removal notice passively.
   - Non-forced `worktree.release` / `CloseIdleWorktreeChildren` with granter worker + granted idle/parked descendant reviewers -> closes descendants before granter and succeeds cleanly without waking reviewers or returning `errExpiryAborted`.
   - `worktree_release_idle.go`: Gate 2 waits for `!c.replaying`, and Gate 3 `errExpiryAborted` error includes the concrete `quiet` failure reason(s).
   - `codexProcess.TurnRunning()`: table-driven coverage for `idle` (empty turns, `completed`, `interrupted`, `failed`), `active` (`inProgress`, `waitingOnApproval`), thread ID mismatch, RPC error, malformed JSON, and unknown status; plus reattach `wrapHold` probe test confirming idle `thread/read` clears `wrapHold`/`c.turn`.
   - Dedicated and multiplexed Codex ordering regression (6529): use a causal barrier to delay recovered-event consumption while `thread/read` completes; assert the recovered final answer precedes exactly one settlement and queued input cannot overtake it.
   - `probeWrapHold` with `c.proc == nil` clears/settles `wrapHold`/`c.turn` instead of stranding.
2. **Existing test suites must remain green** (run from `agents-plugin-tool/`; the race and recursive suites require `ws/exec.locked` per the worker execution policy):
   - `go test -race -count=1 ./internal/wsagent -run 'TestCapabilityGrant|TestWorktreeRelease|TestParkRaceWorktree|TestIdleChildParks|TestDaemonStart.*Parked|TestCodex|TestWorkerRejoin'`
   - `go test -count=1 ./internal/wsagent/...`
   - `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`

   Source selector evidence: `worktree_park_race_test.go#L69-L126` and `park_test.go#L99-L222` contain the parking tests; bounded `rg` over `agents-plugin-tool/internal/wsagent/*_test.go` found no `func TestWorktreePark` or `func TestWorkerHolderRecovery`. Codex recovery tests are covered by `TestCodex` (`codex_shard_recovery_test.go`).

### Result (c77a73a9c6) - 2026-12-22

Implemented and reviewed `238000589e4dea63c0bc57efec5487212dfd0cb1..c77a73a9c63ce65f15c65f36e6c517aee3e91bcb`.

- Grant revocation updates permissions and persisted history immediately. Running workers receive a system steer. Idle, parked and open historical workers receive the notice on a genuine turn without an extra process, wake or send. Bounded in-memory notices survive parking, use exact acknowledgement, and are released on terminal close, historical expiry and dead-binding closure. Grant additions retain their existing wake behavior. T0 applies because record formats and wire contracts are unchanged.
- Worktree release validates ownership and closes deepest descendants first. A channel published by the conversation loop lets release wait for replay without reading loop-owned state off-loop or blocking behind a stalled checkpoint. Failed final quiet checks report the reason and preserve the wrapped error.
- Codex probes parse thread and turn status and fail safely on inconclusive responses. The mapped event stream owns idle settlement so a recovered reply precedes settlement and queued input on dedicated and multiplexed transports (6529). A missing process no longer strands the wrap hold.

#### Verification and review

- At `55e06fb2f6`, the Phase 1 race selector passed 498 tests with 3 skips. Five focused race runs with `GOMAXPROCS=2` passed 305 with 5 skips. The recursive suite passed 8,552 with 6 skips and 33 compaction-test warning lines. Skips were opt-in live probes or helpers. A whiteboard assertion now waits for the loop to acknowledge its send. A stop-tree mail assertion failed once and passed 20 isolated runs and the unchanged recursive rerun.
- Full large-tier review covered the initial candidate through `ad23341ca1` and repairs through `55e06fb2f6`. Correctness, fit and test cleared the repairs. The lead accepted the minor coverage gap for successful resumption of the original replay waiter. Performance identified a remaining cleanup path on forced checkout release and deletion.
- At `c77a73a9c6`, the dead-binding regression reproduced retention before the fix and passed afterward. The focused race suite passed 76 tests with no skips. The wait and Windows guards passed 4 tests. Vet, formatting and whitespace checks passed. These final checks emitted no warnings. The lead selected targeted verification for this last one-line production change.
- Independent read-only performance and correctness reviewers cleared `55e06fb2f6..c77a73a9c6` with clean receipts at `2026-12-22T07:33:00Z`. Performance reviewer `oopsprovokeprimarilydaintily` recorded `e6904574-01-findings.md` and correctness reviewer `snowyuneasilyovercoatplatform` recorded `10b72263-01-findings.md`. All four review lenses cleared with no Critical or Important findings remaining.
