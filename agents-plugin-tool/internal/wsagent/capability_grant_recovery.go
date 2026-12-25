package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Recover before starting any loops or attaching holders. Every record and
// permission selection must be available before checking cross-record reach.
// Persist repairs through the existing store before exposing recovered reach.
func (r *Runner) recoverCapabilityGrants(records []Record) {
	r.recoverCapabilityGrantsWith(records, canonicalWorktreePath)
}

func (r *Runner) recoverCapabilityGrantsWith(records []Record, canonical func(string) string) {
	byID := make(map[string]Record, len(records))
	for _, rec := range records {
		byID[rec.ReplyID] = rec
		r.refreshPermissionSelection(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID))
	}
	r.mu.Lock()
	r.grantStartupRecords = byID
	r.mu.Unlock()
	// Only records reached as ancestry or grant dependencies need canonical
	// roots. An inert closed inventory without grants performs no path reads.
	canonicalized := map[string]bool{}
	lookup := func(id string) (Record, bool) {
		rec, ok := byID[id]
		if ok && !canonicalized[id] {
			rec.Root = canonical(rec.Root)
			r.mu.Lock()
			byID[id] = rec
			r.mu.Unlock()
			canonicalized[id] = true
		}
		return rec, ok
	}
	// Visit both ancestry and grant dependencies first. The fallback sweep
	// below also handles malformed dependency graphs without trusting order.
	ordered := make([]Record, 0, len(records))
	seen := map[string]bool{}
	var visit func(Record)
	visit = func(rec Record) {
		if seen[rec.ReplyID] {
			return
		}
		seen[rec.ReplyID] = true
		if rec.Parent != nil {
			if parent, ok := lookup(rec.Parent.ReplyID); ok {
				visit(parent)
			}
		}
		for _, g := range r.grantsOf(rec.ReplyID, wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)).Active {
			if granter, ok := lookup(g.By); ok {
				visit(granter)
			}
		}
		ordered = append(ordered, rec)
	}
	for _, rec := range records {
		visit(rec)
	}
	records = ordered
	// Removal is monotone. Repeat to handle a descendant encountered before
	// its granter, including a crash halfway through a multihop cascade.
	for changed := true; changed; {
		changed = false
		for _, rec := range records {
			dir := wsdashboard.SessionDir(r.opts.Dir, rec.ReplyID)
			grants := r.grantsOf(rec.ReplyID, dir)
			keep := grants.Active[:0]
			removed := false
			for _, g := range grants.Active {
				reason := r.grantReasonWith(rec, g, lookup)
				if reason == "" && g.By == ownerGrantBy && !r.ownerGrantPathsIntact(g) {
					reason = GrantReasonInvalid
				}
				if reason != "" && (rec.Lead || g.By == ownerGrantBy) {
					r.logOwnerGrantRemoval(rec.ReplyID, g, reason)
				}
				if reason != "" {
					removed = true
					grants.remember(capabilityGrantEvent{ID: g.ID, Op: "revoke", By: g.By, At: r.opts.Now().UTC().Format(time.RFC3339Nano), Reason: reason, Summary: grantSummary(g)})
				} else {
					keep = append(keep, g)
				}
			}
			if !removed {
				continue
			}
			grants.Active = keep
			slot := r.permissionSlot(rec.ReplyID, dir)
			slot.mu.Lock()
			slot.grants = grants
			slot.grantRecoveryNarrowed = true
			if level := grants.appliedLevel(); level.rank() > 0 && level.rank() < slot.level.rank() {
				slot.level = level
			}
			level := slot.level
			slot.mu.Unlock()
			if err := r.writePermissionGrants(rec.ReplyID, dir, level, grants); err != nil {
				slot.mu.Lock()
				slot.err = err
				slot.mu.Unlock()
				// Block admission if the repair cannot be persisted.
				fmt.Fprintf(r.opts.Log, "agent %s: recover capability grants: %v\n", rec.ReplyID, err)
			}
			changed = true
		}
	}
}

// Holder reattach precedes publication of every startup conversation. Consult
// the complete startup snapshot when an ancestor has not been published yet.
func (r *Runner) grantRecordOf(id string) (Record, bool) {
	if rec, ok := r.memoryRecordOf(id); ok {
		return rec, true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.grantStartupRecords[id]
	return rec, ok
}
