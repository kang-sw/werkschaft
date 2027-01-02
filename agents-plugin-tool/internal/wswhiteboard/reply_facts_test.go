package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func pairingReply(id, panel, version string, seq int) Entry {
	return Entry{ID: id, Kind: EntryAgent, Role: EntryRoleReply, ForPanel: panel, ForEntry: version, Seq: seq, Text: "summary"}
}
func pairingPanel(id, panel, name string, seq int) Entry {
	return Entry{ID: id, Kind: EntryPanel, PanelID: panel, PanelName: name, Seq: seq, Recap: "detail", Text: "panel body"}
}
func pairingEvent(id string, seq int) Entry {
	return Entry{ID: id, Kind: EntrySystem, Seq: seq, Text: "intervening event"}
}

func TestReplyPairingFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []Entry
		want    map[string]replyPairFact
		embeds  map[string]string
	}{
		{"reply-before-panel", []Entry{pairingReply("e1", "p1", "e2", 1), pairingPanel("e2", "p1", "analysis", 1)}, map[string]replyPairFact{"e1": {"p1", "e2", true}}, map[string]string{"e2": "e1"}},
		{"panel-before-reply", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "p1", "e1", 1)}, map[string]replyPairFact{"e2": {"p1", "e1", true}}, map[string]string{"e1": "e2"}},
		{"cross-batch-adjacent", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "p1", "e1", 2)}, map[string]replyPairFact{"e2": {"p1", "e1", true}}, map[string]string{"e1": "e2"}},
		{"hidden-event", []Entry{pairingPanel("e1", "p1", "analysis", 1), {ID: "e2", Kind: EntrySystem, Text: "Panel [p1](#p1) added: detail"}, pairingReply("e3", "p1", "e1", 2)}, map[string]replyPairFact{"e3": {"p1", "e1", true}}, map[string]string{"e1": "e3"}},
		{"zero-seq-nonadjacent", []Entry{pairingPanel("e1", "p1", "analysis", 0), pairingEvent("e2", 0), pairingReply("e3", "p1", "e1", 0)}, map[string]replyPairFact{"e3": {"p1", "e1", false}}, nil},
		{"same-batch-separated", []Entry{pairingReply("e1", "p1", "e3", 7), pairingEvent("e2", 7), pairingPanel("e3", "p1", "analysis", 7)}, map[string]replyPairFact{"e1": {"p1", "e3", true}}, map[string]string{"e3": "e1"}},
		{"earliest-qualifying", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingEvent("e2", 2), pairingReply("e3", "p1", "e1", 3), pairingReply("e4", "p1", "e1", 1), pairingReply("e5", "p1", "e1", 1)}, map[string]replyPairFact{"e3": {"p1", "e1", false}, "e4": {"p1", "e1", true}, "e5": {"p1", "e1", false}}, map[string]string{"e1": "e4"}},
		{"later-turn-nonadjacent", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingEvent("e2", 2), pairingReply("e3", "p1", "e1", 3)}, map[string]replyPairFact{"e3": {"p1", "e1", false}}, nil},
		{"first-future-name", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "analysis", "", 2), pairingEvent("e3", 3), pairingPanel("e4", "p2", "analysis", 4), pairingPanel("e5", "p2", "analysis", 5)}, map[string]replyPairFact{"e2": {"p2", "e4", false}}, nil},
		{"first-future-id", []Entry{pairingReply("e1", "p1", "", 1), pairingPanel("e2", "p2", "p1", 2), pairingPanel("e3", "p1", "other", 3), pairingPanel("e4", "p1", "other", 4)}, map[string]replyPairFact{"e1": {"p1", "e3", false}}, nil},
		{"display-bound-adjacent", []Entry{pairingReply("e1", "analysis", "", 1), pairingPanel("e2", "p1", "analysis", 2)}, map[string]replyPairFact{"e1": {"p1", "e2", true}}, map[string]string{"e2": "e1"}},
		{"prior-does-not-bind", []Entry{pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "analysis", "", 2)}, map[string]replyPairFact{"e2": {"analysis", "", false}}, nil},
		{"still-dangling", []Entry{pairingReply("e1", "missing", "", 1)}, map[string]replyPairFact{"e1": {"missing", "", false}}, nil},
		{"cross-topic", []Entry{pairingReply("e1", "p9", "e99", 1)}, map[string]replyPairFact{"e1": {"p9", "e99", false}}, nil},
		{"no-selector", []Entry{pairingReply("e1", "", "", 1)}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := TopicDoc{Name: "test", Entries: tc.entries}
			raw, _ := json.Marshal(doc)
			facts := collectStreamFacts(doc)
			if !reflect.DeepEqual(facts.Replies, tc.want) || !reflect.DeepEqual(facts.Embeds, tc.embeds) {
				t.Fatalf("replies %+v want %+v; embeds %v want %v", facts.Replies, tc.want, facts.Embeds, tc.embeds)
			}
			after, _ := json.Marshal(doc)
			if string(raw) != string(after) {
				t.Fatal("display fold mutated immutable entries")
			}
			var round streamFacts
			data, err := json.Marshal(facts)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &round); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(facts, round) {
				t.Fatal("facts JSON round trip changed nil/empty maps")
			}
		})
	}
}

// Two very distant same-batch pairs straddle both a live cap and old gap.
// A later version makes the old panel historical, so newest-panel retention
// cannot accidentally supply the missing partner. The other pair reverses it.
func replyPairingHistoryFixture() State {
	doc := TopicDoc{Name: "pairs"}
	for i := 1; i <= 520; i++ {
		e := pairingEvent(fmt.Sprintf("e%d", i), i)
		switch i {
		case 3:
			e = pairingPanel(e.ID, "p1", "old", 519)
		case 5:
			e = pairingReply(e.ID, "p2", "e518", 520)
		case 6:
			e = pairingPanel(e.ID, "p1", "old", 6)
		case 250:
			e = pairingReply(e.ID, "later", "", 250)
		case 300:
			e = pairingPanel(e.ID, "p3", "later", 300)
		case 518:
			e = pairingPanel(e.ID, "p2", "", 520)
		case 519:
			e = pairingReply(e.ID, "p1", "e3", 519)
		}
		if i == 5 {
			e.Text = `embedded <ws:wref e="e17"/>`
		}
		if i == 519 {
			e.Text = `embedded <ws:wref e="e18"/>`
		}
		e.At = stateNow.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		doc.Entries = append(doc.Entries, e)
	}
	return State{Seq: 520, EntrySeq: 520, PanelCounter: 3, Counter: 1, Topics: []TopicDoc{doc}, Items: []Item{{ID: 1, Topic: "pairs", Class: ClassTechnical, Status: StatusAnswered, Title: "eventless", Answer: "done"}}}
}

func assertPairPayloads(t *testing.T, topic displayTopic) {
	t.Helper()
	ids := map[string]bool{}
	for _, e := range topic.Entries {
		ids[e.ID] = true
	}
	for id, fact := range topic.Facts.Stream.Replies {
		if fact.Paired && (!ids[id] || !ids[fact.Entry]) {
			t.Fatalf("selected reply %s lost panel %s", id, fact.Entry)
		}
	}
	for id, reply := range topic.Facts.Stream.Embeds {
		if !ids[id] || !ids[reply] {
			t.Fatalf("selected panel %s lost reply %s", id, reply)
		}
	}
}

func TestReplyPairingTailProjectionAndSpans(t *testing.T) {
	s := replyPairingHistoryFixture()
	base := collectTopicFacts(&s)["pairs"]
	var observer displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, observer.options())
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	assertPairPayloads(t, p.topics[0])
	assertDBProjection(t, p, &s, nil)
	for _, cap := range []int{1, 2, 3, 50, 199, 200} {
		t.Run(fmt.Sprint(cap), func(t *testing.T) {
			want := collectTopicFactsTail(&s, cap)["pairs"]
			warm := ProjectState(s, cap)
			assertPairPayloads(t, warm.topics[0])
			got := retargetTimeline(base.Timeline, timelineShells(s.Topics[0].Entries), warm.topics[0].Entries, cap, base.Stream, base.Inputs, topicItems(s.Items, "pairs"))
			if !reflect.DeepEqual(got.Spans, want.Timeline.Spans) || !reflect.DeepEqual(got.Anchors, want.Timeline.Anchors) {
				t.Fatalf("retarget cap %d\ngot %+v\nwant %+v", cap, got, want.Timeline)
			}
			tail, _, _, err := b.HistoryTopics([]string{"pairs"}, cap)
			if err != nil {
				t.Fatal(err)
			}
			assertPairPayloads(t, tail.topics[0])
			if !reflect.DeepEqual(tail.topics[0].Facts.Timeline.Spans, want.Timeline.Spans) {
				t.Fatalf("DB tail %d spans differ", cap)
			}
			assertProjectionOracle(t, s, cap, ViewInput{ReplyID: "fixture", Location: time.UTC})
		})
	}
	if observer.count("entries-full-load") != 0 || b.full {
		t.Fatal("pairing projection loaded history")
	}
}

func TestReplyPairingRangeFactsAndRows(t *testing.T) {
	s := replyPairingHistoryFixture()
	full := collectTopicFacts(&s)["pairs"]
	var observer displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, observer.options())
	in := ViewInput{ReplyID: "fixture", Location: time.UTC}
	eager := BuildView(&s, in)
	for _, bounds := range []struct{ after, limit int }{{2, 1}, {4, 1}, {249, 1}, {299, 1}, {517, 1}, {518, 1}, {0, 200}, {200, 200}, {400, 200}} {
		t.Run(fmt.Sprintf("%d-%d", bounds.after, bounds.limit), func(t *testing.T) {
			rows, _, _, err := b.TopicRange("pairs", bounds.after, bounds.limit, false)
			if err != nil {
				t.Fatal(err)
			}
			selected := rows.projection.topics[0]
			want := selectTopicFacts(full, selected.Entries)
			view, _ := rows.rangeView(in)
			for version, target := range map[string]string{"e3": "e18", "e518": "e17"} {
				for _, entry := range selected.Entries {
					if entry.ID == version && !view.References[referenceKey("e", target)].Resolved {
						t.Fatalf("range panel %s did not receive embedded reply payload", version)
					}
				}
			}
			if !reflect.DeepEqual(want.Stream.Replies, selected.Facts.Stream.Replies) || !reflect.DeepEqual(want.Stream.Embeds, selected.Facts.Stream.Embeds) {
				t.Fatal("range pairing facts differ from whole history")
			}
			if got, err := RenderRangeRows(rows, in, "en"); err != nil {
				t.Fatal(err)
			} else if want := eagerRangeOracle(t, eager, "pairs", *rows.FirstSeq, *rows.LastSeq, rows.atStart); string(got) != want {
				t.Fatal("paired fixture range differs from eager")
			}
		})
	}
	// Full-topic facts merge across the 200-entry chunk boundary.
	p, _, _, err := b.HistoryTopics([]string{"pairs"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.topics[0].Facts.Stream.Replies, full.Stream.Replies) || !reflect.DeepEqual(p.topics[0].Facts.Stream.Embeds, full.Stream.Embeds) {
		t.Fatal("chunked history dropped pairing facts")
	}
	if observer.count("entries-full-load") != 0 || b.full {
		t.Fatal("range pairing loaded complete board")
	}
}

func TestQueryReplyPairingProjection(t *testing.T) {
	s := State{Topics: []TopicDoc{{Name: "pairs", Entries: []Entry{
		pairingPanel("e1", "p1", "analysis", 1), pairingReply("e2", "p1", "e1", 2), pairingReply("e3", "future", "", 3),
		pairingPanel("e4", "p2", "future", 4), pairingReply("e5", "missing", "", 5), pairingReply("e6", "p9", "e99", 6),
	}}, {Name: "other", Entries: []Entry{pairingPanel("e99", "p9", "external", 1)}}}}
	before, _ := json.Marshal(s)
	for id, want := range map[string]string{"e2": "panel p1 entry e1", "e3": "panel p2 entry e4", "e5": `panel "missing" (pending)`, "e6": "panel p9 entry e99"} {
		t.Run(id, func(t *testing.T) {
			for _, payload := range []any{map[string]any{"entry": id}, map[string]any{"topic": "pairs", "entries": "all", "last": float64(100)}} {
				r, problems := Query(&s, payload)
				if len(problems) > 0 {
					t.Fatal(problems)
				}
				if text := FormatQuery(r); !strings.Contains(text, want) {
					t.Fatalf("missing %q in %s", want, text)
				}
				if id == "e3" && r.Direct != nil && (r.Direct.Entry.ForPanel != "future" || r.Direct.Entry.ForEntry != "") {
					t.Fatal("direct payload is not immutable raw history")
				}
			}
		})
	}
	// A read annotates only the replies it prints: reads showing no reply
	// carry no pairing facts, and a canonical pin never folds history.
	for _, payload := range []any{map[string]any{"panel": "e99"}, map[string]any{"topic": "other", "entries": "all", "last": float64(100)}} {
		if r, problems := Query(&s, payload); len(problems) > 0 || r.replyPairs != nil {
			t.Fatalf("read without replies folded pairing facts: %v %v", problems, r.replyPairs)
		}
	}
	if r, _ := Query(&s, map[string]any{"entry": "e2"}); len(r.replyPairs) != 1 || r.replyPairs["e2"] != (replyPairFact{Panel: "p1", Entry: "e1"}) {
		t.Fatalf("direct reply annotation = %v", r.replyPairs)
	}
	after, _ := json.Marshal(s)
	if string(before) != string(after) {
		t.Fatal("query mutated history")
	}
}
