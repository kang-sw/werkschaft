package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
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
	// A conversation whose checkout was released steers nothing into a
	// turn that outlived the release. Its release state was settled when it
	// was loaded, so a claim made before the first holder scan knows it too.
	released := c.released()
	if released == "" && !c.mailDebounce.noKick {
		c.steerQueuedMail()
	}
	// Do not overtake a refused or queued prefix. A fresh claim stages
	// all its messages before the first write, just like a restored FIFO.
	sent := 0
	if released == "" && len(c.rec.Mail) == 0 && len(mail) > 0 {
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
		(len(c.steered) == 0 || durable && rec.DurableTurn != nil) && c.leverC == nil &&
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
		(c.compactResume && c.compactNote != "") ||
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

func (c *conv) kickInput() {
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
		if c.rec.isBoardSidecar() && boardSidecarNotice(rec.Entry.Text()) &&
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
			queue = append(queue, QueuedInput{Command: &cmd, After: from, Operator: operator, InboxClaims: claims, inboxIDs: []string{rec.ID()}})
		} else if text := strings.TrimSpace(rec.Entry.Text()); text != "" {
			_, exec := rec.Entry.ExecNotice()
			queue = append(queue, QueuedInput{Text: text, After: from, Operator: operator, Exec: exec, SystemNotice: rec.Entry.SystemNotice, inboxIDs: []string{rec.ID()}, WhiteboardFirst: rec.Entry.WhiteboardFirst, User: c.rec.Lead && userOriginEntry(rec.Entry), InboxClaims: claims})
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
	// The sticky whiteboard-only state this turn's user input leaves; a turn
	// woken by mail, reports or a notice keeps it as it was.
	whiteboard := c.setWhiteboardOnly(whiteboardOnlyAfter(c.rec.WhiteboardOnly, inputs))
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
			c.passiveTook = nil
			if ordinary {
				text = c.turnInput(text, whiteboard)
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
		// The admitted turn is a keep-awake member before its send is
		// tried; a failed send clears turn below, and the loop step's sync
		// drops it. A refused input never sets turn, so it never joins.
		c.syncAwake()
		c.passiveTook = nil
		if cmd == nil {
			err = c.sendNativePrompt(c.turnInput(strings.Join(append(append(slices.Clone(parts), sentReports...), submitted...), "\n\n"), whiteboard))
		} else if text, ok := c.playbookTurn(*cmd); ok {
			// The runner expands a playbook command itself: the harness
			// has no such command, and the turn carries the playbook's
			// body.
			ordinary = true
			err = c.sendNativePrompt(c.turnInput(text, whiteboard))
		} else {
			err = c.runCommand(*cmd)
		}
	})
	// A failed send never started this interaction. A committed durable
	// turn, on the other hand, delivers the same input on retry.
	if !committed && (refusedBy != "" || err != nil) && c.wbWarning != previousWarning {
		c.mu.Lock()
		c.wbInputs, c.wbWarning = previousInputs, previousWarning
		c.mu.Unlock()
	}
	c.companionLiveSettled(refusedBy == "" && (err == nil || committed))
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
				rec.Reports = nil
				c.parkedReports = 0
			}
			c.setPromptBoundary(rec, startedAt, true)
			if ordinary {
				rec.PendingCompaction, rec.UnansweredInputs = nil, nil
			}
			recordWorkerInstruction(rec, workerInstruction)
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
			rec.TurnStartSeq = max(c.seq, c.lineOpen)
			rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
			if len(mail) > 0 {
				rec.Mail = nil
			}
			if len(reports) > 0 {
				rec.Reports = nil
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
		})
	}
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
			}
		}
		return err
	})
	return true
}
