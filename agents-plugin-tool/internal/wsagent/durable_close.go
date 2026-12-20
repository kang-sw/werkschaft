package wsagent

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

var errDurableStopping = conflict("durable sessions are stopping for Full Quit")

// errRunnerStopping refuses or classifies a non-durable start once
// BeginShutdown ran. Callers hold the input for the next daemon instead of
// failing the turn.
var errRunnerStopping = conflict("the daemon is shutting down; this start resumes on the next daemon")
var errDurableClose = errors.New("the durable session could not be marked closed")
var errDurableUnavailable = errors.New("the durable session record is unavailable")

// admitDurableTransition orders creation, process start and turn submission
// against Full Quit. The fence drains admitted steps before returning.
func (r *Runner) admitDurableTransition() (func(), error) {
	if r.durableStopping.Load() {
		return nil, errDurableStopping
	}
	r.durableAdmissionMu.RLock()
	if r.durableStopping.Load() {
		r.durableAdmissionMu.RUnlock()
		return nil, errDurableStopping
	}
	return r.durableAdmissionMu.RUnlock, nil
}

// FenceDurableStarts blocks new and waking durable sessions. A partial
// Full Quit resumes any wake that encountered the fence.
func (r *Runner) FenceDurableStarts() func() {
	r.durableStopping.Store(true)
	r.durableAdmissionMu.Lock()
	r.durableAdmissionMu.Unlock()
	return func() {
		r.durableStopping.Store(false)
		for _, session := range r.DurableSessions() {
			if !session.Unavailable {
				r.InboxChanged(session.ID)
			}
		}
	}
}

// DurableSessions lists open durable sessions, including sleeping ones
// and live projections whose private record is currently unavailable.
func (r *Runner) DurableSessions() []wsdashboard.DurableSession {
	type liveEntry struct {
		id string
		c  *conv
	}
	r.mu.Lock()
	live := make([]liveEntry, 0, len(r.convs))
	for id, c := range r.convs {
		live = append(live, liveEntry{id: id, c: c})
	}
	var sessions []wsdashboard.DurableSession
	for id, summary := range r.closedIndex {
		rec := summary.record()
		if r.convs[id] == nil && r.durableProcess(rec.Backend) && rec.ClosedAt == "" && rec.handedOff() {
			sessions = append(sessions, wsdashboard.DurableSession{ID: id, Unavailable: true})
		}
	}
	r.mu.Unlock()
	for _, e := range live {
		e.c.mu.Lock()
		ok := !e.c.closed && r.durableProcess(e.c.rec.Backend)
		e.c.mu.Unlock()
		if ok {
			sessions = append(sessions, wsdashboard.DurableSession{ID: e.id})
		}
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
	return sessions
}

// StopDurableSession closes an editable durable lifetime through the same
// descendant and exec fences as an explicit conversation close.
func (r *Runner) StopDurableSession(id string) error {
	rec, ok := r.memoryRecordOf(id)
	if !ok || !r.durableProcess(rec.Backend) || rec.ClosedAt != "" {
		return wsdashboard.ErrUnknownDurableSession
	}
	if rec.handedOff() {
		return errDurableUnavailable
	}
	_, err := r.CloseConversation(id)
	if err == errClosed || err == errUnknown {
		return wsdashboard.ErrUnknownDurableSession
	}
	return err
}

func (c *conv) closeDurable() error {
	_, err := c.closeDurableIf(nil)
	return err
}

func (c *conv) closeDurableIf(done func() bool) (bool, error) {
	// Committed claims already belong to the drained history. Only the
	// staged remainder is discarded after the close has committed.
	if err := c.ackInboxClaims(); err != nil {
		return false, fmt.Errorf("%w: acknowledge input: %w", errDurableClose, err)
	}
	send := c.prepareAbnormalExit("closed")
	now := c.r.opts.Now()
	selection := c.r.permissionSlot(c.rec.ReplyID, c.dir)
	selection.admission.Lock()
	closed, err := c.commitDurableRecordIf(done, func(rec *Record) {
		if done != nil {
			clearTransientQueues(rec)
		}
		rec.ClosedAt = now.UTC().Format(time.RFC3339)
		rec.OpenGen++
		finishActiveTurn(rec, now.UnixMilli())
		if rec.DurableTurn != nil {
			rec.DurableClosedTurnID = rec.DurableTurn.ID
		}
		rec.TurnOpen, rec.DurableTurn, rec.DurableSteers = false, nil, nil
		// Terminal durable close force-settles the union segment (see
		// finishClose for the non-durable path).
		settleActivitySegment(rec, now.UnixMilli())
		rec.Queued, rec.Mail, rec.Reports, rec.DurableInboxClaims = nil, nil, nil, nil
		rec.QuotaContinuation, rec.PendingCompaction, rec.UnansweredInputs = nil, nil, nil
		rec.Capability = ""
		rec.forgetMCP()
	}, func() {
		c.closed = true
	})
	selection.admission.Unlock()
	if err != nil {
		return false, fmt.Errorf("%w: %w", errDurableClose, err)
	}
	if !closed {
		return false, nil
	}
	if err := wsinbox.DiscardClaims(c.inbox); err != nil {
		// Reopen retries before the closed record can admit input again.
		fmt.Fprintf(c.r.opts.Log, "agent %s: discard closed inbox claims: %v\n", c.rec.ReplyID, err)
	}
	if send != nil {
		send()
	}
	c.finishClose()
	return true, nil
}
