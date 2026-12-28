package wsagent

import (
	"slices"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// A durable steer can outlive the process it was sent to. The model log's
// receipt tells the runner whether to advance coverage or requeue the text.
type durableSteer struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Mark uint64 `json:"mark,omitempty"`
	Mail string `json:"mail,omitempty"`
	// Clean is the text without the model-only whiteboard directive Text
	// carries; a requeued steer returns to the report queue as Clean so the
	// directive never leaks into a later turn. Empty when Text has none.
	Clean string `json:"clean,omitempty"`
	// Board IDs travel in the top-level queue stamp, keyed by ID. Older
	// record writers rebuild this nested struct and would lose new fields.
	board *boardSteerStamp
	// stagedIDs names the entries whose staged actions wait for this text.
	stagedIDs *stagedIDList
	// RAM-only receipt ownership. Retry submits the same journaled Text.
	passive *passiveReservation
}

type durableSteerProcess interface {
	submitSteer(turnID string, steer durableSteer) error
}

func (c *conv) steerDurableInbox(p durableSteerProcess) {
	if err := c.ackInboxClaims(); err != nil {
		c.durableTurnError("acknowledge queued steering", err)
		return
	}
	pending, err := wsinbox.PendingClaims(c.inbox, c.rec.DurableInboxClaims)
	if err != nil {
		c.durableTurnError("read claimed steering", err)
		return
	}
	if p == nil && len(pending) == 0 {
		return
	}
	c.admitInput(func() {
		c.mu.Lock()
		var held []wsinbox.Record
		if p != nil {
			held, err = wsinbox.Held(c.inbox)
		}
		pendingCount := len(pending)
		var claimed []wsinbox.Record
		if p != nil {
			c.syncHeldSnapshotLocked(held)
		}
		skipSteer := func(rec wsinbox.Record) bool {
			return !rec.Entry.Steer || rec.Entry.Command != nil
		}
		if err == nil {
			pending = slices.DeleteFunc(pending, skipSteer)
			held = slices.DeleteFunc(held, skipSteer)
			c.withCronClaimConsent(pending, held, func(disposition wsinbox.CronClaimDisposition) {
				if err = classifyCronClaims(c.inbox, pending, held, disposition); err != nil {
					return
				}
				claimed, err = wsinbox.ClaimInputs(c.inbox, held)
			})
			if p != nil {
				c.consumeHeldRecordsLocked(claimed)
			}
		}
		claimedCount := len(claimed)
		// Leave refusals staged for the idle path to settle. Only admitted
		// text can enter Werk's journal or the runner's steer fallback.
		pending = slices.DeleteFunc(pending, refusedCron)
		claimed = slices.DeleteFunc(claimed, refusedCron)
		complete := pendingCount == len(pending) && claimedCount == len(claimed)
		candidate, covered := c.steerPrefixLocked(len(pending)+len(claimed), complete)
		c.mu.Unlock()
		c.inboxMutated(claimedCount)
		if err != nil {
			c.durableTurnError("claim steering", err)
			return
		}
		recs := append(pending, claimed...)
		if len(recs) == 0 {
			return
		}
		orderInboxClaims(recs)
		c.prepareStaged(recs)
		c.cutoverInstructionLeft(recs)
		names := steerClaimNames(recs)
		var queued []QueuedInput
		if steeredGenuine(recs) {
			queued = queuedFromRecords(recs, c.drained, c.rec.Lead, true)
		}
		parts := recordParts(recs)
		steer := c.directedSteer(partsText(parts), recs, covered)
		steer.stagedIDs = newStagedIDList(stagedRecordIDs(recs))
		if ids := c.boardSteerIDs(recs); len(ids) > 0 {
			steer.board = &boardSteerStamp{IDs: ids, WhiteboardFirst: c.rec.WhiteboardOnly}
		}
		if !c.queueDurableSteer(p, steer, names, queued, candidate, liveEvents(parts)) {
			return
		}
		if steeredGenuine(recs) {
			c.noteGenuineSteer()
		}
	})
}

// steerDurableMail transfers the claimed FIFO to the active turn's
// journal in one commit. Only a model receipt retires a submitted ID.
func (c *conv) steerDurableMail(p durableSteerProcess, mail []ClaimedMail, backlog []string) bool {
	committed := false
	batch := c.prepareMailSteers(mail)
	drop := func(steers []durableSteer) {
		for _, s := range steers {
			c.dropAmbientSteer(s.ID)
		}
	}
	var rollbackErr error
	refused := c.admitInput(func() {
		if err := c.commitDurableRecord(func(rec *Record) {
			rec.DurableSteers = slices.Concat(rec.DurableSteers, batch)
			rec.stageUnanswered(mailCandidates(batch, 0))
			if backlog != nil {
				rec.Mail = nil
			}
		}, nil); err != nil {
			drop(batch)
			c.durableTurnError("save mail steering", err)
			return
		}
		committed = true
		if err := c.ackInboxClaims(); err != nil {
			c.durableTurnError("acknowledge steering", err)
		}
		for i, s := range batch {
			if err := p.submitSteer(c.rec.DurableTurn.ID, s); err != nil {
				c.durableTurnError("send mail steering", err)
				if backlog == nil {
					// A fresh claim has already transferred to DurableSteers.
					// Keep the same IDs for retry on the original turn.
					return
				}
				// Remove just the unsubmitted IDs from the current journal.
				// A prior receipt must never be undone by restoring a snapshot.
				unsent := make(map[string]bool, len(batch)-i)
				for _, pending := range batch[i:] {
					unsent[pending.ID] = true
				}
				rollbackErr = c.commitDurableRecord(func(rec *Record) {
					rec.Mail = slices.Concat(backlog[i:], rec.Mail)
					rec.settleUnanswered(len(rec.UnansweredInputs.Entries)-len(unsent), len(unsent), 0)
					rec.DurableSteers = slices.DeleteFunc(slices.Clone(rec.DurableSteers), func(s durableSteer) bool {
						return unsent[s.ID]
					})
				}, nil)
				if rollbackErr == nil {
					drop(batch[i:])
				}
				return
			}
			c.noteGenuineSteer()
			text := s.Text
			if s.Clean != "" {
				text = s.Clean
			}
			c.apply(*wakeEvent("mail", "mailbox", "", text).Live)
			c.changed(false)
		}
	})
	if refused != "" {
		drop(batch)
	}
	if rollbackErr != nil {
		// The journal still owns the suffix. Restart outside the checkout
		// fence so those IDs replay before later input can overtake them.
		c.durableTurnError("restore queued mail", rollbackErr)
		c.stopProcess("")
		c.retryDurableTurn()
	}
	return committed
}

// queueDurableSteer records input before it can enter the session loop.
// Claims belong to the same commit, so recovery never admits them twice.
func (c *conv) queueDurableSteer(p durableSteerProcess, steer durableSteer, claims []string, queued []QueuedInput, candidate uint64, live []wslive.Event) bool {
	steer.ID = newReportID()
	err := c.commitDurableRecord(func(rec *Record) {
		if steer.Text != "" {
			rec.DurableSteers = append(slices.Clone(rec.DurableSteers), steer)
			if len(queued) != 0 {
				rec.stageUnanswered([]unansweredInput{inboxCandidate(steer.ID, 0, queued)})
			}
		}
		if len(claims) > 0 {
			rec.saveSteerDrain(max(c.drained, steer.Mark), candidate)
			rec.DurableInboxClaims = claims
		}
	}, func() {
		if len(claims) > 0 {
			// A failed commit leaves the same claims pending for the next drain.
			c.steerDrainMark = candidate
			c.drained, c.inboxClaimsAcked = max(c.drained, steer.Mark), false
		}
	})
	if err != nil {
		c.compactionAmbientSettled(false)
		c.durableTurnError("save steering", err)
		return false
	}
	// Submission only queues a steer; the harness receipt establishes delivery.
	c.compactionAmbientSteerQueued(steer.ID)
	if err := c.ackInboxClaims(); err != nil {
		c.durableTurnError("acknowledge steering", err)
	}
	if steer.Text != "" && p != nil {
		if err := p.submitSteer(c.rec.DurableTurn.ID, steer); err != nil {
			c.durableTurnError("send steering", err)
		} else {
			if steer.Mail != "" {
				c.noteGenuineSteer()
			}
			c.applyLive(live)
			c.changed(false)
		}
	}
	return true
}

func (c *conv) acceptDurableSteer(id string) {
	// Walk the candidate subsequence alongside the existing ID lookup.
	// Direct reports and internal prompts have no unanswered candidate.
	j := c.rec.UnansweredInputs
	candidate, next := -1, 0
	if j != nil {
		next = j.pendingStart()
	}
	pos := slices.IndexFunc(c.rec.DurableSteers, func(steer durableSteer) bool {
		if j != nil && next < len(j.Entries) && j.Entries[next].ID == steer.ID {
			if steer.ID == id {
				candidate = next
			}
			next++
		}
		return steer.ID == id
	})
	if pos < 0 {
		return
	}
	steer := c.rec.DurableSteers[pos]
	// Ahead of the receipt write, which drops the link to these actions.
	c.acceptStaged(steer.stagedIDs.list())
	var mark uint64
	var ids, delivered []string
	if steer.board != nil {
		ids = steer.board.IDs
	}
	err := c.commitDurableRecord(func(rec *Record) {
		pending := slices.Clone(rec.DurableSteers)
		taken := consumeSteerMark(steer.Mark, pos, func(j int) *uint64 { return &pending[j].Mark })
		mark = max(c.turnMark, taken)
		rec.settleUnanswered(candidate, 1, 1)
		rec.DurableSteers = slices.Delete(pending, pos, pos+1)
		rec.TurnMark = mark
		delivered = c.stageBoardSteer(rec, ids)
	}, func() {
		c.turnMark = mark
		if len(delivered) > 0 {
			c.setBoardDeliveriesLocked(delivered)
		}
	})
	if err != nil {
		c.durableTurnError("save steering receipt", err)
		// Replay the receipt before accepting the turn's terminal event.
		c.stopProcess("")
		c.retryDurableTurn()
		return
	}
	c.passive.acceptSteer(steer.passive)
	c.submittedRemoteMail(steer.Mail)
	c.compactionAmbientSteerAccepted(id)
}

func requeueDurableSteers(rec *Record) {
	if len(rec.DurableSteers) == 0 {
		return
	}
	var queued []QueuedInput
	var reports reportBatch
	for _, steer := range rec.DurableSteers {
		text := steer.Text
		if steer.Clean != "" {
			text = steer.Clean
		}
		if steer.Mail != "" {
			text = steer.Mail
		}
		// The steer's text joins a batch's parts: split it again so each
		// exec notice keeps its own element (splitReportTexts).
		parts := splitReportTexts(text)
		if steer.board != nil {
			// An untaken user steer is a new input on its fallback turn.
			// Preserve its IDs through the ordinary queue and keep exec
			// notices separate, as in the report fallback.
			ids := steer.board.IDs
			live := reportParts(parts)
			linked := stagedPart(live)
			for i, part := range live {
				in := QueuedInput{Text: part.Text, Exec: part.Exec, After: rec.TurnMark}
				if !part.Exec && len(ids) > 0 {
					in.User, in.WhiteboardFirst = true, steer.board.WhiteboardFirst
					in.boardInboxIDs, ids = ids, nil
				}
				if i == linked {
					in.stagedIDs = steer.stagedIDs.list()
				}
				queued = append(queued, in)
			}
			continue
		}
		reports.add(parts, steer.stagedIDs.list())
	}
	rec.appendReportBatch(reports)
	if len(queued) > 0 {
		rec.Queued = slices.Concat(rec.Queued, queued)
	}
	rec.discardCandidates()
	rec.DurableSteers = nil
}
