package wsagent

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// replySenders keeps the local reply ids among trusted delivery senders, in
// order and without repeats. Remote handles and mailbox names have none.
func replySenders(senders ...string) []string {
	var ids []string
	for _, sender := range senders {
		id := agentID(sender)
		if !isRemoteSender(sender) && wsmailbox.IsValidReplyID(id) && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// claimSenders returns the reply ids that delivered the claimed inbox entries.
func (c *conv) claimSenders(names []string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.deliverySenders) == 0 {
		return nil
	}
	byName := make(map[string]string, len(c.deliverySenders))
	for _, d := range c.deliverySenders {
		byName[d.name] = d.sender
	}
	senders := make([]string, len(names))
	for i, name := range names {
		senders[i] = byName[name]
	}
	return replySenders(senders...)
}

// openConversation reports whether id is a conversation of this runner that
// can still read its mail, resident or not.
func (r *Runner) openConversation(id string) bool {
	r.mu.Lock()
	c := r.convs[id]
	open := r.parked[id] || r.historicalLocked(id)
	r.mu.Unlock()
	if c != nil {
		return !c.isClosed()
	}
	return open
}

// failCodexWorkerRecovery is recoveryFailed for an open Codex worker turn whose
// remaining steers cannot be shown taken or not taken. The caller has already
// settled every steer the history does decide. The rest fail with the turn:
// sending them again could run them twice, so they leave the record and the
// inbox claims for good, and whoever sent them is asked to check first. reason
// reaches the log and the parent, so it must not carry a raw RPC error. It runs
// in the loop.
func (c *conv) failCodexWorkerRecovery(reason string) {
	c.failCodexWorkerRecoveryOn(c.proc, c.rec.HolderID, reason)
}

// failCodexWorkerRecoveryOn is failCodexWorkerRecovery for a caller that
// already dropped proc or holder from the conversation.
func (c *conv) failCodexWorkerRecoveryOn(proc any, holder, reason string) {
	rec := c.record()
	if len(c.steered) == 0 || rec.Backend != BackendCodex || rec.Lead || rec.Parent == nil || !rec.TurnOpen {
		c.recoveryFailedOn(proc, holder, reason)
		return
	}
	failed := c.steered
	c.steered = nil
	seqs := make([]int, len(failed))
	var claims []string
	for i, s := range failed {
		seqs[i] = s.Seq
		claims = append(claims, s.InboxClaims...)
		delete(c.steerLive, s.Seq)
		c.dropAmbientSteer(s.AmbientID)
		// A Wait for one of these sends ends with this failed turn.
		c.turnMark = max(c.turnMark, s.Mark)
	}
	c.mu.Lock()
	for send, d := range c.deliverySenders {
		// A later close must not also call them undeliverable.
		if slices.Contains(claims, d.name) {
			delete(c.deliverySenders, send)
		}
	}
	c.mu.Unlock()
	// Retire claims before clearing the saved steers. If acknowledgement
	// fails and the daemon crashes before retry, orphan recovery is at-least-once.
	// Do not persist failed names: the same disk fault may block that write,
	// and stale handled-name lists could silently lose input.
	acked := wsinbox.AcknowledgeClaims(c.inbox, claims)
	if acked == nil {
		c.inboxMutated(len(claims))
	}
	saved := c.update(func(rec *Record) {
		rec.dropUnanswered(seqs)
		c.applySteeredRecord(rec)
	})
	if acked != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: retire unconfirmed steer claims: %v\n", rec.ReplyID, acked)
		c.finishSteerClaims(claims, saved == nil)
	}
	c.tellUnconfirmed(failed, *rec.Parent, c.pendingSettlement == nil)
	c.recoveryFailedOn(proc, holder, fmt.Sprintf("%s; delivery of steer sequence %s to worker %s is unconfirmed, so check with the worker before sending that input again", reason, joinSeqs(seqs), AgentAddress(rec.ReplyID)))
}

// dropUnanswered removes the steers with these sequence numbers, accepted or
// not, so that no continuation carries them.
func (rec *Record) dropUnanswered(seqs []int) {
	j := rec.UnansweredInputs
	if j == nil {
		return
	}
	next := *j
	next.Entries = slices.DeleteFunc(slices.Clone(j.Entries), func(in unansweredInput) bool {
		return in.Seq > 0 && slices.Contains(seqs, in.Seq)
	})
	if len(next.Entries) == 0 {
		rec.UnansweredInputs = nil
		return
	}
	rec.UnansweredInputs = &next
}

// tellUnconfirmed sends each open sender one notice naming only its own steers.
// The parent needs none when the failed turn's own report reaches it.
func (c *conv) tellUnconfirmed(failed []steeredReport, parent ParentRef, parentTold bool) {
	var order []string
	bySender := map[string][]int{}
	for _, s := range failed {
		// The record is not trusted to hold only valid, distinct ids.
		for _, id := range replySenders(s.Senders...) {
			if bySender[id] == nil {
				order = append(order, id)
			}
			bySender[id] = append(bySender[id], s.Seq)
		}
	}
	for _, id := range order {
		if id == c.rec.ReplyID || id == parent.ReplyID && parentTold || !c.r.openConversation(id) {
			continue
		}
		// A failed post is logged there. The parent's report still names
		// these steers.
		_ = c.r.postParentNotice(ParentRef{ReplyID: id}, unconfirmedNotice(c.rec.ReplyID, bySender[id]))
	}
}

func unconfirmedNotice(worker string, seqs []int) string {
	return fmt.Sprintf("Delivery of your input to worker %s is unconfirmed (steer sequence %s). The worker's turn failed during recovery, and its history does not show whether it received that input. ws will not send it again. Check with the worker before sending it again.",
		AgentAddress(worker), joinSeqs(seqs))
}

func joinSeqs(seqs []int) string {
	out := make([]string, len(seqs))
	for i, seq := range seqs {
		out[i] = strconv.Itoa(seq)
	}
	return strings.Join(out, ", ")
}
