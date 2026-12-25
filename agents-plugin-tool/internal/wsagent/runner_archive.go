package wsagent

import (
	"context"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

var _ wsdashboard.SessionArchiveRuntime = (*Runner)(nil)

// SetArchivePromoter binds the daemon's explicit-action cold-session lookup.
// Callbacks run without runner or conversation locks.
func (r *Runner) SetArchivePromoter(fn func(context.Context, string) (bool, error)) {
	r.archiveHooksMu.Lock()
	r.archivePromoter = fn
	r.archiveHooksMu.Unlock()
}

// SetArchiveLocator supplies all surviving copies, including conflicts, for purge.
func (r *Runner) SetArchiveLocator(fn func(string) []string) {
	r.archiveHooksMu.Lock()
	r.archiveLocator = fn
	r.archiveHooksMu.Unlock()
}

func (r *Runner) promoteUnknown(id string) (bool, error) {
	r.archiveHooksMu.RLock()
	fn := r.archivePromoter
	r.archiveHooksMu.RUnlock()
	if fn == nil {
		return false, nil
	}
	return fn(context.Background(), id)
}

// historicalStoppedRegistrationProof reports positive durable evidence that a
// retained holder association ended: the registration names the same session,
// records HostPID 0 with HostStopped and a parseable stop time and exit result,
// and preserves the lead/shared versus agent ownership shape. Closed-record
// holder-busy exemptions require this proof rather than ClosedAt alone.
func historicalStoppedRegistrationProof(rec Record, reg wsdashboard.Registration) bool {
	if reg.ReplyID != rec.ReplyID || reg.Project != rec.Root || reg.Harness != rec.Backend ||
		reg.HostPID != 0 || !reg.HostStopped || reg.HostStoppedAt == "" ||
		(reg.HostExitReason == "" && reg.HostExitCode == nil && reg.HostExitSignal == nil) {
		return false
	}
	if _, err := time.Parse(time.RFC3339, reg.HostStoppedAt); err != nil {
		return false
	}
	if rec.Lead {
		if !reg.Hosted || reg.Agent {
			return false
		}
		if shared := rec.SharedHolderID(); reg.SharedHolderID != "" && reg.SharedHolderID != shared {
			return false
		}
	} else if !reg.Agent || reg.Hosted || reg.SharedHolderID != "" {
		return false
	}
	return true
}

func recordArchiveFactsWithProof(rec Record, holderStopped bool) wsdashboard.ArchiveRuntimeFacts {
	parse := func(s string) time.Time { t, _ := time.Parse(time.RFC3339Nano, s); return t }
	f := wsdashboard.ArchiveRuntimeFacts{
		Known: true, Closed: rec.ClosedAt != "", Retired: rec.ClosedAt != "" || rec.handedOff(),
		Lead: rec.Lead, CompanionRole: rec.CompanionRole, MiniOwnerReplyID: rec.MiniOwnerReplyID,
		UserMessagePreRouter: rec.topLevelInteractiveLead() && rec.UserMessagePreRouter,
		LastActiveAt:         parse(rec.LastActiveAt), CreatedAt: parse(rec.CreatedAt), EndedAt: parse(rec.ClosedAt),
		UnreadMail: len(rec.Mail), TurnOpen: rec.TurnOpen,
		Busy: rec.QuotaContinuation != nil || rec.PendingCompaction != nil || rec.DurableTurn != nil ||
			(rec.HolderID != "" && !holderStopped),
	}
	if f.EndedAt.IsZero() && rec.handedOff() {
		f.EndedAt = parse(rec.HandedOffAt)
	}
	if rec.Parent != nil {
		f.Parent = rec.Parent.ReplyID
	}
	return f
}

func recordArchiveFacts(rec Record) wsdashboard.ArchiveRuntimeFacts {
	return recordArchiveFactsWithProof(rec, false)
}

// ArchiveFacts is bounded by ids and reads only the runner's resident metadata.
// No cold record or inbox is loaded during bulk classification.
func (r *Runner) ArchiveFacts(ids []string) map[string]wsdashboard.ArchiveRuntimeFacts {
	out := make(map[string]wsdashboard.ArchiveRuntimeFacts, len(ids))
	for _, id := range ids {
		r.mu.Lock()
		c := r.convs[id]
		rec, known := r.closedRecordLocked(id)
		f := recordArchiveFacts(rec)
		if s, ok := r.closedIndex[id]; ok {
			f = s.archiveFacts
		}
		parked := r.parked[id]
		transition := r.unparking[id] != nil || r.expiring[id] != nil || r.closing
		r.mu.Unlock()
		if c != nil {
			c.mu.Lock()
			f = recordArchiveFacts(c.rec)
			f.TurnOpen = f.TurnOpen || c.turn
			f.Busy = f.Busy || c.holding || c.compactPending != nil
			c.mu.Unlock()
			known = true
		}
		if !known {
			continue
		}
		f.Known, f.Resident, f.Parked = true, c != nil, parked
		f.Busy = f.Busy || transition
		f.ExecLive = r.execLive(id)
		// CronHeld's nil cannot prove an inbox empty (nor report read failures).
		// Defer authoritative inbox checks to the per-group detach boundary.
		f.CronUnverified = true
		if r.mini != nil {
			r.mini.mu.Lock()
			e := r.mini.leads[id]
			r.mini.mu.Unlock()
			if e != nil {
				// Mini actions hold entry.mu while calling the runner. Never wait for
				// that action while the archive owner holds its own mutex.
				if e.mu.TryLock() {
					f.MiniReplyID = e.rec.MiniReplyID
					e.mu.Unlock()
				} else {
					f.Busy = true
				}
			}
		}
		out[id] = f
	}
	return out
}

// ArchiveDetach drops only RAM ownership. It never deletes or rewrites records.
func (r *Runner) ArchiveDetach(id string) error {
	r.parkedWatchMu.Lock()
	defer r.parkedWatchMu.Unlock()
	// Authoritative bounded cold check, outside registry/conversation locks.
	held, complete, err := wsinbox.HeldComplete(wsinbox.Dir(wsdashboard.SessionDir(r.opts.Dir, id)))
	if err != nil || !complete || len(held) != 0 {
		return wsdashboard.ErrArchiveBusy
	}
	r.mu.Lock()
	if r.convs[id] != nil || r.unparking[id] != nil || r.expiring[id] != nil || r.execLive(id) != 0 || r.closing {
		r.mu.Unlock()
		return wsdashboard.ErrArchiveBusy
	}
	rec, ok := r.closedRecordLocked(id)
	f := recordArchiveFacts(rec)
	if s, found := r.closedIndex[id]; found {
		f = s.archiveFacts
	}
	if f.TurnOpen || f.Busy || (!(f.Closed || f.Retired) && f.UnreadMail != 0) {
		r.mu.Unlock()
		return wsdashboard.ErrArchiveBusy
	}
	// Take the stop out before dropParkedLocked, whose usual asynchronous stop
	// would permit a directory rename while its mailbox watch still owns it.
	stop := r.parkStop[id]
	delete(r.parkStop, id)
	r.dropParkedLocked(id)
	r.removeClosedLocked(id)
	delete(r.deadRefusals, id)
	delete(r.mcpNamespaces, id)
	if ok {
		r.unindexChildLocked(rec)
	}
	r.mu.Unlock()
	if stop != nil {
		stop()
	}
	r.pruneClosedBase()
	return nil
}

// AdoptArchived restores exactly one record after a promotion or rollback,
// using startup's closed/handed-off classification without launching a process.
func (r *Runner) AdoptArchived(id string) error {
	if err := r.migrationAdmissionError(id); err != nil {
		return err
	}
	r.archiveAdoptMu.Lock()
	defer r.archiveAdoptMu.Unlock()
	r.mu.Lock()
	_, known := r.closedRecordLocked(id)
	known = known || r.convs[id] != nil || r.parked[id]
	closing := r.closing
	r.mu.Unlock()
	if known {
		return nil
	}
	if closing {
		return wsdashboard.ErrArchiveBusy
	}
	if r.meta == nil {
		return nil
	}
	ar, found, err := r.meta.Record(context.Background(), id)
	if err != nil {
		return err
	}
	if !found {
		return nil
	} // Standalone terminal sessions have no agent record.
	rec, err := decodeRecord("archived agent record", id, ar.JSON)
	if err != nil {
		return fmt.Errorf("adopt archived session %s: %w", id, err)
	}
	// A cold row may have bypassed startup reconciliation. Never publish
	// an incomplete destination as parked or as reopenable history.
	if rec.CloneIncomplete {
		r.deferMigrationRecovery(id)
		return conflict("cannot restore an incomplete session clone")
	}
	if r.durableProcess(rec.Backend) {
		rec = durableHistoryProjection(rec)
	}
	if rec.ClosedAt != "" || rec.handedOff() || rec.RetiredNonRecoverable || r.RetiredByMove(id) || r.archiveClosedBackend(rec.Backend) {
		r.loadClosed(rec)
	} else {
		r.loadParked(rec)
	}
	return nil
}

// ArchiveRelatedIDs discovers direct children from the resident ownership index.
// Callers walk the closure; no unrelated records or cold bodies are read.
func (r *Runner) ArchiveRelatedIDs(ids []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	found := map[string]bool{}
	for _, id := range ids {
		for _, kind := range []string{ParentLead, ParentConversation} {
			for child := range r.childrenIndex[ParentRef{Kind: kind, ReplyID: id}] {
				found[child] = true
			}
		}
	}
	out := make([]string, 0, len(found))
	for id := range found {
		out = append(out, id)
	}
	return out
}

var _ wsdashboard.SessionArchiveRelations = (*Runner)(nil)
var _ wsdashboard.SessionArchiveExpirer = (*Runner)(nil)

// ExpireArchived purges durable runner state for a retention-expired archived
// session after its directory has been quarantined. Refuses with ErrArchiveBusy
// if the session was revived, has active exec jobs, or still has live descendants.
func (r *Runner) ExpireArchived(id string) error {
	if err := r.closeOwnedMini(id); err != nil {
		return err
	}
	r.mu.Lock()
	if r.convs[id] != nil || r.parked[id] || r.unparking[id] != nil || r.expiring[id] != nil || r.execLive(id) != 0 || r.closing {
		r.mu.Unlock()
		return wsdashboard.ErrArchiveBusy
	}
	rec, ok, canDrop := r.canDropClosedLocked(id)
	if !canDrop || (!ok && (r.hasLiveDescendantsLocked(safeStopParent(id, false), nil) || r.hasLiveDescendantsLocked(safeStopParent(id, true), nil))) {
		r.mu.Unlock()
		return wsdashboard.ErrArchiveBusy
	}
	r.removeClosedLocked(id)
	delete(r.deadRefusals, id)
	delete(r.mcpNamespaces, id)
	r.dropParkedLocked(id)
	if ok {
		r.unindexChildLocked(rec)
	}
	r.mu.Unlock()
	r.pruneClosedBase()
	if !ok && r.meta != nil {
		if ar, found, err := r.meta.Record(context.Background(), id); err == nil && found {
			if decoded, err := decodeRecord("expired archived record", id, ar.JSON); err == nil {
				rec = decoded
				ok = true
			}
		}
	}
	if !r.CronKnown(id) {
		r.cronGone(id)
		if ok && rec.ReplyID != "" {
			r.removeWebResearchScratchOnPurge(rec)
			r.deleteDurableRecord(rec)
		} else if r.durableRecords != nil {
			r.durableProjections.Delete(id)
			if err := r.durableRecords.DeleteDurableAgentRecord(context.Background(), id); err != nil {
				fmt.Fprintf(r.opts.Log, "agent %s: delete durable record: %v\n", id, err)
			}
		}
		r.deleteMetaSession(id)
	}
	return nil
}
