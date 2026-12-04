package wsagent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const nativeDiscardLeadGrace = 24 * time.Hour

func (r *Runner) hasOtherSlotSessionRef(excludeID, backend, slotID, sessionID string, now time.Time) bool {
	normSlot := wscred.NormalizeAccountSlotID(slotID)
	var convs []*conv
	var records []Record
	var coldIDs []string
	r.mu.Lock()
	for id, c := range r.convs {
		if id != excludeID {
			convs = append(convs, c)
		}
	}
	records = append(records, r.nativeDiscardStartup...)
	for id, s := range r.closedIndex {
		if id == excludeID || s.state.Backend != backend || wscred.NormalizeAccountSlotID(s.state.AccountSlotID) != normSlot {
			continue
		}
		_, draining := r.deadBindings[id]
		if !r.parked[id] && s.holderID == "" && !draining && !(s.state.ClosedAt == "" && s.state.HandedOffAt != "") &&
			!(s.state.Lead && !s.record().nativeDiscardedForClose() && (s.retiredAt.IsZero() || now.Sub(s.retiredAt) < nativeDiscardLeadGrace)) {
			continue
		}
		if rec, ok := r.closed[id]; ok {
			records = append(records, rec)
		} else {
			coldIDs = append(coldIDs, id)
		}
	}
	for id, binding := range r.deadBindings {
		if id != excludeID {
			records = append(records, binding.rec)
		}
	}
	r.mu.Unlock()
	matches := func(rec Record) bool {
		return rec.ReplyID != excludeID && rec.Backend == backend && rec.SessionID == sessionID &&
			wscred.NormalizeAccountSlotID(rec.AccountSlotID) == normSlot
	}
	// c.record takes c.mu; never nest it under the runner lock.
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
	for _, id := range coldIDs {
		rec, ok := r.loadClosedRecord(id)
		// An unreadable protected record cannot prove the source unshared.
		if !ok || matches(rec) {
			return true
		}
	}
	return false
}

func (r *Runner) cleanupMigratedSlotCopy(excludeID, backend, srcSlotID, srcHome, sessionID string) {
	if r == nil || sessionID == "" || srcHome == "" {
		return
	}
	d := r.nativeDiscarder(backend)
	if d == nil || r.managedSlotsRoot() == "" {
		return
	}
	if r.hasOtherSlotSessionRef(excludeID, backend, srcSlotID, sessionID, r.opts.Now()) {
		return
	}
	if err := d.DiscardNativeSession(context.Background(), DiscardSpec{
		SessionID: sessionID, AccountSlotID: wscred.NormalizeAccountSlotID(srcSlotID),
		SlotConfigDir: srcHome, ManagedSlotsRoot: r.managedSlotsRoot(),
	}); err != nil && r.opts.Log != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: migrated slot native session cleanup warning (%s/%s): %v\n", excludeID, backend, srcSlotID, err)
	}
}

func (r *Runner) managedSlotsRoot() string {
	if r == nil || strings.TrimSpace(r.opts.Dir) == "" {
		return ""
	}
	return filepath.Join(r.opts.Dir, "slots")
}

func (r *Runner) stampClosedNativeDiscarded(id string, at time.Time) (bool, error) {
	eligible := func() bool {
		s, ok := r.closedIndex[id]
		return r.convs[id] == nil && ok && s.state.ClosedAt != "" && !s.record().nativeDiscardedForClose()
	}
	r.mu.Lock()
	ok := eligible()
	r.mu.Unlock()
	if !ok {
		return false, nil
	}
	unlock, err := wsdashboard.LockRegistration(r.opts.Dir, id)
	if err != nil {
		return false, err
	}
	defer unlock()
	r.mu.Lock()
	ok = eligible()
	r.mu.Unlock()
	if !ok {
		return false, nil
	}
	rec, ok := r.loadClosedRecord(id)
	if !ok {
		return false, errUnknown
	}
	rec.NativeDiscardedAt = at.UTC().Format(time.RFC3339)
	if err := r.persistAgentRecord(wsdashboard.SessionDir(r.opts.Dir, id), rec); err != nil {
		return false, err
	}
	r.mu.Lock()
	if current, still := r.closedIndex[id]; still && current.openGen == rec.OpenGen && current.state.ClosedAt == rec.ClosedAt {
		current.nativeDiscardedAt = rec.NativeDiscardedAt
		r.closedIndex[id] = current
		r.bumpClosedRevLocked(id)
		if _, resident := r.closed[id]; resident {
			r.closed[id] = rec
		}
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	return true, nil
}
