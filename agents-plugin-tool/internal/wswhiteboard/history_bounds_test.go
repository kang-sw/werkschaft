package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

func TestHistoryTailSpansRandomDifferential(t *testing.T) {
	for seed := int64(0); seed < 12; seed++ {
		rng := rand.New(rand.NewSource(seed))
		doc := TopicDoc{Name: "random"}
		for i := 1; i <= 1300; i++ {
			e := Entry{ID: fmt.Sprintf("e%d", i*3), At: stateNow.Add(time.Duration(i) * time.Minute).Format(time.RFC3339), Kind: EntrySystem, Seq: i / 7, Text: "event"}
			if i > 1000 {
				e.Seq = 900
			}
			switch rng.Intn(9) {
			case 0:
				e.Kind = EntryPanel
				e.PanelID = fmt.Sprintf("p%d", rng.Intn(9)+1)
				e.PanelName = e.PanelID
				e.Text = "body"
				e.Recap = "panel"
			case 1:
				e.Kind = EntryAgent
			case 2:
				e.Text = "Stale topic nudge sent"
				e.BoardNotice = json.RawMessage(`{"stale_revision":"x"}`)
			case 3:
				e.Text = "Panel [p1](#p1) added: hidden"
			}
			doc.Entries = append(doc.Entries, e)
		}
		s := State{Topics: []TopicDoc{doc}, Items: []Item{{ID: 1, Topic: "random", Status: StatusAnswered, Class: ClassTechnical, Title: "eventless"}}}
		base := collectTopicFacts(&s)["random"]
		for _, cap := range []int{1, 3, 49, 50, 51, 87, 199, 200} {
			p := ProjectState(s, cap)
			got := retargetTimeline(base.Timeline, timelineShells(doc.Entries), p.topics[0].Entries, cap, base.Stream)
			want := collectTopicFactsTail(&s, cap)["random"].Timeline
			if !reflect.DeepEqual(got.Spans, want.Spans) {
				t.Fatalf("seed %d cap %d spans\nwant %+v\ngot %+v", seed, cap, want.Spans, got.Spans)
			}
		}
	}
}

func TestHistorySummaryOldFormatsRebuildOnceAndKeepArchive(t *testing.T) {
	for _, format := range []int{1, 2} {
		t.Run(fmt.Sprint(format), func(t *testing.T) {
			s := displayDBFixture(true)
			dir := createDisplayDB(t, s)
			raw := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			before, err := raw.ExportArchive()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.db.Exec("UPDATE display_summary SET payload=? WHERE topic_dir='$stamp'", folderJSON(boardDisplayStamp{1, format})); err != nil {
				t.Fatal(err)
			}
			if _, err := raw.db.Exec("DELETE FROM display_summary WHERE topic_dir GLOB '$tail:*'"); err != nil {
				t.Fatal(err)
			}
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
			var observer displayObserver
			b := openTestBoardDB(t, dir, nil, observer.options())
			if observer.count("display-summary-rebuild") != 1 || observer.count("entries-full-load") != 1 {
				t.Fatal("old format did not rebuild exactly once")
			}
			after, err := b.ExportArchive()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("disposable summary changed archive")
			}
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			var next displayObserver
			reopened := openTestBoardDB(t, dir, nil, next.options())
			if reopened.full || next.count("display-summary-rebuild") != 0 {
				t.Fatal("reopened valid summary rebuilt")
			}
			for _, summary := range reopened.display.Topics {
				if summary.TailRows != nil {
					t.Fatal("live cold open decoded tail shells")
				}
			}
			if _, _, _, err := reopened.DisplayProjectionErr(); err != nil {
				t.Fatal(err)
			}
			if next.count("tail-shells-read") != 0 {
				t.Fatal("live SSR read tail metadata")
			}
		})
	}
}

func TestHistoryEntryBodyColdPointBound(t *testing.T) {
	s := historyContextFixture()
	dir := createDisplayDB(t, s)
	var observer displayObserver
	b := openTestBoardDB(t, dir, nil, observer.options())
	rows, _, _, err := b.TopicEntryBody("a", "e6")
	if err != nil || rows == nil {
		t.Fatal(err)
	}
	got, err := RenderEntryBody(rows, historyInput(), "ko")
	if err != nil || got == "" {
		t.Fatalf("body %q err %v", got, err)
	}
	observer.mu.Lock()
	counts := map[string]int{}
	for k, v := range observer.rows {
		counts[k] = v
	}
	observer.mu.Unlock()
	if counts["entry-point-read"] != 1 || counts["range-facts-read"] != 1 || counts["entry-range-read"] != 0 || counts["topic-entries-read"] != 0 {
		t.Fatalf("entry-only reads %v", counts)
	}
	if observer.count("entry-body-projection") != 1 || observer.count("render-entry-body") != 1 || b.full {
		t.Fatal("entry body instrumentation/full-load")
	}
	t.Logf("old panel: one payload point read + one fact row; no history/tail read: %v", counts)
}
