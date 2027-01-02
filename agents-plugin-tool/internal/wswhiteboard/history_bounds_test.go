package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHistoryTailSpansRandomDifferential(t *testing.T) {
	for seed := int64(0); seed < 13; seed++ {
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
			if rng.Intn(13) == 0 {
				sent := stateNow.Add(time.Duration(i) * time.Minute).UnixMilli()
				h := inputHeader{InboxID: fmt.Sprintf("in-%d-%d", seed, i), SentAt: sent}
				switch rng.Intn(4) {
				case 0:
					h.Excerpt = fmt.Sprintf("owner input %d", i)
				case 1:
					h.ChipIDs = []string{"1"}
				case 2:
					h.Excerpt = fmt.Sprintf("owner input %d", i)
					h.ChipIDs = []string{"1"}
				case 3:
					h.ChipIDs = []string{"999"} // non-topic chip: invisible header
				}
				raw, err := json.Marshal([]inputHeader{h})
				if err != nil {
					t.Fatal(err)
				}
				e.Inputs = raw
			}
			doc.Entries = append(doc.Entries, e)
		}
		// Keep the newest renderable row outside every tested raw tail, and
		// distinct from LatestAgent, so both extra point selections are exercised.
		lastID := ""
		if seed == 12 {
			doc.Entries[1048].Kind = EntryAgent
			doc.Entries[1048].PanelID = ""
			doc.Entries[1048].BoardNotice = nil
			doc.Entries[1048].Text = "current agent"
			doc.Entries[1049].Kind = EntrySystem
			doc.Entries[1049].PanelID = ""
			doc.Entries[1049].Seq = 901
			doc.Entries[1049].BoardNotice = nil
			doc.Entries[1049].Text = "newest renderable row"
			lastID = doc.Entries[1049].ID
			for i := 1050; i < len(doc.Entries); i++ {
				doc.Entries[i].Kind = EntrySystem
				doc.Entries[i].PanelID = ""
				doc.Entries[i].Seq = 902
				doc.Entries[i].Text = "Stale topic nudge sent"
				doc.Entries[i].BoardNotice = json.RawMessage(`{"stale_revision":"hidden-tail"}`)
			}
		}
		s := State{EntrySeq: 3900, PanelCounter: 9, Counter: 1, Seq: 902, Topics: []TopicDoc{doc}, Items: []Item{{ID: 1, Topic: "random", Status: StatusAnswered, Class: ClassTechnical, Title: "eventless"}}}
		base := collectTopicFacts(&s)["random"]
		var b *BoardDB
		var observer displayObserver
		if lastID != "" {
			if base.Stream.LatestAgent == nil || base.Stream.LatestAgent.ID == lastID {
				t.Fatal("hidden-tail fixture must have a distinct latest agent")
			}
			b = openTestBoardDB(t, createDisplayDB(t, s), nil, observer.options())
		}
		for _, cap := range []int{1, 3, 49, 50, 51, 87, 199, 200} {
			p := ProjectState(s, cap)
			got := retargetTimeline(base.Timeline, timelineShells(doc.Entries), p.topics[0].Entries, cap, base.Stream, base.Inputs, topicItems(s.Items, "random"))
			want := collectTopicFactsTail(&s, cap)["random"].Timeline
			assertHistoryGapBounds(t, got.Spans)
			assertHistoryGapBounds(t, want.Spans)
			if lastID != "" {
				if !got.Anchors[lastID] || !want.Anchors[lastID] {
					t.Fatalf("cap %d: newest renderable row is not anchored", cap)
				}
				tail, _, _, err := b.HistoryTopics([]string{doc.Name}, cap)
				if err != nil {
					t.Fatal(err)
				}
				for _, projection := range []*BoardDisplayProjection{p, tail} {
					view := BuildProjectedView(projection, historyInput())
					fragments, err := RenderTopicTailFragmentsReuse(view, []string{doc.Name}, nil)
					if err != nil {
						t.Fatal(err)
					}
					// The row folds into the live tail's run ((8405)), which
					// takes the current agent line's identity; its entry
					// article still renders inside the run.
					row := `data-entry="` + lastID + `"`
					if len(fragments) != 1 || !strings.Contains(string(fragments[0].HTML), row) {
						t.Fatalf("cap %d: newest renderable .timeline-row %s missing from lazy tail", cap, lastID)
					}
				}
			}
			if !reflect.DeepEqual(got.Spans, want.Spans) {
				t.Fatalf("seed %d cap %d spans\nwant %+v\ngot %+v", seed, cap, want.Spans, got.Spans)
			}
		}
		if b != nil && (b.full || observer.count("entries-full-load") != 0) {
			t.Fatal("hidden-tail lookup loaded complete history")
		}
	}
}

func assertHistoryGapBounds(t *testing.T, spans []timelineSpan) {
	t.Helper()
	for _, span := range spans {
		if !span.Gap {
			continue
		}
		if span.After == 0 && span.Before == 0 && span.First == 0 && span.Last == 0 {
			continue // Eventless items have no entry cursor; the client fills them.
		}
		if span.Before <= span.After {
			t.Fatalf("gap has no newer anchor: %+v", span)
		}
	}
}

func TestHistoryGapSpanBoundsItemOnly(t *testing.T) {
	s := State{Topics: []TopicDoc{{Name: "items"}}, Items: []Item{{ID: 1, Topic: "items", Status: StatusAnswered, Class: ClassTechnical, Title: "eventless"}}}
	base := collectTopicFacts(&s)["items"]
	p := ProjectState(s, DisplayTail)
	got := retargetTimeline(base.Timeline, nil, p.topics[0].Entries, DisplayTail, base.Stream, base.Inputs, topicItems(s.Items, "items"))
	for _, facts := range []timelineFacts{p.topics[0].Facts.Timeline, got} {
		assertHistoryGapBounds(t, facts.Spans)
		if len(facts.Spans) != 1 || !facts.Spans[0].Gap || facts.Spans[0].After != 0 || facts.Spans[0].Before != 0 {
			t.Fatalf("item-only gap changed: %+v", facts.Spans)
		}
	}
}

func TestHistorySummaryOldFormatsRebuildOnceAndKeepArchive(t *testing.T) {
	for _, format := range []int{1, 2, 3, 4, 5, 6, 7, 11} {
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
			var stamp boardDisplayStamp
			var payload []byte
			if err := b.db.QueryRow("SELECT payload FROM display_summary WHERE topic_dir='$stamp'").Scan(&payload); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(payload, &stamp); err != nil || stamp.Format != summaryFormat {
				t.Fatalf("rebuilt stamp %+v: %v", stamp, err)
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
