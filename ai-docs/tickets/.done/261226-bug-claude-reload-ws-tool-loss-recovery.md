---
title: "데몬 리로드 중 Claude ws 도구 소실 턴 침묵 정지 복구 (#593)"
blocked-by:
  - 261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub
  - 261226-bug-worker-final-result-lost-before-child-checkpoint
related:
  261215-fix-claude-http-mcp-empty-tools-and-recovery: prior symptom where Claude reattach reported connected MCP server with empty tools list
  261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub: sibling reload ticket for still-open or unknown turns; this ticket covers turns that settled done after ws tool loss
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d8fdedf2f2919219
sage-review-completeness-reviewed: d8fdedf2f2919219
promoted: 2026-12-26
completed: 2026-12-27
---

# Recover Claude Turns That Settle Done After Daemon-Reload WS Tool Loss (#593)

## Background

During the 2026-12-26 daemon reload (`develop` `3acd7868d8`, dogfood `#593`), an active Claude review worker lost its `ws` MCP tools across the swap, finished its turn cleanly (`end_turn`) without a verdict, was restarted into idle with nothing queued, and went to sleep after 10 s while its parent waited for a verdict that would never arrive.

Verified on `develop` (`d449254716`). Paths are under `agents-plugin-tool/internal/wsagent/` unless they start with another directory.

- **Classification.** `classifyTurnEnd` (`runner_events_turn.go:362-370`) looks only at the error and the abort reason, not at whether `ws` tools worked.
- **Settlement comes before recovery.** `endTurn` -> `finishEndedTurn` -> `settleOrRetry` -> `finishTurnSettlement` (`runner_events_turn.go:200-360`, `:372-481`; `spawn.go:354-363`, `:428-570`) formats the result with `childMailBody` (`child_mail.go:25-50`) and admits it through `childTurnMail.admit` (`spawn.go:1116-1137`) -> `admitChildMail` (`child_mail.go:62-144`). `restartIfDue` runs later in the same function, or later still from `mcpChecked` (`runner_recovery.go:313-315`) when an asynchronous MCP check is in flight.
- **Restart leaves the session idle.** `restartIfDue` (`runner_recovery.go:350-398`) waits for `idleNow`; `restartProcess` (`:403-447`) resumes the backend session and calls `kick()`. With no held input, workers and leads both go idle. The existing auto-continue (`compactContinueAtIdle` / `stageHardCompaction`, `compaction_hardcap.go:19-78`) is compaction-specific.
- **A restart is not always due.** A `"No such tool available"` failure sets `mcpToolBroken` through `checkMCP(..., refresh)` (`runner_recovery.go:174-179`), but if the in-stream reconnect succeeds and no init reported missing tools, `mcpChecked` (`:284-296`) adds nothing to `mcpBroken`, so no restart follows. `mcpToolRestarted` also bars a second tool-table restart until a live successful call (`runner_recovery.go:335-337`, `runner_events.go:582-601`).
- **Replay-only failures are dropped.** The mapper still emits `MCPCheck`/`MCPRefresh` for a replayed failure (`claude_results.go:109-118`), but `runner_events.go:608-617` ignores it when quiet, and a replayed `init` counts as unknown (`claude_events.go:473-479`). The forced post-rejoin check runs only after `takeMCPWaitMiss` recorded a request that reached the new daemon and timed out: leads at `runner_lead_start.go:316-320`, workers at `worker_rejoin.go:61-66`, consumed at `runner_reattach.go:645-648`. A failure before the request arrived records nothing.
- **A turn that ended while no daemon ran skips even that check.** `replayDone` settles it through `settleReplayedTurn` (`runner_reattach.go:451-462`), then `finishedIdleChild` puts the worker to sleep and returns (`:632-635`) before the `rejoinMCPCheck` block.
- **Test gap.** `TestClaudeMCPInitToolsRecovery` (`mcp_init_tools_test.go:246-310`) covers worker and lead restart recovery, but asserts neither parent mail nor automatic continuation; its zero-call case sends `continue` by hand (`:282`).

### Boundary vs `#589`

- `261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub` (`#589`) recovers a turn that is **still open or unknown** after a reload and excludes genuine-loss recovery for Claude and agy.
- This ticket (`#593`) recovers a turn that **settled as ordinary `done`** after its `ws` tools were lost during or around a reload.
- Citations here are to `develop` at `d449254716`; `#589` edits the same files, so re-read them after it lands.

### Open Non-Blocking Observation

Why Claude Code `2.1.358` reported `mcp_servers: connected` with `tools: []` after a reconnect is unproven (same symptom in `261215-fix-claude-http-mcp-empty-tools-and-recovery`). This ticket makes detection, continuation and notification safe regardless of the cause.

## Decisions

- **Owner `(7754)=a` (2026-12-26, verbatim `7754=a`) — two-step recovery with once-per-outage automatic continuation, lead sessions included:**
  - **Step 1 (unconditional, T0):** Keep a per-turn `ws`-tools-lost flag on the conversation, not keyed solely on `mcpToolBroken`. Set it when a live `init` reports missing expected `ws` tools, a tool call fails with `"No such tool available"` or triggers `checkMCP` on tool-table/MCP transport loss, `mcpToolBroken` is set, or a `ws` tool failure occurs during a turn spanning a daemon rejoin (including failures observed only in replay without a wait-miss). Clear it on a later live `MCPToolsAvailable` call or at the next turn start ((9383) refines this for replayed events). Whenever a child turn settles as `TurnDone` with the flag still set and falls back to delivering parent mail, append a clear daemon warning: the turn ended without working `ws` tools, the assignment may be unfinished, and the parent should message the child to continue.
  - **Step 2:** After `restartProcess` replaces the broken Claude process following such a turn, the daemon sends **at most one automatic `continue` per outage**, holding back the child's `TurnDone` parent mail meanwhile, and falls back to delivering the held mail with the Step 1 warning if the continuation cannot start, fails, or loses `ws` tools again in the same outage. **Lead sessions** get the same single continuation.
  - *Rejected:* `(7754)=b` (marked warning mail only, no automatic continuation, leads needing a separate visible notice).
- **(9380) [technical] Outage identity.** An outage is `(boot id, interrupted turn)`. The turn part is the interrupted turn's `TurnStartSeq` plus `LastTurnStartedAt` (`record.go:394`), stored in the outage entry when the turn settles. `TurnStartedAt` does not work: settlement zeroes it for a child (`active_time.go:33-41`). The automatic continuation inherits that entry instead of opening a new one, because its own `TurnStartSeq` is rewritten and restarts under the new holder; the entry also records the continuation's identity. A second reload during the continuation has a new boot id and may try once more.
  - The boot id is a random value minted once in `NewRunner` (`runner_startup.go:24`). The dashboard's `bootID` cannot be passed in: the runner is built at `agents-plugin-tool/cmd/ws-mcp/dashboard_runner.go:118`, before `newDaemonBootID()` runs (`wsdashboard/daemon_start.go:279`). There is one runner per daemon process, so the two are equivalent.
  - Rejected: the process-local boolean `mcpRestarted`, which neither survives a reload nor tells two outages apart; plumbing the dashboard's `bootID` through `Options`.
- **(9381) [technical] One durable outage entry.** One additive optional object on `Record`, e.g. `ws_tool_loss`: `{boot_id, turn, continuation_turn, stage, mail{key, body, target, mark}}`; a lead's entry has no `mail`. For a child it is written in the same checkpoint that closes the interrupted turn, so no crash point leaves the turn closed with neither mail nor entry. A lead's ordinary settlement is memory-only (`spawn.go:1003-1010`), so a lead needs one explicit record write.
  - **Hold = interim settlement.** The hold reuses `settlementInterim` (`spawn.go:472-476`, `stageTurnSettlement`), which already closes a turn without parent mail or a terminal `LastTurn`. The pending entry must also count as a holding source (`cheapHoldingSourcesLocked`, `spawn.go:775-789`), so `finishedIdleChild`, the idle stop and a waiting parent all see unfinished work. `supersededHolding` reads the same helper (`spawn.go:828`), so a held entry also blocks a superseded-Core recycle; that is intended.
  - **Delivery** goes through `ChildMailStore.AdmitOnce` with the key captured before the turn closed (`childSettlementKey` changes once `TurnOpen` is false). Order: admit, clear the entry durably, then `finalizeChildMail`. The update that clears the entry also writes the terminal `LastTurn` stamp for the interrupted turn's mark and publishes its result, never over a newer stamp. Without it a `CloseAfterReport` child is not closed after a restart (`runner_conv.go:1138`) and a wait on a closed child reports `TurnClosed` (`children.go:1190-1195`). `reconcileChildAdmissions` (`child_mail_cleanup.go:72-147`) must treat the held key as live, or a startup between the first two steps deletes the witness and the mail goes out twice.
  - **Compatibility vs `v0.56.2`: T0.** Its record codec keeps unknown members (`record_codec.go`), so an older daemon ignores the entry and preserves it. An older daemon does not deliver a held mail; that needs an explicit downgrade inside the hold window, and the mail is delivered when a newer daemon reopens the record. An entry is stale only when an older daemon ran a newer turn: the record's latest turn is neither the interrupted turn nor the recorded continuation. Drop a stale entry with a log line and never send it. This daemon never leaves such a state, because every turn start updates a pending entry in its own checkpoint.
  - Rejected: in-memory tracking (loses the mail on a second reload); two separate fields (can disagree after a crash).
- **(9382) [technical] Real input wins, and the held mail is still delivered.** After the restart, held input is submitted by the ordinary `kick()`. If that starts a turn, or any input is still queued (`Record.Queued`, `Mail`, `Reports`, unread inbox), no synthetic `continue` is sent. The held mail is then admitted at once with the warning, before the new turn can settle: a continuation that cannot start is the Owner's fallback case.
  - The checkpoint that starts the real-input turn moves the entry to a deliver stage, so a crash before the mail is admitted still delivers it.
  - Input can also start a turn on the old process while a restart is refused, since `finishEndedTurn` calls `kick()` right after `restartIfDue()` (`runner_events_turn.go:464-466`). The rule is the same; the new turn then gathers its own loss evidence.
  - Rejected: discarding the held mail when newer input arrives. The turn may have finished its work before losing the tools, and the newer input may come from a peer, so the parent could lose the only report.
- **(9383) [technical] Loss evidence.** Only the reserved `ws` server counts; failures of other MCP servers never set the flag.
  - *Any turn:* `MCPToolsMissing`; `"No such tool available"` for a tool the launch offered; the model's reconnect lever for `ws`; `mcpChecked` leaving `ws` in `mcpBroken`. A name outside a known launch allowlist is a model mistake, not tool loss.
  - *A turn spanning a rejoin:* additionally any failed `ws` tool result of that turn, live or replayed. Replay cannot tell a transport failure from an application error by text, so an application error as the turn's last `ws` call can cost one extra continuation; that is accepted.
  - *Clearing:* a later successful `ws` call in stream order clears the flag, replayed or live. A replayed success still never clears `mcpToolBroken`, `mcpToolRestarted` or `mcpBroken`.
  - *Scope:* replayed events count only for the open turn. A lead has no `TurnOpen`, so its turn counts only if it ended past the attach-time cursor (`rec.HolderSeq` at attach); otherwise each reload would replay an old loss and continue an idle session again.
  - An ordinary error in a turn that spans no rejoin never sets the flag.
  - Rejected: waiting for `takeMCPWaitMiss`, which misses failures before the request arrived.
- **(9384) [technical] One implementation phase.** Detection, hold, continuation and fallback share the same settlement/restart seam. Rejected: separate Step 1 and Step 2 phases, which would write the settlement change twice.
- **(9385) [technical] Text contract.** The fallback mail is the ordinary body followed by a block starting `[ws daemon warning]` that states the Step 1 facts. The continuation prompt says that `ws` tools dropped during a daemon reload and are reconnected, asks the session to verify and finish incomplete work, and, for a worker, says its previous final message was not delivered, so its next final message must be the complete report.
- **[technical] One parent mail per recovered turn.** If the continuation runs and settles, its own mail is the delivery and the held mail is dropped in that checkpoint. If it settles cleanly but empty, the held body is used. If it fails, is interrupted, or loses `ws` tools again, its mail carries the warning and quotes the held body. The held mail is sent by itself only when no continuation ran. Rejected: sending both, since a collecting parent treats the first mail as the result.
- **[technical] A flagged turn end always asks for the restart.** When a flagged turn settles, `ws` is marked broken so that `restartIfDue` replaces the process even after an in-stream reconnect reported success, still bounded by `mcpToolRestarted`. If that bound or a failed start means no restart, the fallback runs at once. Rejected: continuing after an in-stream reconnect alone, which does not prove the tool table and is not the Owner's "after `restartProcess`".
- **[technical] Which turns qualify.** Reportable Claude turns that would settle as `TurnDone` for a lead or a parented worker. Excluded: compaction-internal and alarm-check-only turns, router-silent and owned (inline or whiteboard-executor) turns, a turn whose settlement is already interim for another reason, and any interrupted turn. `finishEndedTurn` blanks the abort reason for a session without a parent (`runner_events_turn.go:383-385`), so an interrupted lead turn also classifies as `TurnDone`; the check must read the raw reason, or a user's stop would be answered with a `continue`.

## Constraints

- **Compatibility:** T0 against `v0.56.2`; compat row reserved: 115, final number and marker set at integration.
- **Sequencing:** start only after `#589` lands on `develop`; both edit `runner_events.go`, `runner_events_turn.go` and `runner_reattach.go`.
- **No unbounded hold.** Every held entry ends in a continuation, a delivery or a stale drop. Points that delay the restart or the prompt (`compactPending`/`compactResume`, an exec-bind wait, a running MCP check, a stopping runner, a staged workflow-mode rotation) delay the decision but never lose it. `restartProcess` and `kick()` already send nothing while `workflowModeStagedStamp` is set (`runner_recovery.go:430-438`); `sendStandalonePrompt` has no such check, so the resolver needs one.
- **Performance:** at most one entry and one held body per conversation, cleared on completion. No extra process, timer loop or per-event disk write; the flag itself stays in memory.
- **Shipped text:** the warning and the prompt are downstream-neutral, with no repository paths, ticket ids or internal names.
- **Tests:** targeted `go test -race -run '^(...)' ./internal/wsagent`; never an unfiltered `-race` over the package.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- f65275218d (2026-12-10, commit): "Release the tool-table bound only on a successful MCP tool result from live output, excluding the reconnect lever itself. Historical replay successes cannot establish tool availability in this process" — bearing: constrains
- 5d9271ccb2 (2026-12-10, commit): "Ordinary business errors on connected servers retain status-only behavior." — bearing: constrains (narrowed by `(7754)=a` and (9383) for turns spanning a rejoin)
- 261215-fix-claude-http-mcp-empty-tools-and-recovery (2026-12-15, commit e4e36fbeae): "Invariant: init-derived presence (MCPInitToolsPresent) clears only conv.mcpInitToolsMissing, never mcpToolBroken/mcpToolRestarted/mcpBroken." — bearing: constrains
- 261215-fix-claude-http-mcp-empty-tools-and-recovery (2026-12-15, commit 91c53bc530): "Keep the stale-route gate first. A current route takes held input before restartIfDue" — bearing: supports
- 261225-bug-wsagent-conv-rec-unsynchronized-read-race (2026-12-25, commit 34d07f2bf4): "Never call c.record() inside a c.mu-held callback" — bearing: constrains
- 17685cdafb (2026-12-26, commit): "Ordinary holding, holdingShell, holdingGenuine and the union segment are unchanged" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | runner_events.go, runner_events_turn.go, runner_recovery.go, runner_reattach.go, runner_conv.go, runner_startup.go, claude_results.go, spawn.go, child_mail.go, child_mail_cleanup.go, record.go, mcp_init_tools_test.go |
| scope.surface | internal | all symbols are unexported in package wsagent; no MCP tool, route or hello change |
| scope.new_public_symbol | no | boot id is minted inside NewRunner, no Options field (9380) |
| scope.new_type_contract | yes | additive persisted Record object (9381) |
| scope.test_surface | existing | mcp_init_tools_test.go:246, :427; worker_rejoin_test.go; child_mail_admission_test.go; child_mail_cleanup_test.go; record_test.go:92 |
| complexity.reuse_points | confirmed | settlementInterim spawn.go:472-476; sendStandalonePrompt runner_process.go:61-100; setPromptBoundary runner_process.go:40-55; compactNativeContinue unanswered_continuation.go:108-172; AdmitOnce wsmailbox/remote_admission.go:32-36 |
| complexity.side_effect_risk | high | settlement, holding and replayDone are shared by every backend and by parent waits |
| risk.correctness | high | a missed exit from the hold strands the parent; a wrong replay scope continues an idle lead on every reload |
| risk.fit | moderate | the pending entry joins the holding sources shared with the superseded-Core view, which then also waits for it |
| risk.test | moderate | needs two runner boots and crash points between admit, clear and finalize; fake holder harness exists |
| risk.security_or_contract | moderate | T0 additive record object with stale values after an older writer |

## Phases

### Phase 1: Detect Claude WS tool-loss turns, continue once per outage, and guard settlement

1. **Track loss per turn.** Add the in-memory flag and set or clear it per (9383), including the quiet branches at `runner_events.go:582-617`. It resets when a new turn starts. `replayDone` calls `beginTurn` for a turn that is already running (`runner_reattach.go:571`, `:601`); that call must keep the flag its own replay just set.
2. **Hold at settlement.** When a qualifying turn settles with the flag set and its outage has not used its continuation, settle it as interim and write the outage entry in the same checkpoint, capturing the reply before the interim path clears it. Three places need this:
   - `finishEndedTurn`, for live ends;
   - `settleReplayedTurn`, for a worker turn that ended while no daemon ran;
   - a new lead branch in `replayDone`, for a lead turn that ended past the attach cursor. Neither function above covers it: `finishEndedTurn` is not reportable while replaying (`runner_events_turn.go:382`, `:437-439`), and `settleReplayedTurn` runs only for a worker with `TurnOpen`. This branch also checks the raw end reason.

   The held body includes what `childTurnMail.text` would have added, such as the worktree nudge.
3. **Decide at idle, in one place.** One resolver runs wherever `restartIfDue` is reconsidered after a turn, an MCP check or a rejoin:
   - restart still possible: wait for it;
   - process replaced and no real input: mark the attempt durably, then send one standalone prompt;
   - a real-input turn started or is queued, whether or not the process was replaced: deliver the held mail with the warning;
   - restart barred or failed, or the send refused: deliver the held mail with the warning; a lead gets a log line and `lastErr`.
   A compaction that replaces the process counts as the replacement, and a lead's own post-compaction continuation counts as the outage's continuation.
4. **Continuation turn.** Send it through `sendStandalonePrompt`. For a worker it opens a normal reportable turn (`setPromptBoundary`), so its result reaches the parent. For a lead nothing stamps the turn today (`runner_process.go:86-98`, `runner_events_turn.go:143-144`), so write `continuation_turn` explicitly once the send is accepted. It is daemon-originated, not user text, in the live view. Its settlement follows the one-mail rule and clears the entry in the same checkpoint.
5. **Other exits from the hold.**
   - *New daemon:* what an entry from an earlier boot does depends on its stage.
     - Held, or attempt marked with no continuation turn recorded: a fresh outage if the process was rejoined. The broken-server lists are in memory only, so mark `ws` broken from the entry before `replayDone` reaches its restart checks; otherwise no restart looks due. If the attempt is marked and replay shows a turn that started after it, running or ended, that turn is the continuation: record it and follow the next rule. Do this before testing the entry for staleness (9381), or the continuation itself would look like an older daemon's turn.
     - Continuation running, or ended while no daemon ran: no new prompt. That turn settles through the ordinary rejoin and the one-mail rule, and may use one more attempt only if it lost tools itself.
     - Deliver stage, or no process to rejoin: deliver the held mail with the warning at startup.
   - *Close:* closing a conversation with a held mail delivers it with the warning before the record closes. A `CloseAfterReport` child closes only after the recovered result is delivered.
6. **Manual.** Add the scenario row to `ai-docs/manuals/release-compatibility.md` (T0, number at integration), including the downgrade window from (9381).

**Verification**

- **Recovery:** extend `TestClaudeMCPInitToolsRecovery`. The zero-call worker and lead cases each get exactly one automatic `continue` after the restart, replacing the manual one at `mcp_init_tools_test.go:282`, with no parent mail before the continued turn settles and exactly one after it.
- **Replay only:** a worker whose `ws` failure appears only in replay with no wait-miss, once with the turn still open at rejoin and once with it already ended, is restarted and continued instead of put to sleep. A lead whose flagged turn ended past the attach cursor while no daemon ran gets one `continue`.
- **Empty tools after reconnect:** the reconnect succeeds and the next live `init` has `tools: []`: one restart, one continuation. A tool failure whose in-stream reconnect succeeds also restarts.
- **Negatives:** a later successful `ws` call in the same turn; an ordinary `ws` error with no rejoin; a tool name outside the allowlist; a failure of another MCP server; an interrupted lead turn; a lead turn that ended before the attach cursor, replayed across two reloads. Each leaves mail unmarked and sends no `continue`.
- **Bounds:** the continued turn losing tools again sends one mail with the warning and the held body, and no second `continue`; a second boot id allows one more attempt.
- **Input wins:** input queued before the restart completes, from the user for a lead and from the parent and a peer for a worker: no synthetic `continue`, and the held mail arrives once with the warning.
- **Durability:** a new runner over the same record at each point (held, attempt marked but not sent, prompt accepted but continuation not recorded, continuation running, real input accepted but held mail not admitted, mail admitted but not cleared, cleared but not finalized) delivers exactly once, and a running continuation gets no second prompt, for a lead as well as a worker. An entry left stale by an older writer is dropped. Closing while held delivers the mail. After a fallback delivery the record has a terminal `LastTurn`, and a `CloseAfterReport` child closes, also across a restart.
- **Delays:** no prompt goes out while a workflow-mode stamp is staged; it goes out once after publication.
- **Mail content:** a clean continuation mail has no warning; a clean but empty one carries the held body; a failed start delivers the held mail with the warning.
- Existing holding, child-mail admission, cleanup and record round-trip tests stay green.

### Result (c04f036bb0) - 2026-12-27

#### Landed
- Implemented Claude `ws` MCP tool-loss detection, durable hold (`Record.WSToolLoss`), once-per-outage automatic continuation across `restartProcess`, and `[ws daemon warning]` fallback delivery on branch `impl/develop/clad-buddy-keg` (implementation commits `f9e00a1f4e..c04f036bb0`, merged cleanly with `develop` through `fcbe5ecaed` / `76f2473518`).
- Core files: `agents-plugin-tool/internal/wsagent/ws_tool_loss.go`, `ws_tool_loss_test.go`, `backend.go`, `backend_policy.go`, `claude.go`, `claude_events.go`, `claude_protocol.go`, `claude_results.go`, `record.go`, `spawn.go`, `child_mail_cleanup.go`, `compaction_hardcap.go`, `durable_settle.go`, `runner_conv.go`, `runner_conv_kick_input.go`, `runner_core_expiry.go`, `runner_events.go`, `runner_events_process.go`, `runner_events_state.go`, `runner_events_turn.go`, `runner_lead_start.go`, `runner_park.go`, `runner_process.go`, `runner_reattach.go`, `runner_recovery.go`, `runner_startup.go`, `unanswered_continuation.go`, `worker_mcp_recycle.go`, `ai-docs/manuals/release-compatibility.md`.
- All harness differences are routed through `backend_policy.go` (`WSToolLossRecovery`, `claude.go:61`); `TestCommonCodeHasNoHarnessNameBranch` passes.

#### Production Writer Audit (`rec.TurnStartSeq` / `rec.TurnStartHolderID` / `rec.LastTurnStartedAt`)
Zero production writers exist outside `agents-plugin-tool/internal/wsagent/`. Final `code-review-correctness:large` closure review (`df55aa91-01-findings.md`) independently confirmed this 13-site table is **COMPLETE**:
1. `record_codec.go:19` (`setTurnStartSeq`) — helper only; all callers audited in this table.
2. `runner_process.go:41` (`setPromptBoundary`) — helper only; all callers audited in this table.
3. `ws_tool_loss.go:298` (`recordWSToolLossContinuation`) — sets `wl.Stage=continuing` and `wl.ContinuationTurn` directly in the same checkpoint.
4. `runner_conv_kick_input.go:610-619` (`kickInput` `heldAgy`) — `noteWSToolLossInternalTurnStart` if `cmd != nil && cmd.Name == "compact"`, else `noteWSToolLossTurnStart`.
5. `runner_conv_kick_input.go:732-760` (`kickInput` standard) — `noteWSToolLossInternalTurnStart` if `cmd != nil && cmd.Name == "compact"`, else `noteWSToolLossTurnStart` + `deliverSupersededWSToolLoss()`.
6. `runner_events_turn.go:187-207` (`beginTurnWith` `opensTask`) — `noteWSToolLossInternalTurnStart` if `internalStart || c.isInternalTurn()`, else `noteWSToolLossTurnStart` + `deliverSupersededWSToolLoss()`.
7. `compaction_hardcap.go:229-251` (`noteGenuineSteer`) — fixed in `9a3a717f62`: calls `noteWSToolLossTurnStart(rec)` + `deliverSupersededWSToolLoss()` when genuine steer promotes an internal worker turn to `TurnOpen`.
8. `unanswered_continuation.go:146-163` (`compactNativeContinue`) — calls `adoptWSToolLossContinuation` (lead) / `noteWSToolLossTurnStart` (worker) + `deliverSupersededWSToolLoss()`.
9. `runner_process.go:97-100` (`sendStandalonePrompt`) — not needed: gated by `heldInternalWorker` (Agy-only, `WSToolLossRecovery=false`); callers that open real/continuation turns update `WSToolLoss` in their own checkpoints.
10. `durable_turn.go:124-129` (`admitDurableInput`) — not needed: `durableProcess` (Werk-only, `WSToolLossRecovery=false`).
11. `account_slots.go:569-585` (`recoverSlot2aTurn`) — not needed: restores exact pre-rotation boundary snapshot (`c.turn` remains true; never advances turn identity).
12. `native_session_recovery.go:160-166` (`handleMissingNativeSession`) — not needed: restores exact pre-recovery `boundary.LastTurnStartedAt` only (never advances turn identity).
13. `runner_acp_recovery.go:122-128` (ACP dead-session recovery) — not needed: ACP-only (`WSToolLossRecovery=false`) and restores exact pre-recovery `boundary.LastTurnStartedAt` only.

#### Interaction Checks
- **vs `9d8bfef6bb` (shared-host pool split `#7752`):** Claude runs per-conversation (not shard holder), so `recycleSupersededSharedWorker` does not touch it; superseded recycles persist `host_exit_reason: idle_timeout` (not `cancelled`); `holdingSources.wsToolLoss` blocks superseded recycles while held; `Stage=attempted` + `AttemptAfterSeq` + `promoteReplayedContinuation` prevent duplicate input.
- **vs `fcbe5ecaed` (mid-session controls + Row 121):** `startLeadOnSlot` calls `stampLaunchPosture` after `ResumeReappliesInstructions`; `continueWSToolLoss` sends via `sendStandalonePrompt` and does not touch `delegationPostureTold`; `wsToolLossWaits` gates on `workflowModeStagedStamp` so continuation waits until workflow-mode rotation publishes; Row 121 is preserved alongside Row 115.

#### Compatibility & Ruling `(9381)`
- `ai-docs/manuals/release-compatibility.md`: **Row 115 (`T0 (9381)`)** added between Rows 114 and 116 (including the clause that `continuation_turn` tracks an intervening internal compaction turn or the recorded continuation); **Row 121** from `fcbe5ecaed` retained; `develop` allocator line (`Next new row number: 120 (111-117 and 119 are allocated to pending work)`) kept verbatim as `develop` has it (known develop-side follow-up since rows 120 and 121 exist).
- Verbatim `(9381)` policy:
  > An older daemon does not deliver a held mail; that needs an explicit downgrade inside the hold window, and the mail is delivered when a newer daemon reopens the record. An entry is stale only when an older daemon ran a newer turn: the record's latest turn is neither the interrupted turn nor the recorded continuation. Drop a stale entry with a log line and never send it.

#### Round-2 & Final Proofs
- `Interrupt`/`cancelTurn` (and `Stop` / retired-summary stop) in `held` and `attempted`: `TestWSToolLossInterruptWhileHeld`, `TestWSToolLossStopWhileHeld`, `TestWSToolLossInterruptRetiredSummaryCancelsRecovery`, `TestWSToolLossStopRetiredSummaryCancelsRecovery`.
- Visible daemon-originated system entry live and once after replay: `TestWSToolLossLeadShowsContinuation` (`wsToolLossWakeSource` / `wsToolLossWakeCaption`).
- Missing-tool negative cases: `TestClaudeMCPMissingToolAnswer`, `TestWSToolLossNotLost`.
- Internal compaction across reload & `continuing` `LastTurn.Mark >= Mail.Mark` guard: `TestWSToolLossNativeCompactReloadPreservesRecovery`, `TestWSToolLossContinuingInternalCompactionClearsOnce`, `TestWSToolLossGenuineSteerPromotesInternalTurn`.

#### Review & Verification
- **Review scope:** `full` (`correctness`, `fit`, `test`, `performance` at `:large` through Rounds 1 & 2, followed by final `code-review-correctness:large` closure check `df55aa91-01-findings.md`, verdict `clean`, `ws/review.receipt` pinned to `c04f036bb01dd6dff57bafb4b86bbc1e9f9fc2b6`).
- **Covered range:** `fcbe5ecaed2833928b7d486bfd83c84efb2b92ca..c04f036bb01dd6dff57bafb4b86bbc1e9f9fc2b6` (full implementation chain `f9e00a1f4e..c04f036bb0` over merged `9d8bfef6bb` and `fcbe5ecaed`).
- **Passed on `c04f036bb0` (Mac local `exec.locked` / `exec.shell`, `env -u GOTMPDIR`):**
  - `go vet ./internal/wsagent`: PASS
  - `go test -race -count=1 -timeout 1200s -run '^(TestWSToolLoss|TestClaudeMCP|TestWorkerMCP|TestSupersededCore|TestReconcileChildAdmissions|TestChildMail|TestRecord|TestBuiltinBackendPolicyTable|TestCommonCodeHasNoHarnessNameBranch)' ./internal/wsagent`: PASS (26.846s)
  - `go test -v -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`: PASS (5064 files, 977 exact legacy exceptions)
  - Earlier on `76f2473518` (mid-session controls merge): `go test -count=1 -run '^(TestWorkflowSettings|TestAmbient|TestDelegationPosture)' ./internal/wsagent`: PASS (2.81s)
- **Not run:** unfiltered full-package `go test -race ./internal/wsagent` (disallowed by ticket constraint and `policy.worker-race-test-scope`), full-repo Go/frontend/browser test suites, Linux `wsl-build` lane (closed during quiet hours), and live daemon / live-source checks.

#### Known Limits & Follow-ups
- `mcpChecked` async window (R1 Minor, open).
- `wsToolLossContinuationSettled` matches `LastTurn.Mark >= Mail.Mark`, which could also hold without an older daemon if a harness-started turn kept the previous mark (R2 correctness Minor; follow-up: compare against a mark captured at hold time).
- `closeIf` with `done == nil` still closes after a failed held-mail delivery (R1 Minor, open).
- A crash after the continuation prompt is accepted but before the wake entry is written leaves that lead turn without a visible wake entry.
- Not directly unit-tested: retry stop after failed held-mail delivery + heartbeat reset of `deliverFailed`; refused close on delivery failure; harness-started lead turn dropping a pending entry; `attempted` combined with native compaction (traced in closure review).
- `requireMails` cannot fail for a lead (no parent store wired).
- `isClaudeMissingToolError` accepts the bare `"No such tool available"` phrase without a tool name (theoretical false positive if emitted without a tool name).
- A worker whose tool-lost turn ends while background tasks remain settles as an ordinary interim hold (`stageWSToolLossSettlement` skipped; preserved existing behavior pending design decision).
- Non-blocking observations from final closure code reading (`df55aa91-01-findings.md`): (a) a failed harness compaction turn while a worker is `held` is not interim (requires `TurnDone`), so the parent could receive that failure report before the recovered report (different reports, no loss); (b) after a crash in `attempted` before the prompt was sent, a harness compaction on the same process could be promoted by `promoteReplayedContinuation` (empty result then delivers held text without warning, no loss); (c) a held Claude lead switched to Werk could carry the entry into `admitDurableInput` (no parent mail; at most one unneeded continuation prompt).
- Pre-existing unrelated test noise observed during runs: `TestPermissionSelectionLoweringRecovery` (`permission_runner_test.go:187`, fails on base); one-off Darwin fork-before-exec SIGSEGV in `git rev-parse` under `TestWSToolLossMailContent/empty_reply` (passed on rerun); one-off parallel `-race` `queued_signal` flake in untouched `TestSupersededCoreGuardsBlockStop` (passed 5/5 isolated `-race` and in final suite); `gofmt` flags unrelated untouched `wsagent` test files.
- `ai-docs/manuals/release-compatibility.md` allocator header line (`Next new row number: 120`) is stale on `develop` (rows 120 and 121 already exist); left untouched per lead instruction as a `develop`-side follow-up.
