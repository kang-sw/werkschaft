package wsagent

import (
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// commitDurableTurn reconciles a settled turn, any requeued durable steers,
// and any cut-compaction handoff with the durable record atomically before
// waiters or parent notifications observe the settlement.
func (c *conv) commitDurableTurn(res TurnResult, also func(*Record)) error {
	return c.commitDurableTurnHolding(res, also, false)
}

func (c *conv) commitDurableTurnHolding(res TurnResult, also func(*Record), interim bool) error {
	cut := c.compactCutResume
	hint := ""
	if c.compactPending != nil {
		hint = c.compactPending.hint
	}
	hadSteers := false
	return c.commitDurableRecord(func(rec *Record) {
		if also != nil {
			also(rec)
		}
		now := c.r.opts.Now()
		hadSteers = len(rec.DurableSteers) > 0
		requeueDurableSteers(rec)
		finishActiveTurn(rec, now.UnixMilli())
		rec.TurnOpen, rec.DurableTurn = false, nil
		if cut && also == nil {
			rec.PendingCompaction = &PendingCompaction{Stage: compactStageQueued, Resume: true, Origin: wslive.TriggerManual, Hint: hint}
		}
		if rec.Parent != nil {
			rec.LastTurn = turnStamp(res.mark, res.Status)
			if interim {
				rec.LastTurn = nil
				rec.Voided = max(rec.Voided, res.mark)
			}
			rec.LastActiveAt = now.UTC().Format(time.RFC3339)
		}
	}, func() {
		if hadSteers {
			c.parkedReports = 0
		}
		if interim {
			c.voided = max(c.voided, res.mark)
		}
		res.n = c.settled.n + 1
		c.settled = res
	})
}
