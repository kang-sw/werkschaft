package execjob

import (
	"reflect"
	"sort"
	"unsafe"
)

// residentValueBytes charges string contents and slice backing arrays,
// including nested row metadata. Fixed headers are charged by the job base.
func residentValueBytes(v reflect.Value) int64 {
	switch v.Kind() {
	case reflect.String:
		return int64(v.Len())
	case reflect.Slice:
		n := int64(v.Cap()) * int64(v.Type().Elem().Size())
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return n
		}
		for i := 0; i < v.Len(); i++ {
			n += residentValueBytes(v.Index(i))
		}
		return n
	case reflect.Array:
		var n int64
		for i := 0; i < v.Len(); i++ {
			n += residentValueBytes(v.Index(i))
		}
		return n
	case reflect.Struct:
		var n int64
		for i := 0; i < v.NumField(); i++ {
			n += residentValueBytes(v.Field(i))
		}
		return n
	}
	return 0
}

// residentBytesLocked charges the struct, 2 KiB for channels, indexes and
// synchronization bookkeeping, dynamic metadata, preview arrays, and ring
// backing storage. It reads only memory. Caller holds h.mu.
func (h *Hosted) residentBytesLocked(j *hostedJob) int64 {
	n := int64(unsafe.Sizeof(*j)) + 2048 + residentValueBytes(reflect.ValueOf(j.row))
	n += residentValueBytes(reflect.ValueOf(j.real))
	n += int64(len(j.remoteCancelAddress) + len(j.remoteCancelToken) + len(j.origin) + len(j.scriptPath) + len(j.lockStopOutcome) + len(j.stopNotice))
	if j.out != nil {
		j.out.rings.mu.Lock()
		n += int64(unsafe.Sizeof(*j.out)) + int64(cap(j.out.recs))*int64(unsafe.Sizeof(ringRecord{}))
		for i := j.out.head; i < len(j.out.recs); i++ {
			n += int64(cap(j.out.recs[i].data))
		}
		// Partial front trimming may retain an evicted prefix of one chunk.
		if j.out.head < len(j.out.recs) {
			n += ringChunkMax
		}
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
	h.forget(dropped, ids, claim)
}

// pruneHistoryLocked keeps each owner's newest eligible jobs during ordinary
// pruning. The byte budget overrides that floor, but never eligibility guards.
// A prune can retire more than 200 rows at once: keeping their output resident
// until SQLite recovers would defeat the hard byte budget. Each victim leaves
// only a tombstone; admission refuses once pending deletes and live holders
// fill HostedMaxJobs. Failed deletes retain their claims/ID reservations through
// forget, so retry capacity never permits ID reuse or blocks memory release.
func (h *Hosted) pruneHistoryLocked() ([]*hostedJob, []string, uint64) {
	claim := h.claimLocked()
	var candidates []*hostedJob
	shares := map[string]int{}
	eligible := map[string]int{}
	var used int64
	finished := 0
	for _, j := range h.jobs {
		used += h.residentBytesLocked(j)
		if !j.row.Terminal() {
			continue
		}
		finished++
		shares[j.row.Owner]++
		if j.holderPinned || h.retiring[j.row.ID] > 0 || j.row.Notice == NoticePending || j.delivering || stopNoticeOwedLocked(j) {
			continue
		}
		candidates = append(candidates, j)
		eligible[j.row.Owner]++
	}
	sort.Slice(candidates, func(a, b int) bool {
		x, y := candidates[a].row, candidates[b].row
		if x.EndedAt != y.EndedAt {
			return x.EndedAt < y.EndedAt
		}
		if x.StartedAt != y.StartedAt {
			return x.StartedAt < y.StartedAt
		}
		return x.ID < y.ID
	})
	var dropped []*hostedJob
	var ids []string
	for len(candidates) > 0 && (used > h.opts.MaxResidentBytes || finished > h.opts.MaxHistoryJobs) {
		victim := -1
		for i, j := range candidates {
			if eligible[j.row.Owner] <= h.opts.MinOwnerRetained {
				continue
			}
			if victim < 0 || shares[j.row.Owner] > shares[candidates[victim].row.Owner] {
				victim = i
			}
		}
		if victim < 0 {
			if used <= h.opts.MaxResidentBytes {
				break
			}
			for i, j := range candidates {
				if victim < 0 || shares[j.row.Owner] > shares[candidates[victim].row.Owner] {
					victim = i
				}
			}
		}
		old := candidates[victim]
		used -= h.residentBytesLocked(old)
		finished--
		shares[old.row.Owner]--
		eligible[old.row.Owner]--
		candidates = append(candidates[:victim], candidates[victim+1:]...)
		delete(h.jobs, old.row.ID)
		h.recordEvictedLocked(old.row.ID, old.row.Owner)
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
