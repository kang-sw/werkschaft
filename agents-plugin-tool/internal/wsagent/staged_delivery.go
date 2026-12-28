package wsagent

import (
	"fmt"
	"maps"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// stagedDelivery follows the staged actions of claimed inbox entries until the
// harness takes their text (staged_inputs.go keeps which text holds which
// entry). The loop owns it. The journal on disk is the durable half, so a
// restart starts from the zero value and recoverStaged.
type stagedDelivery struct {
	// open holds the entries neither accepted nor dropped yet. The value is nil
	// once the journal has the actions. Otherwise it could not take them, and
	// this is their only copy.
	open     map[string]*wsinbox.StagedDelivery
	accepted []string // taken by the harness, not reported yet
	// unprepared holds actions the harness took without a marker, not reported
	// yet. handed names them, reported or not, while a store still holds their
	// text: a replayed receipt must not report them again.
	unprepared []wsinbox.StagedDelivery
	handed     map[string]bool
	retry      []string // reported with an error, for the next inbox pass
	failed     bool     // the last report failed, with or without IDs in retry
	// quiet is set once no accepted action waited for a replay. It saves the
	// check on later inbox passes until the next acceptance.
	quiet bool
}

func (s *stagedDelivery) track(id string, unprepared *wsinbox.StagedDelivery) {
	if s.open == nil {
		s.open = map[string]*wsinbox.StagedDelivery{}
	}
	s.open[id] = unprepared
}

// stagedIDSet returns nil, which holds nothing, for no IDs.
func stagedIDSet(ids []string) map[string]bool {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// appendStagedIDs appends those of more that ids does not hold yet.
func appendStagedIDs(ids, more []string) []string {
	if len(more) == 0 {
		return ids
	}
	seen := make(map[string]bool, len(ids)+len(more))
	for _, id := range ids {
		seen[id] = true
	}
	for _, id := range more {
		if !seen[id] {
			seen[id] = true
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
// their text and lets the claims go. What the journal cannot take stays in
// memory with the entry, and the text is delivered all the same. It writes
// files, never the board.
func (c *conv) prepareStaged(recs []wsinbox.Record) {
	ids := stagedRecordIDs(recs)
	if len(ids) == 0 {
		return
	}
	unprepared, err := wsinbox.PrepareStagedActionsWithFallback(c.inbox, recs)
	c.stagedError("prepare", err)
	for _, id := range ids {
		c.staged.track(id, nil)
	}
	for _, d := range unprepared {
		c.staged.track(d.EntryID, &d)
	}
}

// noteStagedAccepted records in memory that the harness took the text of ids.
// It is safe under inputMu; the caller flushes once it holds no lock.
func (c *conv) noteStagedAccepted(ids []string) {
	if len(ids) == 0 {
		return
	}
	var prepared []string
	for _, id := range ids {
		d := c.staged.open[id]
		delete(c.staged.open, id)
		switch {
		case c.staged.handed[id]:
		case d != nil:
			if c.staged.handed == nil {
				c.staged.handed = map[string]bool{}
			}
			c.staged.handed[id] = true
			c.staged.unprepared = append(c.staged.unprepared, *d)
		default:
			prepared = append(prepared, id)
		}
	}
	c.staged.accepted = appendStagedIDs(c.staged.accepted, prepared)
}

// flushStaged reports what noteStagedAccepted recorded, behind what an earlier
// report left. The caller holds none of c.mu, c.wmu and inputMu.
func (c *conv) flushStaged() {
	if len(c.staged.accepted) == 0 && len(c.staged.unprepared) == 0 {
		return
	}
	ids, unprepared := appendStagedIDs(c.staged.retry, c.staged.accepted), c.staged.unprepared
	c.staged.accepted, c.staged.retry, c.staged.unprepared = nil, nil, nil
	c.reportStaged(ids, unprepared)
}

func (c *conv) acceptStaged(ids []string) {
	c.noteStagedAccepted(ids)
	c.flushStaged()
}

// reportStaged passes unprepared on for good: only ids are repeated after an
// error.
func (c *conv) reportStaged(ids []string, unprepared []wsinbox.StagedDelivery) {
	c.staged.quiet, c.staged.failed = false, false
	var err error
	if report := c.r.opts.StagedActions; report != nil {
		err = report(c.rec.ReplyID, ids, unprepared)
	} else {
		err = wsinbox.AcceptStagedActions(c.inbox, ids)
		c.forgetUnprepared(unprepared)
	}
	if err != nil {
		c.staged.retry, c.staged.failed = ids, true
		c.stagedError("accept", err)
	}
}

// forgetUnprepared removes the markers that failed prepares may have left, so
// a restart does not take them for prepared ones.
func (c *conv) forgetUnprepared(unprepared []wsinbox.StagedDelivery) {
	if len(unprepared) == 0 {
		return
	}
	ids := make([]string, len(unprepared))
	for i, d := range unprepared {
		ids[i] = d.EntryID
	}
	c.stagedError("discard unprepared", wsinbox.DiscardStagedActions(c.inbox, ids))
}

// retryStaged runs on each inbox pass. It repeats a failed report, or asks for
// another replay while accepted actions still wait for one.
func (c *conv) retryStaged() {
	if c.staged.failed {
		ids := c.staged.retry
		c.staged.retry = nil
		c.reportStaged(ids, nil)
		return
	}
	if c.staged.quiet || c.r.opts.StagedActions == nil {
		return
	}
	if !wsinbox.HasStagedActions(c.inbox) {
		c.staged.quiet = true
		return
	}
	c.reportStaged(nil, nil)
}

func (c *conv) discardStaged(ids []string) {
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		delete(c.staged.open, id)
	}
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
	if len(c.staged.open)+len(c.staged.handed) == 0 || c.deferRecordPersist {
		return // an uncommitted record change can still restore its links
	}
	held := stagedIDSet(c.heldStagedIDs())
	maps.DeleteFunc(c.staged.handed, func(id string, _ bool) bool { return !held[id] })
	var gone []string
	for id := range c.staged.open {
		if !held[id] {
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
		for _, id := range c.heldStagedIDs() {
			c.staged.track(id, nil)
		}
		return
	}
	if len(ids) == 0 {
		return
	}
	names, err := wsinbox.ClaimNames(c.inbox)
	c.stagedError("read the claims of", err)
	held, claims := stagedIDSet(c.heldStagedIDs()), stagedIDSet(names)
	var orphans []string
	for _, id := range ids {
		name, _ := wsinbox.NameForID(id)
		switch {
		case held[id]:
			c.staged.track(id, nil)
		case err == nil && !claims[name]:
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

// discardUnclaimedStaged is discardClosedStaged for a close that leaves the
// claims in place: a revived conversation still delivers a claimed entry. When
// the claims cannot be read, that revival sorts the markers out.
func (r *Runner) discardUnclaimedStaged(replyID, inbox string, ids []string) {
	if len(ids) == 0 {
		return
	}
	names, err := wsinbox.ClaimNames(inbox)
	if err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: read the claims of staged actions: %v\n", replyID, err)
		return
	}
	claims := stagedIDSet(names)
	var gone []string
	for _, id := range ids {
		if name, _ := wsinbox.NameForID(id); !claims[name] {
			gone = append(gone, id)
		}
	}
	r.discardClosedStaged(replyID, inbox, gone)
}
