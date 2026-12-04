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

func TestSupervisorPinnedRingTailWithLatestMailIsRAMOnly(t *testing.T) {
	stepRingClock(t)
	for _, mail := range []bool{true, false} {
		dir := t.TempDir()
		entries := []RingEntry{}
		if mail {
			entries = append(entries, RingEntry{Kind: RingMail, Text: "old"}, RingEntry{Kind: RingMail, Text: "new"})
		}
		for i := 0; i < 25; i++ {
			entries = append(entries, RingEntry{Kind: RingUser, Text: "later"})
		}
		if err := AppendRing(dir, entries); err != nil {
			t.Fatal(err)
		}
		unavailable := func() {
			t.Helper()
			tail, latest, ok := ReadPinnedRingTailWithLatestMail(dir, 20)
			if ok || tail != nil || latest != nil {
				t.Fatalf("unavailable = %+v %+v %v", tail, latest, ok)
			}
		}
		unavailable()
		release := PinRing(dir)
		t.Cleanup(func() { _ = release(); DropRing(dir) })
		unavailable()
		if _, err := ReadRing(dir); err != nil {
			t.Fatal(err)
		}
		_, expected, ok := ReadPinnedRingTailWithLatestMail(dir, 20)
		if !ok {
			t.Fatal("loaded ring unavailable")
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if err := os.RemoveAll(filepath.Join(dir, file.Name())); err != nil {
				t.Fatal(err)
			}
		}
		tail, latest, ok := ReadPinnedRingTailWithLatestMail(dir, 20)
		if !ok || len(tail) != 20 {
			t.Fatalf("tail = %+v, ok=%v", tail, ok)
		}
		for _, rec := range tail {
			if rec.Kind == RingMail {
				t.Fatal("mail inside tail")
			}
		}
		if mail {
			if latest == nil || latest.Text != "new" || latest.Name != expected.Name {
				t.Fatalf("latest = %+v, expected %+v", latest, expected)
			}
			latest.Text = "mutated"
		} else if latest != nil {
			t.Fatalf("unexpected mail: %+v", latest)
		}
		tail[0].Text = "mutated"
		again, latestAgain, _ := ReadPinnedRingTailWithLatestMail(dir, 20)
		if again[0].Text != "later" || (mail && latestAgain.Text != "new") {
			t.Fatal("returned records alias resident records")
		}
		if err := release(); err != nil {
			t.Fatal(err)
		}
		unavailable()
	}
}
