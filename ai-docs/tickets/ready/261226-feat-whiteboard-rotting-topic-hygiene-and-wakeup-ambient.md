---
title: "화이트보드 6시간 토픽 부패 감지·wakeup 엠비언트 주입 및 executor 부패 알림 복구"
related:
  261210-feat-periodic-ephemeral-project-triage-agent: "sibling periodic-hygiene work for tickets and repository state; this ticket covers whiteboard topics only"
  261115-feat-ws-revive-topic-state-summaries: "parallel consumer of folded topic state; no dependency"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 08a94d227054c193
sage-review-design-reviewed: 08a94d227054c193
promoted: 2026-12-26
---
# Whiteboard Rotting-Topic Hygiene: 6-Hour Detection, Wakeup Ambient Notice, and Executor Stale-Nudge Fix

## Background

Whiteboard topics rot: they stay open after the conversation, the code, or the linked ticket has moved past them. The existing mechanisms do not catch this. Paths without a prefix are under `agents-plugin-tool/internal/` throughout this ticket.

- The write-time stale nudge (`staleNudge`, `wswhiteboard/nudge.go#L64-L153`) only fires on a board update, needs at least 5 open topics, and records itself as sent when it produces text (`#L149-L150`, persisted at `wswhiteboard/board_db_write.go#L485-L486`).
- In executor mode the lead never sees it. `wswhiteboard/store_apply.go#L323` puts it into `Outcome.Info`, but the sidecar branch of `mcp/whiteboard_tools.go#L349-L361` returns only accepted results, structural warnings and held patches. The receipt is consumed and the text is dropped. The sub-lead result (`#L406-L418`) and the committed-with-error result (`#L325-L340`, `#L462-L475`) drop it too.
- The daemon lead-notice scheduler only treats `implementing` and `waiting` topics as candidates (`wswhiteboard/board_notice_candidates.go#L12-L29`, `eligibleState` at `wswhiteboard/board_notice.go#L44-L46`), so an idle `discussing` or `researching` board is never revisited.

The goal is a deterministic 6-hour detector that hands the lead a concrete audit-and-clean-up instruction, delivered live to running leads and on next wakeup to stopped ones, plus a fix for the executor-mode blind spot.

## Decisions

### Owner decisions

Confirmed by the Owner on whiteboard topic `wb-rotting-topic-hygiene-261226` (2026-12-26 11:32Z).

#### `(7740)=a`: Architecture A

- Deterministic Go code detects 6-hour rot.
- The lead dispatches an isolated read-only audit of the board and the codebase, cross-checks the result against its agenda, peers and holds, and applies the updates via `whiteboard.execute`.
- The executor-mode `staleNudge` blind spot (`Outcome.Info` dropped) is fixed as part of this work.
- Rejected: (b) executor self-cleanup (single-slot blocking, widened authority, risk of acting without the lead's agenda); (c) hybrid autonomous recap rewrite.

#### `(7741)=a`: target topics and stopped sessions

Verbatim Owner directive:

> 종료된 세션을 깨우지 않되, 다음 wakeup 때 카운터를 0으로 돌려서 엠비언트로 주입해주는 걸로 하죠.

- Target topics:
  - `waiting`, `discussing` or `researching` topics with no open items, or with only `held` items remaining, that have been idle for 6 hours or more; or
  - any open topic whose linked ticket(s) moved to `.done` or `.dropped`.
- A snooze/pin exception exists for intentional long-wait and archive topics.
- `(1276)=a`, the Owner's 2026-11-17 rule that a nudge of the same kind is not repeated until the board changes, is relaxed (superseded) for 6-hour rotting-topic hygiene repeats only. Hourly and overdue nudges keep `(1276)=a`.
- The 6-hour detector must not wake a stopped or closed session. On that session's next wakeup, if hygiene is overdue, the notice is injected into `<ws-ambient>` and the 6-hour hygiene counter is reset to 0, so the next window starts from the wakeup.

### Technical decisions

**`(9340)` Hygiene records live in two new board-DB tables, not in topic streams.**

- `hygiene_receipts(reply_id PRIMARY KEY, sent_at, loaded_at)` holds the 6-hour window. `topic_hygiene(topic_dir PRIMARY KEY, loaded_at, snooze, user_at)` holds the exception and the last dashboard activity time.
- They are created with `CREATE TABLE IF NOT EXISTS` in `boardDBSchema` with no foreign keys and no `schema_version` change, following `item_holds` and `display_summary` (`wswhiteboard/board_db.go#L164-L216`, `wswhiteboard/board_db_display.go#L11-L13`).
- Writes follow the `SetHold` pattern: no `generation` advance and no `Revision()` change (`wswhiteboard/board_db_holds.go#L68-L140`). A receipt has its own transaction. A snooze joins its batch's transaction, per `(9341)`.
- A row is valid only while its `loaded_at` equals the board's `LoadedAt`, so an archive load by a v0.56.2 daemon, which does not clear unknown tables, cannot attach an old exception to a new board. The current archive load also deletes both tables' rows (`wswhiteboard/board_db_archive.go#L123-L127`).
- Rejected: system entries carrying extra JSON members. v0.56.2 shows them in the topic log, advances the topic's `UpdatedAt` and `LastChange`, and reorders topics.
- Rejected: a sidecar JSON file. It would sit outside the DB transaction and the board artifact cleanup.

**`(9341)` Pin and snooze are one board command, `<wb:snooze for="..."/>`, scoped to a `wb:topic`.**

- `for` takes a duration in hours or days (`"72h"`, `"14d"`; 6 hours to 90 days), `"pinned"` (no expiry), or `"none"` (clear). The latest write wins, and closing the topic removes it.
- In a batch it is written in the same transaction as the board commit, after the topic rows, so it works for a topic the batch creates and succeeds or fails with the batch. A batch holding only `wb:snooze` commits that row alone, without a `generation` advance, and still counts as one accepted command.
- The lead and its whiteboard executor may use it. A sub-lead status write (`Env.StatusAuthor`) is refused.
- `whiteboard.query` shows the active exception on the topic. It writes no log entry and changes no activity time.
- It suppresses the 6-hour check only, for both target branches.
- An Owner request to pin a topic goes through the lead. A dashboard control is additive and out of scope here.
- Rejected: reusing item holds, which are user-owned and cleared by re-asks.

**`(9342)` Each hosted lead conversation keeps an in-memory flag, `leadWoken`. A wakeup is the first ordinary turn accepted while it is false.**

This ticket calls a lead "awake" when the flag is true. `wsagent` already uses `syncAwake` and `wantAwake` for system keep-awake (`wsagent/keep_awake.go#L79-L103`), so the code must not reuse that name.

- It is cleared in one place: after a loop step that leaves the conversation with no process (`c.proc == nil`), beside the existing `syncAwake()` call (`wsagent/runner_conv.go#L1358`).
- It becomes true when an ordinary turn is accepted, or when `c.reattach()` rejoins a live holder after a daemon restart (`wsagent/runner_conversation.go#L519-L532`).
- Starting a process does not change it. An idle-compaction start with no input (`wsagent/compaction_idle_nudge.go#L513-L521`) leaves the lead not awake, so the scheduler does not mail it and the next ordinary turn is still the wakeup.
- A stop and start within one loop step (auth refresh, manual restart, workflow mode) keeps the previous value. A restart that spans steps, such as a deferred compaction rotation or some crash recoveries, clears it. This is accepted: the lead gets no hygiene mail until its next ordinary turn, which carries the notice if due.
- Reattach also marks a process that only compaction had started as awake, so a daemon restart in that window can let one hygiene mail through. This is accepted.
- An ordinary turn is one sent through `turnInput`: user messages, mail, cron, exec notices and child reports. A command turn, a compaction turn, and the two continuation callers of `appendAmbient` (`wsagent/account_slots_conversations.go#L528`, `wsagent/unanswered_continuation.go#L58`) are not.
- Rejected: testing `c.proc == nil` in `kick()` or `kickInput`. It misses a process that compaction started, and lets the scheduler mail that process.

**`(9343)` The same flag prevents double delivery; there is no separate claim.**

- The scheduler sends the hygiene notice to a hosted lead only when the flag is true. It reads the live flag through a lock-free accessor inside `Notify`'s eligibility callback, under the board lock, as `OwnsLive` is read today (`mcp/whiteboard_nudges.go#L226-L243`). Unlike `OwnsLive`, the accessor returns false for a parked conversation (`wsagent/runner_park.go#L800-L802`). Other notices ignore the flag.
- While a hosted lead is not awake, hygiene contributes neither due-ness nor a deadline to its schedule, so an overdue window cannot cause 30-second retries. Becoming awake re-arms it.
- The wakeup path checks whether hygiene is due under the board lock while the flag is false. After the turn is accepted it writes the receipt first and sets the flag second, so the scheduler sees either a lead that is not awake or a fresh receipt.
- A refused start, a failed or refused send, and a command turn leave the flag false and the notice due.
- The due check and the receipt write each have a 2-second limit. When the due check fails or times out, the turn goes out without the notice, the failure is logged, no receipt is written, and the flag still becomes true, so the scheduler mails the notice instead.
- If the receipt write fails or times out after an accepted turn, or the daemon stops between the two, the lead can get one repeat. This matches `MigrationNotice`.
- Rejected: an expiring claim, in memory or persisted. It needs renewal around the send and release on every exit path, and it does not stop mail to a process that only compaction started.

**`(9344)` The linked-ticket branch fires when every linked ticket is closed and the topic has been idle for 6 hours.**

- The topic must have at least one linked ticket, and all must resolve to `.done` or `.dropped`. A missing, malformed or other-repository stem counts as not closed (`wsdoc/tickets.go#L216-L234` cannot tell them apart).
- The branch applies to every open state, including `implementing`, `awaiting-confirmation` and topics with no declared state, as the Owner's rule says. A topic left open on purpose uses `wb:snooze`.
- The 6 idle hours match the 6-hour rot check and give the lead time to finish its own close-out. A ticket move carries no timestamp to measure from.
- Rejected: firing on any one closed ticket while another is still open.

**`(9345)` Activity is what the lead or the user did to the topic.**

- Counts: item `ChangedAt`, topic body and recap change times, every non-system entry, system entries that carry `TopicState` or `WaitingOn`, topic reopen, dashboard answers and topic notes, and a user setting or clearing a hold.
- Does not count: notice, unblocked, stale and hygiene receipts, dashboard-answer markers, automatic hold clears, snooze changes, and ticket links.
- `topic_hygiene.user_at` records the dashboard actions. The existing answer marker goes into the board's first topic, not the answered one (`wswhiteboard/dashboard_answer_revision.go#L65-L80`), and the lead's `wb:answer` arrives later. `RecordDashboardAnswer` therefore also receives the journal entry's `Chips` item IDs and `Topics` names (`wsinbox/inbox.go#L189-L194`, caller `wsdashboard/inbox_routes.go#L350-L354`). The hold setters stamp it in their own transaction.
- The answer journal is replayed asynchronously, so a note that itself wakes the lead may still be listed as idle in that turn. This is accepted: the notice asks for an audit, not a close.
- Activity from board content is a new `ActivityAt` topic fact in the persisted display summary, so no full history load is needed. The detector uses the later of it and `user_at`. `summaryFormat` is bumped; the summary is derived data and rebuilds.
- A topic with no declared state is not a target of the idle branch, only of the linked-ticket branch.

**`(9346)` Terminal leads get the notice by mail, on the existing path.**

- The scheduler already mails a live terminal lead (`mcp/whiteboard_nudges.go#L291`, `#L336`). A terminal session that ended is not live, gets nothing, and is mailed once it registers a live process again.
- Rejected: emitting from `workflow_state` or `workflow_manual`. It would duplicate the mail and make a read tool write a receipt.

**`(9347)` The `whiteboard.execute` completion carries write-time notices to the lead.**

- The write-time stale nudge stays. `Outcome` exposes the stale and transition nudges separately from the structural warnings that `Info` also contains. The execution collects only those nudges from its committed writes and prints them as `info:` lines, or an additive `info` array in JSON. The executor already relays structural warnings itself.
- The executor's own tool result does not carry it. That keeps the existing rule that stale and transition nudges are lead-only (`mcp/whiteboard_tools.go#L351-L352`).
- A write whose result cannot reach the lead does not evaluate these nudges at all, so it consumes no receipt. This covers sub-lead status writes and any execution with no lead-visible completion.
- The committed-with-error result for a direct lead prints `Info`.

**`(9348)` Notice text.** Mail and `<ws-ambient>` share one body, self-contained, with no `whiteboard.md` edit:

```text
Whiteboard hygiene check: <N> open topics look stale (checked every 6 hours).
- <topic> (<state>): idle <H>h; <no open items | only held items | all linked tickets closed: <stems>>
Audit before you tidy. Do not close a topic only because it is listed.
1. Dispatch whiteboard.explore for the listed topics: claims, linked tickets, open and held item IDs.
2. Dispatch a small read-only explore agent to check those claims against code, git and tickets.
3. Cross-check the findings against your agenda, running agents and user holds.
4. Apply updates with whiteboard.execute (whiteboard.update if you write the board directly). Finished work the user has not confirmed goes to awaiting-confirmation with a check item. Close only what the user confirmed, or what was cancelled or folded elsewhere. A topic already waiting on an open check needs no change.
To keep a topic open on purpose, set <wb:snooze for="72h"/> or <wb:snooze for="pinned"/> inside its <wb:topic>.
```

It lists at most 10 topics, longest idle first, then a count of the rest.

### Compatibility classification

- Overall T0 against v0.56.2. The new tables are ignored by the old daemon and survive its writes and its archive load; stale rows are rejected by `loaded_at`.
- While v0.56.2 runs, no hygiene notice is sent. On return to the new version the window is simply overdue.
- The legacy export omits the new tables, so a board restored from it starts with no exceptions and a due window.
- The `info` member of the execute completion and the `wb:snooze` command are additive.
- A topic closed and reopened while v0.56.2 runs keeps its old snooze. `whiteboard.query` shows it, and the lead can clear it.
- Phase 1 records the row in the `ai-docs/manuals/release-compatibility.md` scenario sheet; leave its number to integration.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

### Compatibility with v0.56.2: T0/T1 only, no T3

- Never add a new value to `board_notice.reasons`. `parseAnyBoardNotice` (`wswhiteboard/board_notice.go#L54-L77`) rejects the whole receipt for an unknown reason, which would break hourly and overdue dedup under an older daemon.
- Never add pin or snooze fields to `TopicDoc` or the board state JSON. They have no unknown-member preservation (`wswhiteboard/store.go#L299-L331`), so an older writer drops them on rewrite.
- Hygiene writes never change the board notice revision, so they do not re-arm the hourly notice or the stale nudge.

### Performance

- Resolve tickets outside board locks, as `mcp/whiteboard_nudges.go#L375-L388` does. Resolve linked stems only when the hygiene window has elapsed, and only for open, unsnoozed topics already idle for 6 hours.
- Hygiene evaluation reads display facts and never calls `ensureFullLocked` for a board that the current candidate check would skip.

### Safety and authority

- `whiteboard.explore` reads only the board and narrowly referenced files; it cannot audit general code or git (`agents-plugin-wsflow/rsrc/whiteboard-explore/whiteboard-explore.md`, `mcp/whiteboard_explorer.go`). A generic `explore` child cannot read the board. The audit therefore needs both.
- Never silently close a feature or fix topic only because its ticket moved to `.done`. Move it to `awaiting-confirmation` with a final `check` (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`).
- Do not edit `whiteboard.md`. The executor learns `wb:snooze` from one line in `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`.

### Out of scope

- A dashboard control or badge for pin and snooze.
- Changes to the hourly, overdue, unblocked or write-time stale rules beyond delivery of the last.

## Prior Decisions

- ai-docs/.plans/2026-11/17-0949-board-nudge-quiet.md (2026-11-17, Context): "after a nudge is sent, do not send the same kind again until the board is updated" — bearing: constrains
- ai-docs/.plans/2026-11/17-0949-board-nudge-quiet.md (2026-11-17, Constraints): "Do NOT edit `agents-plugin/rsrc/whiteboard/whiteboard.md` (owner rule)." — bearing: constrains
- ai-docs/.plans/2026-11/08-1857-whiteboard-stale-topic-nudge.md (2026-11-08, plan): write-time nudge with a 5-topic floor and 60-minute idle age, tool result only — bearing: supports
- 45d5b6bfcb (2026-12-25, commit): "resolve waiting_ready_unstarted leases after the board lock; relay structural warnings to the executor" — bearing: constrains
- bb1acb0245 (2026-12-24, commit): "T0 in-process optimization with no outward API, persistence, configuration, or default changes." — bearing: supports
- 11207464f1 (2026-12-14, commit): "One-time <ws-ambient> migration notice is project-neutral, survives restart on Record.MigrationNotice, clears durably only after accepted turn or accepted steer receipt" — bearing: supports
- e9a2707244 (2026-11-29, commit): "cooldown applies only when prior.sent is not after now; a future stamp falls through to trigger." — bearing: supports

The first entry is superseded for 6-hour hygiene repeats only, by `(7741)=a`; it still binds hourly and overdue nudges.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard, mcp, wsagent, wsdashboard, cmd/ws-mcp and one executor playbook |
| scope.surface | cross-module | new runner option called from wsagent and supplied by mcp; new wb:snooze command |
| scope.new_public_symbol | yes | wb:snooze command, info lines in the whiteboard.execute completion, runner option callback |
| scope.new_type_contract | yes | hygiene_receipts and topic_hygiene tables; wakeup notice and settle callback |
| scope.test_surface | new-files | wswhiteboard/board_notice_candidates_test.go, mcp/whiteboard_nudges_cooldown_test.go, wsagent/session_migration_seed_test.go exist; hygiene has no tests yet |
| complexity.reuse_points | confirmed | item_holds table pattern, display_summary facts, MigrationNotice settle, WhiteboardNudges scheduler and gate |
| complexity.side_effect_risk | high | shared scheduler, board commit path and hosted lead input path are all touched |
| risk.correctness | high | wakeup versus scheduler race, awake flag across every start and exit path, activity definition |
| risk.fit | moderate | extends existing notice, hold and ambient patterns across four packages |
| risk.test | moderate | needs fake clock and causal barriers across wsagent and mcp |
| risk.security_or_contract | moderate | on-disk board DB addition read beside v0.56.2; sub-lead authority check on wb:snooze |

## Phases

### Phase 1: Write-time notice delivery, hygiene records, and the 6-hour detector

**Write-time notices.** Implement `(9347)`. Relevant code: `wswhiteboard/store_apply.go`, `wswhiteboard/nudge.go`, `mcp/whiteboard_tools.go`, `mcp/whiteboard_execute.go`, `mcp/whiteboard_execute_result.go`. `transitionNudge` shares the same `Info` string and follows the same rule. Correct the stale comment at `wswhiteboard/nudge.go#L11-L13`: the nudge is gated once per board revision, not hourly.

**Records and command.** Implement `(9340)` and `(9341)`, including the executor playbook line and the `whiteboard.query` display. Add the compatibility row.

**Detector.** Implement the target rule of `(7741)=a` with `(9344)` and `(9345)`.

- Evaluate it beside, not inside, `notifyCandidateLocked`, so hourly and unblocked behavior is unchanged.
- Item holds live in the board DB, not in `State`, so the held-only rule is evaluated on `BoardDB`.
- There is no 5-open-topic floor.
- The window is per `(board, reply ID)`. A receipt stamped in the future does not suppress the check.
- The next hygiene deadline feeds the scheduler's `next` time, including through the cached notice plan in `PeekNotify` (`wswhiteboard/board_notice.go#L611-L663`). A snooze expiry is also a deadline.
- A hold or snooze change does not advance the board revision, and `recoverSchedule` re-checks a board only on a revision change or a ticket dependency (`mcp/whiteboard_nudges.go#L462-L467`). Both changes therefore poke the scheduler for that board after their commit and invalidate its hygiene deadline.
- A board with an idle linked-ticket candidate keeps the scheduler's existing ticket recovery check, so a later ticket close is noticed.

**Verification.** Injected clock only, following the unified test-wait criteria in `testing.md`.

- An executor write that consumes a stale or transition notice delivers its text in the `whiteboard.execute` completion. A sub-lead write consumes nothing, and the next lead write still delivers it. A committed-with-error direct write prints it.
- Each target branch and its negatives: open unheld item, held-only, under 6 hours, snoozed, expired snooze, pinned, `implementing` with and without closed tickets, `awaiting-confirmation` in both branches, closed, no declared state, mixed open and closed tickets, unresolved ticket.
- Hygiene writes change neither the board revision, topic `UpdatedAt`, topic order nor the log, and re-arm neither the hourly notice nor the stale nudge.
- A dashboard answer, topic note or user hold refreshes its own topic only, not the board's first topic.
- On a quiet board, holding the last open item leads to a check 6 hours later without another board write or a daemon restart. Setting and expiring a snooze reschedule too.
- `wb:snooze` works in a batch that creates its topic, rolls back with a failed batch, and commits alone.
- A repeat is due 6 hours after a receipt with no board change; hourly and overdue dedup are unchanged.
- Rows with an old `loaded_at` are ignored after an archive load.
- A board with only `discussing` or `researching` topics is evaluated without a full history load.

### Result (7b08ebc85e) - 2026-12-26

Phase 1 landed in `7405f9674a` (tables and contracts), `b710e566d4` (write-time notices), `90bfefced0` (records, activity, detector, dashboard stamping), `0a7ce92898` (`wb:snooze`) and `7b08ebc85e` (scheduler, compatibility row 114).

**Verification**

- The full `wswhiteboard` package ran on Linux after the detector and again after `wb:snooze`. The second run had three failures: one outdated command list in a test, since fixed, and two tests that need `node`, which that host lacks and which pass on macOS.
- Targeted `-race` runs for the new tests pass in `wswhiteboard`, `mcp` and `wsdashboard`. The test-wait ratchet and the Windows static guards pass.
- The integrated run over the final code follows Phase 2.

**Decisions made while implementing**

- The hygiene pass runs after the ordinary notice pass, with its own preflight and receipt, so a hygiene failure can only shorten the next deadline.
- Until Phase 2 supplies the awake check, hosted leads get no hygiene mail and no hygiene deadline.
- A mail whose receipt write failed is remembered in memory, and later passes write only the receipt. A daemon restart in between can still cause one repeat.
- Setting a snooze or hold to the state it already has writes nothing.

**Known limits**

- A close request from the dashboard does not count as topic activity.
- The failed-admission report of `whiteboard.execute` carries write-time notices but has no test of its own.

### Phase 2: Live delivery, wakeup ambient, and double-delivery guard

Builds on the Phase 1 detector and receipt.

**Running leads.** `WhiteboardNudges` (`mcp/whiteboard_nudges.go`, constructed at `agents-plugin-tool/cmd/ws-mcp/dashboard.go#L385`) mails the `(9348)` notice to awake hosted leads and live terminal leads through the existing delivery gate, then writes the receipt. A failed enqueue writes none. A hosted lead that is not awake delays only the hygiene notice, never the hourly, overdue or unblocked ones.

**Stopped hosted leads.** The scheduler never opens or wakes them (`registrationEligible`, `deliveryGate`). Implement `(9342)` and `(9343)`:

- `wsagent` gets the notice and its settle function through a runner option supplied from `mcp`, like `CompanionStudioContext` (`wsagent/ambient.go#L116-L118`). `wsagent` does not import `mcp`.
- The due check and ticket resolution run in `kickInput` before `admitInput`, only for a hosted lead that is not awake and only for an ordinary turn. They hold no conversation lock, and tickets are resolved outside board locks.
- `appendAmbient` adds the text for `turnInput` only. Settlement follows the send outcome at the same point as `companionLiveSettled` (`wsagent/runner_conv_kick_input.go#L556`), so a committed durable turn counts as accepted.
- Becoming awake pokes the scheduler for that board.

**Verification.** Injected clock and causal barriers; no raw sleeps (`testing.md`).

- A due running lead, hosted or terminal, gets one mail and one receipt per window.
- A stopped or closed lead is not started, woken or mailed by the detector.
- A stopped lead whose process was started only by idle compaction gets no hygiene mail, and its next ordinary turn carries the notice.
- The next wakeup carries the notice once in `<ws-ambient>` and resets the window. A wakeup that is not due carries nothing and leaves the window unchanged.
- Holder reattach and one-step restarts of an awake lead neither inject nor reset.
- A refused start, failed send or command turn leaves the notice due and the lead not awake.
- A failed or slow due check does not block the turn, and the scheduler then delivers the notice.
- A scheduler pass concurrent with a wakeup produces exactly one delivery, for a pass that starts before the process stopped and for one that starts after the turn is accepted.
- Hourly, overdue and unblocked mail to a lead that is not awake is unchanged.

### Result (16e77b0999) - 2026-12-27

Phase 2 landed in `94c056088a` (the `leadWoken` flag and the wakeup notice in `wsagent`) and `16e77b0999` (delivery to awake hosted leads, the notice source in `mcp`, daemon wiring).

**Verification** (code at `16e77b0999`)

- `go vet` passes for the five changed packages on Linux, and for `wsagent`, `wswhiteboard`, `mcp` and `cmd/ws-mcp` with `GOOS=windows`.
- Full packages: `wswhiteboard` passes on Linux except two tests that need `node`, which pass on macOS. `wstestutil` and `wsrsrc` pass on macOS.
- Targeted board, dashboard and tool tests in `mcp` and `wsdashboard` pass. The full `mcp` suite was not run.
- The new hygiene, wakeup, snooze and wiring tests pass with `-race`.
- The full `wsagent` and `cmd/ws-mcp` packages had six failing tests on Linux. All six pass on macOS. Three of them also pass alone on Linux: `TestInProcessCoreHolderProbeUnreachableTrailer`, `TestThreeProcessLiveGuard` and `TestThreeProcessStandaloneSelectionRejected`.
- The other three fail intermittently on Linux, with the same errors on the base commit `1950e69bad`. `TestRouterExploreDegenerationAckNeedsTerminal` and `TestRouterExploreDegenerationTransportFailure` together failed 12 of 120 runs on base and 18 of 120 here. `TestRemoteClaimAdapterDescendantInheritsFD3` failed 12 of 40 on base and 11 of 40 here.
- `test_go_string_literals_downstream_neutral` fails on three lines of `scripts/grammarpack/runtime.go` that are unchanged since base.

**Decisions made while implementing**

- The wakeup check only reads. Its receipt is written after the turn is accepted, because a check that times out keeps running and its answer is dropped.
- Topic labels are escaped in the finished ambient text, not in the mail. Whole `<wb:snooze for="..."/>` examples stay literal.
- A late receipt for an earlier mail is not written while a newer window is open, so it cannot shorten a window that a wakeup opened.
- A lead rejoined after a daemon restart is marked awake once its conversation is published, so the scheduler poke that follows already sees it.

**Known limits**

- If a mail's receipt write fails and the lead then stops and wakes, the wakeup repeats the notice once.
- A durable turn that is committed but fails to submit counts as accepted. The lead then gets no hygiene mail until its next ordinary turn.
- No single test runs a scheduler pass over a parked lead. Two tests cover the halves: a parked lead reads as not awake, and a lead that is not awake gets no mail or deadline.
