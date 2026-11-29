package wslive

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func seedSource(t *testing.T, n int) []RingRecord {
	t.Helper()
	src := filepath.Join(t.TempDir(), "ring")
	entries := make([]RingEntry, 0, n)
	for i := 0; i < n; i++ {
		kind := RingUser
		if i%2 == 1 {
			kind = RingReply
		}
		entries = append(entries, RingEntry{Kind: kind, Text: "line " + string(rune('a'+i%26))})
	}
	if err := AppendRing(src, entries); err != nil {
		t.Fatal(err)
	}
	recs, err := ReadRingRecords(src)
	if err != nil || len(recs) != n {
		t.Fatalf("source ring = %d records, %v", len(recs), err)
	}
	return recs
}

func ringNamesOf(t *testing.T, dir string) []string {
	t.Helper()
	recs, err := ReadRingRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(recs))
	for i, r := range recs {
		names[i] = r.Name
	}
	return names
}

// TestSeedRingPinnedKeepsNamesAndIsIdempotent pins the hosted-session path:
// one batched segment append in the ordinary segment line format, original
// names kept (so the seeded history sorts before the session's own entries),
// and a repeated seed writes nothing.
func TestSeedRingPinnedKeepsNamesAndIsIdempotent(t *testing.T) {
	src := seedSource(t, 6)
	dir := filepath.Join(t.TempDir(), "ring")
	unpin := PinRing(dir)
	defer unpin()

	var mu sync.Mutex
	var observed []string
	stop := RegisterRingObserver(func(d string, added []RingRecord, _ []string) {
		if filepath.Clean(d) != filepath.Clean(dir) {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, r := range added {
			observed = append(observed, r.Name)
		}
	})
	defer stop()

	// The receiving session already wrote one entry of its own.
	if err := AppendRing(dir, []RingEntry{{Kind: RingUser, Text: "fresh"}}); err != nil {
		t.Fatal(err)
	}
	// A duplicate name and an invalid one in the input are skipped.
	in := append(append([]RingRecord(nil), src...), src[0], RingRecord{RingEntry: RingEntry{Kind: RingUser, Text: "bad"}, Name: "../x.json"})
	n, err := SeedRing(dir, in)
	if err != nil || n != len(src) {
		t.Fatalf("SeedRing = %d, %v; want %d", n, err, len(src))
	}
	names := ringNamesOf(t, dir)
	if len(names) != len(src)+1 {
		t.Fatalf("ring holds %d entries, want %d", len(names), len(src)+1)
	}
	for i, r := range src {
		if names[i] != r.Name {
			t.Fatalf("entry %d = %q, want carried name %q", i, names[i], r.Name)
		}
	}
	page, err := ReadRingPage(dir, "", RingCap)
	if err != nil || page.Records[len(page.Records)-1].Text != "fresh" {
		t.Fatalf("newest entry is not the session's own: %+v, %v", page.Records, err)
	}
	if n, err := SeedRing(dir, src); err != nil || n != 0 {
		t.Fatalf("repeated SeedRing = %d, %v; want 0", n, err)
	}
	mu.Lock()
	if len(observed) != len(src)+1 {
		t.Errorf("observers saw %d additions, want %d", len(observed), len(src)+1)
	}
	mu.Unlock()

	// Every line on disk is the ordinary {name, entry} segment line an older
	// binary reads; a cold reload returns the same history.
	if err := unpin(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ringSegmentName(1)))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != len(src)+1 {
		t.Fatalf("segment holds %d lines, want %d", len(lines), len(src)+1)
	}
	for _, line := range lines {
		var item struct {
			Name  string          `json:"name"`
			Entry json.RawMessage `json:"entry"`
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil || !ValidRingName(item.Name) || len(item.Entry) == 0 {
			t.Fatalf("segment line %q: %v", line, err)
		}
	}
	if cold := ringNamesOf(t, dir); strings.Join(cold, ",") != strings.Join(names, ",") {
		t.Fatalf("cold reload = %v, want %v", cold, names)
	}
}

// TestSeedRingUnpinnedWritesEntryFiles pins the external-writer path: one
// atomic .json per record under its original name, idempotent on repeat.
func TestSeedRingUnpinnedWritesEntryFiles(t *testing.T) {
	src := seedSource(t, 4)
	dir := filepath.Join(t.TempDir(), "ring")
	n, err := SeedRing(dir, src)
	if err != nil || n != len(src) {
		t.Fatalf("SeedRing = %d, %v", n, err)
	}
	for _, r := range src {
		got, ok := ReadRingEntry(dir, r.Name)
		if !ok || got.Text != r.Text || got.Kind != r.Kind {
			t.Fatalf("entry %s = %+v (ok %v), want %+v", r.Name, got, ok, r.RingEntry)
		}
		if _, err := os.Stat(filepath.Join(dir, r.Name)); err != nil {
			t.Fatalf("entry file %s: %v", r.Name, err)
		}
	}
	if n, err := SeedRing(dir, src); err != nil || n != 0 {
		t.Fatalf("repeated SeedRing = %d, %v; want 0", n, err)
	}
	if names := ringNamesOf(t, dir); len(names) != len(src) {
		t.Fatalf("ring holds %d entries, want %d", len(names), len(src))
	}
}

// dirSnapshot maps every file in dir to its size.
func dirSnapshot(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]int64, len(entries))
	for _, de := range entries {
		info, err := de.Info()
		if err != nil {
			t.Fatal(err)
		}
		out[de.Name()] = info.Size()
	}
	return out
}

func sameSnapshot(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func observeAdds(t *testing.T, dir string) func() int {
	t.Helper()
	var mu sync.Mutex
	n := 0
	stop := RegisterRingObserver(func(d string, added []RingRecord, _ []string) {
		if filepath.Clean(d) == filepath.Clean(dir) {
			mu.Lock()
			n += len(added)
			mu.Unlock()
		}
	})
	t.Cleanup(stop)
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// TestSeedRingPinnedSkipsRecordsBelowRetentionFloor: a pinned ring already
// at RingHistoryCap with every entry newer than the seed writes nothing (no
// segment growth, seg-1 kept, no notification) and stays idempotent; below
// the cap, only the records that survive the merged cap are written.
func TestSeedRingPinnedSkipsRecordsBelowRetentionFloor(t *testing.T) {
	src := seedSource(t, 4)
	full := filepath.Join(t.TempDir(), "full")
	defer PinRing(full)()
	entries := make([]RingEntry, RingHistoryCap)
	for i := range entries {
		entries[i] = RingEntry{Kind: RingUser, Text: "own"}
	}
	if err := AppendRing(full, entries); err != nil {
		t.Fatal(err)
	}
	adds := observeAdds(t, full)
	before := dirSnapshot(t, full)
	for i := 0; i < 2; i++ {
		if n, err := SeedRing(full, src); err != nil || n != 0 {
			t.Fatalf("seed %d into a full ring = %d, %v; want 0", i, n, err)
		}
	}
	if after := dirSnapshot(t, full); !sameSnapshot(before, after) || after[ringSegmentName(1)] == 0 {
		t.Fatalf("full ring files changed: %v -> %v", before, after)
	}
	if adds() != 0 || len(ringNamesOf(t, full)) != RingHistoryCap {
		t.Fatalf("full ring: %d notified, %d held", adds(), len(ringNamesOf(t, full)))
	}

	near := filepath.Join(t.TempDir(), "near")
	defer PinRing(near)()
	if err := AppendRing(near, entries[:RingHistoryCap-2]); err != nil {
		t.Fatal(err)
	}
	if n, err := SeedRing(near, src); err != nil || n != 2 {
		t.Fatalf("seed near cap = %d, %v; want the newest 2", n, err)
	}
	names := ringNamesOf(t, near)
	if len(names) != RingHistoryCap || names[0] != src[2].Name || names[1] != src[3].Name {
		t.Fatalf("near-cap ring = %d entries starting %v", len(names), names[:2])
	}
	if n, err := SeedRing(near, src); err != nil || n != 0 {
		t.Fatalf("repeated seed near cap = %d, %v", n, err)
	}
}

// TestSeedRingUnpinnedNoOpTouchesNothing: an unpinned ring holding more than
// RingHistoryCap files (a surplus another writer has not trimmed yet) is
// left untouched by a seed that writes nothing, whether every record is
// already held or below the retention floor.
func TestSeedRingUnpinnedNoOpTouchesNothing(t *testing.T) {
	src := seedSource(t, 4)
	dir := filepath.Join(t.TempDir(), "ring")
	for i := 0; i < RingHistoryCap+1; i++ {
		entry := RingEntry{Kind: RingUser, Text: "own"}
		name, _, err := makeRingName(entry)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(entry)
		if err := writeLegacyRingRaw(dir, name, raw); err != nil {
			t.Fatal(err)
		}
	}
	adds := observeAdds(t, dir)
	before := dirSnapshot(t, dir)
	if n, err := SeedRing(dir, src); err != nil || n != 0 {
		t.Fatalf("seed below the floor = %d, %v; want 0", n, err)
	}
	held, err := listRingNames(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := SeedRing(dir, []RingRecord{{RingEntry: RingEntry{Kind: RingUser, Text: "own"}, Name: held[len(held)-1]}}); err != nil || n != 0 {
		t.Fatalf("seed of a held name = %d, %v; want 0", n, err)
	}
	if after := dirSnapshot(t, dir); !sameSnapshot(before, after) || len(after) != RingHistoryCap+1 {
		t.Fatalf("no-op seed changed the ring: %d -> %d files", len(before), len(after))
	}
	if adds() != 0 {
		t.Fatalf("no-op seed notified %d additions", adds())
	}
}

// TestSeedRingPinnedPartialFailureReportsCommitted: when a later segment
// chunk fails, SeedRing returns the records already committed and notifies
// observers of exactly those; a retry writes only the rest.
func TestSeedRingPinnedPartialFailureReportsCommitted(t *testing.T) {
	orig := ringSegmentEntries
	ringSegmentEntries = 2
	t.Cleanup(func() { ringSegmentEntries = orig })
	src := seedSource(t, 3)
	dir := filepath.Join(t.TempDir(), "ring")
	defer PinRing(dir)()
	adds := observeAdds(t, dir)
	// A directory where the second segment goes makes its open fail.
	blocker := filepath.Join(dir, ringSegmentName(2))
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	n, err := SeedRing(dir, src)
	if err == nil || n != 2 {
		t.Fatalf("SeedRing with a failing second chunk = %d, %v; want 2 and an error", n, err)
	}
	if adds() != 2 || len(ringNamesOf(t, dir)) != 2 {
		t.Fatalf("after partial seed: %d notified, %d held; want 2, 2", adds(), len(ringNamesOf(t, dir)))
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if n, err := SeedRing(dir, src); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v; want the 1 remaining", n, err)
	}
	if names := ringNamesOf(t, dir); len(names) != 3 || adds() != 3 {
		t.Fatalf("after retry: %d held, %d notified", len(names), adds())
	}
}

// TestSeedRingEmptyTouchesNothing: nothing to seed creates no ring folder.
func TestSeedRingEmptyTouchesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ring")
	if n, err := SeedRing(dir, nil); err != nil || n != 0 {
		t.Fatalf("SeedRing(nil) = %d, %v", n, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("ring folder created for an empty seed: %v", err)
	}
}
