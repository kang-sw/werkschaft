package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	xhtml "golang.org/x/net/html"
)

func TestLatestMessageSelection(t *testing.T) {
	const earlier = "2026-12-01T01:00:00Z"
	const later = "2026-12-01T01:00:00.000000001Z"
	const newest = "2026-12-02T01:00:00Z"
	log := func(id, at string) Entry {
		return Entry{ID: id, Kind: EntryAgent, Text: "log", At: at}
	}
	reply := func(id, at string) Entry {
		e := pairingReply(id, "", "", 1)
		e.At = at
		return e
	}
	panel := func(id, at string) Entry {
		e := pairingPanel(id, "p1", "analysis", 1)
		e.At = at
		return e
	}
	system := func(id, at string) Entry {
		e := pairingEvent(id, 2)
		e.At = at
		return e
	}
	paired := reply("e2", later)
	paired.ForPanel, paired.ForEntry = "p1", "e1"
	hidden := []Entry{
		{ID: "e101", Kind: EntrySystem, At: newest, Text: "Panel [p1](#p1) added: detail"},
		{ID: "e102", Kind: EntrySystem, At: newest, Text: "Stale topic nudge sent", BoardNotice: json.RawMessage(`{"stale_revision":"fixture"}`)},
		{ID: "e103", Kind: EntrySystem, At: newest, Text: revisionMarkerText, BoardNotice: json.RawMessage(`{"revision_marker":true}`)},
	}
	for _, tc := range []struct {
		name    string
		entries []Entry
		want    string
	}{
		{"empty", nil, ""},
		{"hidden-only", hidden, ""},
		{"panel", []Entry{reply("e1", earlier), panel("e2", later), system("e3", newest)}, "e2"},
		{"log", []Entry{panel("e1", earlier), log("e2", later), system("e3", newest)}, "e2"},
		{"standalone-reply", []Entry{log("e1", earlier), reply("e2", later), system("e3", newest)}, "e2"},
		{"paired-reply-own-entry", []Entry{panel("e1", earlier), paired, system("e3", newest)}, "e2"},
		{"timestamp-before-numeric-id", []Entry{reply("e2", later), log("e100", earlier), system("e101", newest)}, "e2"},
		{"numeric-tie-before-slice-order", []Entry{reply("e10", earlier), panel("e9", earlier)}, "e10"},
		{"parsed-offset-tie", []Entry{log("e9", earlier), reply("e10", "2026-12-01T10:00:00+09:00")}, "e10"},
		{"renderable-system-fallback-time", []Entry{system("e2", later), system("e100", earlier)}, "e2"},
		{"renderable-system-fallback-numeric-tie", []Entry{system("e10", earlier), system("e9", earlier)}, "e10"},
		{"fallback-ignores-hidden", append([]Entry{system("e1", earlier)}, hidden...), "e1"},
		{"message-ignores-hidden", append([]Entry{reply("e1", earlier)}, hidden...), "e1"},
		{"future-role-is-not-a-message", []Entry{log("e1", earlier), {ID: "e2", Kind: EntryAgent, Role: "future", At: newest, Text: "future"}}, "e1"},
		{"future-role-renderable-fallback", []Entry{{ID: "e1", Kind: EntryAgent, Role: "future", At: earlier, Text: "future"}}, "e1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := State{PanelCounter: 1, Topics: []TopicDoc{{Name: "latest", Entries: tc.entries}}}
			for _, e := range tc.entries {
				s.EntrySeq = max(s.EntrySeq, folderNumber(e.ID, "e"))
				s.Seq = max(s.Seq, e.Seq)
			}
			facts := collectTopicFacts(&s)["latest"]
			if got := facts.Stream.LatestMessageEntry; got != tc.want {
				t.Fatalf("whole-history target = %q, want %q", got, tc.want)
			}
			// A selected range must retain the topic-wide target even without its row.
			if got := selectTopicFacts(facts, nil).Stream.LatestMessageEntry; got != tc.want {
				t.Fatalf("selected target = %q, want %q", got, tc.want)
			}
			in := ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: true}
			latestMessageHTML(t, BuildView(&s, in), tc.want)
			p := ProjectState(s, DisplayTail)
			if got := p.topics[0].Facts.Stream.LatestMessageEntry; got != tc.want {
				t.Fatalf("projected target = %q, want %q", got, tc.want)
			}
			latestMessageHTML(t, BuildProjectedView(p, in), tc.want)
			// The collector also accepts reversed inputs above; persisted history
			// must satisfy the store's ascending durable-entry invariant.
			persisted := s.clone()
			slices.SortFunc(persisted.Topics[0].Entries, func(a, b Entry) int {
				return folderNumber(a.ID, "e") - folderNumber(b.ID, "e")
			})
			var observer displayObserver
			b := openTestBoardDB(t, createDisplayDB(t, *persisted), nil, observer.options())
			cold, _, _, err := b.DisplayProjectionErr()
			if err != nil {
				t.Fatal(err)
			}
			if got := cold.topics[0].Facts.Stream.LatestMessageEntry; got != tc.want {
				t.Fatalf("cold target = %q, want %q", got, tc.want)
			}
			latestMessageHTML(t, BuildProjectedView(cold, in), tc.want)
			if b.full || observer.count("entries-full-load") != 0 || observer.count("display-summary-rebuild") != 0 {
				t.Fatal("current-format cold selection loaded full history or rebuilt its cache")
			}
		})
	}
}

// Newer panel versions and a log make the reply distinct from every pre-existing
// retention reason. More than one range chunk of newer systems follows it.
func latestMessageHistoryFixture(paired bool) State {
	doc := TopicDoc{Name: "latest", Entries: []Entry{
		pairingPanel("e1", "p1", "analysis", 1),
		pairingReply("e2", "", "", 2),
		pairingPanel("e3", "p1", "analysis", 3),
		pairingPanel("e4", "p1", "analysis", 4),
		{ID: "e5", Kind: EntryAgent, Seq: 5, Text: "older log"},
	}}
	if paired {
		doc.Entries[1] = pairingReply("e2", "p1", "e1", 1)
	}
	for i := range doc.Entries {
		doc.Entries[i].At = stateNow.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
	}
	doc.Entries[1].At = stateNow.Add(10 * time.Hour).Format(time.RFC3339Nano)
	for i := 6; i <= 225; i++ {
		e := pairingEvent(fmt.Sprintf("e%d", i), i)
		e.At = stateNow.Add(11*time.Hour + time.Duration(i)*time.Minute).Format(time.RFC3339Nano)
		doc.Entries = append(doc.Entries, e)
	}
	return State{Seq: 225, EntrySeq: 225, PanelCounter: 1, Topics: []TopicDoc{doc}}
}

func TestLatestMessageTailRetention(t *testing.T) {
	for _, paired := range []bool{false, true} {
		t.Run(fmt.Sprintf("paired=%t", paired), func(t *testing.T) {
			s := latestMessageHistoryFixture(paired)
			base := collectTopicFacts(&s)["latest"]
			if base.Stream.LatestMessageEntry != "e2" || base.Stream.LatestAgent == nil || base.Stream.LatestAgent.ID == "e2" || base.Head == nil || base.Head.ID == "e2" {
				t.Fatal("fixture does not isolate latest-message retention from log/summary retention")
			}
			if paired && (base.Head.ID == "e1" || base.Stream.Panels["p1"].Latest.ID == "e1" || base.Stream.Panels["p1"].Prior.ID == "e1") {
				t.Fatal("fixture's paired panel already retained by summary or panel-version selection")
			}
			if paired && !base.Stream.Replies["e2"].Paired {
				t.Fatal("fixture reply must be embedded in its old panel")
			}
			for _, cap := range []int{1, 49, 50, 51, 200} {
				t.Run(fmt.Sprintf("memory/tail=%d", cap), func(t *testing.T) {
					p := ProjectState(s, cap)
					want := collectTopicFactsTail(&s, cap)["latest"].Timeline
					got := retargetTimeline(base.Timeline, timelineShells(s.Topics[0].Entries), p.topics[0].Entries, cap, base.Stream, base.Inputs, topicItems(s.Items, "latest"))
					if !reflect.DeepEqual(got.Anchors, want.Anchors) || !reflect.DeepEqual(got.Spans, want.Spans) {
						t.Fatalf("retarget timeline differs from liveAnchors: got %+v, want %+v", got, want)
					}
					assertLatestMessageProjection(t, p, paired, want)
				})
			}
			for _, lazy := range []bool{false, true} {
				t.Run(fmt.Sprintf("full/lazy=%t", lazy), func(t *testing.T) {
					view := BuildView(&s, ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: lazy})
					assertLatestMessageAnchor(t, latestMessageHTML(t, view, "e2"), paired)
				})
			}

			dir := t.TempDir()
			var warmObserver displayObserver
			warm, err := CreateBoardDB(dir, &s, warmObserver.options())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = warm.Close() })
			checkDB := func(t *testing.T, b *BoardDB) {
				t.Helper()
				p, _, _, err := b.DisplayProjectionErr()
				if err != nil {
					t.Fatal(err)
				}
				assertLatestMessageProjection(t, p, paired, collectTopicFactsTail(&s, DisplayTail)["latest"].Timeline)
				for _, cap := range []int{1, 50, 200} {
					t.Run(fmt.Sprintf("tail=%d", cap), func(t *testing.T) {
						tail, _, _, err := b.HistoryTopics([]string{"latest"}, cap)
						if err != nil {
							t.Fatal(err)
						}
						assertLatestMessageProjection(t, tail, paired, collectTopicFactsTail(&s, cap)["latest"].Timeline)
					})
				}
				for _, bounds := range []struct{ after, limit int }{{0, 2}, {100, 1}, {0, 200}, {200, 200}} {
					t.Run(fmt.Sprintf("range=%d/%d", bounds.after, bounds.limit), func(t *testing.T) {
						rows, _, _, err := b.TopicRange("latest", bounds.after, bounds.limit, false)
						if err != nil {
							t.Fatal(err)
						}
						selected := rows.projection.topics[0]
						want := selectTopicFacts(base, selected.Entries)
						if selected.Facts.Stream.LatestMessageEntry != "e2" || !reflect.DeepEqual(selected.Facts.Stream.Replies, want.Stream.Replies) || !reflect.DeepEqual(selected.Facts.Stream.Embeds, want.Stream.Embeds) {
							t.Fatal("range lost whole-history target or pairing facts")
						}
						rendered, err := RenderRangeRows(rows, ViewInput{ReplyID: "fixture", Location: time.UTC}, "en")
						if err != nil {
							t.Fatal(err)
						}
						if bounds.after == 0 {
							assertLatestMessageAnchor(t, latestMessageParse(t, string(rendered)), paired)
						}
					})
				}
				// Full-topic history merges range facts across the 200-row boundary.
				all, _, _, err := b.HistoryTopics([]string{"latest"}, 0)
				if err != nil {
					t.Fatal(err)
				}
				if got := all.topics[0].Facts.Stream.LatestMessageEntry; got != "e2" {
					t.Fatalf("chunked history target = %q, want e2", got)
				}
			}
			t.Run("warm", func(t *testing.T) { checkDB(t, warm) })
			if err := warm.Close(); err != nil {
				t.Fatal(err)
			}
			var coldObserver displayObserver
			cold := openTestBoardDB(t, dir, nil, coldObserver.options())
			t.Run("cold", func(t *testing.T) { checkDB(t, cold) })
			if cold.full || coldObserver.count("entries-full-load") != 0 || coldObserver.count("display-summary-rebuild") != 0 {
				t.Fatal("cold tail/range access loaded the complete board or rebuilt a current cache")
			}
		})
	}
}

func assertLatestMessageProjection(t *testing.T, p *BoardDisplayProjection, paired bool, want timelineFacts) {
	t.Helper()
	if len(p.topics) != 1 {
		t.Fatalf("projection has %d topics, want one", len(p.topics))
	}
	topic := p.topics[0]
	if topic.Facts.Stream.LatestMessageEntry != "e2" || !topic.Facts.Timeline.Anchors["e2"] {
		t.Fatal("latest reply target is missing or not a live anchor")
	}
	ids := map[string]bool{}
	for _, e := range topic.Entries {
		ids[e.ID] = true
	}
	if !ids["e2"] || paired && (!ids["e1"] || !topic.Facts.Timeline.Anchors["e1"]) {
		t.Fatal("selected tail lost the latest reply or its paired panel")
	}
	if len(topic.Entries) >= 225 {
		t.Fatal("tail retained the complete history")
	}
	if !reflect.DeepEqual(topic.Facts.Timeline.Anchors, want.Anchors) || !reflect.DeepEqual(topic.Facts.Timeline.Spans, want.Spans) {
		t.Fatal("selected timeline anchors/spans differ from whole-history liveAnchors")
	}
	assertPairPayloads(t, topic)
	for _, lazy := range []bool{false, true} {
		t.Run(fmt.Sprintf("lazy=%t", lazy), func(t *testing.T) {
			view := BuildProjectedView(p, ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: lazy})
			assertLatestMessageAnchor(t, latestMessageHTML(t, view, "e2"), paired)
		})
	}
}

func latestMessageParse(t *testing.T, rendered string) *xhtml.Node {
	t.Helper()
	doc, err := xhtml.Parse(strings.NewReader(rendered))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func latestMessageHTML(t *testing.T, view View, want string) *xhtml.Node {
	t.Helper()
	if len(view.Topics) != 1 || view.Topics[0].LatestMessageEntry != want {
		t.Fatalf("view target differs from %q", want)
	}
	regions, err := RenderRegions(view)
	if err != nil {
		t.Fatal(err)
	}
	doc := latestMessageParse(t, string(regions.Board))
	sections := 0
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.ElementNode && n.Data == "section" && elementAttr(n, "data-topic") == "latest" {
			sections++
			present := false
			for _, a := range n.Attr {
				if a.Key == "data-latest-message-entry" {
					present = true
					if a.Val != want {
						t.Errorf("topic shell target = %q, want %q", a.Val, want)
					}
				}
			}
			if present != (want != "") {
				t.Errorf("topic shell target attribute present=%t for target %q", present, want)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if sections != 1 {
		t.Fatalf("rendered %d topic sections, want one", sections)
	}
	return doc
}

func assertLatestMessageAnchor(t *testing.T, doc *xhtml.Node, paired bool) {
	t.Helper()
	count := 0
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		// Inert history templates do not make a target directly addressable.
		if n.Type == xhtml.ElementNode && n.Data == "template" {
			return
		}
		if n.Type == xhtml.ElementNode && elementAttr(n, "id") == "e2" {
			count++
			if elementAttr(n, "data-entry") != "e2" {
				t.Error("latest reply anchor lost its own durable entry identity")
			}
			if paired {
				found := false
				for parent := n.Parent; parent != nil; parent = parent.Parent {
					if elementAttr(parent, "id") == "e1" && elementAttr(parent, "data-reply-entry") == "e2" {
						found = true
					}
				}
				if !found {
					t.Error("paired reply anchor is outside its paired panel")
				}
			} else if n.Data != "article" {
				t.Error("standalone reply lost its article anchor")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if count != 1 {
		t.Fatalf("latest reply has %d mounted anchors, want one", count)
	}
}
