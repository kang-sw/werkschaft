package wswhiteboard

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestBoardDBSeekExclusiveWalkAndMemoryAgreement(t *testing.T) {
	s := displayDBFixture(false)
	var o displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, o.options())
	for _, topic := range []string{"a", "b", "closed", "legacy", "absent"} {
		t.Run(topic, func(t *testing.T) {
			all, err := b.TopicEntries(topic)
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Clone(s.topicDoc(topic).Entries)
			if !reflect.DeepEqual(all, want) {
				t.Fatal("full topic differs")
			}
			for _, newest := range []bool{false, true} {
				var walked []Entry
				cursor := 0
				for {
					after, before := 0, 0
					if newest {
						before = cursor
					} else {
						after = cursor
					}
					rows, err := b.TopicEntryRange(topic, after, before, 13, newest)
					if err != nil {
						t.Fatal(err)
					}
					count, err := b.CountTopicEntries(topic, after, before)
					if err != nil {
						t.Fatal(err)
					}
					if count != len(want)-len(walked) {
						t.Fatalf("remaining %d want %d", count, len(want)-len(walked))
					}
					if len(rows) == 0 {
						break
					}
					if newest {
						walked = append(rows, walked...)
						cursor = folderNumber(rows[0].ID, "e")
					} else {
						walked = append(walked, rows...)
						cursor = folderNumber(rows[len(rows)-1].ID, "e")
					}
				}
				if !reflect.DeepEqual(walked, want) {
					t.Fatalf("newest=%v walk differs", newest)
				}
			}
		})
	}
	if b.full || o.count("entries-full-load") != 0 {
		t.Fatal("seek loaded full board")
	}
	type result struct {
		entries []Entry
		count   int
	}
	answers := map[string]result{}
	for _, topic := range []string{"a", "b", "closed", "legacy", "absent"} {
		for _, bounds := range [][2]int{{0, 0}, {6, 30}, {3, 438}, {30, 6}, {3, 6}, {0, 3}, {438, 0}} {
			for _, limit := range []int{0, 1, 5, 200} {
				for _, newest := range []bool{false, true} {
					key := fmt.Sprint(topic, bounds, limit, newest)
					entries, err := b.TopicEntryRange(topic, bounds[0], bounds[1], limit, newest)
					if err != nil {
						t.Fatal(err)
					}
					n, err := b.CountTopicEntries(topic, bounds[0], bounds[1])
					if err != nil {
						t.Fatal(err)
					}
					answers[key] = result{entries, n}
				}
			}
		}
	}
	before := o.readRows()
	b.Snapshot()
	loaded := o.readRows()
	if loaded <= before || o.count("entries-full-load") != 1 {
		t.Fatal("Snapshot did not load history")
	}
	for _, topic := range []string{"a", "b", "closed", "legacy", "absent"} {
		for _, bounds := range [][2]int{{0, 0}, {6, 30}, {3, 438}, {30, 6}, {3, 6}, {0, 3}, {438, 0}} {
			for _, limit := range []int{0, 1, 5, 200} {
				for _, newest := range []bool{false, true} {
					key := fmt.Sprint(topic, bounds, limit, newest)
					entries, err := b.TopicEntryRange(topic, bounds[0], bounds[1], limit, newest)
					if err != nil {
						t.Fatal(err)
					}
					n, err := b.CountTopicEntries(topic, bounds[0], bounds[1])
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(result{entries, n}, answers[key]) {
						t.Fatalf("memory/SQL mismatch %s", key)
					}
				}
			}
		}
	}
	if o.readRows() != loaded {
		t.Fatal("memory seek issued SQL")
	}
}

func TestBoardDBDisplayArchiveReplacementPreservesOldLookup(t *testing.T) {
	s := displayDBFixture(false)
	dir := createDisplayDB(t, s)
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	old, _, held := b.DisplayProjection()
	// Don't resolve the referenced old target before replacement.
	source := boardDBFixture()
	src := openTestBoardDB(t, createDisplayDB(t, *source), nil, BoardDBOptions{})
	data, err := src.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	path := writeDisplayArchive(t, data)
	if _, _, err = b.LoadArchive(path, stateNow); err != nil {
		t.Fatal(err)
	}
	assertDBProjection(t, old, &s, held)
	want := b.State()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var o displayObserver
	reopened := openTestBoardDB(t, dir, nil, o.options())
	if o.count("display-summary-rebuild") != 0 {
		t.Fatal("archive replacement left stale stamp")
	}
	p, _, ids := reopened.DisplayProjection()
	assertDBProjection(t, p, want, ids)
}

func writeDisplayArchive(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
