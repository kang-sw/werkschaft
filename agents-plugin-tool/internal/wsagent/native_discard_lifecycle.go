package wsagent

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// hasOtherBackendSessionRef protects references across all slots, since a close
// removes migrated copies too. Cold payloads are recovered outside r.mu.
func (r *Runner) hasOtherBackendSessionRef(excludeID, backend, sessionID string, now time.Time) bool {
	var convs []*conv
	var records []Record
	var cold []string
	r.mu.Lock()
	for id, c := range r.convs {
		if id != excludeID {
			convs = append(convs, c)
		}
	}
	records = append(records, r.nativeDiscardStartup...)
	for id, s := range r.closedIndex {
		if id == excludeID || s.state.Backend != backend {
			continue
		}
		closedAt, err := time.Parse(time.RFC3339, s.state.ClosedAt)
		protected := r.parked[id] || s.holderID != "" || s.state.ClosedAt == "" && s.state.HandedOffAt != "" ||
			s.state.Lead && !s.record().nativeDiscardedForClose() && (err != nil || closedAt.IsZero() || now.Sub(closedAt) < nativeDiscardLeadGrace)
		if _, draining := r.deadBindings[id]; draining {
			protected = true
		}
		if !protected {
			continue
		}
		if rec, ok := r.closed[id]; ok {
			records = append(records, rec)
		} else {
			cold = append(cold, id)
		}
	}
	for id, binding := range r.deadBindings {
		if id != excludeID {
			records = append(records, binding.rec)
		}
	}
	r.mu.Unlock()
	matches := func(rec Record) bool {
		return rec.ReplyID != excludeID && rec.Backend == backend && rec.SessionID == sessionID
	}
	// Never acquire c.mu under r.mu.
	for _, c := range convs {
		if matches(c.record()) {
			return true
		}
	}
	for _, rec := range records {
		if matches(rec) {
			return true
		}
	}
	for _, id := range cold {
		rec, ok := r.loadClosedRecord(id)
		if !ok || matches(rec) {
			return true
		}
	}
	return false
}

func (r *Runner) discardChildNativeSession(rec *Record, now time.Time) bool {
	if r == nil || rec == nil || rec.Lead || rec.HolderID != "" || rec.nativeDiscardedForClose() {
		return false
	}
	d := r.nativeDiscarder(rec.Backend)
	if d == nil {
		return false
	}
	r.mu.Lock()
	binding, draining := r.deadBindings[rec.ReplyID]
	draining = draining && binding.rec.HolderID == ""
	r.mu.Unlock()
	if draining {
		return false
	}
	if rec.SessionID == "" {
		rec.NativeDiscardedAt = now.UTC().Format(time.RFC3339)
		return true
	}
	if r.managedSlotsRoot() == "" || r.hasOtherBackendSessionRef(rec.ReplyID, rec.Backend, rec.SessionID, now) {
		return false
	}
	if err := d.DiscardNativeSession(context.Background(), r.nativeDiscardSpec(*rec)); err != nil {
		r.logNativeDiscardWarning(*rec, err)
		return false
	}
	rec.NativeDiscardedAt = now.UTC().Format(time.RFC3339)
	return true
}

// discardRotatedNativeSession removes only the replaced native binding. The
// current record and its close marker belong to the replacement session.
func (r *Runner) discardRotatedNativeSession(replyID, backend, sessionID, accountSlotID string) {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		d := r.nativeDiscarder(backend)
		if d == nil || r.managedSlotsRoot() == "" ||
			r.hasOtherBackendSessionRef(replyID, backend, sessionID, r.opts.Now()) {
			return
		}
		rec := Record{ReplyID: replyID, Backend: backend, SessionID: sessionID, AccountSlotID: accountSlotID}
		if err := d.DiscardNativeSession(context.Background(), r.nativeDiscardSpec(rec)); err != nil {
			r.logNativeDiscardWarning(rec, err)
		}
	}()
}

func (r *Runner) nativeDiscardSpec(rec Record) DiscardSpec {
	return DiscardSpec{SessionID: rec.SessionID, AccountSlotID: wscred.NormalizeAccountSlotID(rec.AccountSlotID),
		SlotConfigDir: r.resolveAccountSlotHome(rec.Backend, rec.AccountSlotID), ManagedSlotsRoot: r.managedSlotsRoot(), SearchAllManagedSlots: true}
}

func (r *Runner) logNativeDiscardWarning(rec Record, err error) {
	if r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: native session discard warning (%s): %v\n", rec.ReplyID, rec.Backend, err)
	}
}

// persistClosedNativeRecord updates only the agent record and RAM indexes.
// Registration stays frozen after close. Callers serialize lifecycle changes.
func (r *Runner) persistClosedNativeRecord(rec Record) error {
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID), rec); err != nil {
		return err
	}
	r.mu.Lock()
	if current, ok := r.closedIndex[rec.ReplyID]; ok && current.openGen == rec.OpenGen && current.state.ClosedAt == rec.ClosedAt {
		current.nativeDiscardedAt = rec.NativeDiscardedAt
		current.holderID, current.hostPID = rec.HolderID, rec.HostPID
		r.closedIndex[rec.ReplyID] = current
		r.bumpClosedRevLocked(rec.ReplyID)
		if _, resident := r.closed[rec.ReplyID]; resident {
			r.closed[rec.ReplyID] = rec
		}
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return nil
}

// A complete inventory can prove an unlisted holder absent. A listed holder
// needs a successful Stop; failed stops retain their process fence.
func (r *Runner) finalizeOrphanChildHolders(stopped, present map[string]bool, dead []Record, complete bool) {
	deadIDs := map[string]bool{}
	for _, rec := range dead {
		deadIDs[rec.ReplyID] = true
	}
	var ids []string
	r.mu.Lock()
	for id, s := range r.closedIndex {
		if !s.state.Lead && s.state.ClosedAt != "" && s.holderID != "" && !deadIDs[id] &&
			(stopped[s.holderID] || complete && !present[s.holderID]) {
			ids = append(ids, id)
		}
	}
	r.mu.Unlock()
	for _, id := range ids {
		rec, ok := r.loadClosedRecord(id)
		if !ok {
			continue
		}
		rec.HolderID, rec.HostPID, rec.HolderSeq = "", 0, 0
		r.discardChildNativeSession(&rec, r.opts.Now())
		if err := r.persistClosedNativeRecord(rec); err != nil {
			r.logNativeDiscardWarning(rec, err)
		}
	}
}

const worktreeDiscardCapacity = 2

// acquireWorktreeDiscard runs on the conversation loop before wmu. Shutdown
// still owes committed deletion closes, so quit does not cancel admission.
// Deletion admission verified proc == nil and HolderID == "" under c.mu
// and fenced restarts. Discard markers may become stale when ClosedAt changes.
func (c *conv) acquireWorktreeDiscard() func() {
	c.mu.Lock()
	lead, sessionID, backend := c.rec.Lead, c.rec.SessionID, c.rec.Backend
	c.mu.Unlock()
	if lead || sessionID == "" || c.r.nativeDiscarder(backend) == nil || c.r.managedSlotsRoot() == "" {
		return nil
	}
	r := c.r
	r.worktreeDiscardOnce.Do(func() { r.worktreeDiscardSlots = make(chan struct{}, worktreeDiscardCapacity) })
	r.worktreeDiscardSlots <- struct{}{}
	return func() { <-r.worktreeDiscardSlots }
}
