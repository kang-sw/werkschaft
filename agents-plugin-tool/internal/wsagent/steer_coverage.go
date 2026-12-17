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
		prefix := max(rec.TurnMark, c.steerDrainMark)
		for _, s := range rec.DurableSteers {
			prefix = max(prefix, s.Mark)
		}
		c.drained = min(rec.Drained, prefix)
		c.steerDrainMark = max(c.steerDrainMark, min(rec.Drained, limit))
	}
	if !rec.TurnOpen {
		c.markPublishedSteers()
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

func (c *conv) markPublishedSteers() {
	c.steerDrainMark = 0
	for i := range c.steered {
		s := &c.steered[i]
		if s.Mark != 0 && s.published == 0 {
			s.published = c.settled.n + 1
		}
	}
}

// Fold proof as it arrives so TurnEnd, replay and process loss all see
// the same turnMark. A published predecessor owns its late receipt even
// when the harness has already started a successor.
func (c *conv) recordSteerReceipt(s steeredReport, mark uint64, ids []string) {
	if s.published == 0 {
		c.turnMark = max(c.turnMark, mark)
		if pending := c.pendingSettlement; pending != nil {
			pending.taken = max(pending.taken, mark)
		}
	} else if mark > c.settled.mark {
		// When the successor has already settled, only retire the
		// consumed prefix. Its answer cannot stand in for the old one.
		c.trySettlement(settlementRetry{decision: settlementCoverage, taken: mark, voidOnly: s.published != c.settled.n+1})
		return
	}
	c.saveSteeredWithInputs(ids)
}

// checkpointSteerCoverage retires the matched steer and extends the existing
// result in one write. Like checkpointChildTurn, keep Wait behind the write.
// A failed write retries on the heartbeat without posting or counting again.
func (c *conv) checkpointSteerCoverage(mark uint64, voidOnly bool) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.deferRecordPersist {
		return errors.New("steer coverage deferred during record transition")
	}
	next := c.record()
	c.applySteeredRecord(&next)
	if !voidOnly && !next.TurnOpen && !c.turn {
		next.TurnMark = max(next.TurnMark, mark)
	}
	if last := next.LastTurn; !voidOnly && last != nil {
		next.LastTurn = turnStamp(max(last.Mark, mark), last.Result.Status)
	} else {
		next.Voided = max(next.Voided, mark)
	}
	if err := c.writeRecord(next); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec.Steered, c.rec.SteerMarks = next.Steered, next.SteerMarks
	c.rec.SteerSeq, c.rec.TurnMark = next.SteerSeq, next.TurnMark
	c.rec.LastTurn, c.rec.Voided = next.LastTurn, next.Voided
	c.turnMark, c.voided = next.TurnMark, max(c.voided, next.Voided)
	if !voidOnly {
		c.settled.mark = mark
	}
	c.recordDirty = false
	c.syncStateLocked()
	c.mu.Unlock()
	if !voidOnly {
		c.signalSettled()
	}
	return nil
}
