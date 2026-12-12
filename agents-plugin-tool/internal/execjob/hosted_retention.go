package execjob

import (
	"cmp"
	"container/heap"
	"fmt"
	"slices"
	"unsafe"
)

const (
	residentJobBaseBytes    = int64(unsafe.Sizeof(hostedJob{})) + 2048
	residentOutputBaseBytes = int64(unsafe.Sizeof(JobOutput{}))
	residentRecordBytes     = int64(unsafe.Sizeof(ringRecord{}))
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

// residentOutputBytesLocked reads backing storage under the output's rings.mu.
func residentOutputBytesLocked(out *JobOutput) int64 {
	if out == nil {
		return 0
	}
	n := residentOutputBaseBytes + int64(cap(out.recs))*residentRecordBytes
	for i := out.head; i < len(out.recs); i++ {
		n += int64(cap(out.recs[i].data))
	}
	// Partial front trimming may retain an evicted prefix of one chunk.
	if out.head < len(out.recs) {
		n += ringChunkMax
	}
	return n
}

// residentBytesLocked charges the struct, 2 KiB for channels, indexes and
// synchronization bookkeeping, dynamic metadata, preview arrays, and ring
// backing storage. It reads only memory. Caller holds h.mu.
func (h *Hosted) residentBytesLocked(j *hostedJob) int64 {
	n := residentJobMetadataBytes(j)
	if j.out != nil {
		j.out.rings.mu.Lock()
		n += residentOutputBytesLocked(j.out)
		j.out.rings.mu.Unlock()
	}
	return n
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

type retentionCandidate struct {
	job   *hostedJob
	bytes int64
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

type retentionOwner struct {
	share int                  // All terminal jobs, including jobs guarded against eviction.
	jobs  []retentionCandidate // Oldest eligible job first.
	next  int
}

// Only the selected owner's share and oldest candidate change on a removal,
// so a heap preserves largest-share/oldest fairness in O(log owners) per job.
type retentionOwners []*retentionOwner

func (q retentionOwners) Len() int { return len(q) }
func (q retentionOwners) Less(a, b int) bool {
	if q[a].share != q[b].share {
		return q[a].share > q[b].share
	}
	return compareRetentionAge(q[a].jobs[q[a].next].job, q[b].jobs[q[b].next].job) < 0
}
func (q retentionOwners) Swap(a, b int)   { q[a], q[b] = q[b], q[a] }
func (q *retentionOwners) Push(value any) { *q = append(*q, value.(*retentionOwner)) }
func (q *retentionOwners) Pop() any {
	last := len(*q) - 1
	owner := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	return owner
}

// pruneHistoryLocked keeps each owner's newest eligible jobs during ordinary
// pruning. Either hard limit overrides that floor, but never eligibility guards.
// A prune can retire more than 200 rows at once: keeping their output resident
// until SQLite recovers would defeat the hard byte budget. Each victim leaves
// only a tombstone; admission refuses once pending deletes and live holders
// fill HostedMaxJobs. Failed deletes retain their claims/ID reservations through
// forget, so retry capacity never permits ID reuse or blocks memory release.
func (h *Hosted) pruneHistoryLocked() ([]*hostedJob, []string, uint64) {
	var used int64
	finished := 0
	// Retry only terminal jobs that still own a failed unlink. This bounded
	// pass also runs within budget, so cleanup does not depend on byHolder or
	// another holder event. Jobs without spilled scripts perform no file I/O.
	for _, j := range h.jobs {
		if j.row.Terminal() && j.scriptPath != "" {
			h.removeScriptLocked(j)
		}
	}
	// Every admitted job uses h.rings. One lock captures a consistent accounting
	// snapshot; the common within-budget path allocates no candidates or heap.
	h.rings.mu.Lock()
	for _, j := range h.jobs {
		used += residentJobMetadataBytes(j) + residentOutputBytesLocked(j.out)
		if j.row.Terminal() {
			finished++
		}
	}
	if used <= h.opts.MaxResidentBytes && finished <= h.opts.MaxHistoryJobs {
		h.rings.mu.Unlock()
		return nil, nil, 0
	}
	owners := make(map[string]*retentionOwner)
	candidates := make([]retentionCandidate, 0, finished)
	for _, j := range h.jobs {
		if !j.row.Terminal() {
			continue
		}
		owner := owners[j.row.Owner]
		if owner == nil {
			owner = &retentionOwner{}
			owners[j.row.Owner] = owner
		}
		owner.share++
		if j.scriptPath != "" || j.holderPinned || h.retiring[j.row.ID] > 0 || j.row.Notice == NoticePending || j.delivering || stopNoticeOwedLocked(j) {
			continue
		}
		candidates = append(candidates, retentionCandidate{job: j, bytes: residentJobMetadataBytes(j) + residentOutputBytesLocked(j.out)})
	}
	h.rings.mu.Unlock()
	slices.SortFunc(candidates, func(a, b retentionCandidate) int { return compareRetentionAge(a.job, b.job) })
	for _, candidate := range candidates {
		owner := owners[candidate.job.row.Owner]
		owner.jobs = append(owner.jobs, candidate)
	}
	queue := make(retentionOwners, 0, len(owners))
	for _, owner := range owners {
		if len(owner.jobs) > h.opts.MinOwnerRetained {
			queue = append(queue, owner)
		}
	}
	heap.Init(&queue)
	claim := h.claimLocked()
	var dropped []*hostedJob
	var ids []string
	hard := false
	for used > h.opts.MaxResidentBytes || finished > h.opts.MaxHistoryJobs {
		if len(queue) == 0 {
			if hard {
				break
			}
			// All remaining eligible jobs are at the owner floor. Rebuild once
			// for either hard limit; the same share/age ordering still applies.
			hard = true
			for _, owner := range owners {
				if owner.next < len(owner.jobs) {
					queue = append(queue, owner)
				}
			}
			if len(queue) == 0 {
				break
			}
			heap.Init(&queue)
		}
		owner := heap.Pop(&queue).(*retentionOwner)
		victim := owner.jobs[owner.next]
		owner.next++
		owner.share--
		if owner.next < len(owner.jobs) && (hard || len(owner.jobs)-owner.next > h.opts.MinOwnerRetained) {
			heap.Push(&queue, owner)
		}
		old := victim.job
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
		used -= victim.bytes
		finished--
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
	return dropped, ids, claim
}
