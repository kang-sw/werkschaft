package wsagent

import (
	"errors"

	"github.com/kang-sw/devenv/internal/wslive"
)

// stageDurableSettlement folds pending steers and a cut handoff into the
// same checkpoint that retires the durable input.
func (c *conv) stageDurableSettlement(rec *Record, cut bool) {
	requeueDurableSteers(rec)
	if cut {
		hint := ""
		if c.compactPending != nil {
			hint = c.compactPending.hint
		}
		origin := wslive.TriggerManual
		if c.compactPending != nil && c.compactPending.auto {
			origin = wslive.TriggerAuto
		}
		rec.PendingCompaction = &PendingCompaction{Stage: compactStageQueued, Resume: true, Origin: origin, Hint: hint}
		rec.freezeUnanswered()
	} else {
		rec.UnansweredInputs = nil
	}
	rec.DurableTurn = nil
}

func (c *conv) commitDurableTurn(res TurnResult, also func(*Record)) error {
	now := c.r.now()
	// Sample wait sources outside the commit's wmu+mu hold (see spawn.go).
	waitsActive, waitsKnown := c.sampleActivityUnion(true)
	hadSteers := false
	return c.commitDurableRecord(func(rec *Record) {
		if also != nil {
			also(rec)
		}
		hadSteers = len(rec.DurableSteers) > 0
		c.stageDurableSettlement(rec, c.compactCutResume && also == nil && res.Status == TurnDone)
		stageTurnSettlement(rec, res, now, false)
		settleActivityIfWaitsInactive(rec, now.UnixMilli(), waitsActive, waitsKnown)
		rec.checkpointUnanswered()
	}, func() {
		if hadSteers {
			c.parkedReports = 0
		}
		c.publishTurn(res, false)
	})
}

// checkpointChildTurn orders against Send and deferred record writes under
// wmu. Wait reads c.settled directly, so even an unsignalled mutation under
// mu would expose success before the write. Run I/O and hooks outside mu.
func (c *conv) checkpointChildTurn(res TurnResult, interim bool, pendingKey string) error {
	now := c.r.now()
	// Sample wait sources before wmu: the staged copy below settles the
	// union segment in its single write only when no wait remains.
	waitsActive, waitsKnown := c.sampleActivityUnion(true)
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.deferRecordPersist {
		// The harness switch or rotation owns an uncommitted record.
		return errors.New("child settlement deferred during record transition")
	}
	next := c.record()
	// Retry keeps the original admission key, reply and decision. Only
	// the checkpoint and Wait may include subsequent receipts.
	if pending := c.pendingSettlement; pending != nil {
		res.mark = max(res.mark, pending.taken)
	}
	durable := c.r.durableProcess(next.Backend)
	hadSteers := len(next.DurableSteers) > 0
	// The count belongs only to the open turn. Carry the safe drain
	// boundary into the next kick, including an ordinary requeue.
	if next.TurnOpen && next.workerSteerCountAllowed() && next.Drained > c.drained {
		next.Drained = c.drained
	}
	// Keep the answer that covers more sends, including a predecessor
	// still awaiting its receipt at the same boundary. Reporting and
	// admission always use this turn's own result.
	answer, answerInterim := res, interim
	priorInterim := next.LastTurn == nil && next.Voided > res.mark
	if !durable && (c.settled.mark > res.mark || priorInterim || c.hasPublishedSteerAfter(res.mark)) {
		answerInterim = next.LastTurn == nil
		// Restored interim coverage alone cannot supply a live answer.
		if c.settled.Status != "" {
			answer = c.settled
		}
	}
	// A journaled candidate still belongs to this turn if a harness
	// successor starts. Leave its unconfirmed suffix in SteerMarks alone.
	if !durable && next.Drained > res.mark {
		for _, mark := range next.SteerMarks {
			if mark == next.Drained {
				next.Drained = min(next.Drained, max(res.mark, c.settled.mark))
				break
			}
		}
	}
	stageTurnSettlement(&next, answer, now, answerInterim)
	settleActivityIfWaitsInactive(&next, now.UnixMilli(), waitsActive, waitsKnown)
	c.checkpointBoardSidecar(&next, res, interim, pendingKey)
	if durable {
		c.stageDurableSettlement(&next, c.compactCutResume && res.Status == TurnDone)
		if inject := c.r.opts.beforeDurableWrite; inject != nil {
			if err := inject(next); err != nil {
				return err
			}
		}
	} else if j := next.UnansweredInputs; j != nil && (!interim || j.RequestID == "") {
		if next.matchesUnanswered() {
			next.PendingCompaction = nil
		}
		next.UnansweredInputs = nil
	}
	next.checkpointUnanswered()
	if err := c.writeRecord(next); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec.Drained = next.Drained
	c.rec.UnansweredInputs, c.rec.PendingCompaction = next.UnansweredInputs, next.PendingCompaction
	c.rec.ActiveMs, c.rec.ActivityStartedAt, c.rec.TurnStartedAt, c.rec.TurnOpen = next.ActiveMs, next.ActivityStartedAt, next.TurnStartedAt, next.TurnOpen
	if next.isBoardSidecar() {
		if !interim {
			c.recoveringBoardSidecar = false
		}
		c.rec.BoardSidecarRequest, c.rec.BoardSidecarMark, c.rec.BoardSidecarJSON = next.BoardSidecarRequest, next.BoardSidecarMark, next.BoardSidecarJSON
		c.rec.BoardSidecarInterruption = next.BoardSidecarInterruption
		c.rec.BoardSidecarAdmissionKey = next.BoardSidecarAdmissionKey
		c.rec.BoardSidecarQuota, c.rec.BoardSidecarResetAt = next.BoardSidecarQuota, next.BoardSidecarResetAt
		c.rec.Queued = next.Queued
	}
	c.rec.LastTurn, c.rec.Voided, c.rec.LastActiveAt = next.LastTurn, next.Voided, next.LastActiveAt
	if durable {
		c.rec.DurableTurn, c.rec.DurableSteers = next.DurableTurn, next.DurableSteers
		c.rec.Queued, c.rec.Reports = next.Queued, next.Reports
		if hadSteers {
			c.parkedReports = 0
		}
	}
	c.recordDirty = false
	c.markPublishedSteers(res, interim)
	c.publishTurn(answer, answerInterim)
	c.syncStateLocked()
	c.mu.Unlock()
	return nil
}
