package wsagent

import (
	"errors"
	"slices"
)

// restoreSendCoverage runs after the startup inbox snapshot, before replay.
func (c *conv) restoreSendCoverage() {
	rec := &c.rec
	c.sends, c.drained, c.turnMark, c.voided = rec.Sends, rec.Drained, rec.TurnMark, rec.Voided
	c.steerSeq, c.steerAnswers = rec.SteerSeq, rec.SteerAnswers
	if last := rec.LastTurn; last != nil {
		// Persisted coverage keeps a wait for queued input from taking a
		// prior settlement. Legacy records retain their zero-count behavior.
		c.settled = TurnResult{ID: rec.ReplyID, Status: last.Result.Status, n: 1, mark: last.Mark}
	}
	limit := rec.Sends - min(rec.Sends, uint64(c.held))
	c.steered = slices.Clone(rec.Steered)
	for i := range c.steered {
		s := &c.steered[i]
		s.Mark = min(rec.SteerMarks[s.Seq], rec.Sends)
		// Older snapshots could include a held or queued send in the
		// steer watermark. A later send above the mark stays separate.
		if len(rec.Queued) > 0 || s.Mark > limit {
			s.Mark = min(s.Mark, rec.TurnMark)
		}
		c.steerDrainMark = max(c.steerDrainMark, s.Mark)
	}
	// Retirement can close a worker without a settlement checkpoint.
	// Discard its partial count too, but preserve a requeued full drain.
	partial := rec.Drained < rec.Sends || c.held > 0
	if rec.workerSteerCountAllowed() && partial && rec.Drained > rec.TurnMark && (rec.TurnOpen || len(rec.Reports) == 0) {
		// A pending batch can still carry the full drain prefix. Anything
		// above the journal and turn marks is only a count, even after the
		// receipt removed the overtaking steer. Older raw snapshots may
		// include held sends, so never count those a second time.
		prefix := max(rec.TurnMark, c.steerDrainMark, c.settled.mark)
		for _, s := range rec.DurableSteers {
			prefix = max(prefix, s.Mark)
		}
		c.drained = min(rec.Drained, prefix)
		c.steerDrainMark = max(c.steerDrainMark, min(rec.Drained, limit))
	}
	// An open turn journals its own full candidate in Drained. A
	// predecessor left only the consumed prefix there at publication.
	inherited := rec.Parent != nil && !rec.Lead && c.steerDrainMark > max(rec.Drained, rec.TurnMark)
	if inherited {
		c.drained = c.steerDrainMark
	}
	if !rec.TurnOpen || inherited {
		origin := c.settled
		if origin.mark > rec.TurnMark && rec.Drained >= origin.mark {
			// T0 stores one LastTurn. A smaller successor with its own
			// pending steer kept the prior stamp. After restart retire
			// its receipt via Voided without borrowing that stamp.
			origin = TurnResult{}
		}
		c.markPublishedSteers(origin, rec.LastTurn == nil)
		c.steerDrainMark = 0
	}
}

// A queued batch owns its own drain boundary. With a zero turn mark,
// downgrade retirement uses Drained itself as proof of consumption.
func (rec *Record) workerSteerCountAllowed() bool {
	return !rec.Lead && rec.Parent != nil && rec.TurnMark != 0 && len(rec.Queued) == 0
}

func (rec *Record) saveSteerDrain(drained, candidate uint64) {
	rec.Drained = drained
	if rec.TurnOpen && rec.workerSteerCountAllowed() && candidate < rec.Sends {
		rec.Drained = max(drained, candidate)
	}
}

// steerPrefixLocked counts drained inbox entries across batches in this
// turn. A steer can overtake an older send, and cancellation can leave an
// empty inbox. Only offer the full mark for acceptance when every send is
// accounted for. The caller retains the candidate once it owns the batch.
func (c *conv) steerPrefixLocked(count int, complete bool) (candidate, covered uint64) {
	candidate = c.sends
	if !c.rec.Lead {
		base := max(c.turnMark, c.drained, c.voided, c.steerDrainMark)
		candidate = min(c.sends, base+uint64(count))
	}
	if !complete || c.held != 0 || len(c.rec.Queued) != 0 || candidate < c.sends {
		return candidate, c.turnMark
	}
	return candidate, c.sends
}

// consumeSteerMark carries an out-of-order receipt on the nearest earlier
// unresolved send. The existing journal thus retains the proof across
// recovery. Reports and mail with no Send mark never block the prefix.
func consumeSteerMark(mark uint64, pos int, at func(int) *uint64) uint64 {
	if mark == 0 {
		return 0
	}
	for i := pos - 1; i >= 0; i-- {
		if prior := at(i); *prior != 0 {
			*prior = max(*prior, mark)
			return 0
		}
	}
	return mark
}

// steerWorker defers new marked drains until the predecessor's receipts
// arrive. One shared origin therefore suffices across harness turns.
type steerOrigin struct {
	result  TurnResult
	interim bool
	// Set only on the private copy passed to a coverage checkpoint.
	receiptSeq int
}

func (c *conv) hasPublishedSteerAfter(mark uint64) bool {
	return slices.ContainsFunc(c.steered, func(s steeredReport) bool {
		return s.origin != nil && s.Mark > mark
	})
}

func (c *conv) markPublishedSteers(res TurnResult, interim bool) {
	var origin *steerOrigin
	for i := range c.steered {
		s := &c.steered[i]
		if s.Mark != 0 && s.origin == nil {
			if origin == nil {
				origin = &steerOrigin{result: res, interim: interim}
			}
			s.origin = origin
		}
	}
}

// Fold proof as it arrives so TurnEnd, replay and process loss all see
// the same turnMark. A published predecessor owns its late receipt even
// when the harness has already started a successor.
func (c *conv) recordSteerReceipt(s steeredReport, mark uint64, ids []string) bool {
	if s.origin == nil {
		c.turnMark = max(c.turnMark, mark)
		if pending := c.pendingSettlement; pending != nil {
			pending.taken = max(pending.taken, mark)
		}
	} else if mark > c.settled.mark {
		origin := *s.origin
		origin.receiptSeq = s.Seq
		return c.trySettlement(settlementRetry{decision: settlementCoverage, taken: mark, origin: &origin})
	}
	if !c.needsSteeredRecord() && len(ids) == 0 && len(s.InboxClaims) == 0 && c.rec.UnansweredInputs == nil {
		return true
	}
	return c.update(func(rec *Record) {
		rec.acceptNativeInput(s.Seq)
		c.applySteeredRecord(rec)
		if delivered := c.stageBoardSteer(rec, ids); len(delivered) > 0 && !c.replaying {
			c.setBoardDeliveriesLocked(delivered)
		}
	}) == nil
}

// checkpointSteerCoverage retires the matched steer and extends the existing
// result in one write. Like checkpointChildTurn, keep Wait behind the write.
// A failed write retries on the heartbeat without posting or counting again.
func (c *conv) checkpointSteerCoverage(mark uint64, origin *steerOrigin) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.deferRecordPersist {
		return errors.New("steer coverage deferred during record transition")
	}
	next := c.record()
	// A cut may still own this candidate. A normal end that already
	// retired it cannot create a new entry on the successor.
	next.acceptNativeInput(origin.receiptSeq)
	c.applySteeredRecord(&next)
	res := origin.result
	if !next.TurnOpen && !c.turn && (origin.interim || res.Status != "") {
		next.TurnMark = max(next.TurnMark, mark)
		next.Drained = max(next.Drained, mark)
	}
	if origin.interim {
		next.LastTurn = nil
	}
	if origin.interim || res.Status == "" {
		next.Voided = max(next.Voided, mark)
	} else {
		next.LastTurn = turnStamp(mark, res.Status)
	}
	if err := c.writeRecord(next); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec.UnansweredInputs = next.UnansweredInputs
	c.rec.Steered, c.rec.SteerMarks = next.Steered, next.SteerMarks
	c.rec.SteerSeq, c.rec.TurnMark = next.SteerSeq, next.TurnMark
	c.rec.CodexWorkerTurn = next.CodexWorkerTurn
	c.rec.Drained = next.Drained
	c.rec.LastTurn, c.rec.Voided = next.LastTurn, next.Voided
	c.turnMark, c.voided = next.TurnMark, max(c.voided, next.Voided)
	if res.Status != "" {
		res.n, res.mark = c.settled.n, mark
		c.settled = res
	}
	c.recordDirty = false
	c.syncStateLocked()
	c.mu.Unlock()
	if res.Status != "" {
		c.signalSettled()
	}
	return nil
}
