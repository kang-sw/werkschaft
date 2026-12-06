package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func historyInput() ViewInput {
	return ViewInput{ReplyID: "fixture", Location: time.UTC, Held: []int{1}, LazyHistory: true,
		Tickets:     fakeTickets{"261206-feat-fixture": TicketReady},
		ImageSrc:    func(path string) string { return "/images/" + path },
		DocImageSrc: func(path string) string { return "/docs/" + path },
	}
}

func assertHistoryHTML(t *testing.T, want, got []TopicFragment) {
	t.Helper()
	if reflect.DeepEqual(want, got) {
		return
	}
	if len(want) != len(got) {
		t.Fatalf("fragments want %d got %d", len(want), len(got))
	}
	for i := range want {
		a, b := string(want[i].HTML), string(got[i].HTML)
		if a == b {
			continue
		}
		at := 0
		for at < min(len(a), len(b)) && a[at] == b[at] {
			at++
		}
		t.Fatalf("%s differs at %d\nwant %s\ngot  %s", want[i].Name, at, a[max(0, at-100):min(len(a), at+350)], b[max(0, at-100):min(len(b), at+350)])
	}
}

func historyContextFixture() State {
	s := displayDBFixture(false)
	// A nonselected waiter must appear in a selected topic's reverse badges.
	s.EntrySeq++
	s.Topics[1].Entries = append(s.Topics[1].Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntrySystem, Seq: 901, At: stateNow.Format(time.RFC3339), Text: "waiting on alpha", TopicState: json.RawMessage(`{"v":1,"op":"set","value":"waiting"}`), WaitingOn: waitingPayload([]string{"topic:a"})})
	s.Topics[0].Entries[0].Text += ` <ws:wref p="p3"/> <ws:wref e="` + s.Topics[1].Entries[0].ID + `"/>`
	return s
}

func TestHistoryTopicsLegacyDifferential(t *testing.T) {
	for n, s := range []State{historyContextFixture(), *streamFixture(), *lazyFixture(t), *stateBoard(t)} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dir := createDisplayDB(t, s)
			var observer displayObserver
			b := openTestBoardDB(t, dir, nil, observer.options())
			for _, lang := range []string{"en", "ko"} {
				in := historyInput()
				oracle := BuildView(&s, in)
				oracle.Lang = lang
				for _, name := range folderKeys(&s) {
					p, _, _, err := b.HistoryTopics([]string{name}, 0)
					if err != nil {
						t.Fatal(err)
					}
					built := 0
					in.Observe = func(stage string) {
						if stage == "build-topic-view" {
							built++
						}
						if stage == "build-view/full" || stage == "build-projected-view/full" {
							t.Fatal(stage)
						}
					}
					view := BuildProjectedView(p, in)
					view.Lang = lang
					want, err := RenderTopicFragments(oracle, []string{name})
					if err != nil {
						t.Fatal(err)
					}
					got, err := RenderTopicFragments(view, []string{name})
					if err != nil {
						t.Fatal(err)
					}
					assertHistoryHTML(t, want, got)
					if built != 1 {
						t.Fatalf("built %d topic views", built)
					}
				}
			}
			if b.full || observer.count("state-snapshot") != 0 || observer.count("entries-full-load") != 0 {
				t.Fatal("full board work")
			}
		})
	}
}

func TestHistoryTopicsTailDifferential(t *testing.T) {
	s := historyContextFixture()
	// A tail containing only hidden receipts must still use the last visible
	// batch from the summary, and must never scan backwards through receipts.
	hidden := s
	hidden.Topics = slices.Clone(s.Topics)
	doc := hidden.Topics[0]
	doc.Entries = slices.Clone(doc.Entries)
	for i := 0; i < 800; i++ {
		hidden.EntrySeq++
		doc.Entries = append(doc.Entries, Entry{ID: fmt.Sprintf("e%d", hidden.EntrySeq), Kind: EntrySystem, Seq: 950, At: stateNow.Format(time.RFC3339), Text: "Stale topic nudge sent", BoardNotice: json.RawMessage(`{"stale_revision":"hidden"}`)})
	}
	hidden.Topics[0] = doc
	for n, state := range []State{s, hidden} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dir := createDisplayDB(t, state)
			var observer displayObserver
			b := openTestBoardDB(t, dir, nil, observer.options())
			for _, requested := range []int{-1, 1, 3, 49, 50, 51, 87, 199, 200, 900} {
				cap := ClampDisplayLimit(requested)
				for _, lang := range []string{"en", "ko"} {
					in := historyInput()
					oracle := buildViewTail(&state, in, cap)
					oracle.Lang = lang
					for _, name := range []string{"a", "b", "closed", "closed-00"} {
						p, _, _, err := b.HistoryTopics([]string{name}, requested)
						if err != nil {
							t.Fatal(err)
						}
						view := BuildProjectedView(p, in)
						view.Lang = lang
						want, err := RenderTopicTailFragmentsReuse(oracle, []string{name}, nil)
						if err != nil {
							t.Fatal(err)
						}
						got, err := RenderTopicTailFragmentsReuse(view, []string{name}, nil)
						if err != nil {
							t.Fatal(err)
						}
						t.Run(fmt.Sprintf("cap%d/%s/%s", cap, lang, name), func(t *testing.T) { assertHistoryHTML(t, want, got) })
					}
				}
			}
			if b.full || observer.count("entries-full-load") != 0 {
				t.Fatal("tail loaded history")
			}
		})
	}
}

func TestHistoryEntryBodyDifferential(t *testing.T) {
	for n, state := range []State{historyContextFixture(), *streamFixture(), *lazyFixture(t)} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dir := createDisplayDB(t, state)
			var observer displayObserver
			b := openTestBoardDB(t, dir, nil, observer.options())
			a, err := loadAssets()
			if err != nil {
				t.Fatal(err)
			}
			for _, lang := range []string{"en", "ko"} {
				in := historyInput()
				in.LazyHistory = false
				view := BuildView(&state, in)
				view.Lang = lang
				oracle := newPageData(view, a)
				for _, doc := range state.Topics {
					for _, entry := range doc.Entries {
						if entry.Kind != EntryPanel {
							continue
						}
						rows, _, _, err := b.TopicEntryBody(doc.Name, entry.ID)
						if err != nil || rows == nil {
							t.Fatalf("entry %s: %v", entry.ID, err)
						}
						got, err := RenderEntryBody(rows, in, lang)
						if err != nil {
							t.Fatal(err)
						}
						want := oracle.EntryHTML(entry.ID)
						assertHistoryHTML(t, []TopicFragment{{entry.ID, want}}, []TopicFragment{{entry.ID, got}})
					}
				}
			}
			for _, pair := range [][2]string{{"absent", "e6"}, {"a", "e99999999"}, {"b", "e6"}, {"a", "e3"}} {
				rows, _, _, err := b.TopicEntryBody(pair[0], pair[1])
				if err != nil || rows != nil {
					t.Fatalf("missing %v rows %v err %v", pair, rows, err)
				}
			}
			if b.full || observer.count("entries-full-load") != 0 {
				t.Fatal("body loaded full board")
			}
		})
	}
}

func TestHistoryTopicsBoundedColdAndPointTargets(t *testing.T) {
	s := displayDBFixture(true)
	dir := createDisplayDB(t, s)
	var observer displayObserver
	b := openTestBoardDB(t, dir, nil, observer.options())
	before := historyPayloadRows(&observer)
	for _, target := range []string{"p1", "p3", "item-1", "item-4"} {
		want, ok := s.TargetTopic(target)
		got, found, err := b.TargetTopic(target)
		if err != nil || got != want || found != ok {
			t.Fatalf("target %s: %s/%v %v", target, got, found, err)
		}
	}
	if historyPayloadRows(&observer) != before {
		t.Fatal("summary targets read SQLite entries")
	}
	id := s.Topics[len(s.Topics)-1].Entries[100].ID
	got, found, err := b.TargetTopic(id)
	if err != nil || !found || got != "long-11" {
		t.Fatalf("point target %s %v %v", got, found, err)
	}
	if n := historyPayloadRows(&observer) - before; n != 1 {
		t.Fatalf("point target decoded %d", n)
	}
	for _, tail := range []int{0, 1, 50, 200} {
		start := historyPayloadRows(&observer)
		p, _, _, err := b.HistoryTopics([]string{"long-00", "long-00"}, tail)
		if err != nil {
			t.Fatal(err)
		}
		view := BuildProjectedView(p, historyInput())
		if len(view.Topics)+len(view.DeferredTopics) != 1 {
			t.Fatal("unrequested topic views")
		}
		bound := 451
		if tail > 0 {
			bound = tail*2 + 2
		}
		if n := historyPayloadRows(&observer) - start; n > bound {
			t.Fatalf("tail %d decoded %d > %d", tail, n, bound)
		}
		t.Logf("5400+ entries, tail %d: %d decoded rows", tail, historyPayloadRows(&observer)-start)
	}
	if b.full || observer.count("state-snapshot") != 0 || observer.count("entries-full-load") != 0 {
		t.Fatal("unbounded board read")
	}
	// A fully loaded board answers from resident indices without SQLite reads.
	b.Snapshot()
	shellReads := observer.count("tail-shells-read")
	start := observer.readRows()
	p, _, _, err := b.HistoryTopics([]string{"a"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	BuildProjectedView(p, historyInput())
	rows, _, _, err := b.TopicEntryBody("a", "e6")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenderEntryBody(rows, historyInput(), "en"); err != nil {
		t.Fatal(err)
	}
	if observer.readRows() != start || observer.count("tail-shells-read") != shellReads {
		t.Fatal("resident history read SQLite")
	}
}

func TestHistoryTailMatchesLiveUnits(t *testing.T) {
	s := historyContextFixture()
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	in := historyInput()
	live, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	v := BuildProjectedView(live, in)
	v.Lang = "ko"
	_, units, err := RenderUnits(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _, _, err := b.HistoryTopics([]string{"a"}, DisplayTail)
	if err != nil {
		t.Fatal(err)
	}
	v = BuildProjectedView(p, in)
	v.Lang = "ko"
	fragments, err := RenderTopicTailFragmentsReuse(v, []string{"a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var want template.HTML
	for _, u := range units.Topics {
		if u.ID == "a" {
			want = template.HTML(strings.TrimSpace(string(u.HTML)))
		}
	}
	if want == "" {
		t.Fatal("missing live topic unit")
	}
	assertHistoryHTML(t, []TopicFragment{{"a", want}}, fragments)
}

// Shell identities are bounded metadata, counted independently from decoded
// entry bodies and per-entry range facts.
func historyPayloadRows(o *displayObserver) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for stage, count := range o.rows {
		if stage != "tail-shells-read" {
			n += count
		}
	}
	return n
}
