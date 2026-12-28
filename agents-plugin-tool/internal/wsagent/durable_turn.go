package wsagent

import (
	"errors"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// ackInboxClaims retires the previous claim batch before a new commit
// replaces its acknowledgement list. A failed move keeps that list durable.
func (c *conv) ackInboxClaims() error {
	if c.inboxClaimsAcked {
		return nil
	}
	if err := wsinbox.AcknowledgeClaims(c.inbox, c.rec.DurableInboxClaims); err != nil {
		return err
	}
	c.inboxClaimsAcked = true
	return nil
}

func (c *conv) commitInboxClaims(recs []wsinbox.Record, queue []QueuedInput, covered uint64) error {
	names := make([]string, 0, len(recs))
	for _, rec := range recs {
		names = append(names, rec.Name)
	}
	if err := c.commitDurableRecord(func(rec *Record) {
		rec.Queued, rec.Drained = queue, covered
		rec.DurableInboxClaims = names
	}, func() {
		c.drained, c.inboxClaimsAcked = covered, false
	}); err != nil {
		return err
	}
	return c.ackInboxClaims()
}

func orderInboxClaims(records []wsinbox.Record) {
	slices.SortStableFunc(records, compareInboxClaims)
}

func compareInboxClaims(a, b wsinbox.Record) int {
	if a.Entry.Steer != b.Entry.Steer {
		if a.Entry.Steer {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Name, b.Name)
}

type durableTurnProcess interface {
	submitTurn(id, text string, steers []durableSteer, interactive bool) error
}

// admitDurableTurn commits the prepared model input with the inbox coverage.
// A failed submit leaves that same input available to a successor. It runs
// under admitInput, which orders the commit and submit against release.
func (c *conv) admitDurableTurn(text string, rest []QueuedInput, mark uint64, startedAt int64, mail, reports, settleHeld, interactive bool) (bool, error) {
	_ = settleHeld
	var mails []string
	if mail {
		mails = slices.Clone(c.record().Mail)
	}
	return c.admitDurableInput(continuationInput{text: text, mail: mails}, rest, mark, startedAt, reports, interactive, false)
}

// admitDurableTurnIdleNudge admits an idle compaction nudge so its fired
// marker commits in the same Record transaction as the DurableTurn: the
// explicit idle admission never commits without the accompanying fired
// epoch (the current effective window at stage time). A committed input
// consumes the window even when submission fails; retries resubmit the
// same input.
func (c *conv) admitDurableTurnIdleNudge(text string, rest []QueuedInput, mark uint64, startedAt int64) (bool, error) {
	return c.admitDurableInput(continuationInput{text: text}, rest, mark, startedAt, false, false, true)
}

// Admit the rendered input and retire exactly its captured owners in one
// transaction. A cut already has a stable request ID before the first attempt.
func (c *conv) admitDurableInput(captured continuationInput, rest []QueuedInput, mark uint64, startedAt int64, reports, interactive, idleNudge bool) (bool, error) {
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		return false, err
	}
	release, err := c.r.admitDurableTransition()
	if err != nil {
		return false, err
	}
	defer release()
	input := &durableTurnInput{Text: captured.text, Operator: interactive}
	if captured.journal != nil {
		input.ID = captured.journal.RequestID
	} else {
		input.ID = newReportID()
	}
	if hooks, ok := c.r.opts.RemoteMail.(DurableRemoteMailHooks); ok {
		var texts []string
		texts = append(texts, captured.mail...)
		if reports {
			texts = append(texts, c.rec.Reports...)
		}
		if err := hooks.StageMail(c.rec.ReplyID, input.ID, texts); err != nil {
			c.durableTurnError("stage remote input attribution", err)
		}
	}
	stage := func(rec *Record) {
		if idleNudge {
			rec.IdleNudgeFiredEpoch = rec.CompactionEpoch + 1
		}
		var staged []string
		if captured.journal == nil {
			staged = consumedStagedIDs(rec.Queued, rest)
		}
		if reports {
			staged = append(staged, rec.takeReports()...)
		}
		input.stagedIDs = newStagedIDList(staged)
		rec.DurableTurn, rec.DurableInboxClaims = input, nil
		if c.owned.isPersistent() {
			// The live owner alone may submit this request. Keep the normal
			// journal identity for settlement without a replayable command.
			notice := *input
			notice.Text = boardSidecarDispatchNotice
			rec.DurableTurn = &notice
		}
		if captured.journal == nil {
			rec.Queued = rest
		}
		rec.Drained, rec.TurnMark, rec.Voided = c.drained, mark, c.voided
		prevLastTurnStartedAt := rec.LastTurnStartedAt
		c.setPromptBoundary(rec, startedAt, true)
		if idleNudge {
			// An idle compaction advisory is internal, not a genuine wakeup.
			rec.LastTurnStartedAt = prevLastTurnStartedAt
		}
		rec.checkpointBoardInputs(boardDeliveryIDs(c.wbInputs))
		captured.consume(rec)
	}
	committed, err := c.commitDurableRecordIf(func() bool {
		return captured.current(&c.rec)
	}, stage, func() {
		c.holding, c.holdingShell = false, false
		c.trimHeldSenders()
	})
	if err == nil && !committed {
		err = errContinuationChanged
	}
	if err != nil {
		if hooks, ok := c.r.opts.RemoteMail.(DurableRemoteMailHooks); ok {
			_ = hooks.DiscardInput(c.rec.ReplyID, input.ID)
		}
		return false, err
	}
	if reports {
		c.parkedReports = 0
	}
	return true, c.submitDurableTurn(input)
}

// compactDurableContinue admits a requested, separate continuation through
// the same journal as every other prompt. A cut's continuation supersedes
// the unfinished result atomically, leaving ordinary inputs queued.
func (c *conv) compactDurableContinue() bool {
	if !c.continuationClaimsReady() {
		return true
	}
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		c.setStatus(func() { c.lastErr = err.Error() })
		return false
	}
	c.turnDaemonInternal = true
	c.compactResume = false
	if err := c.ackInboxClaims(); err != nil {
		c.durableTurnError("acknowledge queued input", err)
		return c.retryCutContinuation()
	}
	input := c.continuationInput()
	start := c.r.opts.Now()
	c.markIdleCompactionContinuationTurn()
	var committed bool
	defer func() {
		if !committed {
			c.idleNudge.continuationTurn = false
		}
	}()
	err := c.sendStandalonePrompt(true, func() error {
		var err error
		committed, err = c.admitDurableInput(input, c.rec.Queued, c.rec.TurnMark, start.UnixMilli(), false, false, false)
		return err
	})
	if checkout, ok := releasedInput(err); ok {
		c.dropReleasedInput("continuation after compaction", checkout)
		return false
	}
	if errors.Is(err, errDurableStopping) {
		c.compactResume = true
		return true
	}
	if committed {
		c.restartDenialCarried(input.denial)
		c.compactCutResume = false
		c.acceptPendingCompactionNote() // the committed journal retains the exact rendered input for retry
		c.clearRestoreID()
		c.compactNote = "" // delivery is acknowledged by submitDurableTurn, including retries
		c.compactNoteStatic = ""
		c.compactInternalTurn, c.compactResumeInternal = false, false
	}
	if err != nil {
		c.durableTurnError("continue after compaction", err)
		if committed {
			c.retryDurableTurn()
		}
		return committed || c.retryCutContinuation()
	}
	// submitDurableTurn already set c.turn; beginTurn would skip this event.
	c.apply(wslive.Event{Kind: wslive.KindTurnStart})
	return true
}

func (c *conv) submitDurableTurn(input *durableTurnInput) error {
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		return err
	}
	p, ok := c.proc.(durableTurnProcess)
	if !ok {
		return errors.New("the backend does not accept durable turn input")
	}
	c.onIdleCompactionTurnBegin()
	c.stopIdle()
	c.stopBgGrace()
	c.turnMark, c.reply = c.rec.TurnMark, ""
	c.snapshotBoardRevision()
	c.prepareTurnGen()
	c.setStatus(func() { c.turn, c.lastErr, c.holding, c.holdingShell = true, "", false, false })
	c.syncAwake()
	if err := p.submitTurn(input.ID, input.Text, c.rec.DurableSteers, input.Operator); err != nil {
		c.setStatus(func() { c.turn = false })
		return err
	}
	// Admission can commit before submission fails. A durable retry reaches
	// this same acceptance boundary with the captured input and callback.
	c.acceptPendingNote()
	c.noteStagedAccepted(input.stagedIDs.list()) // the caller flushes outside inputMu
	if hooks, ok := c.r.opts.RemoteMail.(DurableRemoteMailHooks); ok {
		if err := hooks.SubmittedInput(c.rec.ReplyID, input.ID); err != nil {
			// Model input is already accepted. Do not turn an observer failure into
			// a resubmission; replay can restore the attribution independently.
			c.durableTurnError("record remote input acceptance", err)
		}
	}
	return nil
}

func (c *conv) resumeDurableTurn() {
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		c.setStatus(func() { c.lastErr = err.Error() })
		return
	}
	if checkout := c.released(); checkout != "" {
		c.refuseStart(checkoutReleasedRefusal(checkout))
		return
	}
	if c.rec.BoardSidecarActive != nil {
		c.restoreBoardInputs()
	}
	if c.proc == nil {
		if err := c.startProcess(); err != nil {
			if errors.Is(err, errDurableStopping) {
				return
			}
			var refused *admissionRefusal
			if errors.As(err, &refused) {
				c.refuseStart(refused)
			} else {
				c.durableTurnError("restore the durable process", err)
			}
			return
		}
		c.setStatus(func() { c.wakeRefused = false })
	}
	if _, ok := c.proc.(durableSteerProcess); ok {
		// Include any interrupted steering claims in the resumed turn's
		// durable input, before starting the model loop again.
		c.steerDurableInbox(nil)
	}
	var err error
	refused := c.admitInput(func() {
		var release func()
		release, err = c.r.admitDurableTransition()
		if err != nil {
			return
		}
		defer release()
		err = c.submitDurableTurn(c.rec.DurableTurn)
	})
	c.flushStaged()
	if refused != "" {
		c.refuseStart(checkoutReleasedRefusal(refused))
		c.armIdle()
		return
	}
	if errors.Is(err, errDurableStopping) {
		return
	}
	if err != nil {
		c.durableTurnError("resume durable turn", err)
		c.stopProcess("")
		c.retryDurableTurn()
		return
	}
	c.apply(wslive.Event{Kind: wslive.KindTurnStart})
	c.notifyLeadBusy()
	c.started()
}

func (c *conv) retryDurableTurn() {
	if input := c.rec.DurableTurn; input != nil && !c.closedMirror.Load() && !c.quitting && c.durableRetried != input.ID {
		c.durableRetried = input.ID
		c.signalInbox()
	}
}

func (c *conv) durableTurnError(action string, err error) {
	c.setStatus(func() { c.lastErr = action + ": " + err.Error() })
	c.live.writeSnapshot()
	c.r.notify(c.rec.ReplyID, c.rec.Root)
}
