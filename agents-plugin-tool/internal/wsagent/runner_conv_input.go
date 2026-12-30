package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// mailChanged claims the session's waiting mail and delivers it: steered
// into the running turn when the session takes a message mid-turn
// (steersMail), else into the record, so a message taken from the mailbox
// survives until it is delivered, and submitted with the held messages
// (kick), which wakes a sleeping child past its parent's width cap. Mail a
// sleeping child's refused wake keeps stays in the record, and each of its
// senders is told once per claim (Options.WakeRefused). It runs in the
// loop.
func (c *conv) mailChanged() {
	if c.boardReplace.Load() != nil {
		// Guarded predecessor: requeue the wake. The loop masks mailC
		// while the guard is held, so the token stays queued until
		// release re-enables it.
		c.signalMail()
		return
	}
	if c.closedMirror.Load() || c.hiddenMirror.Load() || c.migrationHold.Load() || c.r.opts.Mail == nil {
		if c.mailDebounce.bypass {
			c.stopMailDebounce()
		}
		return
	}
	hold, waiting := c.holdChildMail()
	if hold {
		return
	}
	rec := c.record()
	relation := func(sender string) string { return c.r.mailRelation(rec, sender) }
	var mail []ClaimedMail
	var err error
	var recheckParent bool
	if rec.Lead {
		c.stopMailDebounce()
		// The claim and the check that the session is still the daemon's
		// are one step: a terminal login that takes the row waits for the
		// lock, and what was claimed before it goes back to the mailbox
		// (release).
		drain := c.r.opts.Mail.Drain
		releaseOrder := func() {}
		if ordered, ok := c.r.opts.Mail.(interface {
			DrainRingOrdered(string, string, func(string) string) ([]ClaimedMail, error)
		}); ok {
			// Ordering must precede the row flock. DrainRingOrdered joins
			// this fence without recursively acquiring it during append.
			releaseOrder = wslive.LockRingOrder(wslive.RingDir(c.live.dir))
			if err := wslive.FlushRingRetry(wslive.RingDir(c.live.dir)); err != nil {
				releaseOrder()
				return
			}
			drain = ordered.DrainRingOrdered
		}
		unlock, ok := c.lockRow()
		if !ok {
			releaseOrder()
			return
		}
		mail, err = drain(rec.Root, rec.WSKey, relation)
		unlock()
		releaseOrder()
	} else {
		// Hand off the debounce before disarming it. A drain with no known
		// mail counts only if an unchecked signal exists or arrives during it.
		c.mu.Lock()
		c.mailDraining, c.mailClaimed = true, waiting
		signal := c.mailSignal.Load()
		c.mu.Unlock()
		c.stopMailDebounce()

		// A child's row is never a terminal's: its claim touches no file.
		mail, err = c.r.opts.Mail.Drain(rec.Root, rec.WSKey, relation)
		c.mu.Lock()
		c.mailDraining, c.mailClaimed = false, len(mail) != 0
		if err == nil {
			c.mailChecked = signal
			recheckParent, c.mailObserved = c.mailObserved, false
		}
		c.mu.Unlock()
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: mailbox: %v\n", rec.ReplyID, err)
	}
	// A successful empty drain proves a transient peek failure or stale watch
	// signal no longer represents pending worker mail. Revalidate a hold the
	// failed peek or signal published so a resident parent can settle again.
	if err == nil && len(mail) == 0 && !rec.Lead {
		c.mu.Lock()
		refresh := c.holding || c.pendingDuringTurn
		c.mu.Unlock()
		if refresh && c.refreshHolding() {
			c.watched()
		} else if recheckParent {
			// The parent alone may have seen an unpeekable watch signal.
			c.r.releaseParent(rec.ReplyID)
		}
	}
	if len(mail) > 0 {
		c.stopIdleCompactionNudgeTimer()
	}
	if !rec.Lead && !rec.isBoardSidecar() {
		// Record the parent's assignment at claim time, before any steer or
		// hold, so every delivery exit (steer, kick, <held-mail>) and
		// commitMailSteers' snapshot carry it into the next compaction's
		// <task>. Advisory: a failed write stays dirty and never blocks
		// delivery. The relation reads the pre-drain snapshot outside c.mu.
		if text := parentMailInstruction(mail, relation); text != "" {
			_ = c.update(func(rec *Record) { recordWorkerMailInstruction(rec, text) })
		}
	}
	// A conversation whose checkout was released steers nothing into a
	// turn that outlived the release. Its release state was settled when it
	// was loaded, so a claim made before the first holder scan knows it too.
	released := c.released()
	if released == "" && !c.companionHold.Load() && !c.mailDebounce.noKick {
		c.steerQueuedMail()
	}
	// Do not overtake a refused or queued prefix. A fresh claim stages
	// all its messages before the first write, just like a restored FIFO.
	sent := 0
	if released == "" && !c.companionHold.Load() && len(c.rec.Mail) == 0 && len(mail) > 0 {
		sent = c.steerMailBatch(mail, nil)
	}
	var held []string
	for _, m := range mail[sent:] {
		held = append(held, m.Text)
		c.holdSender(m.Sender)
	}
	if len(held) > 0 {
		c.update(func(rec *Record) {
			rec.Mail = append(rec.Mail, held...)
			if rec.Parent != nil {
				// Any mail resets a spawned child's waiting expiry; a
				// steered one rides a turn, whose settle resets it.
				rec.LastActiveAt = c.r.opts.Now().UTC().Format(time.RFC3339)
			}
		})
	}
	if c.companionHold.Load() {
		return // Claims remain durable; no steer, wake or recovery of the source.
	}
	if len(mail) > 0 {
		if !rec.Lead {
			// Every message has now been steered or published in rec.Mail.
			c.mu.Lock()
			c.mailClaimed = false
			c.mu.Unlock()
		}
		// The claim changed the session's mail history and held count. A
		// turn that runs submits nothing now, so nothing else would tell
		// the page.
		c.r.notify(rec.ReplyID, rec.Root)
	}
	if len(mail) > 0 {
		if c.treeBarrier.Load() > 0 {
			// Claimed while a tree stop bars this conversation: seal
			// the claim as fresh-barrier mail for the release wake
			// instead of clearing the latch mid-cascade. The claimed
			// mail stays in the record; the kick below starts nothing
			// while barred.
			fresh := c.mailSignal.Load()
			c.treeMailFreshSeq.Store(fresh)
			if c.treeBarrier.Load() == 0 && fresh > c.treeWakeMailSignal.Load() {
				// The release raced this claim: its wake may already
				// have evaluated treeWakeDue before the seal landed.
				// Only mail signaled after the latch is the fresh wake
				// that clears it here; older mail stays residual behind
				// the latch for the next genuine wake.
				c.treeWakeLatched.Store(false)
			}
		} else if c.treeWakeFreshMail() {
			// Mail signaled after a tree stop latched this conversation is
			// the fresh wake the stop preserves resumability for; mail
			// claimed here that signaled before the latch stays held
			// behind it (kick below then starts nothing).
			c.treeWakeLatched.Store(false)
		}
	}
	if (len(mail) > 0 || len(c.rec.Mail) > 0) && c.hasQuotaContinuation() {
		c.cancelQuotaContinuation(false)
	}
	// Mail claimed earlier and not yet delivered (a start that failed, a
	// daemon that ended) goes with it: nothing else would submit it.
	if len(c.rec.Mail) > 0 && !c.mailDebounce.noKick {
		c.kick()
	}
	if released == "" {
		// A release that landed after the snapshot refused a steer above
		// (admitInput); its senders are told too.
		released = c.released()
	}
	if released != "" {
		// Told whether or not the kick reached a start: a running turn, or
		// a start deferred past the first holder scan, defers the kick, and
		// the refusal does not wait for it.
		c.tellHeldSenders(released, checkoutReleasedRefusal(released).Error())
	} else if len(held) > 0 {
		c.tellRefusedWake()
	}
}

// tellRefusedWake tells each sender of held mail, claimed for a sleeping
// child whose wake admission refused, that its mail waits
// (Options.WakeRefused). It runs in the loop.
func (c *conv) tellRefusedWake() {
	c.mu.Lock()
	refused, reason, checkout := c.wakeRefused, c.lastErr, c.releasedCheckout
	c.mu.Unlock()
	if !refused {
		return
	}
	c.tellHeldSenders(checkout, reason)
}

// holdSender records the sender of one pending message. It runs in the loop.
func (c *conv) holdSender(sender string) {
	// Anonymous mail occupies a position too, even after a restart.
	c.heldSenders = append(c.heldSenders, sender)
}

// tellHeldSenders tells each sender of held mail not yet told, once, that
// conversation c refused its start (checkout set: by that checkout's
// release). It runs in the loop.
func (c *conv) tellHeldSenders(checkout, reason string) {
	senders := c.heldSenders
	c.heldSenders = nil
	if len(senders) == 0 {
		return
	}
	dead := c.r.deadBindingRefusal(c.record(), checkout)
	seen := make(map[string]bool)
	for _, sender := range senders {
		if sender == "" {
			continue
		}
		if dead != nil {
			c.r.tellUndeliverable(sender, c.rec.ReplyID, dead)
		} else if !seen[sender] {
			c.r.tellRefused(sender, c.rec.ReplyID, checkout, reason)
			seen[sender] = true
		}
	}
}

// steersMail reports whether a mail claimed now reaches the running turn
// as a steer rather than waiting for the next turn: a turn runs that
// takes a message mid-turn, and the harness's catalog profile, when it has
// one and reported, does not grade steer unsupported. The transport
// selects acknowledged delivery when available, otherwise plain stdin.
func (c *conv) steersMail() bool {
	if c.degenerationTeardownActive() || c.piEffortTeardownActive() || c.deferRecordPersist || !c.turn || c.proc == nil || c.replaying || c.wrapHold || c.closedMirror.Load() || c.hiddenMirror.Load() || c.compactPending != nil || c.compacting || c.compactCommand || c.frozenCut() || c.unansweredSavePending || c.turnAlarmCheckOnly {
		return false
	}
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	if caps != nil && !caps.Allows(ItemSteer) {
		return false
	}
	ctl := controlsFor(c.proc)
	if c.holdsSteer(ctl) {
		return false
	}
	st, _ := ctl.steerTransport(c.rec.Lead)
	return st != nil
}

// steerMail steers one claimed mail into the running turn when the session
// takes it now (steersMail), and reports whether it did; a failed steer
// leaves it for the next turn. The steer is a submission of its own, so it
// carries the legend of its own sender (mailLegend). It runs in the loop.
func (c *conv) steerMail(m ClaimedMail) bool {
	return c.steerMailBatch([]ClaimedMail{m}, nil) == 1
}

// mailLegend is texts as one submission of claimed mail carries them, with
// the sender legend Options.MailLegend places; texts itself without one.
// senders are Drain's sender reply-ids, nil for a turn's held texts and
// reports. The ordinary queue always keeps raw text. The unanswered
// journal retains the submitted legend for continuation.
func (c *conv) mailLegend(texts, senders []string) []string {
	if len(texts) == 0 || c.r.opts.MailLegend == nil {
		return texts
	}
	if out := c.r.opts.MailLegend(c.rec.Root, texts, senders); len(out) == len(texts) {
		return out
	}
	return texts
}

// inboxChanged takes the inbox's interrupt requests and submits the held
// messages, starting the process when needed (kick). It runs in the loop.
func (c *conv) inboxChanged() {
	if c.companionHold.Load() {
		c.refreshHeld()
		return
	}
	if c.boardRoute.Load() != nil {
		c.signalInbox()
		return
	}
	if c.boardReplace.Load() != nil {
		// Guarded predecessor: requeue the wake (see mailChanged).
		c.signalInbox()
		return
	}
	c.refreshHeld()
	c.cutoverInstructionGone()
	c.mu.Lock()
	held := c.held
	c.mu.Unlock()
	if held > 0 {
		c.stopIdleCompactionNudgeTimer()
	}
	if c.modelWaitBackoffC != nil && held > 0 {
		c.cancelModelWaitBackoff()
	}
	if !c.quotaInjecting && held > 0 && c.hasQuotaContinuation() {
		c.cancelQuotaContinuation(false)
	}
	c.checkInterrupt()
	if c.degenerationTeardownActive() || c.piEffortTeardownActive() {
		return // incoming input remains held until this recovery settles
	}
	if c.r.checkStoredHarness(c.record().Backend) == nil {
		c.steer()
		// An MCP call's end signals the inbox: a milestone that call held goes now.
		c.steerDeferredMilestone()
	}
	c.kick()
	if c.refreshHolding() {
		c.watched()
	}
}

// inboxMutated wakes readers only after an actual inbox mutation.
func (c *conv) inboxMutated(n int) {
	if n == 0 {
		return
	}
	if slot, ok := c.live.currentSlot().(wsdashboard.InboxMutationSlot); ok {
		slot.InboxMutated()
	} else {
		c.r.notify(c.rec.ReplyID, c.rec.Root)
	}
}

// kick submits the next turn when no turn runs, starting the process first
// when there is none. A failed start leaves everything held.
//
// The turn is taken from the drained inbox, in order, behind what earlier
// drains queued (Record.Queued): the messages up to the first slash command
// are joined into one turn with a lead's claimed mail, and a command at the
// front runs alone, as its bare typed line, so the harness runs it as a
// command. What follows the turn's part stays queued for the turns after
// it, which each turn end submits; mail waits for the next message turn, or
// goes alone once nothing is queued.
func (c *conv) canKick() bool {
	if c.companionHold.Load() {
		return false
	}
	// A tree-stopped conversation resumes only on a fresh message or
	// post-latch mail (both clear the latch before signaling): residual
	// inbox entries, exec notices and child reports stay held.
	if c.treeWakeLatched.Load() && c.proc == nil {
		return false
	}
	// A tree-stop barrier bars processless starts for the whole cascade,
	// including genuine input admitted (and marked fresh) meanwhile: it
	// waits in the inbox for the barrier-release wake. A running process
	// is unaffected; the cascade retires it in its loop. The deferred
	// mark owes a release re-signal when no latch owns this
	// conversation (e.g. a transient safe-only fence over a sleeping
	// child whose retirement never latches it).
	if c.treeBarrier.Load() > 0 && c.proc == nil {
		c.deferTreeWake()
		return false
	}
	if c.degenerationTeardownActive() || c.piEffortTeardownActive() || c.boardReplace.Load() != nil || c.boardRoute.Load() != nil || c.pendingSettlement != nil || (c.rec.CloseAfterReport && !c.rec.TurnOpen && c.rec.LastTurn != nil) {
		return false
	}
	if c.r.checkStoredHarness(c.record().Backend) != nil {
		return false
	}
	if c.proc == nil && !c.r.publicationReady() {
		return false
	}
	// After BeginShutdown no processless start is admitted: its input waits
	// for the next daemon. A live process keeps taking turns.
	if c.proc == nil && c.r.stopping.Load() {
		return false
	}
	// Send stamps c.rec.Sends/LastActiveAt from outside the loop under mu, so
	// the loop reads the record through a copy taken under mu.
	rec := c.record()
	durable := c.r.durableProcess(rec.Backend)
	if durable && (c.r.durableStopping.Load() || !c.r.startupReady() || c.r.exec.deferred.Load() && !c.r.exec.bound.Load()) {
		return false
	}
	// A processless cutover session waits for BindExecJobs, which signals
	// every inbox: its start would be refused (errExecNotBound).
	if c.proc == nil && (c.execNotBound(rec) != nil || c.degenerationFenced) {
		return false
	}
	return !c.closedMirror.Load() && !c.hiddenMirror.Load() && !c.migrationHold.Load() && !c.quitting && !c.turn && !c.replaying &&
		(len(c.steered) == 0 || c.hasSessionRecoveryResume() || durable && rec.DurableTurn != nil) && c.leverC == nil &&
		!(c.r.opts.Holders != nil && !c.r.scanDone())
}

// hasPendingKick reports from in-memory state whether a processless
// conversation has queued work waiting to kick once serving opens.
func (c *conv) hasPendingKick() bool {
	c.mu.Lock()
	held := c.held
	c.mu.Unlock()
	return c.boardRoute.Load() != nil || c.boardReplace.Load() != nil || held > 0 || len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 || len(c.rec.Reports) > 0 && !c.reportsParked() ||
		c.rec.DurableTurn != nil || c.compactCutResume && c.compactPending != nil || c.kickDeferred.Load() || c.quotaPendingFire ||
		(c.compactResume && c.compactNote != "") || c.hasSessionRecoveryResume() && !c.sessionRecoveryFailed ||
		c.compactPending != nil && (c.compactPending.triggerPath == retiredSummaryTriggerPath || c.compactPending.retiredSummary)
}

// deferKickIfUnpublished defers a processless start kick until
// StartForPublication's serving channel closes. Storing kickDeferred before
// re-checking publicationReady prevents a missed wakeup when close(serving) +
// kickAfterServing runs between the first check and the store.
func (c *conv) deferKickIfUnpublished() bool {
	if c.r.publicationReady() {
		return false
	}
	if hook := c.r.onDeferKick; hook != nil {
		hook()
	}
	c.kickDeferred.Store(true)
	if c.r.publicationReady() {
		c.kickDeferred.Store(false)
		return false
	}
	return true
}

func (c *conv) kick() {
	if c.companionHold.Load() {
		return
	}
	if c.boardReplace.Load() != nil {
		// Guarded predecessor: requeue the wake (see mailChanged).
		c.signalInbox()
		return
	}
	if c.workflowModeStagedStamp != nil {
		// A deferred workflow-mode rotation owns the replacement
		// process until its checked stamp publication lands: no
		// input may dispatch to it under the still-unpublished
		// stamp. Requeue the wake so held work redispatches after
		// settlement (publication, or retire-and-restore on failure).
		c.signalInbox()
		return
	}
	if c.degenerationTeardownActive() || c.piEffortTeardownActive() {
		return
	}
	if c.pendingSettlement != nil {
		// The loop leaves this coalesced signal queued until commit.
		c.signalInbox()
		return
	}
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		c.setStatus(func() { c.lastErr = err.Error() })
		return
	}
	if err := c.applyGrantLaunch(); err != nil {
		c.refuseStart(&admissionRefusal{reason: err.Error()})
		return
	}
	if c.proc == nil && c.deferKickIfUnpublished() {
		return
	}
	if !c.canKick() {
		return
	}
	if c.kickSessionRecovery() {
		return
	}
	if c.rec.DurableTurn != nil && c.r.durableProcess(c.rec.Backend) {
		if c.owned.isPersistent() || c.recoveringBoardSidecar {
			c.settleOrRetry(TurnInterrupted, "whiteboard executor interrupted", c.rec.TurnMark)
			return
		}
		c.resumeDurableTurn()
		return
	}
	if c.quotaPendingFire && !c.compacting && !c.compactCommand && c.quotaContinuationTimedOut() {
		return
	}
	// A released binding gets no compaction command, continuation or restore
	// turn: kickInput refuses whatever input waits instead.
	if c.released() == "" && c.compactIdle() {
		return
	}
	c.kickInput()
}

func (c *conv) kickCompactionNudge() {
	if c.compactionNudgeReady() {
		c.kick()
	}
}

// refuseStart records a refused start (an admission refusal, or a release
// of the conversation's checkout): the input stays for a later admitted
// start, and the conversation counts as asleep. It runs in the loop.
func (c *conv) refuseStart(refused *admissionRefusal) {
	c.setStatus(func() {
		c.lastErr, c.wakeRefused = refused.Error(), true
		if refused.checkout != "" {
			c.releasedCheckout = refused.checkout
		}
	})
	c.refreshHolding()
	fmt.Fprintf(c.r.opts.Log, "agent %s: start: %v\n", c.rec.ReplyID, refused)
	c.live.writeSnapshot()
	c.r.notify(c.rec.ReplyID, c.rec.Root)
	c.watched()
	// Persist the input's coverage so crash recovery cannot expire it as
	// quiet.
	c.flushRecord()
	// The senders of mail held since its claim hear the refusal now, also
	// when the claim's own kick was deferred (the first holder scan).
	c.tellHeldSenders(refused.checkout, refused.Error())
	// Admission can change after delivery checked it. Do not leave the
	// caller waiting or replay its failed request on a later wake.
	if c.owned.isPersistent() && !c.rec.TurnOpen && !c.turn && c.pendingSettlement == nil {
		c.settleOrRetry(TurnFailed, refused.Error(), c.owned.persistent.inputMark)
	}
}

// voidCancelled counts the sends no drain took as voided when kick finds
// nothing to send with no turn running: every send a drain took went in a
// turn, so one the inbox no longer holds was cancelled from the page, and
// no turn will ever cover it. A conversation parent whose child lost
// unsettled work is notified via notifyAbnormalExit. It runs in the loop.
func (c *conv) voidCancelled() {
	c.mu.Lock()
	held, err := wsinbox.Held(c.inbox)
	previous := max(c.voided, c.settled.mark)
	grew := err == nil && len(held) == 0 && c.sends > previous
	if grew {
		c.voided = c.sends
		c.syncHeldSnapshotLocked(held)
		clear(c.deliverySenders)
		c.syncStateLocked()
	}
	c.mu.Unlock()
	if grew {
		if c.owned.isPersistent() && !c.rec.TurnOpen && !c.turn {
			p := c.owned.persistent
			if p.inputName != "" && p.inputMark > previous && p.inputMark <= c.voided {
				c.settleOrRetry(TurnInterrupted, "cancelled", p.inputMark)
				return
			}
		}
		c.notifyAbnormalExit("cancelled")
	}
}

// nextTurn splits queue at its first slash command: a command at the front
// is the turn (cmd), else the texts before the first command are (inputs).
// rest is what waits for the turns after it; nil when nothing does.
func nextTurn(queue []QueuedInput) (cmd *wsinbox.Command, inputs []QueuedInput, rest []QueuedInput) {
	n := 0
	if len(queue) > 0 && queue[0].Command != nil {
		cmd, n = queue[0].Command, 1
	} else {
		for n < len(queue) && queue[n].Command == nil {
			inputs = append(inputs, queue[n])
			n++
		}
	}
	if n < len(queue) {
		rest = slices.Clone(queue[n:])
	}
	return cmd, inputs, rest
}

// A startup slot rotation holds input in the ordinary queue while the pool
// runs. Completion's kick retries delivery only after the new holder exists.
// The callback runs in the loop: every pendingRotation.finish that runs
// callbacks does so inside the conversation's loop.
func (c *conv) holdPendingProcessStart(err error) bool {
	if rotationPending(err) == nil {
		return false
	}
	afterRotation(err, func(err error) error {
		if err != nil {
			var refused *admissionRefusal
			if errors.As(err, &refused) {
				c.refuseStart(refused)
				if dead := c.r.deadBindingRefusal(c.record(), refused.checkout); dead != nil {
					c.closeDeadAfterRefusal(dead)
				}
			} else {
				c.setStatus(func() { c.lastErr, c.wakeRefused = err.Error(), false })
				c.live.writeSnapshot()
				c.r.notify(c.rec.ReplyID, c.rec.Root)
				c.settleOrRetry(TurnFailed, err.Error(), c.sendCount())
				// As kickInput's start failure: after the settlement, so the
				// startup scan's kick does not start this attempt again.
				c.markFailedStart()
			}
		}
		return err
	})
	return true
}
