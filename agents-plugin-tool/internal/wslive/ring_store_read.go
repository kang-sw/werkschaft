package wslive

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func appendRingEntries(dir string, entries []RingEntry) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	records := make([]RingRecord, 0, len(entries))
	for _, entry := range entries {
		name, at, err := makeRingName(entry)
		if err != nil {
			return 0, err
		}
		records = append(records, RingRecord{RingEntry: entry, Name: name, At: at})
	}
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(true); err != nil {
				rm.mu.Unlock()
				return 0, err
			}
			n, evicted, err := rm.appendRecordsNLocked(records)
			cleanDir := rm.dir
			rm.mu.Unlock()
			notifyRingObservers(cleanDir, records[:n], evicted)
			return n, err
		}
		rm.mu.Unlock()
	}
	clean := filepath.Clean(dir)
	n := 0
	// Even a partial legacy append publishes its committed prefix. Trimming
	// stays once per append call, outside the per-entry write loop.
	defer func() {
		if n > 0 {
			evicted := trimLegacyRing(clean)
			notifyRingObservers(clean, records[:n], evicted)
		}
	}()
	for _, rec := range records {
		raw, err := json.Marshal(rec.RingEntry)
		if err != nil {
			return n, err
		}
		if err := writeLegacyRingRaw(clean, rec.Name, raw); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// appendRingNamed writes one pre-named frozen entry (SummaryCommits), refusing
// conflicting bytes for an already-present name. Pinned hosted rings append to
// their active JSONL segment; unpinned callers write an atomic .json file so
// they never race with or hold open a segment file.
func appendRingNamed(dir, name string, raw []byte) error {
	at, ok := parseRingNameStamp(name)
	if !ok {
		return fmt.Errorf("invalid ring entry name %q", name)
	}
	var entry RingEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return err
	}
	rec := RingRecord{RingEntry: entry, Name: name, At: at}
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(true); err != nil {
				rm.mu.Unlock()
				return err
			}
			idx := sort.Search(len(rm.records), func(i int) bool { return rm.records[i].Name >= name })
			if idx < len(rm.records) && rm.records[idx].Name == name {
				prior, err := json.Marshal(rm.records[idx].RingEntry)
				cleanDir := rm.dir
				rm.mu.Unlock()
				if err == nil && bytes.Equal(prior, raw) {
					notifyRingObservers(cleanDir, []RingRecord{rec}, nil)
					return nil
				}
				return fmt.Errorf("immutable summary turn already exists with different bytes")
			}
			evicted, err := rm.appendRecordsLocked([]RingRecord{rec})
			cleanDir := rm.dir
			rm.mu.Unlock()
			if err != nil {
				return err
			}
			notifyRingObservers(cleanDir, []RingRecord{rec}, evicted)
			return nil
		}
		rm.mu.Unlock()
	}
	clean := filepath.Clean(dir)
	if existing, found := readRingByName(clean, name); found {
		prior, err := json.Marshal(existing.RingEntry)
		if err == nil && bytes.Equal(prior, raw) {
			notifyRingObservers(clean, []RingRecord{rec}, nil)
			return nil
		}
		return fmt.Errorf("immutable summary turn already exists with different bytes")
	}
	if err := writeLegacyRingRaw(clean, name, raw); err != nil {
		return err
	}
	evicted := trimLegacyRing(clean)
	notifyRingObservers(clean, []RingRecord{rec}, evicted)
	return nil
}

func sliceRingPage(recs []RingRecord, before string, n int) RingPage {
	if len(recs) == 0 {
		return RingPage{End: true}
	}
	if before != "" {
		cut := sort.Search(len(recs), func(i int) bool { return recs[i].Name >= before })
		recs = recs[:cut]
	}
	if n < 0 {
		n = 0
	}
	start := len(recs) - n
	if start < 0 {
		start = 0
	}
	page := RingPage{End: start == 0}
	recs = recs[start:]
	if len(recs) > 0 {
		page.Before = recs[0].Name
		page.Records = make([]RingRecord, len(recs))
		copy(page.Records, recs)
	}
	return page
}

// RingFingerprint returns compact change-detection tokens for the ring at dir
// without reading file bodies or pinning closed/non-hosted rings in RAM.
// Pinned hosted rings are served directly from RAM with zero disk operations.
func RingFingerprint(dir string) ([]string, error) {
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		if !rm.closed && rm.loaded {
			if len(rm.records) == 0 {
				rm.mu.Unlock()
				return nil, nil
			}
			last := rm.records[len(rm.records)-1].Name
			gen, n := rm.gen, len(rm.records)
			rm.mu.Unlock()
			return []string{fmt.Sprintf("mem:%d:%d:%s", gen, n, last)}, nil
		}
		rm.mu.Unlock()
	}
	dirEntries, missing, err := readRingDirEntries(filepath.Clean(dir))
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, nil
	}
	tokens := make([]string, 0, len(dirEntries))
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if _, ok := parseRingSegmentSeq(name); ok {
			if info, ierr := de.Info(); ierr == nil {
				tokens = append(tokens, fmt.Sprintf("%s:%d:%d", name, info.Size(), info.ModTime().UnixNano()))
			} else {
				tokens = append(tokens, name)
			}
		} else if isRingEntryName(name) {
			tokens = append(tokens, name)
		}
	}
	sort.Strings(tokens)
	return tokens, nil
}

// RingWatermarkFingerprint fingerprints the complete disk generation without
// opening ring files. Errors never yield a usable partial fingerprint.
func RingWatermarkFingerprint(dir string) (string, error) {
	entries, missing, err := readRingDirEntries(filepath.Clean(dir))
	if err != nil {
		return "", err
	}
	if missing {
		return "empty", nil
	}
	return ringWatermarkEntries(entries)
}

func ringWatermarkEntries(entries []os.DirEntry) (string, error) {
	tokens := []string{}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if seq, ok := parseRingSegmentSeq(name); ok {
			info, err := de.Info()
			if err != nil {
				return "", err
			}
			tokens = append(tokens, fmt.Sprintf("seg:%d:%d:%d", seq, info.Size(), info.ModTime().UnixNano()))
		} else if isRingEntryName(name) {
			tokens = append(tokens, "legacy:"+name)
		}
	}
	if len(tokens) == 0 {
		return "empty", nil
	}
	sort.Strings(tokens)
	sum := sha256.Sum256([]byte(strings.Join(tokens, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

func listRingNames(dir string) ([]string, error) {
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(false); err != nil {
				return nil, err
			}
			if len(rm.records) == 0 {
				return nil, nil
			}
			names := make([]string, len(rm.records))
			for i, r := range rm.records {
				names[i] = r.Name
			}
			return names, nil
		}
	}
	clean := filepath.Clean(dir)
	dirEntries, missing, err := readRingDirEntries(clean)
	if err != nil {
		return nil, err
	}
	if missing {
		return nil, nil
	}
	var segSeqs []uint64
	seen := map[string]struct{}{}
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if seq, ok := parseRingSegmentSeq(name); ok {
			segSeqs = append(segSeqs, seq)
		} else if isRingEntryName(name) {
			seen[name] = struct{}{}
		}
	}
	sort.Slice(segSeqs, func(i, j int) bool { return segSeqs[i] < segSeqs[j] })
	for _, seq := range segSeqs {
		segNames, rerr := readSegmentNames(filepath.Join(clean, ringSegmentName(seq)))
		if rerr != nil {
			if errors.Is(rerr, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read conversation ring segment %s: %w", ringSegmentName(seq), rerr)
		}
		for _, name := range segNames {
			seen[name] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > RingHistoryCap {
		names = names[len(names)-RingHistoryCap:]
	}
	return names, nil
}

func readRingPage(dir, before string, n int) (RingPage, error) {
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(false); err != nil {
				return RingPage{}, err
			}
			return sliceRingPage(rm.records, before, n), nil
		}
	}
	return readRingPageWindow(filepath.Clean(dir), before, n)
}

// ReadPinnedRingTail returns the newest n records of dir's ring from RAM
// alone, oldest first: ok is false (and nothing is read) when the ring is not
// pinned, already closed, or not yet loaded into memory. It never touches
// disk, for readers that must omit the ring rather than fall back to its
// segments.
func ReadPinnedRingTail(dir string, n int) ([]RingRecord, bool) {
	rm := pinnedRing(dir)
	if rm == nil {
		return nil, false
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.closed || !rm.loaded {
		return nil, false
	}
	return sliceRingPage(rm.records, "", n).Records, true
}

// ReadPinnedRingTailWithLatestMail reads the newest n records and latest mail
// from a loaded pinned ring in RAM. It never loads segments from disk.
func ReadPinnedRingTailWithLatestMail(dir string, n int) (tail []RingRecord, latestMail *RingRecord, ok bool) {
	rm := pinnedRing(dir)
	if rm == nil {
		return nil, nil, false
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.closed || !rm.loaded {
		return nil, nil, false
	}
	tail = sliceRingPage(rm.records, "", n).Records
	for i := len(rm.records) - 1; i >= 0; i-- {
		if rm.records[i].Kind == RingMail {
			record := rm.records[i]
			latestMail = &record
			break
		}
	}
	return tail, latestMail, true
}

// ReadRingRecords returns all retained ring records for dir in chronological
// order (bounded by RingHistoryCap). Pinned rings are copied from RAM without
// disk reads; unpinned rings load once from disk (used for one-time index
// backfill and first-touch non-hosted reconciliation).
func ReadRingRecords(dir string) ([]RingRecord, error) {
	if rm := pinnedRing(dir); rm != nil {
		rm.mu.Lock()
		if !rm.closed {
			if err := rm.ensureLoadedLocked(false); err != nil {
				rm.mu.Unlock()
				return nil, err
			}
			out := append([]RingRecord(nil), rm.records...)
			rm.mu.Unlock()
			return out, nil
		}
		rm.mu.Unlock()
	}
	loaded, err := loadRingDir(filepath.Clean(dir), false)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return loaded.records, nil
}

// ReadRingRecordsForReconcile reads an authoritative disk snapshot. Unlike
// tolerant display reads, a failed legacy read rejects the snapshot so index
// reconciliation cannot interpret temporary unreadability as retention removal.
func ReadRingRecordsForReconcile(dir string) ([]RingRecord, error) {
	loaded, err := loadRingDirMode(filepath.Clean(dir), false, true)
	if err != nil {
		return nil, err
	}
	return loaded.records, nil
}

// readRingPageWindow reads only the window needed to satisfy an unpinned
// ReadRingPage(dir, before, n) call while enforcing RingHistoryCap: legacy
// .json files are filtered by `< before` and capped before opening any file,
// and segments are scanned newest-first stopping early only when the segment's
// recorded prevMax upper bound proves no earlier segment can supply an entry
// newer than the collected window (or shift the RingHistoryCap boundary).
func readRingPageWindow(dir, before string, n int) (RingPage, error) {
	if n < 0 {
		n = 0
	}
	dirEntries, missing, err := readRingDirEntries(dir)
	if err != nil {
		return RingPage{}, err
	}
	if missing {
		return RingPage{End: true}, nil
	}
	var segSeqs []uint64
	var legacy []string
	for _, de := range dirEntries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if seq, ok := parseRingSegmentSeq(name); ok {
			segSeqs = append(segSeqs, seq)
		} else if ValidRingName(name) {
			legacy = append(legacy, name)
		}
	}
	sort.Slice(segSeqs, func(i, j int) bool { return segSeqs[i] < segSeqs[j] })
	sort.Strings(legacy)

	// Fast path: legacy-only directory (no segments) enforces RingHistoryCap
	// and reads at most n files.
	if len(segSeqs) == 0 {
		if len(legacy) > RingHistoryCap {
			legacy = legacy[len(legacy)-RingHistoryCap:]
		}
		if before != "" {
			legacy = legacy[:sort.SearchStrings(legacy, before)]
		}
		start := len(legacy) - n
		if start < 0 {
			start = 0
		}
		page := RingPage{End: start == 0}
		window := legacy[start:]
		if len(window) > 0 {
			page.Before = window[0]
			page.Records = make([]RingRecord, 0, len(window))
			for _, name := range window {
				if rec, ok := readLegacyRingEntry(dir, name); ok {
					page.Records = append(page.Records, rec)
				}
			}
		}
		return page, nil
	}

	var legacyBefore, legacyAtOrAfter []string
	if before == "" {
		legacyBefore = legacy
	} else {
		cut := sort.SearchStrings(legacy, before)
		legacyBefore = legacy[:cut]
		legacyAtOrAfter = legacy[cut:]
	}

	newerNames := make(map[string]struct{}, len(legacyAtOrAfter))
	for _, name := range legacyAtOrAfter {
		newerNames[name] = struct{}{}
	}
	if len(newerNames) >= RingHistoryCap {
		return RingPage{End: true}, nil
	}

	hasOlder := false
	byNameCap := n + 1
	if byNameCap > RingHistoryCap {
		byNameCap = RingHistoryCap
	}
	byName := make(map[string]RingRecord, byNameCap)
	for i := len(segSeqs) - 1; i >= 0; i-- {
		seq := segSeqs[i]
		recs, prevMax, _, _, rerr := readSegmentFileWithMeta(filepath.Join(dir, ringSegmentName(seq)), false)
		if rerr != nil {
			if errors.Is(rerr, fs.ErrNotExist) {
				continue
			}
			return RingPage{}, fmt.Errorf("read conversation ring segment %s: %w", ringSegmentName(seq), rerr)
		}
		for _, rec := range recs {
			if before != "" && rec.Name >= before {
				newerNames[rec.Name] = struct{}{}
				continue
			}
			if _, exists := byName[rec.Name]; !exists {
				byName[rec.Name] = rec
			}
		}
		if len(newerNames) >= RingHistoryCap {
			return RingPage{End: true}, nil
		}
		if i > 0 && prevMax != "" && (before == "" || prevMax < before) {
			budget := RingHistoryCap - len(newerNames)
			need := n
			if need > budget {
				need = budget
			}
			strictlyNewer := 0
			for name := range byName {
				if name > prevMax {
					strictlyNewer++
				}
			}
			if strictlyNewer >= need && (budget <= n || len(byName) > need) {
				if len(byName) > need && budget > n {
					hasOlder = true
				}
				break
			}
		}
	}

	if len(newerNames) >= RingHistoryCap {
		return RingPage{End: true}, nil
	}
	budget := RingHistoryCap - len(newerNames)
	need := n
	if need > budget {
		need = budget
	}

	if len(legacyBefore) > need {
		if budget > n {
			hasOlder = true
		}
		legacyBefore = legacyBefore[len(legacyBefore)-need:]
	}

	// Skip reading legacy .json files strictly older than the need-th newest
	// segment record we already have; their presence only marks hasOlder.
	var cutoff string
	if need > 0 && len(byName) >= need {
		segNames := make([]string, 0, len(byName))
		for name := range byName {
			segNames = append(segNames, name)
		}
		sort.Strings(segNames)
		cutoff = segNames[len(segNames)-need]
	}
	for _, name := range legacyBefore {
		if _, exists := byName[name]; exists {
			continue
		}
		if cutoff != "" && name < cutoff {
			if budget > n {
				hasOlder = true
			}
			continue
		}
		if need == 0 {
			if budget > n {
				hasOlder = true
			}
			continue
		}
		if rec, ok := readLegacyRingEntry(dir, name); ok {
			byName[name] = rec
		}
	}

	records := make([]RingRecord, 0, len(byName))
	for _, rec := range byName {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })
	if len(records) > need {
		if budget > n {
			hasOlder = true
		}
		records = records[len(records)-need:]
	}
	if budget <= n {
		hasOlder = false
	}
	page := RingPage{End: !hasOlder}
	if len(records) > 0 {
		page.Before = records[0].Name
		page.Records = records
	}
	return page, nil
}
