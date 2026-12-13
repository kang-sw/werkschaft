package wslive

import (
	"path/filepath"
	"testing"
)

// TestReadRingEntriesUnpinnedSinglePass pins the batch read a transcript page
// uses: on an unpinned ring of legacy files plus several segments it decodes
// each needed segment once (not once per name), returns names order without
// repeats or unknown names, and matches both per-name and pinned reads.
func TestReadRingEntriesUnpinnedSinglePass(t *testing.T) {
	origEntries, origMax := ringSegmentEntries, ringMaxSegments
	ringSegmentEntries, ringMaxSegments = 5, 16
	t.Cleanup(func() { ringSegmentEntries, ringMaxSegments = origEntries, origMax })

	dir := filepath.Join(t.TempDir(), "ring")
	stepRingClock(t)
	// 20 legacy .json files (m0..m19), then 30 segment entries (m20..m49)
	// across 6 segments of 5.
	appendTexts(t, dir, 0, 20)
	unpin := PinRing(dir)
	appendTexts(t, dir, 20, 50)
	if err := unpin(); err != nil {
		t.Fatal(err)
	}
	all, err := ReadRingPage(dir, "", 100)
	if err != nil || len(all.Records) != 50 {
		t.Fatalf("seed page = %d err=%v", len(all.Records), err)
	}
	name := func(i int) string { return all.Records[i].Name }

	t.Run("segment-window", func(t *testing.T) {
		// m32..m41 spans segments 3..5; the newest segment (m45..m49) is
		// scanned first, so four segment decodes bound the window.
		var names []string
		for i := 41; i >= 32; i-- { // reversed: output follows names order
			names = append(names, name(i))
		}
		names = append(names, name(35), "not-a-ring-name") // repeat + junk

		before := ringIOCount("read_file")
		got := ReadRingEntries(dir, names)
		if n := ringIOCount("read_file") - before; n > 4 {
			t.Fatalf("unpinned ReadRingEntries(10 names) made %d read_file calls, want <= 4 (one per segment)", n)
		}
		if len(got) != 10 {
			t.Fatalf("got %d records, want 10", len(got))
		}
		for i, rec := range got {
			if rec.Name != names[i] {
				t.Fatalf("got[%d] = %s, want %s", i, rec.Name, names[i])
			}
			one, ok := ReadRingEntry(dir, rec.Name)
			if !ok || one.Text != rec.Text || one.Kind != rec.Kind || !one.At.Equal(rec.At) {
				t.Fatalf("got[%d] = %+v, per-name read = %+v ok=%v", i, rec, one, ok)
			}
		}
	})

	t.Run("legacy-and-segment-mix-parity-with-pinned", func(t *testing.T) {
		names := []string{name(3), name(48), name(19), name(20), name(27)}
		unpinned := ReadRingEntries(dir, names)
		unpinAgain := PinRing(dir)
		pinned := ReadRingEntries(dir, names)
		if err := unpinAgain(); err != nil {
			t.Fatal(err)
		}
		if len(unpinned) != len(names) || len(pinned) != len(names) {
			t.Fatalf("unpinned=%d pinned=%d, want %d", len(unpinned), len(pinned), len(names))
		}
		for i := range names {
			u, p := unpinned[i], pinned[i]
			if u.Name != names[i] || p.Name != names[i] || u.Text != p.Text || u.Kind != p.Kind || !u.At.Equal(p.At) {
				t.Fatalf("[%d] unpinned=%+v pinned=%+v want name %s", i, u, p, names[i])
			}
		}
	})

	t.Run("empty-and-invalid", func(t *testing.T) {
		if got := ReadRingEntries(dir, nil); len(got) != 0 {
			t.Fatalf("nil names = %d records", len(got))
		}
		if got := ReadRingEntries(dir, []string{"junk"}); len(got) != 0 {
			t.Fatalf("junk names = %d records", len(got))
		}
	})
}
