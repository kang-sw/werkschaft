package wsagent

import (
	"context"
	"errors"
	"fmt"
)

var errCompanionHandoffHeld = errors.New("companion input is held for handoff")

type companionHandoffControl struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func (c *conv) cancelCompanionHandoff() {
	if control := c.companionFold.Load(); control != nil {
		control.cancel()
	}
}

// IsCompanionHandoffHeld includes a restart-restored hold, even if the pool
// is now disabled. Such a predecessor must be replaced rather than adopted.
func (r *Runner) IsCompanionHandoffHeld(id string) bool {
	rec, ok := r.recordOf(id)
	return ok && rec.ClosedAt == "" && rec.CompanionRole != "" &&
		(rec.CompanionHandoffHeld || rec.CompanionHandoffSource != "")
}

// CancelCompanionHandoff cancels inference/publication intent without releasing
// the durable hold. Failed launches and daemon shutdown leave input on source.
func (r *Runner) CancelCompanionHandoff(id string) {
	if c := r.resident(id); c != nil {
		c.cancelCompanionHandoff()
	}
}

// BeginCompanionHandoff durably holds input and evidences the predecessor's
// stop before freezing evidence. Call outside the actor, with the caller's
// launch mutex held. Fold runs only after releasing that mutex. A nil result
// keeps the existing synchronous path when unwired; an already-held source
// stays held and must use CommitCompanionHandoff even on that path.
func (r *Runner) BeginCompanionHandoff(id string) (*CompanionFold, error) {
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	rec, ok := r.recordOf(id)
	if !ok || rec.CompanionRole == "" {
		return nil, fmt.Errorf("%s is not a companion conversation", id)
	}
	if rec.ClosedAt != "" || rec.handedOff() || rec.CompanionHandoffSource != "" {
		return nil, errClosed
	}
	probe := &conv{r: r, rec: rec}
	wired := r.compactionSummaryWiring().Pool != nil && probe.migrationSummaryRoute(rec).Enabled
	if !wired && !rec.CompanionHandoffHeld {
		return nil, nil
	}
	c, err := r.unparkForCompanionHandoff(id, 0, false, true)
	if err == nil && c == nil {
		c, err = r.open(id)
	}
	if err != nil {
		return nil, err
	}
	control := &companionHandoffControl{}
	control.ctx, control.cancel = context.WithCancel(context.Background())
	if !c.do(func() {
		if c.closedMirror.Load() || c.quitting || r.stopping.Load() {
			err = errClosed
			return
		}
		if old := c.companionFold.Swap(control); old != nil {
			old.cancel()
		}
		// Publish the no-start gate before the durable write or stop callbacks.
		// A write failure retains the gate in memory and retries may persist it.
		c.companionHold.Store(true)
		if err = c.update(func(rec *Record) { rec.CompanionHandoffHeld = true }); err != nil {
			return
		}
		if err = c.stopProcessEvidence(""); err != nil {
			return
		}
		err = c.retireHolder()
	}) {
		err = errClosed
	}
	if err != nil {
		control.cancel()
		return nil, err
	}
	// Prepare calls c.do itself and never runs inference.
	fold, err := r.PrepareCompanionFold(id)
	if err != nil {
		control.cancel()
		return nil, err
	}
	if fold != nil {
		fold.control = control
	}
	return fold, nil
}

// CompanionHandoffDestination finds an unactivated recipient after failure or
// restart. Reuse it for the same predecessor: binding handoff is irreversible.
func (r *Runner) CompanionHandoffDestination(source string) (Record, bool) {
	if rec, ok := r.recordOf(source); ok && rec.CompanionHandoffTarget != "" {
		if target, found := r.recordOf(rec.CompanionHandoffTarget); found && target.ClosedAt == "" {
			return target, true
		}
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	var found Record
	for id := range r.parked {
		rec, ok := r.closedRecordLocked(id)
		if ok && rec.CompanionHandoffSource == source && rec.ClosedAt == "" {
			found = rec
		}
	}
	r.mu.Unlock()
	for _, c := range convs {
		rec := c.record()
		if rec.CompanionHandoffSource == source && rec.ClosedAt == "" &&
			(found.ReplyID == "" || rec.ReplyID < found.ReplyID) {
			found = rec
		}
	}
	return found, found.ReplyID != ""
}

// Explicit closure drops a provisional recipient too. A committed recipient
// survives its predecessor's retirement and is activated by the commit path.
func (c *conv) closeCompanionHandoffOrphans() {
	rec := c.record()
	if !rec.CompanionHandoffHeld || rec.CompanionHandoffSource != "" || rec.CompanionHandoffTarget != "" {
		return
	}
	for {
		target, ok := c.r.CompanionHandoffDestination(c.id)
		if !ok {
			return
		}
		dst, err := c.r.open(target.ReplyID)
		if err == nil && !dst.do(func() { err = dst.close() }) {
			err = errClosed
		}
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: close staged companion %s: %v\n", c.id, target.ReplyID, err)
			return
		}
	}
}

// Restart can observe the durable hold before the previous daemon evidenced
// its stop. Retire that holder under the normal inventory ownership checks;
// reattach must never resume its input while publication is pending.
func (c *conv) retireCompanionHandoffHolder() {
	if c.proc != nil {
		if err := c.stopProcessEvidence(""); err != nil {
			c.setStatus(func() { c.lastErr = err.Error() })
			return
		}
	}
	if c.rec.HolderID == "" {
		return
	}
	if err := c.retireHolder(); err != nil {
		c.setStatus(func() { c.lastErr = err.Error() })
	}
}
