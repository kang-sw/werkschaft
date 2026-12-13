package execjob

import (
	"cmp"
	"fmt"
	"unsafe"
)

const (
	residentJobBaseBytes    = int64(unsafe.Sizeof(hostedJob{})) + 2048
	residentOutputBaseBytes = int64(unsafe.Sizeof(JobOutput{}))
	residentRecordBytes     = int64(unsafe.Sizeof(ChunkRecord{}))
	residentStringBytes     = int64(unsafe.Sizeof(""))
)

func residentStringSliceBytes(values []string) int64 {
	n := int64(cap(values)) * residentStringBytes
	for _, value := range values {
		n += int64(len(value))
	}
	return n
}

// Fixed headers are included in residentJobBaseBytes. Charge all retained
// string contents and slice backing arrays directly, without reflection.
func residentJobMetadataBytes(j *hostedJob) int64 {
	r := &j.row
	n := residentJobBaseBytes + int64(
		len(r.ID)+len(r.Owner)+len(r.Tool)+len(r.Root)+len(r.Cwd)+
			len(r.RealRoot)+len(r.RealCwd)+len(r.Command)+len(r.Shell)+
			len(r.LockDomain)+len(r.LockLane)+len(r.LockProfile)+len(r.LockETA)+len(r.LockNotice)+
			len(r.ProbeID)+len(r.ProbeProfile)+len(r.ProbeLane)+len(r.ProbeResult)+
			len(r.LockMode)+len(r.LockOutcome)+len(r.LockPriority)+
			len(r.RemoteCleanupState)+len(r.LockFetchStatus)+len(r.HolderID)+
			len(r.State)+len(r.Error)+len(r.Notice)+
			len(j.remoteCancelAddress)+len(j.remoteCancelToken)+len(j.origin)+
			len(j.scriptPath)+len(j.lockStopOutcome)+len(j.stopNotice))
	n += residentStringSliceBytes(r.Argv) + residentStringSliceBytes(r.LockSync) +
		residentStringSliceBytes(r.LockFetch) + residentStringSliceBytes(j.real)
	for _, tail := range r.Tails {
		n += int64(cap(tail))
	}
	return n
}

// residentBytesLocked charges metadata only; output RAM belongs to the rings LRU.
// Caller holds h.mu; retention never needs rings.mu.
func (h *Hosted) residentBytesLocked(j *hostedJob) int64 {
	return residentJobMetadataBytes(j)
}

func (h *Hosted) pruneBeforeAdmit() {
	h.mu.Lock()
	if !h.started || h.closed {
		h.mu.Unlock()
		return
	}
	dropped, ids, claim := h.pruneHistoryLocked()
	h.mu.Unlock()
	if len(dropped) > 0 {
		// Only terminal rows were removed. Flush their proof deletions without
		// rebuilding active lock metadata or invoking Track/Untrack.
		h.lockMu.Lock()
		h.syncRemoteCleanupProofs()
		h.lockMu.Unlock()
		h.hudChanged()
	}
	h.forget(dropped, ids, claim)
}

// These intrusive indexes and charges are owned exclusively by h.mu.
// Admission, restore, completion and metadata snapshots refresh the charge;
// every removal unlinks before the job leaves h.jobs.
type retentionLink struct {
	job        *hostedJob
	prev, next *retentionLink
}
type retentionList struct{ head, tail *retentionLink }

func (l *retentionList) append(n *retentionLink, j *hostedJob, ordered bool) {
	// Restored rows arrive sorted at startup. Global live completion uses
	// endSeq order; owner fairness preserves EndedAt/StartedAt/ID ties.
	if ordered && l.tail != nil && compareRetentionAge(l.tail.job, j) > 0 {
		before := l.tail
		for before.prev != nil && compareRetentionAge(before.prev.job, j) > 0 {
			before = before.prev
		}
		n.job, n.prev, n.next = j, before.prev, before
		if before.prev != nil {
			before.prev.next = n
		} else {
			l.head = n
		}
		before.prev = n
		return
	}
	n.job, n.prev, n.next = j, l.tail, nil
	if l.tail != nil {
		l.tail.next = n
	} else {
		l.head = n
	}
	l.tail = n
}
func (l *retentionList) remove(n *retentionLink) {
	if n.prev != nil {
		n.prev.next = n.next
	} else {
		l.head = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else {
		l.tail = n.prev
	}
	*n = retentionLink{}
}

type retentionShare struct {
	jobs  retentionList
	count int
}
type retentionIndex struct {
	bytes    int64
	finished int
	jobs     retentionList
	owners   map[string]*retentionShare
	// visits counts candidate examinations, excluding the separately owned
	// script-unlink retry pass. Used to assert the constant-time budget path.
	visits uint64
}

func (h *Hosted) retentionRefreshLocked(j *hostedJob) {
	if h.jobs[j.row.ID] != j {
		return
	}
	idx := &h.retention
	charge := residentJobMetadataBytes(j)
	idx.bytes += charge - j.metadataBytes
	j.metadataBytes = charge
	if j.retentionGlobal.job != nil {
		return
	}
	if !j.row.Terminal() {
		return
	}
	if idx.owners == nil {
		idx.owners = make(map[string]*retentionShare)
	}
	owner := idx.owners[j.row.Owner]
	if owner == nil {
		owner = &retentionShare{}
		idx.owners[j.row.Owner] = owner
	}
	idx.jobs.append(&j.retentionGlobal, j, j.endSeq == 0)
	owner.jobs.append(&j.retentionOwner, j, true)
	owner.count++
	idx.finished++
}
func (h *Hosted) retentionRemoveLocked(j *hostedJob) {
	idx := &h.retention
	idx.bytes -= j.metadataBytes
	j.metadataBytes = 0
	if j.retentionGlobal.job == nil {
		return
	}
	idx.jobs.remove(&j.retentionGlobal)
	owner := idx.owners[j.row.Owner]
	owner.jobs.remove(&j.retentionOwner)
	owner.count--
	if owner.count == 0 {
		delete(idx.owners, j.row.Owner)
	}
	idx.finished--
}
func (h *Hosted) retentionGuardedLocked(j *hostedJob) bool {
	return !j.row.Terminal() || j.scriptPath != "" || j.holderPinned || h.retiring[j.row.ID] > 0 || j.row.Notice == NoticePending || j.delivering || stopNoticeOwedLocked(j)
}

func compareRetentionAge(a, b *hostedJob) int {
	if c := cmp.Compare(a.row.EndedAt, b.row.EndedAt); c != 0 {
		return c
	}
	if c := cmp.Compare(a.row.StartedAt, b.row.StartedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.row.ID, b.row.ID)
}

// Select by largest terminal share, then the owner's oldest eligible row.
// Looking ahead only floor+1 eligible rows preserves the established eligible
// floor without rebuilding/sorting candidates across the entire history.
// Guarded rows never count toward that floor and are never selected.
func (h *Hosted) retentionVictimLocked(protect bool) *hostedJob {
	var victim *hostedJob
	share := -1
	for _, owner := range h.retention.owners {
		var first *hostedJob
		eligible := 0
		for n := owner.jobs.head; n != nil; n = n.next {
			h.retention.visits++
			if h.retentionGuardedLocked(n.job) {
				continue
			}
			if first == nil {
				first = n.job
			}
			eligible++
			if !protect || eligible > h.opts.MinOwnerRetained {
				break
			}
		}
		if first == nil || (protect && eligible <= h.opts.MinOwnerRetained) {
			continue
		}
		if victim == nil || owner.count > share || (owner.count == share && compareRetentionAge(first, victim) < 0) {
			victim, share = first, owner.count
		}
	}
	return victim
}

// pruneHistoryLocked keeps each owner's newest eligible jobs during ordinary
// pruning. Either hard limit overrides that floor, but never eligibility guards.
// A prune can retire more than 200 rows at once: keeping their metadata
// until SQLite recovers would defeat the hard byte budget. Each victim leaves
// only a tombstone; admission refuses once pending deletes and live holders
// fill HostedMaxJobs. Failed deletes retain their claims/ID reservations through
// forget, so retry capacity never permits ID reuse or blocks memory release.
func (h *Hosted) pruneHistoryLocked() ([]*hostedJob, []string, uint64) {
	// Retry only terminal jobs that still own a failed unlink. This bounded
	// pass also runs within budget, so cleanup does not depend on byHolder or
	// another holder event. Jobs without spilled scripts perform no file I/O.
	for _, j := range h.jobs {
		if j.row.Terminal() && j.scriptPath != "" {
			h.removeScriptLocked(j)
		}
	}
	idx := &h.retention
	cutoff := h.opts.Now().Add(-h.opts.HistoryTTL).UnixMilli()
	expired := idx.jobs.head != nil && idx.jobs.head.job.row.EndedAt < cutoff
	if idx.bytes <= h.opts.MaxResidentBytes && idx.finished <= h.opts.MaxHistoryJobs && !expired {
		return nil, nil, 0
	}
	claim := h.claimLocked()
	var dropped []*hostedJob
	var ids []string
	drop := func(old *hostedJob, reason string) {
		h.retentionRemoveLocked(old)
		h.hudRemoveLocked(old)
		delete(h.jobs, old.row.ID)
		h.recordEvictedLocked(old.row.ID, old.row.Owner, reason)
		if h.byHolder[old.row.HolderID] == old {
			delete(h.byHolder, old.row.HolderID)
		}
		h.deleting[old.row.ID] = &tombstone{holder: old.row.HolderID, claim: claim}
		h.rings.Release(old.out)
		dropped = append(dropped, old)
		ids = append(ids, old.row.ID)
	}
	// TTL overrides owner floors, never lifecycle guards.
	for n := idx.jobs.head; n != nil && n.job.row.EndedAt < cutoff; {
		next := n.next
		idx.visits++
		if !h.retentionGuardedLocked(n.job) {
			drop(n.job, "finished history TTL expired")
		}
		n = next
	}
	if idx.bytes <= h.opts.MaxResidentBytes && idx.finished <= h.opts.MaxHistoryJobs {
		return dropped, ids, claim
	}
	for idx.bytes > h.opts.MaxResidentBytes || idx.finished > h.opts.MaxHistoryJobs {
		old := h.retentionVictimLocked(true)
		if old == nil {
			// All remaining eligible jobs are at the owner floor. Either hard
			// limit overrides that floor, retaining the same share/age ordering.
			old = h.retentionVictimLocked(false)
		}
		if old == nil {
			break
		}
		used, finished := idx.bytes, idx.finished
		reason := ""
		if used > h.opts.MaxResidentBytes {
			reason = fmt.Sprintf("resident bytes %d > limit %d", used, h.opts.MaxResidentBytes)
		}
		if finished > h.opts.MaxHistoryJobs {
			if reason != "" {
				reason += "; "
			}
			reason += fmt.Sprintf("finished history jobs %d > limit %d", finished, h.opts.MaxHistoryJobs)
		}
		drop(old, reason)
	}
	return dropped, ids, claim
}
