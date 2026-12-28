package wsagent

import (
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// stagedDelivery follows the staged actions of claimed inbox entries until the
// harness takes their text (staged_inputs.go keeps which text holds which
// entry). The loop owns it. The journal on disk is the durable half, so a
// restart starts from the zero value and recoverStaged.
type stagedDelivery struct {
	open     []string // prepared, neither accepted nor discarded yet
	accepted []string // taken by the harness, not reported yet
	retry    []string // reported with an error, for the next inbox pass
	// quiet is set once no accepted action waited for a replay. It saves the
	// check on later inbox passes until the next acceptance.
	quiet bool
}

func appendStagedIDs(ids, more []string) []string {
	for _, id := range more {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (c *conv) stagedError(what string, err error) {
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s staged actions: %v\n", c.rec.ReplyID, what, err)
	}
}

// prepareStaged journals the actions of claimed records before any store takes
// their text and lets the claims go. An error can concern some actions only, so
// the text is delivered all the same. It writes files, never the board.
func (c *conv) prepareStaged(recs []wsinbox.Record) {
	ids := stagedRecordIDs(recs)
	if len(ids) == 0 {
		return
	}
	c.stagedError("prepare", wsinbox.PrepareStagedActions(c.inbox, recs))
	c.staged.open = appendStagedIDs(c.staged.open, ids)
}

// noteStagedAccepted records in memory that the harness took the text of ids.
// It is safe under inputMu; the caller flushes once it holds no lock.
func (c *conv) noteStagedAccepted(ids []string) {
	if len(ids) == 0 {
		return
	}
	c.staged.open = slices.DeleteFunc(c.staged.open, func(id string) bool { return slices.Contains(ids, id) })
	c.staged.accepted = appendStagedIDs(c.staged.accepted, ids)
}

// flushStaged reports what noteStagedAccepted recorded, behind what an earlier
// report left. The caller holds none of c.mu, c.wmu and inputMu.
func (c *conv) flushStaged() {
	if len(c.staged.accepted) == 0 {
		return
	}
	ids := appendStagedIDs(c.staged.retry, c.staged.accepted)
	c.staged.accepted, c.staged.retry = nil, nil
	c.reportStaged(ids)
}

func (c *conv) acceptStaged(ids []string) {
	c.noteStagedAccepted(ids)
	c.flushStaged()
}

func (c *conv) reportStaged(ids []string) {
	c.staged.quiet = false
	var err error
	if report := c.r.opts.StagedActions; report != nil {
		err = report(c.rec.ReplyID, ids)
	} else {
		err = wsinbox.AcceptStagedActions(c.inbox, ids)
	}
	if err != nil {
		c.staged.retry = ids
		c.stagedError("accept", err)
	}
}

// retryStaged runs on each inbox pass. It repeats a failed report, or asks for
// another replay while accepted actions still wait for one.
func (c *conv) retryStaged() {
	if ids := c.staged.retry; len(ids) > 0 {
		c.staged.retry = nil
		c.reportStaged(ids)
		return
	}
	if c.staged.quiet || c.r.opts.StagedActions == nil {
		return
	}
	if !wsinbox.HasStagedActions(c.inbox) {
		c.staged.quiet = true
		return
	}
	c.reportStaged(nil)
}

func (c *conv) discardStaged(ids []string) {
	if len(ids) == 0 {
		return
	}
	c.staged.open = slices.DeleteFunc(c.staged.open, func(id string) bool { return slices.Contains(ids, id) })
	c.stagedError("discard", wsinbox.DiscardStagedActions(c.inbox, ids))
}

// heldStagedIDs lists the entries whose text this conversation may still
// deliver, native steers in flight included.
func (c *conv) heldStagedIDs() []string {
	c.mu.Lock()
	ids := c.rec.undeliveredStagedIDs()
	c.mu.Unlock()
	for _, s := range c.steered {
		ids = append(ids, s.allStagedIDs()...)
	}
	return ids
}

// settleStaged ends every loop step. It discards the open actions whose text no
// store holds any more, whichever path dropped it. Should the claim of such an
// entry survive, its next delivery prepares the actions again.
func (c *conv) settleStaged() {
	c.flushStaged()
	if len(c.staged.open) == 0 || c.deferRecordPersist {
		return // an uncommitted record change can still restore its links
	}
	held := c.heldStagedIDs()
	var gone []string
	for _, id := range c.staged.open {
		if !slices.Contains(held, id) {
			gone = append(gone, id)
		}
	}
	c.discardStaged(gone)
}

// recoverStaged runs once, before the loop delivers anything. It drops prepared
// actions without a text or a claim left to deliver. Accepted actions wait for
// the first inbox pass.
func (c *conv) recoverStaged() {
	ids, err := wsinbox.PreparedStagedActionIDs(c.inbox)
	if err != nil {
		c.stagedError("list prepared", err)
		c.staged.open = appendStagedIDs(nil, c.heldStagedIDs())
		return
	}
	if len(ids) == 0 {
		return
	}
	claims, err := wsinbox.ClaimNames(c.inbox)
	c.stagedError("read the claims of", err)
	held := c.heldStagedIDs()
	var orphans []string
	for _, id := range ids {
		name, _ := wsinbox.NameForID(id)
		switch {
		case slices.Contains(held, id):
			c.staged.open = append(c.staged.open, id)
		case err == nil && !slices.Contains(claims, name):
			orphans = append(orphans, id)
		}
	}
	c.discardStaged(orphans)
}

// discardClosedStaged drops the actions of a record the startup closes without
// a loop. ids are the links it held before its stores were cleared.
func (r *Runner) discardClosedStaged(replyID, inbox string, ids []string) {
	if len(ids) == 0 {
		return
	}
	if err := wsinbox.DiscardStagedActions(inbox, ids); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: discard staged actions: %v\n", replyID, err)
	}
}
