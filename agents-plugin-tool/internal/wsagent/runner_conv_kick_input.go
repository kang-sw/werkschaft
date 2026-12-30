package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func (c *conv) kickInput() {
	if c.companionHold.Load() {
		return
	}
	// Direct automatic callers (quota continuation) obey the same tree
	// wake latch as canKick: held input waits for a fresh message/mail.
	// The barrier behind the latch bars the same starts directly, so a
	// direct caller cannot slip a processless start into a cascade.
	if c.treeWakeLatched.Load() && c.proc == nil {
		return
	}
	if c.treeBarrier.Load() > 0 && c.proc == nil {
		c.deferTreeWake()
		return
	}
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		c.setStatus(func() { c.lastErr = err.Error() })
		return
	}
	c.retrySteerClaims()
	if c.boardReplace.Load() != nil {
		// Guarded predecessor: requeue the wake (see mailChanged).
		c.signalInbox()
		return
	}
	if c.boardRoute.Load() != nil || !c.syncPiCompactionPolicy() {
		return
	}
	// compactIdle itself can fail to settle an abandoned continuation
	// after canKick has already admitted this pass.
	if c.pendingSettlement != nil {
		c.signalInbox()
		return
	}
	// Checked before anything is sent: a released binding gets no
	// compaction nudge, and no new turn or start below.
	released := c.released()
	// Before the compaction nudge too: no turn starts on stale credentials.
	if c.recycleStaleChild(released) {
		return
	}
	// Nor on a shared host of a superseded Core.
	if c.recycleSupersededSharedWorker(released) {
		return
	}
	if released == "" && !c.quotaInjecting && c.sendCompactionNudge() {
		return
	}
	c.mu.Lock()
	held, err := wsinbox.Held(c.inbox)
	if err == nil {
		c.syncHeldSnapshotLocked(held)
	}
	c.mu.Unlock()
	durable := c.r.durableProcess(c.rec.Backend)
	var pending []wsinbox.Record
	var orphanClaims map[string]bool
	if durable {
		if err := c.ackInboxClaims(); err != nil {
			c.durableTurnError("acknowledge queued input", err)
			return
		}
		var claimErr error
		pending, claimErr = wsinbox.PendingClaims(c.inbox, c.rec.DurableInboxClaims)
		if claimErr != nil {
			c.durableTurnError("read claimed input", claimErr)
			return
		}
	} else if !c.checkedOrphanClaims {
		if orphan, claimErr := wsinbox.PendingClaims(c.inbox, c.committedClaims()); claimErr == nil {
			if len(orphan) == 0 {
				c.checkedOrphanClaims = true
			} else {
				pending = orphan
				orphanClaims = make(map[string]bool, len(orphan))
				for _, rec := range orphan {
					orphanClaims[rec.Name] = true
				}
			}
		}
	}
	mail := c.rec.Mail
	// A child's reports (children.go) go with the next message turn, as
	// mail does.
	reports := c.rec.Reports
	// Reports parked for a scheduled quota continuation (quota_hop.go) wait
	// for its turn, or any other input's, and never start one alone.
	reportsWake := len(reports) > 0 && !c.reportsParked()
	// A worker fenced after a compaction rotation-cap abort keeps its queued
	// reports for the next genuine recovery turn; they wake none
	// (compaction_cap_fence.go). Durable (Werk) workers are not fenced.
	fenced := !c.rec.Lead && !durable && c.compactCapAborted != nil
	if fenced {
		reportsWake = false
	}
	if (err != nil || len(held) == 0) && len(mail) == 0 && len(c.rec.Queued) == 0 && !reportsWake && len(pending) == 0 {
		c.voidCancelled()
		return
	}
	if released != "" {
		// Its checkout's release ended the binding: a live process that
		// outlived it takes no new turn. The release notice handles its
		// cancellation. A processless binding can be closed here too.
		refused := deadCheckoutRefusal(released)
		c.refuseStart(refused)
		if c.proc == nil && !c.replaying {
			c.closeDeadAfterRefusal(refused)
		}
		return
	}
	if fenced {
		if c.applyCapAbortFence(pending) {
			return
		}
		reportsWake = len(reports) > 0 && !c.reportsParked()
	}
	// A live holder can consume a pending slot on /clear or /compact while
	// the newer registry generation's fan-out is still blocked elsewhere.
	c.reconcileAdoptedAccountSlot()
	if c.proc == nil && !(!durable && c.frontBoundaryCommandPending(held) && c.authenticatedPendingAccountSlot("boundary") != "") {
		if c.rec.Lead && c.rec.HolderID != "" && !c.r.scanDone() {
			// The holder the record names may still run unseen: the start
			// waits for the first scan (holdersScanned kicks again), since
			// retireHolder would not find that holder to end it first.
			return
		}
		if err := c.startProcess(); err != nil {
			if errors.Is(err, errTreeWakeBarrier) {
				// A tree stop barred this start after canKick passed:
				// nothing was drained, so the input stays held and the
				// barrier release re-signals it. Nothing settles.
				c.flushRecord()
				return
			}
			if c.holdPendingProcessStart(err) {
				return
			}
			if c.r.stopping.Load() {
				// The daemon is shutting down: nothing was drained, so the
				// input stays held in the inbox for the next daemon's start.
				// No error, report or turn settles for a start it defers.
				c.flushRecord()
				return
			}
			if errors.Is(err, errDurableStopping) || errors.Is(err, errExecNotBound) {
				return
			}
			var refused *admissionRefusal
			if errors.As(err, &refused) {
				c.refuseStart(refused)
				if dead := c.r.deadBindingRefusal(c.record(), refused.checkout); dead != nil {
					c.closeDeadAfterRefusal(dead)
				}
				return
			}
			c.setStatus(func() { c.lastErr, c.wakeRefused = err.Error(), false })
			fmt.Fprintf(c.r.opts.Log, "agent %s: start: %v\n", c.rec.ReplyID, err)
			c.live.writeSnapshot()
			c.r.notify(c.rec.ReplyID, c.rec.Root)
			c.settleOrRetry(TurnFailed, err.Error(), c.sendCount())
			// After the settlement, so its own record changes are not
			// mistaken for new input: the startup scan's kick must not
			// start this failed attempt a second time.
			c.markFailedStart()
			return
		}
		c.setStatus(func() { c.wakeRefused = false })
	}
	// A mode change can race the launch handshake. Keep input undrained.
	if !c.syncPiCompactionPolicy() {
		return
	}
	// Cancellation can race a slow start while the loop cannot service
	// the owner's callback. Withdraw the prompt before the first drain.
	if c.owned.isPersistent() && c.owned.state.Load() == ownedCancelled && !c.rec.TurnOpen && c.owned.persistent.inputName != "" {
		c.cancelPersistent(c.owned)
		if c.pendingSettlement != nil || c.owned != nil {
			return
		}
	}
	// Preserve Send coverage while keeping non-durable drain I/O off mu.
	// The barrier-fresh seal is fixed at this same synchronization point
	// (durable: under c.mu here; ordinary: under c.wmu inside the sealed
	// drain), never re-read after the drain releases its locks: an
	// admission landing in that gap would otherwise be marked consumed
	// by a turn that never drained it and stranded behind the latch.
	var isolatedCron bool
	var claimPartial bool
	// freshOwed records that this drain's claim plan excluded an entry
	// that may carry a fresh barrier seal (a cron admitted fresh under
	// the barrier, or any non-cron entry past a refused cron): the
	// delivered turn must not consume the seal. An excluded refused
	// cron admitted before the barrier is residual work and does not
	// set this.
	var freshOwed bool
	var covered uint64
	var seal inboxDrainSeal
	var recs []wsinbox.Record
	if durable {
		c.mu.Lock()
		covered = c.sends
		seal = inboxDrainSeal{freshSeq: c.treeFreshSeq.Load(), mailFreshSeq: c.treeMailFreshSeq.Load()}
		// Refresh under the same lock as Send, since a process start
		// can take time and the earlier held snapshot is only advisory.
		held, err = wsinbox.Held(c.inbox)
		if err == nil {
			c.syncHeldSnapshotLocked(held)
			c.withCronClaimConsent(pending, held, func(disposition wsinbox.CronClaimDisposition) {
				if err = classifyCronClaims(c.inbox, pending, held, disposition); err != nil {
					return
				}
				take, cron := planInputClaims(c.rec.Queued, pending, held)
				if take != nil {
					isolatedCron = cron
					for _, rec := range pending {
						if !take(rec) && (!refusedCron(rec) || c.treeFreshCronOwedLocked(rec)) {
							freshOwed = true
						}
					}
					for _, rec := range held {
						if !take(rec) && (!refusedCron(rec) || c.treeFreshCronOwedLocked(rec)) {
							freshOwed = true
						}
					}
					available := len(pending) + len(held)
					pending = slices.DeleteFunc(pending, func(rec wsinbox.Record) bool { return !take(rec) })
					held = slices.DeleteFunc(held, func(rec wsinbox.Record) bool { return !take(rec) })
					if len(pending)+len(held) < available {
						// A held cron can be older than the input taken here.
						// Advance the prefix once the deferred entries settle.
						// The excluded entries may carry fresh seals this
						// drain does not cover (freshOwed, above), so the
						// submitted turn must not advance the consumed seals
						// for them; an excluded pre-barrier refused cron is
						// residual and does not hold the delivered input's
						// seal.
						claimPartial = true
						covered = c.drained
					}
				}
				recs, err = wsinbox.ClaimInputs(c.inbox, held)
			})
			if err == nil {
				// Claimed entries are delivered (or settling below), so
				// their fresh-cron marks retire here; excluded entries
				// keep theirs until a later claim takes them.
				for _, rec := range recs {
					c.dropTreeFreshCronLocked(rec)
				}
				for _, rec := range pending {
					c.dropTreeFreshCronLocked(rec)
				}
			}
		}
		c.consumeHeldRecordsLocked(recs)
		c.mu.Unlock()
	} else {
		c.beginInboxDrain()
		defer c.endInboxDrain()
		recs, covered, seal = c.drainUnconfirmedInboxSealed(false, nil)
	}
	c.inboxMutated(len(recs))
	if durable && err != nil {
		c.durableTurnError("claim input", err)
		return
	}
	if len(pending) > 0 {
		recs = append(pending, recs...)
		orderInboxClaims(recs)
	}
	if isolatedCron {
		if len(recs) > 0 {
			c.settlePlanCronRefusal(recs[0].Name, covered)
		} else {
			// A cancellation won the claim. Recheck the deferred entries.
			c.signalInbox()
		}
		return
	}
	c.prepareStaged(recs)
	// Barrier-fresh seals this drain covers, snapshotted at the drain
	// synchronization point above: admissions racing the drain keep a
	// higher seal and stay owed.
	freshAtDrain := seal.freshSeq
	mailFreshAtDrain := seal.mailFreshSeq
	from := c.drained
	if !durable {
		c.drained = covered
	}
	queue := slices.Clone(c.rec.Queued)
	c.cutoverInstructionLeft(recs)
	for _, rec := range recs {
		if c.owned.isPersistent() {
			c.owned.persistent.trackSteeredInput(rec)
		}
		if cur := c.record(); cur.isBoardSidecar() && boardSidecarNotice(rec.Entry.Text()) &&
			(!c.owned.isPersistent() || rec.Name != c.owned.persistent.inputName) {
			if orphanClaims[rec.Name] {
				_ = wsinbox.AcknowledgeClaims(c.inbox, []string{rec.Name})
			}
			continue
		}
		operator := durable && c.rec.Lead && rec.Entry.Operator
		var claims []string
		if orphanClaims[rec.Name] {
			claims = []string{rec.Name}
		}
		if cmd := rec.Entry.Command; cmd != nil {
			cmd := *cmd
			queue = append(queue, QueuedInput{Command: &cmd, After: from, Operator: operator, InboxClaims: claims, inboxIDs: []string{rec.ID()}, stagedIDs: stagedRecordIDs([]wsinbox.Record{rec})})
		} else if text := strings.TrimSpace(rec.Entry.Text()); text != "" {
			_, exec := rec.Entry.ExecNotice()
			queue = append(queue, QueuedInput{Text: text, After: from, Operator: operator, Exec: exec, SystemNotice: rec.Entry.SystemNotice, inboxIDs: []string{rec.ID()}, stagedIDs: stagedRecordIDs([]wsinbox.Record{rec}), WhiteboardFirst: rec.Entry.WhiteboardFirst, User: c.rec.Lead && userOriginEntry(rec.Entry), InboxClaims: claims})
		} else if len(claims) > 0 {
			_ = wsinbox.AcknowledgeClaims(c.inbox, claims)
		}
	}
	if durable && len(recs) > 0 {
		if err := c.commitInboxClaims(recs, queue, covered); err != nil {
			c.durableTurnError("save queued input", err)
			return
		}
	}
	if len(queue) == 0 && len(mail) == 0 && !reportsWake {
		if len(orphanClaims) > 0 {
			c.checkedOrphanClaims = true
		}
		// A cancel took the message after the start: the process waits for
		// input like after a turn.
		c.voidCancelled()
		if !c.turn {
			c.armIdle()
		}
		return
	}
	if c.persistentInputGone(queue, covered) {
		// Preserve the rest across a checkpoint retry, just as for a failed send.
		if !durable && len(recs) > 0 {
			c.update(func(rec *Record) { rec.Queued = queue })
		}
		c.refreshHeld()
		c.settleOrRetry(TurnInterrupted, "cancelled", c.owned.persistent.inputMark)
		c.signalInbox()
		return
	}
	cmd, inputs, rest := nextTurn(queue)
	if c.preTurnHardCompaction(cmd, durable, queue, inputs, mail, orphanClaims) {
		return
	}
	// Only the owned input ID receives the literal prompt, as plain text
	// outside the user envelope. Other inbox entries keep normal composer
	// semantics. queue itself keeps the inert notice for any retry.
	if c.owned.isPersistent() {
		p := c.owned.persistent
		for i := range inputs {
			if p.prompt != "" && p.ownsInput(inputs[i]) {
				inputs[i].Text = p.prompt
			}
		}
	}
	alarmCheckOnly := cmd == nil && c.alarmCheckPending && len(recs) == 0 && len(pending) == 0 && len(inputs) == 0 && len(rest) == 0 && len(mail) == 0 && len(reports) == 1 && reports[0] == c.alarmCheckReport
	// A command preempts the pending report; mixed external input also loses
	// alarm-only provenance. Failed sends may retry as ordinary activity.
	c.alarmCheckPending, c.alarmCheckReport = false, ""
	parts := queuedInputTexts(inputs)
	var workerInstructionParts []string
	for _, input := range inputs {
		// Exec and daemon system notices are never a worker instruction.
		if !c.rec.Lead && cmd == nil && !input.Exec && !input.SystemNotice {
			if t := strings.TrimSpace(input.Text); t != "" {
				workerInstructionParts = append(workerInstructionParts, t)
			}
		}
	}
	workerInstruction := strings.Join(workerInstructionParts, "\n\n")
	if !durable && cmd != nil && cmd.Name == "clear" && c.authenticatedPendingAccountSlot("clear") != "" {
		// Intercept /clear before it reaches RunCommand (which codex does not
		// support and claude would execute on the existing process), forcing a
		// cold teardown + pending account slot commit + fresh respawn (D6).
		c.update(func(rec *Record) {
			rec.Queued = rest
			rec.Drained, rec.Voided = c.drained, c.voided
		})
		if len(orphanClaims) > 0 {
			c.checkedOrphanClaims = true
		}
		if err := c.coldRestartPendingAccountSlot("clear"); err != nil {
			c.setStatus(func() { c.lastErr = "account slot switch on /clear: " + err.Error() })
			c.live.writeSnapshot()
			c.r.notify(c.rec.ReplyID, c.rec.Root)
			return
		}
		c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: c.record().CompactionResetPendingSeq})
		if len(rest) > 0 {
			c.signalInbox()
		}
		return
	}
	if !durable && cmd != nil && cmd.Name == "compact" {
		c.refreshCompaction()
		if c.wsManagedCompaction() {
			c.update(func(rec *Record) {
				rec.Queued = rest
				rec.Drained, rec.Voided = c.drained, c.voided
			})
			if len(orphanClaims) > 0 {
				c.checkedOrphanClaims = true
			}
			if c.compactPending == nil && !c.compacting && !c.compactCommand {
				c.compactPending = &compactRequest{resume: false, rotate: true, triggerPath: "manual"}
				c.publishCompaction(false)
			}
			if !c.compactIdle() {
				c.signalInbox()
			}
			return
		}
		if c.authenticatedPendingAccountSlot("compact") != "" {
			// Native compaction mode with a queued account slot switch: route
			// through compactIdle so c.proc reuse is blocked and a cold restart
			// commits the pending slot (D6).
			c.update(func(rec *Record) {
				rec.Queued = rest
				rec.Drained, rec.Voided = c.drained, c.voided
			})
			if len(orphanClaims) > 0 {
				c.checkedOrphanClaims = true
			}
			if c.compactPending == nil && !c.compacting && !c.compactCommand {
				c.compactPending = &compactRequest{resume: false, internal: false, auto: false, triggerPath: "account_slot_compact"}
				c.publishCompaction(false)
			}
			if !c.compactIdle() {
				c.signalInbox()
			}
			return
		}
	}
	if !c.prepareDrainedInput(durable, queue, orphanClaims) {
		return
	}

	if cmd != nil {
		mail, reports = nil, nil
	}
	// The held mail goes with its legend, resolved now; the record keeps
	// the texts without it. A steered mail no run took is among the
	// reports (requeueSteered), so one legend covers both, and lands on
	// the first mail text of the turn.
	legended := c.mailLegend(append(slices.Clone(reports), mail...), nil)
	sentReports, submitted := legended[:len(reports)], legended[len(reports):]
	// The turn covers the sends its messages hold: all the drain took
	// when nothing waits behind it, else only those before the drain that
	// took the first input left waiting (a leading slash command's turn
	// leaves the text drained with it for the next turn).
	mark := covered
	if len(rest) > 0 {
		mark = rest[0].After
	}
	c.onIdleCompactionTurnBegin()
	c.stopIdle()
	// Read before the send: a request boundary is never later than the
	// prompt's delivery.
	sentAt := c.r.opts.Now()
	startedAt := sentAt.UnixMilli()
	heldAgy := c.r.heldInternalWorker(c.record())

	c.holderIdleLine = 0
	if !durable && (len(recs) > 0 || c.rec.HolderIdleSeq != 0) {
		// Revoke the idle proof before the holder can accept input, even
		// when only previously queued input or mail is being submitted.
		hadIdle := c.rec.HolderIdleSeq != 0
		saveErr := c.update(func(rec *Record) {
			rec.Queued = queue
			rec.clearHolderIdle()
		})
		if saveErr != nil && hadIdle {
			// A crash could still find the old proof. Keep the input queued
			// and retire this holder before another attempt.
			c.setStatus(func() { c.lastErr = saveErr.Error() })
			c.stopProcess("")
			return
		}
		if len(orphanClaims) > 0 {
			c.checkedOrphanClaims = true
		}
	}

	// The turn reaches the page only once its send went through: a failed
	// send leaves no user entry or turn line of its own (its error shows),
	// so its retry shows the message once. The process's events for the
	// turn are handled by this loop after kick returns, so they still
	// follow the turn's start.
	ordinary := cmd == nil
	var committed bool
	// The release check above is a snapshot: a release notice can land
	// between it and the send, so the send is admitted against it once more
	// (admitInput).
	previousInputs, previousWarning := c.wbInputs, c.wbWarning
	c.prepareLeadWake(cmd)
	staged := consumedStagedIDs(queue, rest)
	if len(reports) > 0 {
		c.mu.Lock()
		staged = append(staged, c.rec.reportStagedIDs()...)
		c.mu.Unlock()
	}
	refusedBy := c.admitInput(func() {
		if c.rec.Lead && c.rec.BoardSidecarEnabled {
			c.noteBoardSidecarInputs(inputs)
		}
		if durable {
			text := strings.Join(append(append(slices.Clone(parts), sentReports...), submitted...), "\n\n")
			if cmd != nil {
				if body, ok := c.playbookTurn(*cmd); ok {
					text, ordinary = body, true
				} else {
					text = cmd.Line()
				}
			}
			c.passiveTook, c.restartDenialTook = nil, false
			if ordinary {
				text = c.turnInput(text)
			}
			interactive := c.rec.Lead && slices.ContainsFunc(queue[:len(queue)-len(rest)], func(input QueuedInput) bool { return input.Operator })
			committed, err = c.admitDurableTurn(text, rest, mark, startedAt, len(mail) > 0, len(reports) > 0, false, interactive)
			if committed {
				c.turnAlarmCheckOnly, c.turnDaemonInternal = alarmCheckOnly, cmd != nil && cmd.Name == "compact"
			}
			return
		}
		c.resetDegenerationForNewTurn()
		c.prepareTurnGen()
		c.setStatus(func() { c.turn, c.lastErr, c.holding, c.holdingShell = true, "", false, false })
		c.disarmSupersededRecycle()
		// The admitted turn is a keep-awake member before its send is
		// tried; a failed send clears turn below, and the loop step's sync
		// drops it. A refused input never sets turn, so it never joins.
		c.syncAwake()
		c.passiveTook, c.restartDenialTook = nil, false
		if cmd == nil {
			err = c.sendNativePrompt(c.turnInput(strings.Join(append(append(slices.Clone(parts), sentReports...), submitted...), "\n\n")))
		} else if text, ok := c.playbookTurn(*cmd); ok {
			// The runner expands a playbook command itself: the harness
			// has no such command, and the turn carries the playbook's
			// body.
			ordinary = true
			err = c.sendNativePrompt(c.turnInput(text))
		} else {
			err = c.runCommand(*cmd)
		}
	})
	if !durable && refusedBy == "" && err == nil {
		// Ahead of the checkpoint that takes the text off the queue: a crash
		// between them must not leave a delivered text with an unaccepted action.
		c.noteStagedAccepted(staged)
	}
	c.flushStaged()
	// A failed send never started this interaction. A committed durable
	// turn, on the other hand, delivers the same input on retry.
	if !committed && (refusedBy != "" || err != nil) && c.wbWarning != previousWarning {
		c.mu.Lock()
		c.wbInputs, c.wbWarning = previousInputs, previousWarning
		c.mu.Unlock()
	}
	c.companionLiveSettled(refusedBy == "" && (err == nil || committed))
	c.leadWakeSettled(ordinary && refusedBy == "" && (err == nil || committed))
	if refusedBy != "" {
		// Nothing was sent: the input stays queued (persisted above), as a
		// refused start keeps it, and the idle process may sleep again.
		c.refuseStart(checkoutReleasedRefusal(refusedBy))
		c.armIdle()
		return
	}
	if durable && err != nil {
		if committed {
			c.passive.ack(c.passiveTook)
			c.passiveTook = nil
			c.restartDenialAccepted()
		}
		if errors.Is(err, errDurableStopping) {
			return
		}
		c.durableTurnError("start durable turn", err)
		if c.owned.isPersistent() {
			if committed {
				c.stopProcess("")
			}
			c.settleOrRetry(TurnFailed, err.Error(), mark)
			return
		}
		if committed {
			c.stopProcess("")
			c.retryDurableTurn()
		}
		return
	}
	var checkpointErr error
	if err == nil && heldAgy {
		// The holder accepted the prompt and outlives the daemon from here.
		// Record the prompt's boundary and take its input off the queue in
		// one write at once: a successor then waits for this prompt's
		// response and never submits its input again. Nothing is recorded
		// before the holder accepts, so a send the holder never took leaves
		// the input queued and no prompt for a successor to wait on.
		checkpointErr = c.update(func(rec *Record) {
			rec.Queued = rest
			rec.Drained, rec.TurnMark, rec.Voided = c.drained, mark, c.voided
			if len(mail) > 0 {
				rec.Mail = nil
			}
			if len(reports) > 0 {
				rec.takeReports()
				c.parkedReports = 0
			}
			c.setPromptBoundary(rec, startedAt, true)
			if ordinary {
				rec.PendingCompaction, rec.UnansweredInputs = nil, nil
			}
			recordWorkerInstruction(rec, workerInstruction)
			if cmd != nil && cmd.Name == "compact" {
				noteWSToolLossInternalTurnStart(rec)
			} else {
				noteWSToolLossTurnStart(rec)
			}
		})
	}
	if err != nil && cmd != nil && cmd.Name == "compact" {
		c.setStatus(func() { c.turn, c.lastErr = false, "compaction: "+err.Error() })
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
		c.update(func(rec *Record) { rec.Queued = rest })
		c.signalInbox()
		return
	}
	if err != nil {
		// No account-slot fallback rotation while the daemon shuts down: its
		// start would be refused, but the slot change would still commit.
		if !durable && ordinary && !c.r.stopping.Load() && c.slot2aVerifyPending && !c.slot2aFallbackRetried && c.isSlot2aTurnRejection(err) {
			c.slot2aVerifyPending = false
			c.slot2aFallbackRetried = true
			c.setStatus(func() { c.turn, c.lastErr = false, "" })
			if fbErr := c.fallbackSlot2aTo2b(err); fbErr == nil {
				c.sendRetried = true
				c.signalInbox()
				return
			} else {
				err = fbErr
			}
		}
		// The turn never began: its process ends with no turn to close.
		c.setStatus(func() { c.turn, c.lastErr = false, "send turn: "+err.Error() })
		c.stopProcess("")
		if c.r.stopping.Load() {
			// The daemon is shutting down, and no retry could start a process:
			// the record keeps the whole queue, with the drain it came from,
			// for the next daemon's start to submit. Nothing settles.
			c.update(func(rec *Record) { rec.Queued = queue; rec.Drained, rec.Voided = c.drained, c.voided })
			return
		}
		// The turn stays queued (its mail stays claimed), and nothing else
		// would submit it before an unrelated signal: it is retried once on
		// a new process, through the loop's inbox signal rather than on
		// this stack. A send that fails again leaves it for the next inbox
		// or mail signal, so a send that always fails does not spin.
		if (len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 || (len(c.rec.Reports) > 0 && !c.reportsParked())) && !c.sendRetried {
			c.sendRetried = true
			c.signalInbox()
		} else {
			c.settleOrRetry(TurnFailed, c.lastError(), mark)
		}
		return
	}
	// This turn was delivered to the process: advance the barrier-fresh
	// seals over exactly what was drained, and only when nothing drained
	// waits behind it (rest) and no excluded entry of a partial claim
	// still carries a fresh seal (freshOwed: a fresh refused cron, or a
	// non-cron entry past a refused cron). An excluded pre-barrier
	// refused cron is residual behind the latch and does not preserve
	// the delivered input's seal. Input queued behind a leading command
	// is not delivered yet, so its fresh seal stays owed a release wake.
	// The mail seal keeps the stricter partial-claim gate.
	if len(rest) == 0 && !freshOwed {
		c.treeFreshConsumed.Store(freshAtDrain)
	}
	if len(rest) == 0 && !claimPartial && len(mail) > 0 {
		c.treeMailConsumedSeq.Store(mailFreshAtDrain)
	}
	if !durable {
		c.submittedRemoteMail(mail...)
		// Reports can contain requeued mail; the hook requires exact daemon envelopes.
		c.submittedRemoteMail(reports...)
	}
	if ordinary {
		c.clearPendingNote()
		if genuineExternalInput(inputs, mail) {
			c.noteGenuineExternalInput()
		} else {
			// A notice- or report-only turn keeps the hard-cap latches (only
			// genuine external input clears them) yet, as every ordinary turn
			// does, starts a new rotation budget.
			c.compactTurnRotations, c.compactNoShrink = 0, 0
			c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0
		}
		c.passive.ack(c.passiveTook)
		c.passiveTook = nil
		c.restartDenialAccepted()
		if !c.compactNudge.standalone {
			c.consumeCompactionNudge()
		}
		c.compactResume = false
		c.compactResumeInternal = false
		c.startModelWait(sentAt)
	}
	c.sendRetried = false
	c.compactPreTurnStaged = false
	c.acpRecoveryRetried = false
	c.mu.Lock()
	for send := range c.deliverySenders {
		if send <= mark {
			delete(c.deliverySenders, send)
		}
	}
	c.mu.Unlock()
	c.stopBgGrace()
	if c.owned.isPersistent() && slices.ContainsFunc(inputs, c.owned.persistent.ownsInput) {
		c.owned.persistent.inputName = ""
		c.owned.persistent.prompt = ""
	}
	c.turnMark, c.reply = mark, ""
	c.resetWSToolLossTurn()
	c.snapshotBoardRevision()
	if !heldAgy && !durable {
		// A held agy worker wrote all of this when its holder accepted
		// the prompt (above); a second identical write would only cost.
		checkpointErr = c.update(func(rec *Record) {
			rec.Queued = rest
			rec.Drained, rec.TurnMark, rec.Voided = c.drained, mark, c.voided
			rec.TurnStartedAt = startedAt
			if startedAt > 0 {
				rec.LastTurnStartedAt = startedAt
			}
			rec.setTurnStartSeq(max(c.seq, c.lineOpen))
			if ordinary {
				rec.markCodexPrompt()
			}
			rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
			if len(mail) > 0 {
				rec.Mail = nil
			}
			if len(reports) > 0 {
				rec.takeReports()
				c.parkedReports = 0
			}
			if ordinary {
				rec.PendingCompaction, rec.UnansweredInputs = nil, nil
			}
			recordWorkerInstruction(rec, workerInstruction)
			if rec.Parent != nil {
				rec.TurnOpen = true
				openActivitySegment(rec, startedAt)
			}
			if cmd != nil && cmd.Name == "compact" {
				noteWSToolLossInternalTurnStart(rec)
			} else {
				noteWSToolLossTurnStart(rec)
			}
		})
	}
	c.deliverSupersededWSToolLoss()
	// Clear derived holding when a turn starts; Turn 2 supersedes any
	// earlier idle state without retaining an interim held turn. This
	// runs only after the checkpoint above published TurnOpen (held and
	// durable workers checkpointed theirs earlier): reconciling before
	// it would settle a still-open wait segment at the post-send reading
	// and reopen it at the pre-send startedAt, double-counting the send.
	c.refreshHolding()
	if !durable {
		var sentClaims []string
		for _, input := range inputs {
			sentClaims = append(sentClaims, input.InboxClaims...)
		}
		c.finishSteerClaims(sentClaims, checkpointErr == nil)
	}
	if !durable && len(mail) > 0 {
		// The durable path trims senders at commit, even if submit retries.
		c.trimHeldSenders()
	}
	// Mail shows on the page through the session's mail history, so only
	// the dashboard's own text is a user entry; a turn of mail alone is
	// marked as mail's.
	//
	// An exec job's completion notice is a background_exit wake, never the
	// user's text: it is recorded in queue order beside the user entries,
	// and a turn made of notices alone keeps the mail origin so the ring
	// marks it a wake turn.
	origin := wslive.OriginMail
	var shown []livePart
	if cmd != nil {
		shown = []livePart{{Text: cmd.Line()}}
	} else {
		for _, input := range inputs {
			shown = append(shown, livePart{Text: input.Text, Exec: input.Exec})
		}
		shown = append(shown, reportParts(reports)...)
		for i := range sentReports {
			// A text report shows as sent (with its legend, if any); a
			// notice keeps its envelope, which a legend would not parse.
			if p := &shown[len(shown)-len(reports)+i]; !p.Exec {
				p.Text = sentReports[i]
			}
		}
	}
	shown = slices.DeleteFunc(shown, func(p livePart) bool { return p.Text == "" })
	live := liveEvents(shown)
	if hasUserText(live) {
		origin = wslive.OriginWhiteboard
	}
	c.applyLive(live)
	for _, text := range submitted {
		c.apply(*wakeEvent("mail", "mailbox", "", text).Live)
	}
	c.turnAlarmCheckOnly = alarmCheckOnly
	c.alarmNudgeSuppressed = alarmCheckOnly
	c.turnDaemonInternal = cmd != nil && cmd.Name == "compact"
	c.apply(wslive.Event{Kind: wslive.KindTurnStart, Origin: origin})
	c.notifyLeadBusy()
	c.started()
}
