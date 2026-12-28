package wsagent

import (
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"strings"
)

// QueuedInput is one drained dashboard input waiting for its turn.
type QueuedInput struct {
	// Dashboard delivery evidence stays process-local. Only board attribution
	// can use the IDs recovered from the top-level queue stamp.
	inboxIDs      []string
	boardInboxIDs []string
	// stagedIDs names the entries whose staged actions wait for this text.
	// Record.StagedInputs carries them over a restart.
	stagedIDs []string
	Operator  bool             `json:"operator,omitempty"`
	Text      string           `json:"text,omitempty"`
	Command   *wsinbox.Command `json:"command,omitempty"`
	// Exec marks an exec job's completion notice (Entry.ExecNotice): Text is
	// its <ws:exec> envelope, which the live ring shows as a background_exit
	// wake, not as the user's text. An older binary ignores the field and
	// shows the notice as it did before.
	Exec bool `json:"exec,omitempty"`
	// SystemNotice carries Entry.SystemNotice (a daemon notice such as a
	// capability grant change) through the queue: it is never a worker
	// instruction nor genuine external input (genuineExternalInput). An
	// older binary ignores the field (T0).
	SystemNotice bool `json:"system_notice,omitempty"`
	// WhiteboardFirst carries Entry.WhiteboardFirst through the queue, so a
	// retried board steer replays the same board stamp. It never changes the
	// whiteboard-only mode. An older binary ignores it.
	WhiteboardFirst bool `json:"whiteboard_first,omitempty"`
	// User marks a message the user typed (userOriginEntry), the only kind
	// for board sidecar input routing; it never changes the whiteboard-only
	// mode. An older binary ignores it.
	User bool `json:"user,omitempty"`
	// After is the send coverage before this input's drain.
	After uint64 `json:"after,omitempty"`
	// InboxClaims names the wsinbox runner-claims entries staged for a
	// confirmed steer that was requeued before acceptance. They move to
	// drained/ only once the next idle turn sends this input. An older binary
	// ignores it (T0).
	InboxClaims []string `json:"inbox_claims,omitempty"`
}

// QueuedInboxState copies delivery state while holding the conversation lock.
// It never returns the mutable Record.Queued slice or its backing storage.
func (r *Runner) QueuedInboxState(id string) wsdashboard.QueuedInboxState {
	r.mu.Lock()
	c := r.convs[id]
	summary := r.closedIndex[id]
	r.mu.Unlock()
	if c == nil {
		return wsdashboard.QueuedInboxState{HasQueued: summary.queuedCount > 0}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.queuedInboxStateLocked()
}

func (c *conv) queuedInboxStateLocked() wsdashboard.QueuedInboxState {
	state := wsdashboard.QueuedInboxState{HasQueued: len(c.rec.Queued) > 0, Draining: c.drainingInbox > 0, Running: c.turn, Epoch: c.inboxEpoch}
	// Queued batches carry their own identity after dispatch. During a drain,
	// use the IDs already published before queue recording. Any unidentified
	// recovered input makes the entire presentation uncertain.
	if !state.Draining {
		for _, input := range c.rec.Queued {
			if len(input.inboxIDs) == 0 {
				state.IDs = nil
				return state
			}
			state.IDs = append(state.IDs, input.inboxIDs...)
		}
		return state
	}
	for id := range c.queuedInboxIDs {
		state.IDs = append(state.IDs, id)
	}
	return state
}

// beginInboxDrain publishes the transition before any drain I/O. Callers
// register endInboxDrain only after this method has released mu.
func (c *conv) beginInboxDrain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainingInbox++
	c.inboxEpoch++
}

// inboxDrainSeal is the barrier-fresh snapshot taken at the exact
// synchronization point where a drain fixes its Send coverage: the
// genuine-admission sequences (inbox fresh seals and claimed-mail
// seals) the drain can cover. Admissions racing the drain keep a
// higher seal and stay owed a barrier-release wake.
type inboxDrainSeal struct {
	freshSeq     uint64
	mailFreshSeq uint64
}

// drainUnconfirmedInboxSealed is drainUnconfirmedInbox plus its seal;
// the plain wrapper keeps the existing callers (tests included) on the
// two-value form. The snapshot is taken under wmu together with
// the c.sends coverage read: every genuine admission (Send, PageInput's
// committed write, a scheduled prompt) notes its fresh seal under
// wmu+c.mu, and wmu is held for the whole drain, so no admission can
// advance a seal between the snapshot and the drain completing. A
// Send admitted after the drain releases wmu therefore keeps a higher
// seal than the drained records cover and can never be marked consumed
// by the turn those records submit. PageInput counts pageInputs, not
// sends, so the coverage value alone cannot stand in for this seal.
// The existing write mutex preserves Send/Drain coverage ordering while
// leaving the snapshot mutex available throughout inbox I/O.
func (c *conv) drainUnconfirmedInbox(steer bool, take func(wsinbox.Entry) bool) ([]wsinbox.Record, uint64) {
	records, covered, _ := c.drainUnconfirmedInboxSealed(steer, take)
	return records, covered
}

func (c *conv) drainUnconfirmedInboxSealed(steer bool, take func(wsinbox.Entry) bool) ([]wsinbox.Record, uint64, inboxDrainSeal) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	covered := c.sends
	seal := inboxDrainSeal{freshSeq: c.treeFreshSeq.Load(), mailFreshSeq: c.treeMailFreshSeq.Load()}
	c.mu.Unlock()
	var records []wsinbox.Record
	if steer {
		records, _ = wsinbox.DrainSteerWhere(c.inbox, take)
	} else {
		records, _ = wsinbox.Drain(c.inbox)
	}
	c.mu.Lock()
	c.trackInboxRecordsLocked(records)
	c.consumeHeldRecordsLocked(records)
	c.mu.Unlock()
	return records, covered, seal
}

func (c *conv) trackInboxRecordsLocked(records []wsinbox.Record) {
	if c.queuedInboxIDs == nil {
		c.queuedInboxIDs = make(map[string]bool)
	}
	for _, rec := range records {
		c.queuedInboxIDs[rec.ID()] = true
	}
}

// Every return from dispatch, including a failed send, closes the transition.
// Retain only IDs still associated with queued inputs; successful inputs have
// already been removed from that queue. No recovery data is written here.
func (c *conv) endInboxDrain() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drainingInbox--
	c.inboxEpoch++
	c.queuedInboxIDs = nil
	for _, input := range c.rec.Queued {
		if len(input.inboxIDs) > 0 && c.queuedInboxIDs == nil {
			c.queuedInboxIDs = make(map[string]bool)
		}
		for _, id := range input.inboxIDs {
			c.queuedInboxIDs[id] = true
		}
	}
}

// queuedInputTexts preserves the canonical dashboard envelopes without
// replaying delivery receipts, board actions or live events.
func queuedInputTexts(inputs []QueuedInput) []string {
	parts := make([]string, len(inputs))
	for i, input := range inputs {
		parts[i] = input.Text
	}
	return parts
}

func queuedFromRecords(recs []wsinbox.Record, from uint64, lead, keepClaims bool) []QueuedInput {
	var queue []QueuedInput
	var extraClaims []string
	for _, rec := range recs {
		if text := strings.TrimSpace(rec.Entry.Text()); text != "" {
			_, exec := rec.Entry.ExecNotice()
			var claims []string
			if keepClaims {
				claims = append(extraClaims, rec.Name)
				extraClaims = nil
			}
			queue = append(queue, QueuedInput{
				Text:            text,
				Operator:        lead && rec.Entry.Operator,
				inboxIDs:        []string{rec.ID()},
				stagedIDs:       stagedRecordIDs([]wsinbox.Record{rec}),
				After:           from,
				Exec:            exec,
				SystemNotice:    rec.Entry.SystemNotice,
				WhiteboardFirst: rec.Entry.WhiteboardFirst,
				User:            lead && userOriginEntry(rec.Entry),
				InboxClaims:     claims,
			})
		} else if keepClaims {
			extraClaims = append(extraClaims, rec.Name)
		}
	}
	if len(extraClaims) > 0 && len(queue) > 0 {
		queue[len(queue)-1].InboxClaims = append(queue[len(queue)-1].InboxClaims, extraClaims...)
	}
	return queue
}

// prepareDrainedInput retains drained input when a process start is deferred.
func (c *conv) prepareDrainedInput(durable bool, queue []QueuedInput, orphanClaims map[string]bool) bool {
	if c.proc == nil && !durable {
		// Re-ensure a process when the pre-drain boundary command peek was
		// superseded by a concurrent cancel or non-boundary input.
		if err := c.startProcess(); err != nil {
			if rotationPending(err) != nil {
				// This boundary was superseded after the drain. Retain every
				// claimed input for the successful replacement's normal kick.
				c.update(func(rec *Record) { rec.Queued = queue; rec.Drained, rec.Voided = c.drained, c.voided })
				if len(orphanClaims) > 0 {
					c.checkedOrphanClaims = true
				}
				c.holdPendingProcessStart(err)
				return false
			}
			if c.r.stopping.Load() {
				// The daemon is shutting down: the drained input is no longer in
				// the inbox, so only the record carries it to the next daemon,
				// whose start submits it. The turn never began; nothing settles.
				c.update(func(rec *Record) { rec.Queued = queue; rec.Drained, rec.Voided = c.drained, c.voided })
				if len(orphanClaims) > 0 {
					c.checkedOrphanClaims = true
				}
				return false
			}
			if errors.Is(err, errExecNotBound) {
				// BindExecJobs signals the inbox and the kick retries. Retain
				// the queue in memory without adding a recovery write here.
				c.setStatus(func() { c.rec.Queued = queue })
				if len(orphanClaims) > 0 {
					c.checkedOrphanClaims = true
				}
				return false
			}
			var refused *admissionRefusal
			if errors.As(err, &refused) {
				c.refuseStart(refused)
				if dead := c.r.deadBindingRefusal(c.record(), refused.checkout); dead != nil {
					c.closeDeadAfterRefusal(dead)
				}
				return false
			}
			c.setStatus(func() { c.lastErr, c.wakeRefused = err.Error(), false })
			fmt.Fprintf(c.r.opts.Log, "agent %s: start: %v\n", c.rec.ReplyID, err)
			c.live.writeSnapshot()
			c.r.notify(c.rec.ReplyID, c.rec.Root)
			c.settleOrRetry(TurnFailed, err.Error(), c.sendCount())
			// As kickInput's start failure: after the settlement, so the
			// startup scan's kick does not start this attempt again.
			c.markFailedStart()
			return false
		}
		c.setStatus(func() { c.wakeRefused = false })
	}
	return true
}
