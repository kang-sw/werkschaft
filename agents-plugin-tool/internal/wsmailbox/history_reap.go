package wsmailbox

import (
	"container/heap"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func historyEntryBytes(e HistoryEntry) int64 {
	return int64(len(e.Name)+len(e.Direction)+len(e.Counterparty)+len(e.Body)) + 64
}

func historyWindowBytes(window []HistoryEntry) int64 {
	var n int64
	for _, e := range window {
		n += historyEntryBytes(e)
	}
	return n
}

func (st *state) recomputeHistoryBytes() {
	st.historyBytes = make(map[string]int64, len(st.History))
	st.totalHistoryBytes = 0
	for key, window := range st.History {
		n := historyWindowBytes(window)
		st.historyBytes[key] = n
		st.totalHistoryBytes += n
	}
}

func newestHistoryTime(window []HistoryEntry) (time.Time, bool) {
	var newest time.Time
	found := false
	for _, e := range window {
		if at, ok := HistoryTime(e.Name); ok && (!found || at.After(newest)) {
			newest, found = at, true
		}
	}
	return newest, found
}

func (st *state) sessionHistoryActive(key string, window []HistoryEntry, now time.Time, snap *activeSessionSet) bool {
	if _, armed := st.Listening[key]; armed {
		return true
	}
	id := ReplyID(key)
	if snap != nil {
		if _, ok := snap.replyIDs[id]; ok {
			return true
		}
	}
	if at, err := time.Parse(time.RFC3339Nano, st.Reply.Entries[id].LastSeen); err == nil && now.Sub(at) <= historyActiveWindow {
		return true
	}
	at, ok := newestHistoryTime(window)
	return ok && now.Sub(at) <= historyActiveWindow
}

func (in *instance) reapState(now time.Time) int64 {
	return in.st.reapAt(now, filepath.Join(in.cacheRoot, HistoryDirName))
}

// historyOrder is a total order, including damaged timestamps. Both whole
// windows and single-entry reselection use it, independent of map iteration.
type historyOrder struct {
	at        time.Time
	parsed    bool
	key, name string
}

func (a historyOrder) before(b historyOrder) bool {
	if a.parsed != b.parsed {
		return !a.parsed
	}
	if !a.at.Equal(b.at) {
		return a.at.Before(b.at)
	}
	if a.key != b.key {
		return a.key < b.key
	}
	return a.name < b.name
}

func (st *state) reapAt(now time.Time, legacyHistoryRoot string) (removedBytes int64) {
	// A shallow state copy may still own the old map/window. Replace only the
	// history map here, and clone trimmed slices so evicted bodies can be freed.
	st.History = maps.Clone(st.History)
	reaped := map[string]struct{}{}
	dropWindow := func(key string) {
		n := st.historyBytes[key]
		removedBytes += n
		st.totalHistoryBytes -= n
		delete(st.historyBytes, key)
		delete(st.History, key)
		reaped[key] = struct{}{}
	}
	for key, window := range st.History {
		if historyIdle(window, now) {
			dropWindow(key)
		}
	}
	// Baseline names remain a tombstone for early evictions: an unchanged
	// downgrade export must never resurrect a byte-capped window on reopen.
	prunedBaseline := false
	for key, names := range st.Baseline.History {
		if len(st.History[key]) != 0 {
			continue
		}
		expired := true
		for _, name := range names {
			at, ok := HistoryTime(name)
			if !ok || now.Sub(at) <= HistoryRetention {
				expired = false
				break
			}
		}
		if !expired {
			continue
		}
		if legacyHistoryRoot != "" {
			info, err := wsstate.Stat(filepath.Join(legacyHistoryRoot, key))
			if !os.IsNotExist(err) && (err != nil || now.Sub(info.ModTime()) <= HistoryRetention) {
				continue
			}
		}
		if !prunedBaseline {
			st.Baseline.History = maps.Clone(st.Baseline.History)
			prunedBaseline = true
		}
		delete(st.Baseline.History, key)
		// Count removed baseline bytes too, so startup relief persists a
		// baseline-only cleanup even when history was already absent.
		removedBytes += int64(len(key)) + 64
		for _, name := range names {
			removedBytes += int64(len(name)) + 4
		}
	}
	if prunedBaseline {
		st.revs.bumpBaselineOnly()
	}
	snap := activeSessions.Load()
	if snap != nil && snap.ready && st.totalHistoryBytes > historyByteCap {
		var closed []historyOrder
		for key, window := range st.History {
			if !st.sessionHistoryActive(key, window, now, snap) {
				at, ok := newestHistoryTime(window)
				closed = append(closed, historyOrder{at: at, parsed: ok, key: key})
			}
		}
		sort.Slice(closed, func(i, j int) bool { return closed[i].before(closed[j]) })
		for _, candidate := range closed {
			if st.totalHistoryBytes <= historyByteCap {
				break
			}
			dropWindow(candidate.key)
		}
		for _, floor := range []int{historyActiveProtectedCount, 1} {
			candidates := historyCandidates{}
			for key, window := range st.History {
				if len(window) > floor {
					candidates = append(candidates, oldestHistoryCandidate(key, window))
				}
			}
			heap.Init(&candidates)
			for st.totalHistoryBytes > historyByteCap && candidates.Len() > 0 {
				best := heap.Pop(&candidates).(historyCandidate)
				window := st.History[best.key]
				n := historyEntryBytes(window[best.index])
				window = slices.Delete(slices.Clone(window), best.index, best.index+1)
				st.History[best.key] = window
				st.historyBytes[best.key] -= n
				st.totalHistoryBytes -= n
				removedBytes += n
				reaped[best.key] = struct{}{}
				// Reinsert the changed session's new oldest eligible entry. The heap
				// reselects globally after each removal without rescanning every session.
				if len(window) > floor {
					heap.Push(&candidates, oldestHistoryCandidate(best.key, window))
				}
			}
		}

	}
	if len(reaped) > 0 {
		st.revs.bumpHistoryReap(slices.Sorted(maps.Keys(reaped)))
	}
	st.reapReply(now)
	return removedBytes
}

type historyCandidate struct {
	historyOrder
	index int
}

type historyCandidates []historyCandidate

func (h historyCandidates) Len() int           { return len(h) }
func (h historyCandidates) Less(i, j int) bool { return h[i].historyOrder.before(h[j].historyOrder) }
func (h historyCandidates) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *historyCandidates) Push(v any)        { *h = append(*h, v.(historyCandidate)) }
func (h *historyCandidates) Pop() any {
	old := *h
	v := old[len(old)-1]
	*h = old[:len(old)-1]
	return v
}

func oldestHistoryCandidate(key string, window []HistoryEntry) historyCandidate {
	var best historyCandidate
	for i, e := range window {
		at, ok := HistoryTime(e.Name)
		next := historyCandidate{historyOrder: historyOrder{at: at, parsed: ok, key: key, name: e.Name}, index: i}
		if i == 0 || next.historyOrder.before(best.historyOrder) {
			best = next
		}
	}
	return best
}
