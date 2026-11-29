package wslive

import (
	"encoding/json"
	"path/filepath"
	"sort"
)

// SeedRing writes records another ring already named (a companion session's
// chat history carried across a session handoff) into the ring at dir under
// their original names and stamps. Keeping the names makes a repeated or
// chained seed skip every entry dir already holds, and sorts the carried
// history before anything the receiving session writes. Records whose name
// is not a valid entry name, that dir already holds, or that would fall below
// the RingHistoryCap retention floor of the merged ring (and so be evicted
// on arrival) are skipped. The stored format is the one AppendRing writes
// (segment lines when pinned, per-entry .json files otherwise), so every
// reader, old or new, reads the seeded entries as ordinary history.
//
// A pinned ring checks names against its RAM copy and takes one batched
// segment append; an unpinned ring lists its names once and writes one
// atomic .json per record (the external-writer path). Returns how many
// records were written; on error, the records written before it (observers
// are notified of exactly those).
//
// SeedRing is meant for bootstrapping a fresh ring, before it rotates past
// its first segment: seeded names usually predate the receiving ring's own,
// and a rotated multi-segment ring would hold those older stamps in a
// higher-sequence segment, which segment pruning does not order by name.
func SeedRing(dir string, records []RingRecord) (int, error) {
	fresh := make([]RingRecord, 0, len(records))
	seen := make(map[string]struct{}, len(records))
	for _, rec := range records {
		at, ok := parseRingNameStamp(rec.Name)
		if !ok {
			continue
		}
		if _, dup := seen[rec.Name]; dup {
			continue
		}
		seen[rec.Name] = struct{}{}
		rec.At = at
		fresh = append(fresh, rec)
	}
	if len(fresh) == 0 {
		return 0, nil
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].Name < fresh[j].Name })

	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(true); err != nil {
				rm.mu.Unlock()
				return 0, err
			}
			fresh = seedFilter(fresh, len(rm.records), func(i int) string { return rm.records[i].Name })
			if len(fresh) == 0 {
				rm.mu.Unlock()
				return 0, nil
			}
			n, evicted, err := rm.appendRecordsNLocked(fresh)
			cleanDir := rm.dir
			rm.mu.Unlock()
			if n > 0 || len(evicted) > 0 {
				notifyRingObservers(cleanDir, fresh[:n], evicted)
			}
			return n, err
		}
		rm.mu.Unlock()
	}

	clean := filepath.Clean(dir)
	held, err := listRingNames(clean)
	if err != nil {
		return 0, err
	}
	fresh = seedFilter(fresh, len(held), func(i int) string { return held[i] })
	if len(fresh) == 0 {
		return 0, nil
	}
	for i, rec := range fresh {
		raw, err := json.Marshal(rec.RingEntry)
		if err == nil {
			err = writeLegacyRingRaw(clean, rec.Name, raw)
		}
		if err != nil {
			if i > 0 {
				notifyRingObservers(clean, fresh[:i], nil)
			}
			return i, err
		}
	}
	evicted := trimLegacyRing(clean)
	notifyRingObservers(clean, fresh, evicted)
	return len(fresh), nil
}

// seedFilter drops from fresh (sorted, distinct names) every record the
// target ring already holds, and every record that would sit below the
// retention floor once merged: when held plus fresh exceed RingHistoryCap,
// the oldest surplus names of the union are evicted on arrival, so a fresh
// record among them is never written. held is the target's sorted name list,
// given as its length and an accessor.
func seedFilter(fresh []RingRecord, n int, held func(int) string) []RingRecord {
	out := fresh[:0]
	for _, rec := range fresh {
		i := sort.Search(n, func(i int) bool { return held(i) >= rec.Name })
		if i >= n || held(i) != rec.Name {
			out = append(out, rec)
		}
	}
	surplus := n + len(out) - RingHistoryCap
	if surplus <= 0 {
		return out
	}
	// Walk the union's oldest surplus names; the fresh ones among them are
	// a prefix of out (both lists are sorted).
	drop, h := 0, 0
	for k := 0; k < surplus; k++ {
		if drop < len(out) && (h >= n || out[drop].Name < held(h)) {
			drop++
		} else {
			h++
		}
	}
	return out[drop:]
}
