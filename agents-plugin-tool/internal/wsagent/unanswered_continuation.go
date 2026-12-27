package wsagent

import (
	"errors"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

// Capture before rendering. Restore hooks can append mail. The immutable
// journal owns already accepted inputs, while only the ordinary mail prefix
// still needs remote attribution. Queued waits for its own next turn.
type continuationInput struct {
	journal *unansweredJournal
	mail    []string
	text    string
	// denial marks that text carries the restart notice.
	denial bool
}

func (c *conv) continuationInput() continuationInput {
	rec := c.record()
	input := continuationInput{mail: slices.Clone(rec.Mail)}
	if rec.matchesUnanswered() {
		input.journal = rec.UnansweredInputs
	}
	note := c.renderPendingNote(c.compactNote)
	held := c.mailLegend(slices.Clone(input.mail), nil)
	if j := input.journal; j != nil {
		// Project only historical evidence. Projection over live inputs can
		// collapse distinct deliveries with identical bodies or mail stamps.
		parts := []string{strings.TrimSpace(new(wscompact.MailProjection).Project(note))}
		for _, in := range j.Entries[:j.pendingStart()] {
			if len(in.Queued) != 0 {
				parts = append(parts, queuedInputTexts(in.Queued)...)
				continue
			}
			// Text carries the sender legend frozen at submission, without
			// the original turn's ambient or passive directives.
			text := in.Text
			if text == "" {
				text = in.Mail
			}
			parts = append(parts, continuationMail([]string{text}))
		}
		if len(held) > 0 {
			parts = append(parts, continuationMail(held))
		}
		note = strings.Join(parts, "\n\n")
	} else {
		if len(held) > 0 {
			note = insertBeforeRestoreClose(note, continuationMail(held))
		}
		note = new(wscompact.MailProjection).Project(note)
	}
	c.measurePendingCompactionNote(c.compactNote, note)
	input.text = strings.TrimSpace(note) + "\n\nContinue the work that was pending."
	if c.rec.Lead {
		input.text = c.appendAmbient(input.text, c.rec.WhiteboardOnly)
	} else {
		input.text += "\n\n" + wscompact.WorkerConvergenceDirective(c.compactTurnRotations, compactTurnRotationCap)
		input.text, input.denial = c.continuationDenial(input.text)
	}
	return input
}

// Unlike the bounded evidence preview this is the actual delivery.
func continuationMail(texts []string) string {
	return "<held-mail>\n" + wscompact.EscapeFramingCloseTags(strings.Join(texts, "\n\n")) + "\n</held-mail>"
}

// A frozen prefix cannot grow. Rebinding can replace its journal header,
// so check the request, turn and ordered identities, never payload equality.
func (input continuationInput) current(rec *Record) bool {
	j := rec.UnansweredInputs
	if input.journal == nil {
		return j == nil || j.RequestID == ""
	}
	return rec.matchesUnanswered() && j.RequestID == input.journal.RequestID && j.TurnID == input.journal.TurnID &&
		slices.EqualFunc(j.Entries, input.journal.Entries, func(a, b unansweredInput) bool { return a.ID == b.ID })
}

func (input continuationInput) consume(rec *Record) {
	consumeCompactionMail(rec, input.mail)
	rec.cancelPendingCompaction()
}

var errContinuationChanged = errors.New("compaction continuation changed during admission")

// Startup reserves possible orphan claims before exposing the actor. A
// direct compaction kick can precede the first inbox notification. Filter
// already acknowledged names before replacing either acknowledgement list.
func (c *conv) continuationClaimsReady() bool {
	if !c.frozenCut() {
		return true
	}
	c.retrySteerClaims()
	if c.recheckSteerClaims || len(c.pendingSteerClaims) != 0 || len(c.pendingSteerLive) != 0 {
		c.unansweredSavePending = true
		return false
	}
	return true
}

func (c *conv) compactNativeContinue() bool {
	if !c.continuationClaimsReady() {
		return true
	}
	input := c.continuationInput()
	var startedAt int64
	if pre := c.record(); input.journal != nil && pre.Parent != nil && !pre.TurnOpen {
		startedAt = c.r.opts.Now().UnixMilli()
	}
	c.compactResume = false
	err := c.sendStandalonePrompt(true, func() error {
		// Snapshot at admission (inputMu -> mu is the documented order) so
		// the staleness check sees the record as admission finds it.
		rec := c.record()
		if !input.current(&rec) {
			return errContinuationChanged
		}
		return c.proc.Send(input.text)
	})
	if err != nil {
		if checkout, ok := releasedInput(err); ok {
			c.abandonStandaloneCut("continuation after compaction: " + err.Error())
			c.compactResumeInternal = false
			c.clearPendingCompactionResume()
			c.dropReleasedInput("continuation after compaction", checkout)
			return false
		}
		c.setStatus(func() { c.lastErr = err.Error() })
		if c.frozenCut() {
			// The same request still owns the cut. Do not let ordinary
			// input drain consume the note after a rejected submission.
			return c.retryCutContinuation()
		}
		c.abandonStandaloneCut("continuation after compaction: " + err.Error())
		c.compactResumeInternal = false
		c.clearPendingCompactionResume()
		return false
	}
	c.restartDenialCarried(input.denial)
	// Publish consumption and the new holder boundary in one record. A
	// failed write leaves the live transition dirty for flush, never a
	// second live submission. A crash before flush retries the saved cut.
	replaced := c.rec.WSToolLoss != nil && c.wsToolLossReplaced(c.rec.WSToolLoss)
	sentAt := c.r.now().UnixMilli()
	err = c.update(func(rec *Record) {
		if !input.current(rec) {
			return
		}
		if c.compactCutResume && rec.Parent != nil && rec.TurnOpen {
			rec.setTurnStartSeq(max(c.seq, c.lineOpen))
			rec.markCodexPrompt()
		} else if startedAt != 0 {
			c.setPromptBoundary(rec, startedAt, true)
		}
		if rec.Lead {
			c.adoptWSToolLossContinuation(rec, replaced, sentAt)
		} else {
			noteWSToolLossTurnStart(rec)
		}
		input.consume(rec)
	})
	c.deliverSupersededWSToolLoss()
	if input.journal != nil {
		c.unansweredSavePending = err != nil || !c.unansweredSaved()
	}
	c.submittedRemoteMail(input.mail...)
	c.compactCutResume = false
	c.trimHeldSenders()
	c.clearPendingNote()
	c.compactInternalTurn, c.compactResumeInternal = false, false
	c.turnDaemonInternal = true
	c.markIdleCompactionContinuationTurn()
	c.beginTurn(false)
	c.mu.Lock()
	held := c.held
	c.mu.Unlock()
	if held > 0 {
		c.signalInbox()
	}
	return true
}

// The conversation loop gates later steer submissions from the cut through
// admission. Only this interval permits a whole-queue clear. A missing
// process has already lost its queue, so never clear its replacement.
func (c *conv) retireCutQueue() bool {
	if c.turn || c.replaying || len(c.steered) != 0 {
		return false
	}
	if c.proc == nil || c.rec.UnansweredInputs.QueueRetired || c.r.durableProcess(c.rec.Backend) {
		return true
	}
	st := controlsFor(c.proc).queuedSteers
	if st == nil {
		return true
	}
	if err := st.ClearSteered(); err != nil {
		c.setStatus(func() { c.lastErr = "clear steering queue before compaction: " + err.Error() })
		c.retryCut()
		return false
	}
	c.compactCutRetried = false
	// Persist this receipt before dispatch. A crash between clear and
	// receipt can only repeat the clear while submissions remain gated.
	err := c.update(func(rec *Record) {
		next := *rec.UnansweredInputs
		next.QueueRetired = true
		rec.UnansweredInputs = &next
	})
	c.unansweredSavePending = err != nil || !c.unansweredSaved()
	return !c.unansweredSavePending
}
