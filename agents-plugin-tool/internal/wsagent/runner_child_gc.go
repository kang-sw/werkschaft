package wsagent

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

var _ wsdashboard.ChildGCPlanner = (*Runner)(nil)

// PrepareChildGC proves retained ancestry without hydrating cold records.
func (r *Runner) PrepareChildGC(ctx context.Context, id string) wsdashboard.ChildGCCommit {
	return r.prepareChildGC(ctx, id, nil)
}

// childGCRecordLocked reads only routing and end-state fields for the walk.
func (r *Runner) childGCRecordLocked(id string) (Record, bool) {
	if r.closing || r.convs[id] != nil || r.parked[id] || r.unparking[id] != nil || r.expiring[id] != nil {
		return Record{}, false
	}
	rec, ok := r.closed[id]
	if !ok {
		s, found := r.closedIndex[id]
		ok = found
		rec = Record{ReplyID: s.state.ID, Parent: s.state.Parent, Lead: s.state.Lead, ClosedAt: s.state.ClosedAt, HandedOffAt: s.state.HandedOffAt}
	}
	return rec, ok && rec.ReplyID == id && !rec.Lead && (rec.ClosedAt != "" || rec.HandedOffAt != "") && r.pendingSpawns[safeStopParent(id, false)] == 0
}

// step runs outside mu at chunk boundaries; tests use it as a causal barrier.
func (r *Runner) prepareChildGC(ctx context.Context, id string, step func()) wsdashboard.ChildGCCommit {
	r.mu.Lock()
	defer r.mu.Unlock()
	edges, transitions := r.descendantRev.Load(), r.childGCRev
	valid := func() bool {
		return ctx.Err() == nil && !r.closing && edges == r.descendantRev.Load() && transitions == r.childGCRev
	}
	if !valid() {
		return nil
	}
	if _, ok := r.childGCRecordLocked(id); !ok {
		return nil
	}
	budget := 64
	var walk func(string, int) bool
	walk = func(parentID string, depth int) bool {
		// Legal spawn depth is four. The generous fixed ceiling rejects cycles
		// without allocating a visited set or retaining a family-sized queue.
		if depth > 32 {
			return false
		}
		parent := safeStopParent(parentID, false)
		for child, present := range r.childrenIndex[parent] {
			if budget == 0 {
				r.mu.Unlock()
				if step != nil {
					step()
				}
				r.mu.Lock()
				// Never resume any suspended map iterator after a generation change.
				if !valid() {
					return false
				}
				budget = 64
			}
			budget--
			rec, ok := r.childGCRecordLocked(child)
			if !present || !ok || rec.Parent == nil || *rec.Parent != parent || !walk(child, depth+1) {
				return false
			}
		}
		return true
	}
	if !walk(id, 0) || !valid() {
		return nil
	}
	used := false // protected by r.mu, including failed detach attempts
	return func(detach func() bool) func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if used {
			return nil
		}
		used = true
		if !valid() {
			return nil
		}
		if _, ok := r.childGCRecordLocked(id); !ok || detach == nil {
			return nil
		}
		rec, _ := r.closedRecordLocked(id)
		if !detach() {
			return nil
		}
		r.removeClosedLocked(id)
		delete(r.deadRefusals, id)
		r.dropParkedLocked(id)
		return func() {
			r.pruneClosedBase()
			if !r.CronKnown(id) {
				r.cronGone(id)
				r.removeWebResearchScratchOnPurge(rec)
				r.deleteDurableRecord(rec)
				r.deleteMetaSession(id)
			}
		}
	}
}
