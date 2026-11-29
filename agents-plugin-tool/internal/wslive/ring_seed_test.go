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
