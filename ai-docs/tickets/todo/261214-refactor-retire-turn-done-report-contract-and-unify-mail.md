---
title: "turn_done 리포트 계약 전면 폐기 및 자식 메일 단일화"
related:
  261214-bug-worker-internal-recovery-turn-steer-and-mail-gate: superseded and dropped per (3979)=a
  261214-feat-subagent-mail-debounce-and-batch-deprecation: prior 5s child-mail debounce and spawn_batch deprecation (773252c46a11)
  261214-bug-reattach-premature-child-turn-done: liveness and reattach invariants to preserve (34d441de94c1)
---

# Retire `turn_done` Report Contract and Unify Child Reporting on Mailbox

## Background

Subagent reporting currently maintains a heavy hybrid state machine: child workers send structured reports via `ws/mailbox.send`, while `internal/wsagent` simultaneously constructs, holds, deduplicates, persists, and delivers legacy `turn_done` report payloads (`Record.PendingReports`, `Record.HeldTurn`, `Record.LastTurn`, `Record.ReportID`, `Record.LastReportedTurn`, `Record.DurableHeldReportID`, `holdsReport()`, `settleTurn()`, `reportLast()`, `deliver()`, `deliverPending()`).

This dual contract causes recurring fragility and workarounds — most recently forcing `compaction.go:1362` to preserve `compactInternalTurn` on worker post-compaction continuations (`c.compactResumeInternal && !c.rec.Lead`) solely to protect `HeldTurn`/parent-report boundaries, which blocked live steers and risked deadlock with `children.go:588` (`len(c.rec.Mail) > 0`). Rather than layering another workaround onto `261214-bug-worker-internal-recovery-turn-steer-and-mail-gate`, this refactor retires the `turn_done` report payload contract altogether and unifies child-to-parent reporting on ordinary mailbox delivery while preserving liveness, reattach, background-exec continuity, `OwnedTurn` (`whiteboard.explore`), and the 5-second child-mail debounce.

## Decisions

- **(3979) Retire the `turn_done` report payload contract and unify on mailbox delivery:**
  - Remove the report-payload and hold-until-child-reports state machine (`PendingReports`, `PendingReport`, `HeldTurn`, `DurableHeldReportID`, `ReportID`, `LastReportedTurn`, `conv.heldRes`, `conv.holding`, `conv.settledReport`, `holdsReport()`, `shellHoldsReport()`, `otherWorkHoldsReport()`, `pendingExecNoticeHoldsReport()`, `hasOpenReportChild()`, `compactHoldsReport()`, `openChildOf()`, `releaseHeld()`, `refreshShellHold()`, `hold()`, `holdDurable()`, `settleTurn()`, `publish()`, `publishWith()`, `publishDurableRecord()`, `reportLast()`, `deliver()`, `deliverPending()`, `takePendingReports()`, `reportTexts()`, `ReportText()`, `reportSummary()`, `AgentChild.LastReport`, `AgentTurnSnapshot`, `discardCollectionTurn()`, `continuingCollectionTurn()`, `CollectionTurnDone` report holds, and `takeReportsWithMail`/`reportMail`/`reportsCarryMail` bundling).
  - Remove the `!c.rec.Lead` worker exception in `compaction.go:1362` so worker post-compaction continuations run as normal steerable turns; resolve the `children.go:588` `len(c.rec.Mail) > 0` steer gate (drain/flush queued `c.rec.Mail` into the steer or clear blocking on steerable turns) while keeping `c.holdsNotices(ctl)` and `c.holdsSteer(ctl)`.
  - Supersede and drop `261214-bug-worker-internal-recovery-turn-steer-and-mail-gate`.
  - *Rejected:* Layering another recovery-turn workaround onto `compactInternalTurn`/`HeldTurn` while keeping the dual `turn_done` + mailbox report system alive.

- **(4022) Runtime auto-mail fallback for `mailbox: false` and own-contract playbooks:**
  - Keep all 5 `mailbox: false` playbooks (`explore`, `web-research`, `whiteboard-explore`, `fresh-read-doc-auditor`, `fresh-reader-audit`) and all own-contract playbooks (`ticket-classifier`, `ticket-selector`, `ticket-batch-selector`, `code-reviewer` family, `ticket-reviewer-completeness`, `ticket-reviewer-design`, `reference-discovery`, `ticket-fact-populator`) unmodified, preserving `whiteboard-explore`'s 2-tool `BoardExplorerWSTools` isolation and zero extra LLM turns.
  - On child turn completion, when the child either lacks `mailbox.send` capability or sent no mail during that turn (`!sentMailThisTurn`), AND the turn is not a daemon-internal advisory turn, not an inline `OwnedTurn`, and not waiting on its own live background work (`!ownsLiveExec() && bgTasks == 0`), the runtime automatically mails the final turn text (or terminal `TurnFailed`/`TurnInterrupted` error) as a normal mailbox message to the parent.
  - Keep daemon-internal advisory turn markers (`compaction.go:1914` `sendCompactionNudge`, `compaction_idle_nudge.go:304` `sendIdleCompactionNudge`) solely to prevent self-retriggering (`compaction_steer.go`, `compaction_zero_tool.go`, `compaction_hardcap.go`, `agy_watchdog.go`), skip `stageWhiteboardNudge`/`leadTurnSnapshot`, and suppress auto-mail of advisory acknowledgements; clear `compactInternalTurn = false` when a genuine parent mail or user steer arrives so the steered turn reports normally.
  - *Rejected:* Granting `mailbox.send` and editing all 13+ playbooks to mandate explicit `mailbox.send` calls (adds an extra LLM turn/token cost to every single-turn helper, breaks `whiteboard-explore` 2-tool isolation, and still requires a runtime failure-mail path for crashes/interrupts).

- **(4023) `0.55.x` T0 compatibility for `agent.spawn_batch` `mode: "turn_done"`:**
  - Keep `agent.spawn_batch` accepting `mode: "turn_done"` as a deprecated T0 alias mapped to mail-based waiting through `0.55.x` (`internal/mcp/agent_batch.go:20-22`); actual removal stays scheduled for `0.56.0`.
  - *Rejected:* Hard-rejecting `mode: "turn_done"` in `0.55.x`, which would constitute a T3 breaking change requiring a minor bump per `ai-docs/manuals/release-compatibility.md`.

- **(4024) Minimal `LastTurn` `{Mark}` stub for `0.55.x` downgrade park/expiry parity:**
  - Strip all report payload fields from `LastTurn`, retaining only a minimal `{Mark}` stub (or `Voided` synchronization) so older `0.55.x` binaries evaluating `rec.Sends <= max(rec.Voided, rec.LastTurn.Mark)` in `runner_park.go:53-57` (`recordParkable`), `agent_delivery.go:848-853` (`quiet` expiry), and `worker_rejoin.go:185` (`downgradeSettledChild`) continue to park and expire settled children on same-minor downgrade.
  - *Rejected:* Removing `LastTurn` completely without `{Mark}`/`Voided` parity, which would leave downgraded `0.55.x` sessions permanently unparkable and non-expiring.

## Constraints

- **Compatibility tier: T0/T1 (patch-safe on `0.55.x`).**
  - Storage (`internal/wsmeta/store.go`, `records.go`, `durable_records.go`, `internal/wsagent/record.go`): `wsmeta.SchemaVersion = 1` stays unchanged; `Record.UnmarshalJSON` preserves unknown legacy JSON keys (`pending_reports`, `held_turn`, `report_id`, `last_reported_turn`, `durable_held_report_id`). On upgrade startup, handle any pre-existing legacy persisted `pending_reports`/`held_turn` gracefully (one-time drain to mail or clean retirement without dropping active children).
  - Downgrade (`0.55.x` old binary reading new records): T1 display-degraded for `AgentChild.LastReport` (`""`), `overview_agents_route.go` (`PendingReports`/`LastTurn` empty/zero), and T0 for park/expiry via the `{Mark}` stub from `(4024)`.
  - MCP wire surface: `agent.spawn_batch` retains `mode: "turn_done"` as a T0 deprecated alias per `(4023)`.
- **Preserve liveness, exec continuity, `OwnedTurn`, and 5s child-mail debounce:**
  - Keep `Record.TurnOpen`, `Record.TurnStartedAt`, `Record.TurnStartSeq`, `replayDone()` (`runner_reattach.go`), `finishedIdleChild()`, `sleepFinishedChild()`, `sleepAtShutdown()` (`runner_events_process.go`), updating callers (`recordParkable`, `ActiveChildrenSummary`, `compactionState`, `session_archive_ladder.go`) to drop `HeldTurn`/`PendingReports`/`c.holding` checks while preserving `TurnOpen`, `c.turn`, `bgTasks`, `ownsLiveExec()`, `len(Queued)`, `len(Mail)`, and `c.held`.
  - Keep Turn 1->2 background exec continuity (`conv.heldExec`, `ownsLiveExec()`, `bgTasks`, `bgGraceTimer`) and suppress interim auto-mail while `ownsLiveExec() || bgTasks > 0`.
  - Keep `OwnedTurn` (`owned_turn.go`) + `CloseAfterReport` (`spawn.go`) for `whiteboard.explore` (`internal/mcp/whiteboard_explore.go`), decoupled from `PendingReports`/`LastTurn`.
  - Keep pure 5-second child-mail debounce (`runner_mail_debounce.go`, `subagentMailDebounce`, `holdChildMail`, `mailDebounceFired`, `flushMail`, `stopMailDebounce` in `letGo`).
- **Leave unrelated same-name symbols untouched:** `wslive.Snapshot.Lead.LastTurnOutput`, `wsdashboard` `insights_reports*` `ReportID`, `wsledger.PendingReport`, and `wsholdergo/server_transport.go` `replayDone`.
- **Host-neutral execution (`(3909)=a`):** Check `ws/config.get` for `exec.lock_profiles` before specifying any remote `profile`; omit `profile` to run `ws/exec.locked` locally when no remote offload profile is configured.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Every new or modified Go test must use `wstestutil.Wait*` / `ShortTimeout*` (no new raw `time.Sleep`, `time.After`, `NewTimer`, or positive-budget `WaitFor`).
- Follow `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: Retire `turn_done` Report State Machine and Wire Runtime Auto-Mail Fallback

1. **Remove report-payload & hold machinery in `internal/wsagent/`:**
   - Remove `PendingReports`, `PendingReport`, `HeldTurn`, `DurableHeldReportID`, `ReportID`, `LastReportedTurn`, `heldRes`, `holding`, `settledReport`, `holdsReport()`, `shellHoldsReport()`, `otherWorkHoldsReport()`, `pendingExecNoticeHoldsReport()`, `hasOpenReportChild()`, `compactHoldsReport()`, `openChildOf()`, `releaseHeld()`, `refreshShellHold()`, `hold()`, `holdDurable()`, `settleTurn()`, `publish()`, `publishWith()`, `publishDurableRecord()`, `reportLast()`, `deliver()`, `deliverPending()`, `takePendingReports()`, `reportTexts()`, `ReportText()`, `reportSummary()`, `AgentChild.LastReport`, `AgentTurnSnapshot`, `discardCollectionTurn()`, `continuingCollectionTurn()`, `CollectionTurnDone` report holds, and `takeReportsWithMail`/`reportMail`/`reportsCarryMail` bundling.
   - Replace `LastTurn` payload retention with the minimal `{Mark}` stub (or `Voided` sync) per `(4024)` and ensure one-time upgrade safety for pre-existing persisted `pending_reports`/`held_turn` records.
   - Decouple `OwnedTurn` + `CloseAfterReport` (`owned_turn.go`, `spawn.go`, `internal/mcp/whiteboard_explore.go`) from `PendingReports`/`LastTurn`.
   - Preserve `TurnOpen`/`TurnStartedAt`/`TurnStartSeq`, `replayDone()`, `finishedIdleChild()`, `sleepFinishedChild()`, `sleepAtShutdown()`, `conv.heldExec`, `ownsLiveExec()`, `bgTasks`, `bgGraceTimer`, and the simplified 5s child-mail debounce.
2. **Implement runtime auto-mail fallback (`(4022)`):**
   - Track per-turn child mail transmission (`sentMailThisTurn`) on child turns.
   - When a child turn finishes (`TurnDone`, `TurnFailed`, `TurnInterrupted`) without having sent mail during that turn (or without `mailbox.send` capability), and the turn is not a daemon-internal advisory turn, not an inline `OwnedTurn`, and not waiting on active background work (`!ownsLiveExec() && bgTasks == 0`), deliver the final turn output (or terminal error summary) to the parent as a normal mailbox message (routed through existing 5s child-mail debounce).
   - Keep all 5 `mailbox: false` and 8+ own-contract playbooks under `agents-plugin-wsflow/rsrc/` unmodified.
3. **Remove worker compaction steer blocks and simplify `children.go:588`:**
   - Delete the `!c.rec.Lead` exception at `compaction.go:1362` so worker post-compaction continuation turns run as ordinary steerable turns.
   - Keep advisory-turn marking at `compaction.go:1914` and `compaction_idle_nudge.go:304` to prevent self-retriggering and suppress advisory auto-mail; clear `compactInternalTurn = false` when genuine parent mail/user steer arrives.
   - Update `children.go:588` (`steerWorker`) to preserve `c.holdsNotices(ctl)` and `c.holdsSteer(ctl)` while draining/unblocking queued `c.rec.Mail` so steerable turns cannot deadlock.
4. **Update `internal/mcp/` and `internal/wsdashboard/` consumers:**
   - Remove `AgentTurnReporter` / `Options.Report` `turn_done` report hooks (`internal/mcp/agent_report.go`, `agent_tools.go`, `session_state_bounds.go`), keeping `agent.spawn_batch` `mode: "turn_done"` mapped to mail-based waiting as a deprecated T0 alias (`internal/mcp/agent_batch.go`).
   - Update `internal/wsdashboard/agent_sessions.go`, `overview_agents_route.go`, `session_archive.go`, and `session_archive_ladder.go` to remove `PendingReports`/`LastTurn` payload reads while keeping `TurnOpen` liveness checks intact.
   - Verify no stale `turn_done` guidance remains in MCP tool descriptions (`internal/mcp/agent_tools.go`).

**Verification:**
- `go test -race -count=1 ./internal/wsagent/... ./internal/mcp/... ./internal/wsdashboard/...` (via `ws/exec.locked`, checking `ws/config.get` for `exec.lock_profiles` and omitting `profile` locally when none is configured).
- Targeted regression tests (using `wstestutil.Wait*`):
  1. `mailbox: false` child (`explore`-style) auto-mails final text on turn end and delivers through parent mailbox; explicit `mailbox.send` child does NOT trigger duplicate auto-mail on turn end.
  2. `TurnFailed` / `TurnInterrupted` child delivers error mail to parent; `ownsLiveExec() || bgTasks > 0` suppresses interim Turn 1 auto-mail until Turn 2 completes; `whiteboard.explore` `OwnedTurn` inline and async paths work without `PendingReports`.
  3. Worker compaction continuation receives live steer immediately without `compactInternalTurn` blocking or `children.go:588` `len(c.rec.Mail) > 0` deadlock; advisory nudge turns suppress auto-mail unless genuinely steered.
  4. `agent.spawn_batch` `mode: "turn_done"` alias waits via mail without error (T0); `LastTurn` `{Mark}` stub satisfies `0.55.x` `recordParkable` / `quiet` expiry / `downgradeSettledChild` invariants.
  5. Reattach (`replayDone` / `finishedIdleChild`) and 5s child-mail debounce regression suites pass; `TestTestwaitRatchet` and `GOOS=windows go vet ./...` pass.
