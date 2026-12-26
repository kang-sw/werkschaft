---
title: 데몬 리로드 시 열린 워커 턴 복구 오탐·GOTMPDIR 누수·로그 보강 수정
blocked-by: [261226-bug-superseded-core-recycle-holder-scope-and-max-age]
related:
  261226-bug-superseded-core-recycle-holder-scope-and-max-age: "must land first: both tickets edit wsagent (runner_events_turn.go, runner_reattach.go, runner_events.go) and it owns holderhub/core_shard_retirement.go and operations_retire.go"
  261226-bug-ws-exec-gotmpdir-inside-protected-cache: "introduced the <temp>/ws-gotmp-<hash>/<job id> layout whose inherited value this ticket scrubs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 92f75638efc4f62c
sage-review-completeness-reviewed: 92f75638efc4f62c
promoted: 2026-12-26
completed: 2026-12-27
---

# Daemon Reload: False Worker-Recovery Failures on Open Turns, Inherited Per-Job GOTMPDIR, and Missing Recovery Logs

## Background

Dogfood #589. Held workers are expected to continue across a daemon reload, but a worker with an open turn can be failed although nothing of that turn was lost. Paths below are under `agents-plugin-tool/internal/` unless they start with another top-level directory.

1. **False replay loss (A).** Submitting a turn revokes the idle proof (`wsagent/runner_conv_kick_input.go:472-481`). With no idle proof, `replayUntil` calls the replay wrapped whenever the first buffered seq exceeds 1 (`wsagent/holder.go:654-665`), and the gap rule at `holder.go:600-606` behaves the same way (`idleSeq` also reads 0 when `HolderIdleSends` no longer matches `Sends`, `holder.go:258-263`). Any historical ring eviction therefore counts as loss of the open turn. `replayDone` (`wsagent/runner_reattach.go:502-546`) then calls `probeWorkerRecovery` (`:720-725`), and only Pi supplies a recovery control (`pirpc_process.go:414`), so Claude, Codex and agy workers fail with "the held process cannot reconcile RPC messages".
2. **Genuine Codex loss is not recovered (A2).** Codex can already answer a `thread/read` probe, but a worker with an open turn never reaches it: `replayDone` returns at `runner_reattach.go:535-545` before the probe at `:594-602`. Workers without an open turn, or with a frozen compaction cut, already take that second path.
3. **Silent failure (B).** `recoveryFailed` (`runner_reattach.go:668-693`) writes nothing to `dashboard.log`. The early return at `:545` also skips the existing loss lines at `:595-603`.
4. **Inherited `GOTMPDIR` (C).** The wsdev exec path gives each job `GOTMPDIR=<temp>/ws-gotmp-<sha256[:12]>/<job id>` (`execjob/dev_go_wsdev.go:35-45`, `:83-96`, `:346-375`). A daemon, app or holder started from inside a ws exec job (observed 10:17Z) keeps that value after the job exits and its directory is gone, and passes it to every child. `scripts/dev_lib/launch.py:203-208` strips only the older `exec-exits/gotmp` layout.
5. **Manual overstates the guarantee (D).** `ai-docs/manuals/ws-mcp.md:62-63` says held workers continue while holder and child survive, without the bounded-buffer exception.
6. **Misleading stop error (E).** `Hub.Stop` (`holderhub/operations.go:347-415`) stops the child and waits for exit delivery. On a retiring Core shard `persistExit` (`holderhub/events.go:992-997`) then returns `ErrStopping`, "every session holder is being stopped; no new one starts" (`wsholder/manager.go:100`). The child is not leaked: `retryCoreShardExitLocked` retries the acknowledgement (`holderhub/core_shard_retirement.go:84-103`, 250ms to 30s). The message is wrong, and `releaseHolder` (`wsagent/runner_events_process.go:356-389`) keeps `HolderID` and overwrites `lastErr` with it. Nothing clears `HolderID` when the deferred acknowledgement succeeds; the next `retireHolder` (`wsagent/runner_lead_start.go:638-662`) does.

## Decisions

- **(agreed baseline)** Held workers continue across a daemon reload while holder and child survive (`ai-docs/manuals/ws-mcp.md:62-63`). A and C to E repair behavior within that baseline.
- **`(7738)=a` [Owner, 2026-12-26]** A Codex worker that hits genuine mid-turn buffer loss (past `TurnStartSeq`) is recovered through the existing Codex `thread/read` probe instead of failing. This reopens the scope boundary of `010c908e85`, which left Codex workers out as a scope limit; the `backend.go:351-353` comment names final-reply and steer reconciliation as what a worker recovery must supply. Claude and agy workers keep failing honestly on genuine loss, because neither has a `turnProber`.
- **Compatibility tier: T0 against v0.56.2.** `turn_start_seq` is already persisted there (`184452a152` is an ancestor of the tag), so the boundary reads an existing field. New record members are additive, optional, and safe when absent or stale.
  - v0.56.2 has the same record codec (`wsagent/record_codec.go:32-121`): it keeps unknown members and writes them back, so an older binary's rewrite does not drop a new field, but it can leave it stale.
  - A stale holder binding is harmless. After a holder change it mismatches and the conservative rule applies; under the same holder, the older binary's `TurnStartSeq` is still from that holder. A stale harness turn id is not harmless, which is why (9274) binds it to the turn as well.
  - The `release-compatibility.md` scenario row number is allocated at integration time (110 or above), not here.
- **(9260) [technical, auto-confirmed]** Holder-bind the boundary: an additive `Record` field (e.g. `turn_start_holder_id`) is stamped with every `TurnStartSeq` write, and `TurnStartSeq` is trusted only when the field equals a non-empty current `HolderID`. Precedent: `HolderNativeAutoID` (`record_codec.go:19-30`, `runner_process.go:759`).
  - `c.lineOpen` must also be reset where a new holder is recorded (`runner_process.go:754-768`, `runner_lead_start.go:568`). Today it is not, so `max(c.seq, c.lineOpen)` can stamp the previous holder's sequence under the new holder id.
  - Rejected: clearing `TurnStartSeq` in `resetHolder`, because the value is also an identity key (see Constraints).
- **(9261) [technical, auto-confirmed]** An absent or mismatched binding keeps today's conservative rule for that turn. A bound `TurnStartSeq == 0` is a valid boundary with the same effect: a new holder's first turn is normally stamped 0, so any eviction during it counts as loss. Rejected: trusting an unbound value, which could hide real loss.
- **(9262) [technical, auto-confirmed]** Loss rule for a bound worker turn, with `bound = max(idleSeq, TurnStartSeq)`: wrapped only if `first > bound+1`; a gap counts only if `ev.To > bound+1`. This deliberately narrows the rule `e682e2edcd` preserved, for bound open worker turns only. Rejected: ignoring gaps while a turn is open.
- **(9263) [technical, auto-confirmed]** `ReplayLost`/`ReplayGap` (`backend.go:571-579`) keep today's meaning, which is already filtered by `idleSeq` (`holder.go:604`, `:662`). Add a separate turn-scoped loss signal for the runner, covering both the wrapped check and the gap that `runner_events.go:158-162` latches in `c.replayGap`. Rejected: narrowing the existing events, which changes `pirpc_mapper.go:298-310`, `codex_mapper.go:217-229` and `summaryGap`.
- **(9264) [technical, auto-confirmed]** Stay conservative when any journaled steer was pending at attach and records past the attach-time cursor were lost (`first-1` or a gap's `To-1` above `h.skipTo`, `holder.go:259`). `rec.HolderSeq` advances during replay, so it is not a substitute.
  - `steeredReport` has no turn identity, so the rule covers every pending steer, not only pre-turn ones. Claude and agy worker steers are never journaled (`backend.go:398-402`) and have no answer to lose.
  - Never advance the boundary to a compaction cut's `AfterSeq`. Rejected: treating `TurnStartSeq` alone as proof that every earlier steer answer was applied.
- **(9265) [technical, auto-confirmed]** Retain the first buffered seq from `replayUntil` beside the `wrapped` bool and log one structured line from `recoveryFailed`, with `HolderID` captured before any reset. The callers at `runner_reattach.go:244`, `:296` and `:302` run before `replayUntil` (`:411`), so the line reports the first seq as unavailable there. Rejected: logging at each caller.
- **(9266) [technical, auto-confirmed]** Put the `GOTMPDIR` rule in a separate inherited-environment helper in `childenv`, plus an unset at daemon and holder process start. Rejected: adding it to `childenv.Scrub`, which also filters explicit job environments (`wsholder/client.go:479-494`, `holderhub/hub.go:722-723`) and would strip each exec job's own fresh directory.
- **(9267) [technical, auto-confirmed]** Match on value: a last segment `ws-gotmp-<12 hex>`, or its direct child, or a legacy `exec-exits/gotmp/<id>` path; case- and separator-insensitive on Windows. Rejected: dropping every `GOTMPDIR` (loses user configuration) and matching only the current checkout's hash (misses foreign roots). A value that does not match is kept, and a daemon start that drops one logs one line naming the variable and value.
- **(9268) [technical, auto-confirmed]** Give the deferred acknowledgement its own `wsholder` sentinel that does not wrap `ErrStopping`, and let the runner treat it as "child exited, record pending". `persistExit` and the runner share the daemon process, so `errors.Is` works; no wire error changes. A spawn failure whose cleanup stop returns the new sentinel stays non-retryable, as with `ErrStopping` today (`wsagent/holder.go:303`, `:408`). Rejected: rewording `ErrStopping`, whose other uses are correct.
- **(9269) [technical, auto-confirmed]** Leave `HolderID` fenced until the next `retireHolder` clears it, and cover that path by test. `retireHolder` must accept the new sentinel as "ended": `persistExit` returns it for as long as the generation is retiring, so otherwise the next start fails too. Rejected: a new callback from the retirement retry, which would edit `core_shard_retirement.go`.
- **(9270) [technical, auto-confirmed]** Route Codex worker loss through the mapped `thread/read` stream (`probeWrapHold` and `codexMapper.recover`), leaving that stream the only settlement owner. Rejected: also implementing `workerRecoverer` on `codexProcess`, whose callback would race the mapped `TurnEnd`.
- **(9271) [technical, auto-confirmed]** Reconcile Codex steers from the `userMessage` items of the recovered turn, before its `TurnEnd` and in stream order: matched steers are taken once, then the answer cursor is resynced so the rest are requeued once. Apply it when the probe answers idle and when a turn that was running at the probe later ends. In the second case the source is a second `thread/read` sent after that turn's end, and the turn settles from its response: real `turn/completed` events carry only a summary or no items (`itemsView` is `summary` or `notLoaded` at `testdata/codex-0.160.0-hosted-lead.jsonl:73` and `:83`), while `thread/read` returns `full` (`:86`). Rejected: merging the probe's in-progress snapshot with later live items, which needs a second dedupe path. Echoes already applied before the loss reappear in the history and must not consume a second steer. Rejected: relying on `SteerAnswer` alone, since lost answers leave `unsteer` waiting forever.
- **(9272) [technical, auto-confirmed]** A steer that cannot be matched with certainty (masked text without a pre-mask identity, or a history that does not show steered messages) is not silently requeued or dropped: recovery ends as an honest failure that names it. Rejected: best-effort text matching, which can deliver twice.
- **(9273) [technical, auto-confirmed]** For a Codex worker, a failed, malformed or contradictory `thread/read`, an empty history, or a history without the open turn's id (9274) goes to `recoveryFailed`. Rejected: the lead's behavior of holding input indefinitely, and settling with an empty or previous reply.
- **(9274) [technical, auto-confirmed]** Persist the Codex turn id of the open worker turn when its `turn/started` is applied, as an additive record field trusted only while both the holder and the `TurnStartSeq` it was stamped with still match. Recovery settles from the history turn with that id, not from the last one.
  - Nothing identifies the turn today: the `turn/start` response is discarded (`codex.go:765`), `codexMapper.turnID` lives in memory and is cleared by a gap, and `thread/read` can end in a separate compaction turn (`testdata/codex-0.160.0-hosted-lead.jsonl:86`).
  - A promotion that stamps `TurnStartSeq` for a turn already running (`compaction_hardcap.go:221-242`) stamps the mapper's current turn id with it, because that turn's `turn/started` came earlier.
  - Without a trusted id, recovery fails honestly per (9273).
  - Rejected: matching the prompt text (identical prompts, masked text) and matching `startedAt` against the daemon's own clock.
- **(9275) [technical, auto-confirmed]** The recovered reply is built from all `agentMessage` items of the matched turn, including those already in the persisted ring. Ring entries stay deduplicated; only the turn's reply text ignores that dedupe. Today `codexMapper.item` drops a persisted message entirely (`codex_mapper.go:631-634`), so the settled reply would lack it. Rejected: disabling the dedupe, which writes the entry twice.

## Constraints

- **Sequencing.** Start only after `261226-bug-superseded-core-recycle-holder-scope-and-max-age` lands, and re-read the cited lines then. Shared surfaces:
  - `wsagent/runner_events_turn.go`, `runner_reattach.go`, `runner_events.go`.
  - `holderhub/core_shard_retirement.go` and `operations_retire.go`: that ticket's files. E stays in `holderhub/events.go`, `wsholder/manager.go` and `wsagent`; if it turns out to need either file, stop and report.
  - `ws-mcp.md:53-61` is the process-budget text and is not edited here; D touches only `:62-63`.
  - `wrapHold` blocks superseded-Core recycling (`wsagent/superseded_core.go:222`). Fewer false holds let recycling arm sooner, so an open turn must still block it by its own guard.
- **`TurnStartSeq` is an identity key.** Do not clear or rewrite it for replay purposes: `child_mail.go:238`, `spawn.go:1009`, `unanswered_cut.go:58`, `unanswered_recovery.go:25` and `:50`, `board_sidecar_inputs.go:205`, `lifecycle_transition.go:20`, `unanswered_input.go:64` and `:118`, `mcp/whiteboard_agent_lifecycle.go:144`.
- **Stale boundary trap.** `c.seq` restarts at 0 for a new holder (`runner_process.go:754-768`) while `TurnStartSeq` and `c.lineOpen` survive, so a larger value from the previous holder could mask real loss.
- **Lead conversations** do not set `TurnOpen`; their replay behavior does not change.
- **`GOTMPDIR`.** A user-configured value is preserved everywhere. The per-job value set explicitly for an exec job (`execjob/hosted_launch.go:512-520`, through `Hub.Spawn` at `holderhub/hub.go:864-876` and `wsholder/client.go:479-494`) must still reach that job.
- **Out of scope:** the 16 MiB shared Codex tenant output ring budget (`wsholdergo/tenant.go:16-29`), and genuine-loss recovery for Claude or agy workers.
- **Tests:** positive waits use `wstestutil.Wait*`; no raw sleeps, timers or deadline loops. Race runs are targeted (`go test -race -run '^(...)'`); no unfiltered `-race` over `wsagent` or `wsdashboard`.
- Convention: follow `ai-docs/manuals/release-compatibility.md` for the additive record fields and mixed-version records.
- Convention: follow `ai-docs/manuals/performance.md` for process spawns, record writes and bounded buffers.
- Convention: follow `ai-docs/manuals/testing.md` for waits, OS parity guards and test lanes.
- Convention: follow `ai-docs/manuals/shipped-surface-boundary.md` for any downstream-shipped string; no ticket stems or commit hashes there.

## Prior Decisions

- 010c908e85 (2026-12-22, commit): "Rejected broad recovery or signature changes: Codex has no workerRecoverer and existing worker recovery error handling remains unchanged" — bearing: contradiction-candidate (reopened by `(7738)=a`)
- 010c908e85 (2026-12-22, commit): "the mapper remains the sole idle settlement owner for Codex so recovered output precedes one TurnEnd" — bearing: supports
- e682e2edcd (2026-12-23, commit): "Preserve the conservative while-attached loss rule without a matching settled send count." — bearing: contradiction-candidate (narrowed by (9262))
- 261214-bug-reattach-premature-child-turn-done (2026-12-14, Decisions): "after a ring gap, the replayed boundary cannot be tied to the open turn" — bearing: constrains
- 900cc759d3 (2026-12-26, commit): "holderChild.event must call h.seen(seq) only after the record's feed/deliver/finish returns" — bearing: constrains
- ea4df27e51 (2026-12-26, commit): "right after resetHolder, so the binding is always tied to the freshly written HolderID" — bearing: supports
- 184452a152 (2026-11-13, commit): "Bounded-ring gaps reconcile current state and saved RPC messages, or report a specific recovery failure instead of inventing success" — bearing: supports
- 6647221411 (2026-12-25, commit): "run_daemon_start pops GOTMPDIR when normcased, separator-normalized path has consecutive exec-exits/gotmp segments" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent (holder.go, runner_reattach.go, runner_events*.go, runner_process.go, codex_mapper.go, children.go, record.go), holderhub/events.go, wsholder/manager.go, childenv, spawn sites, desktop/electron, scripts/dev_lib/launch.py, ws-mcp.md |
| scope.surface | cross-module | childenv helper used by cmd/ws-mcp, wsdashboard, wsholder, wsholdergo and holderhub; wsholder sentinel read by wsagent and wsdashboard |
| scope.new_public_symbol | yes | exported childenv helper (9266) and wsholder sentinel (9268) |
| scope.new_type_contract | yes | additive persisted Record fields (9260), (9274) |
| scope.test_surface | new-files | childenv has no tests today; existing worker_rejoin_open_turn_test.go, wrap_hold_test.go, codex_lead_test.go, codex_turn_probe_test.go, core_shard_durability_test.go, desktop/test, scripts/test_dev.py |
| complexity.reuse_points | confirmed | HolderNativeAutoID binding pattern record_codec.go:19-30, setPromptBoundary runner_process.go:46, codexTurnRunning codex_mapper.go:450, steerTakenIdentity children.go:772-793, cursor resync runner_reattach.go:760-763 |
| complexity.side_effect_risk | high | replayDone, wrapHold and steer journals are shared by all backends; fewer holds arm superseded recycling sooner |
| risk.correctness | high | a wrong boundary hides real loss; a wrong turn match reports another turn's reply |
| risk.fit | moderate | two loss signals must coexist with the idle-filtered events (9263) |
| risk.test | high | steered messages in a full thread/read are unverified by any fixture |
| risk.security_or_contract | moderate | T0 additive record fields with mixed-version stale values; environment scrub must keep explicit job values |

## Phases

### Phase 1: Reload boundary, recovery log, GOTMPDIR scrub, stop error

**A. Open-turn replay boundary.** An open worker turn counts as fully replayed when the buffer still holds everything after its holder-bound `TurnStartSeq` (`record.go:425`), for both the wrapped check and gap events.

- Stamp the holder binding wherever `TurnStartSeq` is written: `runner_process.go:46`, `runner_conv_kick_input.go:724`, `runner_events_turn.go:180`, `compaction_hardcap.go:235` and `:237`, `unanswered_continuation.go:149`. `account_slots.go:569-575` restores a rollback copy: the binding joins both its guard and its restore, so a rollback under a rotated holder stays conservative. Reset `c.lineOpen` with `c.seq` for a new holder (9260).
- `compaction_hardcap.go` promotes a turn that is already running, so the harness's turn start can precede the stamp. A replay without a visible start must still leave that turn in flight. For Codex the mapper drops every item whose turn id is not the current `turnID` (`codex_mapper.go:403`), so an evicted `turn/started` would lose the reply: a Codex turn promoted this way counts as lost when its start may be evicted, until Phase 2 supplies the id.
- Compaction: `queuedPiCut` (`runner_reattach.go:695-703`) requires `AfterSeq >= TurnStartSeq`, and the running stage uses `max(startSeq, AfterSeq)` (`runner_process.go:506-514`). Both keep working when pre-turn records are evicted.
- Steers: `SteerAnswer` persists its cursor at once (`runner_events.go:487-492`); refusals that carry text match by text, other answers by cursor order (`children.go:713-756`). Cover a steer written before the turn whose answer is unapplied at reload; `turn_aborted_test.go:392` sets up a `HolderSeq` below `TurnStartSeq`.
- Mappers keep receiving today's `ReplayLost` and `ReplayGap`. The other consumers of loss in `replayDone` (board sidecar `:508-515`, compaction `:530`, loss log and hold `:594-602`, model wait `:611`) are each checked against the right signal.

**B. Recovery failure log.** One line through `c.r.opts.Log` for every `recoveryFailed` call (`runner_reattach.go:244`, `:296`, `:302`, `:723`, `:751`), carrying the worker `ReplyID`, `Backend`, first buffered seq (or that none exists yet), `TurnStartSeq`, `HolderID`, last applied `c.seq`, and the quoted reason. The `:296` caller resets the holder first (`:290-295`), so its `HolderID` has to be captured earlier.

**C. Inherited `GOTMPDIR`.** Apply the scrub to inherited bases only:

- Startup: `cmd/ws-mcp/proxy.go:610` (daemon start), the `dashboard` and `daemon-start` commands dispatched at `cmd/ws-mcp/main.go:67-72`, `wsholdergo/service.go:42-50` (`ScrubServiceEnvironment`, called at `cmd/ws-mcp/holder.go:157`).
- Daemon spawns: `wsdashboard/spawn_unix.go:25-27` and `spawn_windows.go:36-40` (a nil `cmd.Env` inherits silently), `spawn_launch_windows.go:15-22`, `spawn_launchd_darwin.go:44` and `:80`. `cmd/ws-mcp/dashboard.go:1211` delegates to these.
- Holder spawns: `wsholder/spawn_unix.go:24`, `spawn_windows.go:39`, `wsholdergo/bootstrap.go:114-121`, and the nil-`Env` base of `wsholder/client.go:479-494` and `holderhub/hub.go:864`. An explicit `Env` replaces that base entirely, so the scrub belongs on the nil branch only. `wsholdergo/process_unix.go:61` uses only the explicit environment and needs no change.
- Desktop: `scrubbedEnv` (`agents-plugin-tool/desktop/electron/daemon-launch.cjs:68-75`) needs a value check beside its key list. `daemon-recover.cjs:138-144` and `daemon-starter.cjs:26` get their environment through it; confirm by test.
- Scripts: extend `scripts/dev_lib/launch.py:203-208` to the `ws-gotmp-*` layout.

**D. Manual.** In `ws-mcp.md:62-63`, state that a held worker's open turn continues while the holder's bounded buffer still has that turn's records, and what happens otherwise. Phase 2 completes the per-harness wording. Row 63 of `release-compatibility.md` covers Core shards and says nothing about replay eviction, so it stays; the additive record fields get their own scenario row, numbered at integration time.

**E. Refused stop.** `persistExit` returns the new sentinel on a retiring shard. Audit every classifier: `wsagent/holder.go:303` and `:408` treat `ErrStopping` as shutdown, and must treat the new sentinel the same way there. `knownFullStopError` (`wsdashboard/full_stop_diagnostics.go:287-304`) and its Desktop copy `KNOWN_ERRORS` (`agents-plugin-tool/desktop/electron/full-stop-diagnostics.cjs:135-151`) whitelist exact sentences; add the new one to both, or it is redacted. Also audit the callers that read any stop error as "not ended": `stopProcess` (`wsagent/runner_events_process.go:593-611`), `retireDowngradedWorker` (`wsagent/worker_rejoin.go:242-245`) and `stopDeadHolder` (`wsagent/dead_binding.go:245`), plus the direct `Holders.Stop` callers at `dead_binding.go:268` and `:597`, `runner_startup.go:693`, `worker_rejoin.go:101` and `exec_lifecycle.go:752`. For each, the new sentinel means the child has ended; `stopProcess` then reports no failure although `HolderID` is still fenced (9269). The runner must not show the worker a "no new one starts" error for a child that exited, and its next start must clear the fenced `HolderID`.

**Verification**

- Rework `replay_lost_enters_probe_worker_recovery` (`wsagent/worker_rejoin_open_turn_test.go:341-381`) into two cases, each for wrapped and gap loss: pre-turn eviction continues the turn and delivers its reply; mid-turn loss still fails honestly on a harness without recovery. The pre-turn case needs a second turn, because a holder's first turn is stamped 0 (9261).
- Cases for a stale larger `TurnStartSeq` from a previous holder, a stale `lineOpen` at a holder change, a binding left stale by an older writer, an unbound older record, a pending compaction cut, and a pre-turn unanswered steer. `wrap_hold_test.go` (`TestHolderIdleReplay`, `TestHolderIdleGap`, `TestHolderIdleOlderWriter`) and the Pi and Codex mapper gap tests stay green.
- The log line is asserted by field, including the reset-first caller and one without a first seq.
- `childenv` table tests (none exist today): both layouts, bare root, foreign hash, Windows forms, and user values preserved. `TestExecGoTmpDirGuardedFS` (`-tags wsdev`, `mcp`) stays green. Extend `agents-plugin-tool/desktop/test/*.test.cjs` and `scripts/test_dev.py:248-288`.
- E: add a sentinel case beside the retiring-generation setup at `holderhub/core_shard_durability_test.go:201`, which asserts no stop error today. Add runner cases where a deferred acknowledgement is followed by a successful start, both after it completes and while the shard is still retiring. Cover the audited stop callers for the sentinel, including `stopUnattachedDeadHolder` forgetting the holder of an exited child.
- C: a daemon start that drops a matching `GOTMPDIR` logs its line; one that keeps a user value logs nothing.

### Result (4e1fbe98c3) - 2026-12-26

An open worker turn now uses a holder-bound replay boundary. A gap or ring wrap before the turn no longer prevents settlement. Unbound records, possible loss of a pending steer answer and genuine mid-turn loss remain conservative. The original idle-filtered mapper events and turn identity are unchanged. Recovery failures log the worker, backend, holder, buffered and applied sequences, turn boundary and reason.

- The lead approved an optional Codex prompt marker to distinguish an ordinary prompt awaiting its start from a promoted turn whose start may have been evicted. Only a nonzero marker matching both the boundary and its holder counts. SQLite writes a cleared marker with the next cursor update. Both additive fields are T0 against `v0.56.2` (row 112). Its codec preserves unknown fields on rewrite, so the checks also cover stale values.
- Go, Desktop and Python launchers strip inherited job-owned `GOTMPDIR` values and keep user values and explicit job environments. The daemon logs each drop. A Go 1.23.12 failure at `exec_gotmp_guard_wsdev_test.go:96` reproduced on the integrated base. Its testing library ignores `GOTMPDIR`, so the test helper now uses the received value for the platform temp variables after requiring it to be nonempty.
- A deferred exit acknowledgement means the child exited. The holder ID remains until retirement on the next start. As agreed with the lead, `wsagent/mini_backend.go:47` still refuses an immediate switch, `wsagent/runner_finish_close.go:161` defers native discard while fenced, and `wsdashboard/holders.go:191` still returns HTTP 409. The mini refusal explains how to restore the prior settings, start once and retry. The dashboard message explains the automatic retry.
- Integrated the lead's exact `1c6c1ebaf3`. The by-token restore and launch allowlist remain intact. Only compatibility documentation conflicted. Rows 110 and 112 were retained.

Verification on the integrated branch, with `GOTMPDIR` unset and isolated temp paths, passed for the following checks.

- Linux `GOMAXPROCS=2 go test -race -count=5` with anchored replay, idle, admission and exit acknowledgement selectors in `wsagent` and `holderhub` (935 passes including subtests). The related Pi, Codex, compaction, token, lifecycle and retirement selectors passed (225).
- `go test -tags wsdev` for `TestDevGo*` and `TestExecGoTmpDirGuardedFS` passed on Go 1.23.12 (80). The guarded filesystem test also passed on Darwin Go 1.26.2. An overlay removing the job variable failed at the missing-value assertion on both toolchains. Affected-package vet and `GOOS=windows go vet ./...` passed.
- Darwin launcher and full-stop checks in six packages passed (67) along with `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`. Four Node test files passed (74). `python3 -B scripts/test_dev.py` ran 105 tests with two Windows-only skips. No native Windows run. Changed Go files passed gofmt and the diff passed whitespace checks. No compiler or test warnings. Five SSH connections to WSL each emitted one key-exchange warning (five total).

Full review of `1c6c1ebaf3..4e1fbe98c3` by four independent large reviewers found no Critical or Important issues. `interrupted` clears only transient replay state after its existing settlement guards. Minor notes concerned duplicate stop checks and test cases, keeping the job layout in sync across languages, exact restart counts, secondary stamp and rollback paths, multiple gaps, Pi and agy pre-turn coverage, and Windows or CLI wiring.

### Phase 2: Codex worker recovery after genuine mid-turn loss

Builds on Phase 1's boundary: only loss past `TurnStartSeq` reaches this path.

**Route.** For a Codex worker, `replayDone` sends genuine loss to `probeWrapHold` (`runner_reattach.go:795-846`) instead of `probeWorkerRecovery`. `codexProcess.TurnRunning` (`codex.go:859-875`) issues `thread/read` with turns included; `codexMapper.recover` (`codex_mapper.go:793-829`) emits the final reply and then `TurnEnd` on the same stream. The Codex exemption at `runner_events_turn.go:249-260` lets that `TurnEnd` settle the turn. Each worker turn settles exactly once, with its reply.

- **Turn identity (9274):** a trusted id also seeds the mapper's `turnID` after a loss, so retained and live items of the open turn are not dropped at `codex_mapper.go:403` and interrupt reaches it (`codex.go:801-804` is a no-op without an id).
- **Turn still running:** the hold stays, and the later live turn end triggers a second `thread/read` that settles it (9271), if it is the open turn. Input stays held until then. Two current behaviors must change for this: the live end's own `TurnEnd` settles the turn at once from the summary (`codex_mapper.go:351-356`, `runner_events_turn.go:249-260`), and the same event sets `liveBoundarySinceReplay`, which makes `recover` ignore the second response (`codex_mapper.go:794-796`). If another turn, such as a compaction, is running, its end does not settle the open turn. `codexMapper.endTurn` (`:743-789`) emits only the agent messages present in the live event, which is not the full turn.
- **Wrong turn:** today `recover` settles from the last turn in the history without comparing ids. That can be the previous turn, or a later compaction turn. An empty history yields a bare `TurnEnd`. None of these may be reported as this turn's result.
- **Compaction cut:** when the open turn has a pending compaction, an interrupted matched turn may be the daemon's own cut. It is not settled as the task's result; the existing compaction restore owns it, or recovery fails honestly.
- **Probe failure:** `wrapProbed` keeps the hold on an error, and the mapper emits only a notice or, for an RPC error or a live boundary since replay (`codex_mapper.go:794-796`), nothing. On an idle answer `wrapProbed` returns silently, so no event means no settlement. A worker needs a terminal outcome so its parent is not left waiting.

**Steer reconciliation.** Codex workers use the confirmed transport: `codex.go:285-289` sets `controls.reports` for a worker, so `steerTransport(false)` (`backend.go:398-402`) returns `confirmed = true`. Their steers are journaled in `c.steered` until a `UserTaken` echo.

- A lost `SteerAnswer` leaves `s.Seq > c.steerAnswers`, so `unsteer` (`children.go:861-867`) returns early and the message is stranded. Pi avoids this by resyncing the cursor (`runner_reattach.go:760-763`); the Codex path does not.
- `codexMapper.endTurn` re-emits only `agentMessage` items, so a lost `userMessage` echo is not recovered from `thread/read` today.
- The pre-mask identity is read from the notification (`codex_mapper.go:416`), not from `thread/read` items. A multiplexed host also masks tokens in responses, so masked steers may not match by text; a dedicated process is not masked.
- History items carry an id and text but no holder seq, and `clientId` is null. The turn's own prompt is a `userMessage` too and must not match a steer.
- An interrupt response also emits a `SteerAnswer` for a worker (`codex.go:806`, `codex_mapper.go:538-546`), so the answer cursor can run ahead of the real answers.
- Audit each input path: `takeSteerLiveWith` (`children.go:639-706`), `steerWorker` (`:495-620`), queued mail (`queued_mail_steer.go`), and `compactSteer` replies, whose text also appears in the history without a journal entry. `durableSteerProcess` is implemented only by `werkLoop` (`werk_loop.go:541`), so Codex cannot reach it.

| Steer state at the loss | Required outcome |
| --- | --- |
| Taken; echo lost | Retired once, coverage and inbox claims settled |
| Accepted; not taken before the turn ended | Requeued once for the next turn |
| Refused; refusal lost | Requeued once |
| Written; never reached Codex | Requeued once |
| Two steers with identical text, one taken | One retired, one requeued |
| Cannot be matched with certainty | Neither dropped nor resent silently (9272) |

**Manual.** Complete `ws-mcp.md:62-63`: after genuine mid-turn loss, Pi and Codex workers are reconciled with the harness, while Claude and agy workers end with a recovery failure because neither can be asked whether a turn runs. Update the `backend.go:351-353` comment to match.

**Verification**

- First capture a real `thread/read` with turns included, for a turn that was steered, as a fixture: no existing fixture shows whether a steered `userMessage` appears in the full view. If it does not appear, stop and report before continuing: every pending steer would then end per (9272), and the steer table's delivery rows would need a new decision.
- Worker counterparts of `TestCodexLeadSyntheticReplayGapOrdersRecoveryBeforeFollowUps` (`codex_lead_test.go:604`): wrapped and gap loss, idle and active, dedicated and multiplexed. The active cases use a `turn/completed` with `summary` and `notLoaded` items, as Codex really sends. Assert one settlement, the right reply, and queued input only after it.
- Every row of the steer table, plus queued mail, each asserting exactly one delivery. The uncertain-match row instead asserts a named failure with no silent resend or drop.
- Probe error, RPC error, malformed or contradictory response, empty history, and a history without the open turn's id: each ends in `recoveryFailed` with Phase 1's log line.
- A promoted turn whose `turn/started` was evicted, a compaction turn after the matched turn, a turn id left stale by an older writer, and a reply part persisted before the reload: the right turn settles with its complete reply, or recovery fails honestly.
- Claude and agy workers on genuine loss still fail honestly. The lead path and `codex_turn_probe_test.go` are unchanged.

### Result (4005d5f4e4) - 2026-12-27

A throwaway Codex 0.180.0 app-server thread showed the original prompt and steer as separate `userMessage` entries in the same completed turn, both with a null client id. The full saved history included the reply. The live end contained only a summary. The sanitized fixture and parser check landed first in `6290929220`.

- On genuine loss, a held Codex worker reads the recorded turn through the ordered mapper. The turn id must still match its holder and start sequence. A running turn stays held through its live end and the next full read. Recovery rebuilds the complete reply without duplicating ring entries. Unusable history fails with the original holder evidence and no partial reply. Pi still reconciles, while Claude and agy report recovery failure.
- Under (9272), steers proven taken retire, proven untaken or refused input returns to the queue once, and uncertain input fails with the turn. This includes missing history unless the input provably never went out. Open senders get the worker id and their own sequence numbers with a request to check before resending. The parent failure report covers missing sender evidence. Neither the notice nor the log contains the input.
- Row 112 records the T0 additions against `v0.56.2`. A stale top-level `codex_worker_turn` is ignored on a binding mismatch. Bounded echo evidence prevents matching the same item twice. Older writers can drop nested `steered_reports[].senders` on rewrite, leaving the parent report.
- Integrated the exact approved `baac5711fa` in `4005d5f4e4`, keeping all incoming compatibility rows and the allocator line. The holder match precedes token restoration and replay. Recovery failure revokes the token. The exec overlay keeps the job's temp directory while daemon startup removes worker identity and the inherited job-owned path.

Verification used isolated temporary directories and `env -u GOTMPDIR`. Counts include subtests.

- Before integration, Linux targeted `-race -count=3` passed 1,308 and adjacent tests passed 616. Affected Linux vet and Windows cross-vet passed. The transport emitted one SSH key-exchange warning.
- On the integrated Mac tree, the anchored worker, token, queue and replay `-race` selection passed 543. Adjacent `wsagent` and `holderhub` checks passed 719. The wsdev Go and guarded filesystem selection passed 80, worker environment checks 67, daemon and launcher checks 75, and static guards 2. Affected-package vet and `GOOS=windows go vet ./...` passed. Node passed 74. Python ran 113 with two Windows-only skips. No compiler, vet or test warnings.
- Both dedicated and multiplexed reload tests cover wrap and gap loss, summary and unloaded ends, promotion after eviction, steers, queued mail, malformed history and a second reload. Three overlay mutations failed as expected when skipping the second read, skipping steer reconciliation or delivering a daemon-cut turn.

Full review of both phases over `baac5711fa..4005d5f4e4` produced clean receipts from four independent large reviewers. Correctness, fit, test and performance found no Critical or Important issue. All four checked (8509). No escalation was requested. Changed Go files passed gofmt and the diff passed whitespace checks.

Limits and minor review notes

- (8509) A failed inbox claim move followed by a daemon crash before retry can repeat one input. Failed names remain in memory to avoid silent loss from stale records. `TestCodexWorkerUnconfirmedClaimCrashReopen` verified one redelivery, intact drained input and no orphan or further delivery after another reopen.
- No native Windows execution. Linux tests ran before integration only. The integrated run used the Mac under the owner's remote-build hold.
- Two additional risks came from code inspection and were not reproduced. A crash between holder release during recovery and recording failure may requeue a steer once without notice. Replaying a skipped answer after restart may delay handling a refusal until turn end.
- The test review noted a misleading case name, a hand-simulated replay sequence and gaps in direct assertions for command/internal compaction, ordinary live exit, token revocation on Codex failure, a second reload during the read, and native Windows and CLI startup. A crash after clearing claims and the journal but before notifying senders can also interrupt the notice.
- The fit review noted repeated replay resets, a repeated worker guard and a duplicate exit-acknowledgement test table.
