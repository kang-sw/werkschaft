package wslive

import (
	"os"
	"path/filepath"
	"testing"
)

// ReadPinnedRingTail reads RAM alone: nothing for an unpinned ring or a
// pinned one not yet loaded, the newest records once loaded (even with its
// files gone), and nothing again after the last release.
func TestSupervisorPinnedRingTailIsRAMOnly(t *testing.T) {
	stepRingClock(t)
	dir := t.TempDir()
	if err := AppendRing(dir, []RingEntry{{Kind: RingUser, Text: "one"}, {Kind: RingReply, Text: "two"}, {Kind: RingUser, Text: "three"}}); err != nil {
		t.Fatal(err)
	}
	if recs, ok := ReadPinnedRingTail(dir, 2); ok || recs != nil {
		t.Fatalf("unpinned ring = %v, %v", recs, ok)
	}
	release := PinRing(dir)
	t.Cleanup(func() {
		_ = release()
		DropRing(dir)
	})
	if recs, ok := ReadPinnedRingTail(dir, 2); ok || recs != nil {
		t.Fatalf("pinned ring not yet loaded = %v, %v", recs, ok)
	}
	if _, err := ReadRing(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			t.Fatal(err)
		}
	}
	recs, ok := ReadPinnedRingTail(dir, 2)
	if !ok || len(recs) != 2 || recs[0].Text != "two" || recs[1].Text != "three" {
		t.Fatalf("loaded pinned ring tail = %+v, %v", recs, ok)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if recs, ok := ReadPinnedRingTail(dir, 2); ok || recs != nil {
		t.Fatalf("released ring = %v, %v", recs, ok)
	}
}
