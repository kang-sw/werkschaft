package wsagent

import (
	"context"
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wscred"
)

// revision covers all registry writes, including replacement of an inactive
// home. Only the separately captured active cursor can advance the record.
type pendingRestartProbe struct {
	ctx      context.Context
	revision uint64
	slot     slotAdmission
	err      error
}

func (r *Runner) slotRegistryRevision() uint64 {
	if r.opts.AccountSlots == nil {
		return 0
	}
	return r.opts.AccountSlots.Revision()
}

// Called off the conversation loop with a captured record. Read the revision
// before resolving the home so a write during the credential read invalidates it.
func (r *Runner) probePendingRestart(ctx context.Context, rec Record, target string) *pendingRestartProbe {
	p := &pendingRestartProbe{ctx: ctx, revision: r.slotRegistryRevision()}
	p.slot, p.err = r.admitSlotTarget(rec, target)
	return p
}

func (c *conv) restartCanceled(ctx context.Context) bool {
	select {
	case <-c.r.quit:
		return true
	default:
		return ctx.Err() != nil || c.r.stopping.Load() || c.closedMirror.Load() || c.quitting || c.hiddenMirror.Load() || c.migrationHold.Load()
	}
}

// Sends and mail may still arrive. Only changes to the session being
// resumed invalidate the captured record.
func (c *conv) restartSourceChanged(rec Record) bool {
	now := c.record()
	return now.ClosedAt != "" || now.handedOff() || now.OpenGen != rec.OpenGen ||
		now.Backend != rec.Backend || now.Profile != rec.Profile || now.Provider != rec.Provider ||
		now.Model != rec.Model || now.SessionID != rec.SessionID || now.SessionFile != rec.SessionFile ||
		now.AccountSlotID != rec.AccountSlotID
}

// Under input admission, prefer a failed credential check on the pinned
// target even when a different choice was queued during the summary.
func (c *conv) validatePendingRestart(rec Record, target string, pinned slotAdmission, probe *pendingRestartProbe) error {
	if c.restartCanceled(probe.ctx) || rec.ClosedAt != "" || rec.handedOff() {
		return context.Canceled
	}
	if probe.err != nil {
		return probe.err
	}
	if pinned.id == "" || pinned.id != target || pinned.backend != rec.Backend || probe.slot != pinned ||
		c.pendingAccountSlot() != target || c.r.slotRegistryRevision() != probe.revision {
		return errors.New("account_slot_not_found")
	}
	return nil
}

type pendingRestartAdmission struct {
	target     string
	cursor     slotCursor
	probe      *pendingRestartProbe
	current    slotAdmission
	currentErr error
}

// Hold the same input and report boundary as a pooled rotation. A stop or
// close owns completion once it detaches this pendingRotation from the loop.
func (c *conv) beginPendingRestart(rec Record, target string) error {
	if c.summaryPending != nil {
		return conflict("conversation_busy")
	}
	r := c.r
	start := pendingRestartAdmission{target: target, cursor: r.currentHarnessSlotCursor(rec.Backend)}
	ctx, cancel := context.WithCancelCause(context.Background())
	p := &pendingRotation{done: make(chan struct{}), cancel: cancel}
	epoch := c.summaryTurnEpoch
	c.summaryPending, c.compactCommand = p, true
	c.syncLoopBusy()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer cancel(nil)
		if ctx.Err() == nil && !r.stopping.Load() {
			start.probe = r.probePendingRestart(ctx, rec, target)
			// An initially rejected choice leaves the native session on its
			// current slot. A named current slot needs its own admission too.
			current := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
			if start.probe.err != nil && current != wscred.DefaultAccountSlotID &&
				ctx.Err() == nil && !r.stopping.Load() && r.slotRegistryRevision() == start.probe.revision {
				start.current, start.currentErr = r.admitSlotTarget(rec, current)
			}
		}
		c.do(func() {
			if c.summaryPending != p {
				return
			}
			c.summaryPending, c.compactCommand = nil, false
			defer c.publishCompaction(false)
			if start.probe == nil || c.restartCanceled(ctx) || c.proc != nil || c.summaryTurnEpoch != epoch || c.restartSourceChanged(rec) {
				p.abortRotation()
				if c.refreshHolding() {
					c.watched()
				}
				return
			}
			// Run the normal launch gates against current state. A 2b summary
			// can take over here, so forward callbacks without clearing its hold.
			err := c.startProcessWithRecovery(&start)
			p.finish(err, true)
			if c.summaryPending != nil {
				return
			}
			if p.err == nil {
				c.kick()
			}
			if c.refreshHolding() {
				c.watched()
			}
		})
	}()
	return p
}

func (c *conv) startPendingRestart(rec Record, rp ResolvedProfile, start *pendingRestartAdmission) error {
	probe := start.probe
	if c.restartCanceled(probe.ctx) {
		return context.Canceled
	}
	if c.pendingAccountSlot() != start.target || c.r.slotRegistryRevision() != probe.revision {
		return errors.New("account_slot_not_found")
	}
	if probe.err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: refusing pending account slot %s (start): %v\n", rec.ReplyID, start.target, probe.err)
		if start.currentErr != nil {
			return start.currentErr
		}
		return c.startOnSlot(rec, rp.Definition, start.current)
	}
	return c.restartOnPendingSlot(rec, probe.slot, start.cursor, probe)
}
