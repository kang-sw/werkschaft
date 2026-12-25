package execjob

import (
	"cmp"
	"container/heap"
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
			len(r.LockMode)+len(r.LockOutcome)+len(r.LockPriority)+len(r.CallReason)+
			len(r.RemoteCleanupState)+len(r.LockFetchStatus)+len(r.HolderID)+
			len(r.State)+len(r.Error)+len(r.Notice)+len(r.Origin)+
			len(r.RaceGroup)+len(r.RaceOutcome)+
			len(j.raceToken)+len(j.raceAddress)+len(j.raceLostWinner)+
			len(j.raceDisp.Outcome)+len(j.raceDisp.Winner)+len(j.raceDisp.Extra)+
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
	h.retryScripts()
	h.mu.Lock()
	if !h.started || h.closed {
		h.mu.Unlock()
		return
	}
	dropped, ids, claim := h.pruneHistoryLocked()
	h.mu.Unlock()
	h.publishHistoryDrops(dropped)
	h.forget(dropped, ids, claim)
}

// Only terminal rows were removed. Flush their proof deletions without
// rebuilding active lock metadata or invoking Track/Untrack.
func (h *Hosted) publishHistoryDrops(dropped []*hostedJob) {
	if len(dropped) == 0 {
		return
	}
	h.lockMu.Lock()
	h.syncRemoteCleanupProofs()
	h.lockMu.Unlock()
	h.hudChanged()
}

// These intrusive indexes and charges are owned exclusively by h.mu.
// Admission, restore, completion and metadata snapshots refresh the charge;
// every removal unlinks before the job leaves h.jobs.
type retentionLink struct {
	job        *hostedJob
	prev, next *retentionLink
}
type retentionList struct{ head, tail *retentionLink }

func (l *retentionList) insert(n *retentionLink, j *hostedJob) {
	// Restore and most live completions append at the tail. A late holder
	// exit can carry an earlier stop time, so both lists need ordered insertion.
	if l.tail != nil && compareRetentionAge(l.tail.job, j) > 0 {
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
	key   string
	jobs  retentionList
	count int
	// at is this share's slot in retentionIndex.heap; -1 while a prune has
	// parked it (it cannot yield a victim in the current pass).
	at int
}

// retentionHeap orders owners by largest terminal share, then by their oldest
// retained row. Every add/remove fixes only the touched owner, so victim
// selection reads the top in O(1) and never ranges over every owner.
type retentionHeap []*retentionShare

func (q retentionHeap) Len() int { return len(q) }
func (q retentionHeap) Less(a, b int) bool {
	if q[a].count != q[b].count {
		return q[a].count > q[b].count
	}
	return compareRetentionAge(q[a].jobs.head.job, q[b].jobs.head.job) < 0
}
func (q retentionHeap) Swap(a, b int) {
	q[a], q[b] = q[b], q[a]
	q[a].at, q[b].at = a, b
}
func (q *retentionHeap) Push(value any) {
	owner := value.(*retentionShare)
	owner.at = len(*q)
	*q = append(*q, owner)
}
func (q *retentionHeap) Pop() any {
	last := len(*q) - 1
	owner := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	owner.at = -1
	return owner
}

type retentionIndex struct {
	bytes    int64
	finished int
	jobs     retentionList
	owners   map[string]*retentionShare
	heap     retentionHeap
	// Owners unable to yield a victim above the floor stay off the heap
	// until pruning ends. Global fallback can still remove their rows.
	parked []*retentionShare
	// visits counts owner and candidate examinations, excluding the separately
	// owned script-unlink retry pass. Tests use it to assert that selection
	// cost does not grow with the number of owners or rows.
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
	fresh := owner == nil
	if fresh {
		owner = &retentionShare{key: j.row.Owner, at: -1}
		idx.owners[j.row.Owner] = owner
	}
	idx.jobs.insert(&j.retentionGlobal, j)
	owner.jobs.insert(&j.retentionOwner, j)
	owner.count++
	idx.finished++
	if fresh {
		heap.Push(&idx.heap, owner)
	} else if owner.at >= 0 {
		heap.Fix(&idx.heap, owner.at)
	}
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
	idx.finished--
	if owner.count == 0 {
		delete(idx.owners, j.row.Owner)
		if owner.at >= 0 {
			heap.Remove(&idx.heap, owner.at)
		}
		return
	}
	if owner.at >= 0 {
		heap.Fix(&idx.heap, owner.at)
	}
}

// retentionUnparkLocked returns every parked owner that still holds terminal
// rows to the heap, in O(parked log owners).
func (h *Hosted) retentionUnparkLocked() {
	idx := &h.retention
	for i, owner := range idx.parked {
		idx.parked[i] = nil
		if owner.at < 0 && owner.count > 0 && idx.owners[owner.key] == owner {
			heap.Push(&idx.heap, owner)
		}
	}
	idx.parked = idx.parked[:0]
}
func (h *Hosted) retentionGuardedLocked(j *hostedJob) bool {
	return !j.row.Terminal() || j.scriptPath != "" || devPendingLocked(j) || j.scriptCleaning || j.outputPending > 0 || j.holderPinned || h.retiring[j.row.ID] > 0 || j.row.Notice == NoticePending || j.delivering || stopNoticeOwedLocked(j)
}

func compareRetentionAge(a, b *hostedJob) int {
	if c := cmp.Compare(a.row.EndedAt, b.row.EndedAt); c != 0 {
		return c
	}
	if c := cmp.Compare(a.endSeq, b.endSeq); c != 0 {
		return c
	}
	if c := cmp.Compare(a.row.StartedAt, b.row.StartedAt); c != 0 {
		return c
	}
	return cmp.Compare(a.row.ID, b.row.ID)
}

// retentionFirstLocked returns the owner's oldest eligible row only when
// the owner has more eligible rows than the floor.
// Looking ahead only floor+1 eligible rows preserves the established eligible
// floor without rebuilding/sorting candidates. Guarded rows never count
// toward that floor and are never selected.
func (h *Hosted) retentionFirstLocked(owner *retentionShare) *hostedJob {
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
		if eligible > h.opts.MinOwnerRetained {
			return first
		}
	}
	return nil
}

// Select by largest terminal share, then the owner's oldest eligible row.
// Owners leave the heap in (share desc, oldest retained row asc) order.
// A top share at or below the floor means no owner can exceed it,
// so selection ends without visiting another owner. An eligible
// head beats every later owner of its share, whose heads are all younger, so
// the common pick reads one owner. Only a guarded head makes the next owners
// of that share worth reading, and only while their heads are older than the
// best eligible row found. An owner left without a victim is parked for the
// rest of the pass, so repeated picks never re-walk it. Each pick therefore
// costs O(floor + guarded rows examined) plus O(log owners) per heap move.
func (h *Hosted) retentionVictimLocked() *hostedJob {
	idx := &h.retention
	var best *hostedJob
	share := 0
	var held []*retentionShare
	for len(idx.heap) > 0 {
		owner := idx.heap[0]
		idx.visits++
		if owner.count <= h.opts.MinOwnerRetained {
			break
		}
		if best != nil && (owner.count != share || compareRetentionAge(owner.jobs.head.job, best) >= 0) {
			break
		}
		first := h.retentionFirstLocked(owner)
		if best == nil && first != nil && first == owner.jobs.head.job {
			return first
		}
		heap.Pop(&idx.heap)
		if first == nil {
			idx.parked = append(idx.parked, owner)
			continue
		}
		// Candidates return to the heap below; they stay valid for later picks.
		held = append(held, owner)
		if best == nil || compareRetentionAge(first, best) < 0 {
			best, share = first, owner.count
		}
	}
	for _, owner := range held {
		heap.Push(&idx.heap, owner)
	}
	return best
}

// pruneHistoryLocked keeps each owner's newest eligible jobs during ordinary
// pruning. Either hard limit overrides that floor, but never eligibility guards.
// A prune can retire more than 200 rows at once: keeping their metadata
// until SQLite recovers would defeat the hard byte budget. Each victim leaves
// only a tombstone; admission refuses once pending deletes and live holders
// fill HostedMaxJobs. Failed deletes retain their claims/ID reservations through
// forget, so retry capacity never permits ID reuse or blocks memory release.
func (h *Hosted) pruneHistoryLocked() ([]*hostedJob, []string, uint64) {
	return h.pruneHistoryWithReserveLocked(0)
}

// A pending launch adds metadata bytes but no finished row. Include those
// bytes in budget checks and eviction reasons without charging the index.
func (h *Hosted) pruneHistoryWithReserveLocked(reservedBytes int64) ([]*hostedJob, []string, uint64) {
	idx := &h.retention
	overLimit := func() bool {
		return idx.bytes+reservedBytes > h.opts.MaxResidentBytes || idx.finished > h.opts.MaxHistoryJobs
	}
	cutoff := h.opts.Now().Add(-h.opts.HistoryTTL).UnixMilli()
	expired := idx.jobs.head != nil && idx.jobs.head.job.row.EndedAt < cutoff
	if !overLimit() && !expired {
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
	if !overLimit() {
		return dropped, ids, claim
	}
	dropForLimit := func(old *hostedJob) {
		used, finished := idx.bytes+reservedBytes, idx.finished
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
	defer h.retentionUnparkLocked()
	for overLimit() {
		old := h.retentionVictimLocked()
		if old == nil {
			break
		}
		dropForLimit(old)
	}
	// Shares can only shrink while h.mu holds guards stable. Once no owner
	// exceeds the eligible floor, walk the remaining history oldest first.
	for n := idx.jobs.head; n != nil && overLimit(); {
		old := n.job
		n = n.next // Removal clears the link.
		idx.visits++
		if !h.retentionGuardedLocked(old) {
			dropForLimit(old)
		}
	}
	return dropped, ids, claim
}
