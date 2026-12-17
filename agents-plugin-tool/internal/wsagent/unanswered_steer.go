package wsagent

import (
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Unconfirmed native writes use the same recoverable claim as ACP. A
// process exit before staging leaves the original entries for orphan recovery.
// Keep inbox I/O off mu and serialize the snapshot against Send with wmu.
func (c *conv) claimSteerInputs(take func(wsinbox.Entry) bool) (recs []wsinbox.Record, candidate, covered uint64) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.deferRecordPersist {
		return nil, 0, 0
	}
	held, err := wsinbox.Held(c.inbox)
	if err != nil {
		return nil, 0, 0
	}
	c.mu.Lock()
	c.syncHeldSnapshotLocked(held)
	c.mu.Unlock()
	held = slices.DeleteFunc(held, func(r wsinbox.Record) bool {
		return !r.Entry.Steer || r.Entry.Command != nil || take != nil && !take(r.Entry)
	})
	recs, err = wsinbox.ClaimInputs(c.inbox, held)
	c.mu.Lock()
	if c.drainingInbox > 0 {
		c.trackInboxRecordsLocked(recs)
	}
	c.consumeHeldRecordsLocked(recs)
	candidate, covered = c.steerPrefixLocked(len(recs), err == nil)
	c.mu.Unlock()
	return recs, candidate, covered
}

func steerClaimNames(recs []wsinbox.Record) []string {
	names := make([]string, len(recs))
	for i, rec := range recs {
		names[i] = rec.Name
	}
	return names
}

func inboxCandidate(id string, seq int, queued []QueuedInput) unansweredInput {
	in := unansweredInput{ID: id, Seq: seq, Queued: queued}
	for _, q := range queued {
		in.InboxIDs = append(in.InboxIDs, q.inboxIDs...)
	}
	return in
}

func mailCandidates(batch []durableSteer, firstSeq int) []unansweredInput {
	entries := make([]unansweredInput, len(batch))
	for i, s := range batch {
		text := s.Clean
		if text == "" {
			text = s.Text
		}
		entries[i] = unansweredInput{ID: s.ID, Mail: s.Mail, Text: text}
		if firstSeq > 0 {
			entries[i].Seq = firstSeq + i
		}
	}
	return entries
}

// A crash can leave a claim between the receipt commit and the move to
// drained. Reconcile only names still on disk during the existing orphan
// check. An accepted entry's provenance is never another input to submit.
func (c *conv) reconcileSteerClaims(orphan []wsinbox.Record) []wsinbox.Record {
	j := c.rec.UnansweredInputs
	if j == nil || len(orphan) == 0 {
		return orphan
	}
	accepted := make(map[string]bool)
	for _, in := range j.Entries[:j.pendingStart()] {
		for _, q := range in.Queued {
			for _, name := range q.InboxClaims {
				accepted[name] = true
			}
		}
	}
	var ack []string
	orphan = slices.DeleteFunc(orphan, func(r wsinbox.Record) bool {
		if !accepted[r.Name] {
			return false
		}
		ack = append(ack, r.Name)
		return true
	})
	c.finishSteerClaims(ack, true)
	return orphan
}

func (c *conv) finishSteerClaims(names []string, saved bool) {
	c.finishSteerReceipt(names, nil, saved, false)
}

// update publishes to RAM even if persistence failed or is deferred. Never
// retire a claim or publish a deferred bubble on that basis. Retry at the
// next inbox boundary after the record flush.
func (c *conv) finishSteerReceipt(names []string, live []wslive.Event, saved, quiet bool) {
	c.pendingSteerClaims = append(c.pendingSteerClaims, names...)
	c.pendingSteerLive = append(c.pendingSteerLive, live...)
	if saved {
		c.publishSteerReceipt(quiet)
	}
}

func (c *conv) retrySteerClaims() {
	c.publishSteerReceipt(c.replaying)
}

func (c *conv) publishSteerReceipt(quiet bool) {
	if len(c.pendingSteerClaims) == 0 && len(c.pendingSteerLive) == 0 {
		return
	}
	c.wmu.Lock()
	pending := c.recordDirty || c.deferRecordPersist
	c.wmu.Unlock()
	if pending || c.pendingSettlement != nil && c.pendingSettlement.decision == settlementCoverage {
		return
	}
	if n := len(c.pendingSteerClaims); n != 0 {
		if err := wsinbox.AcknowledgeClaims(c.inbox, c.pendingSteerClaims); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: acknowledge steered claims: %v\n", c.rec.ReplyID, err)
		} else {
			c.pendingSteerClaims = nil
			c.inboxMutated(n)
		}
	}
	if len(c.pendingSteerLive) > 0 {
		live := c.pendingSteerLive
		c.pendingSteerLive = nil
		c.applyLive(live)
		c.changed(quiet)
	}
}
