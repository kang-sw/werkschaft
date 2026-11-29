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
// is not a valid entry name, or that dir already holds, are skipped. The
// stored format is the one AppendRing writes (segment lines when pinned,
// per-entry .json files otherwise), so every reader, old or new, reads the
// seeded entries as ordinary history.
//
// A pinned ring checks names against its RAM copy and takes one batched
// segment append; an unpinned ring lists its names once and writes one
// atomic .json per record (the external-writer path). Returns how many
// records were written.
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
			fresh = dropHeldNames(fresh, func(name string) bool {
				i := sort.Search(len(rm.records), func(i int) bool { return rm.records[i].Name >= name })
				return i < len(rm.records) && rm.records[i].Name == name
			})
			evicted, err := rm.appendRecordsLocked(fresh)
			cleanDir := rm.dir
			rm.mu.Unlock()
			if err != nil {
				return 0, err
			}
			notifyRingObservers(cleanDir, fresh, evicted)
			return len(fresh), nil
		}
		rm.mu.Unlock()
	}

	clean := filepath.Clean(dir)
	held, err := listRingNames(clean)
	if err != nil {
		return 0, err
	}
	fresh = dropHeldNames(fresh, func(name string) bool {
		i := sort.SearchStrings(held, name)
		return i < len(held) && held[i] == name
	})
	for i, rec := range fresh {
		raw, err := json.Marshal(rec.RingEntry)
		if err == nil {
			err = writeLegacyRingRaw(clean, rec.Name, raw)
		}
		if err != nil {
			notifyRingObservers(clean, fresh[:i], nil)
			return i, err
		}
	}
	evicted := trimLegacyRing(clean)
	notifyRingObservers(clean, fresh, evicted)
	return len(fresh), nil
}

// dropHeldNames filters records in place to those held reports absent.
func dropHeldNames(records []RingRecord, held func(string) bool) []RingRecord {
	out := records[:0]
	for _, rec := range records {
		if !held(rec.Name) {
			out = append(out, rec)
		}
	}
	return out
}
