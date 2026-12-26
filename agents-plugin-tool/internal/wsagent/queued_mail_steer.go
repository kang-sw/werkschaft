package wsagent

import (
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
)

// heldSenders covers a suffix of Mail. Older messages may have survived
// restart or already had their senders notified of a refused wake.
func (c *conv) trimHeldSenders() {
	remaining := len(c.rec.Mail)
	if remaining == 0 {
		c.heldSenders = nil
	} else if n := len(c.heldSenders); n > remaining {
		c.heldSenders = slices.Clone(c.heldSenders[n-remaining:])
	}
}

// steerQueuedMail moves the claimed FIFO ahead of later input. Callers
// leave that input pending while any of the FIFO remains in Mail.
func (c *conv) steerQueuedMail() {
	if len(c.rec.Mail) == 0 || c.mailDebounce.noKick || !c.steersMail() || c.released() != "" {
		return
	}
	if !c.rec.Lead {
		// Confirmed and durable steers remove Mail before the native write.
		// Keep it visible to the parent through promotion or rollback, then
		// restore any fresh claim that mailChanged is still delivering.
		c.mu.Lock()
		claimed := c.mailClaimed
		c.mailClaimed = true
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			c.mailClaimed = claimed
			c.mu.Unlock()
		}()
	}
	mail := make([]ClaimedMail, len(c.rec.Mail))
	offset := len(mail) - len(c.heldSenders)
	for i, text := range c.rec.Mail {
		mail[i].Text = text
		if i >= offset {
			mail[i].Sender = c.heldSenders[i-offset]
		}
	}
	defer c.trimHeldSenders()
	c.steerMailBatch(mail, c.rec.Mail)
}

// A nil backlog is a fresh claim. Its caller holds the unsubmitted suffix.
// Queued claims instead remove their prefix in the same record transaction.
func (c *conv) steerMailBatch(mail []ClaimedMail, backlog []string) int {
	if len(mail) == 0 || !c.steersMail() || c.released() != "" {
		return 0
	}
	if p, ok := c.proc.(durableSteerProcess); ok && c.rec.DurableTurn != nil {
		if c.steerDurableMail(p, mail, backlog) {
			return len(mail)
		}
		return 0
	}
	ctl := controlsFor(c.proc)
	st, confirmed := ctl.steerTransport(c.rec.Lead)
	if confirmed {
		return c.steerConfirmedMail(ctl, mail, backlog)
	}
	// A write-only transport has no ordinary receipt queue. Leave queued
	// mail in place until the successful prefix is known. Stage clean
	// legends together, but settle ambient directives after each write.
	batch := make([]unansweredInput, len(mail))
	for i, m := range mail {
		text := c.mailLegend([]string{m.Text}, []string{m.Sender})[0]
		batch[i] = unansweredInput{ID: newReportID(), Text: text, Mail: m.Text, FreshMail: backlog == nil}
	}
	if !c.commitMailSteers(backlog, batch, false) {
		return 0
	}
	sent := 0
	for _, in := range batch {
		directed := c.steerWithDirective(in.Text)
		if err := c.submitNativeSteer(st, directed); err != nil {
			c.compactionAmbientSettled(false)
			fmt.Fprintf(c.r.opts.Log, "agent %s: steer a mail: %v\n", c.rec.ReplyID, err)
			break
		}
		sent++
		c.compactionAmbientSettled(true)
		c.submittedRemoteMail(in.Mail)
		c.noteGenuineSteer()
		c.modelWaitExternalSteered()
		c.apply(*wakeEvent("mail", "mailbox", "", directed).Live)
	}
	// Commit the successful prefix and any refusal together. A failed
	// acceptance write leaves the accepted snapshot dirty for retry.
	c.update(func(rec *Record) {
		rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-len(batch), len(batch), sent)
		if backlog != nil && sent > 0 {
			rec.Mail = slices.Clone(rec.Mail[sent:])
		}
	})
	return sent
}

// prepareMailSteers preserves Drain's text separately from the per-message
// legend and model-only directives. Receipts can arrive independently.
func (c *conv) prepareMailSteers(mail []ClaimedMail) []durableSteer {
	batch := make([]durableSteer, len(mail))
	// Resolve after the epoch reset, then restore pendingAddress for each
	// receipt: settling the previous message clears its pending state.
	var resolved bool
	var address, pendingAddress string
	resolveAddress := func() string {
		if !resolved {
			address = c.sessionAddressDirective()
			pendingAddress = c.compactionAmbient.pendingAddress
			resolved = true
		}
		c.compactionAmbient.pendingAddress = pendingAddress
		return address
	}
	for i, m := range mail {
		text := c.mailLegend([]string{m.Text}, []string{m.Sender})[0]
		s := durableSteer{Text: c.steerWithAmbientDirective(text, c.compactionAmbientBlockWithAddress(resolveAddress))}
		if s.Text != text {
			s.Clean = text
		}
		s.ID, s.Mail = newReportID(), m.Text
		batch[i] = s
		// Prune old receipts once. The rest of this batch isn't in the
		// journal yet, so another prune would discard its earlier entries.
		if i == 0 {
			c.compactionAmbientSteerQueued(s.ID)
			continue
		}
		a := &c.compactionAmbient
		a.steers[s.ID] = a.pending
		a.steerAddresses[s.ID] = a.pendingAddress
		if a.pendingMigrationNotice {
			a.steerMigrationNotice[s.ID] = true
		}
		c.compactionAmbientSettled(false)
	}
	return batch
}

// commitMailSteers stages the entire batch before the first submission.
// Only a confirmed transport transfers backlog ownership to Steered now.
// A failed or deferred write leaves the live queues and journal untouched.
func (c *conv) commitMailSteers(backlog []string, batch []unansweredInput, confirmed bool) bool {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.deferRecordPersist {
		return false
	}
	next := c.record()
	if len(backlog) > 0 && !slices.Equal(next.Mail, backlog) {
		return false
	}
	next.stageUnanswered(batch)
	if confirmed {
		if len(backlog) > 0 {
			next.Mail = nil
		}
		c.applySteeredRecord(&next)
	}
	if err := c.writeRecord(next); err != nil {
		return false
	}
	c.mu.Lock()
	c.rec.UnansweredInputs = next.UnansweredInputs
	if confirmed {
		c.rec.Mail = next.Mail
		c.rec.Steered, c.rec.SteerMarks = next.Steered, next.SteerMarks
		c.rec.SteerSeq, c.rec.TurnMark = next.SteerSeq, next.TurnMark
		c.rec.CodexWorkerTurn = next.CodexWorkerTurn
	}
	c.recordDirty = false
	c.syncStateLocked()
	c.mu.Unlock()
	return true
}

// steerConfirmedMail journals the batch before its first holder write.
// For a fresh claim backlog is nil and mailChanged owns any refusal.
func (c *conv) steerConfirmedMail(ctl processControls, mail []ClaimedMail, backlog []string) int {
	st, _ := ctl.steerTransport(c.rec.Lead)
	prior, seq := c.steered, c.steerSeq
	batch := c.prepareMailSteers(mail)
	for i, s := range batch {
		c.steerSeq++
		c.steered = append(c.steered, steeredReport{
			Seq: c.steerSeq, Text: s.Text, Mail: s.Mail, Clean: s.Clean, AmbientID: s.ID,
			Senders: replySenders(mail[i].Sender),
		})
	}
	discard := func(from int) {
		for _, s := range batch[from:] {
			c.dropAmbientSteer(s.ID)
		}
		c.steerSeq = seq + from
		c.steered = slices.DeleteFunc(c.steered, func(s steeredReport) bool {
			return s.Seq > c.steerSeq && s.Seq <= seq+len(batch)
		})
	}
	if !c.commitMailSteers(backlog, mailCandidates(batch, seq+1), true) {
		discard(0)
		c.steered = prior
		return 0
	}
	for i, s := range batch {
		if err := c.submitNativeSteer(st, s.Text); err != nil {
			// Only successful writes consume sequence numbers. Put the
			// unsent suffix back before any later arrivals in one write.
			discard(i)
			c.update(func(rec *Record) {
				if backlog != nil {
					rec.Mail = slices.Concat(backlog[i:], rec.Mail)
				}
				n := len(batch) - i
				rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-n, n, 0)
				c.applySteeredRecord(rec)
			})
			fmt.Fprintf(c.r.opts.Log, "agent %s: steer a mail: %v\n", c.rec.ReplyID, err)
			return i
		}
		c.noteGenuineSteer()
		ev := *wakeEvent("mail", "mailbox", "", s.Text).Live
		if c.rec.Lead {
			// Only accepted writes need a bubble deferred to UserTaken.
			if c.steerLive == nil {
				c.steerLive = map[int][]wslive.Event{}
			}
			c.steerLive[seq+i+1] = []wslive.Event{ev}
			c.modelWaitExternalSteered()
		} else {
			c.apply(ev)
			c.changed(false)
		}
	}
	return len(batch)
}

func (c *conv) submitNativeSteer(st steerer, text string) error {
	var err error
	if checkout := c.admitInput(func() { err = st.Steer(text) }); checkout != "" {
		return checkoutReleasedRefusal(checkout)
	}
	return err
}
