package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func projectionFixture() State {
	s := State{Seq: 901, Labels: map[string]string{"a": "Alpha", "b": "Beta"}, ClosedTopics: []string{"closed"}, CloseResults: map[string]string{"closed": "done"}}
	s.Items = []Item{
		{ID: 1, Topic: "a", Class: ClassPolicy, Status: StatusOpen, Title: "Choose", Options: []string{"One", "Two"}, Rationale: `See <ws:wref e="e3"/>`},
		{ID: 2, Topic: "a", Class: ClassCheck, Status: StatusOpen, Title: "Reasked", ReaskedAt: stateNow.Add(time.Hour).Format(time.RFC3339Nano)},
		{ID: 3, Topic: "a", Class: ClassCheck, Status: StatusAnswered, Title: "Done", Answer: "yes", AnsweredAt: stateNow.Format(time.RFC3339Nano)},
		{ID: 4, Topic: "legacy", Class: ClassTechnical, Status: StatusAnswered, Title: "Eventless", Answer: "done"},
		{ID: 5, Topic: "b", Class: ClassPolicy, Status: StatusOpen, Title: "Converted open"},
	}
	add := func(d *TopicDoc, e Entry) string {
		s.EntrySeq += 3
		e.ID = fmt.Sprintf("e%d", s.EntrySeq)
		if e.At == "" {
			e.At = stateNow.Add(time.Duration(s.EntrySeq) * time.Minute).Format(time.RFC3339Nano)
		}
		d.Entries = append(d.Entries, e)
		return e.ID
	}
	a := TopicDoc{Name: "a", Body: "![body](body.png)", Recap: "Legacy recap", Changed: 10, ChangedAt: stateNow.Format(time.RFC3339Nano), Tickets: []string{"261206-feat-fixture"}}
	add(&a, Entry{Kind: EntrySystem, Text: "Referenced hidden event", Seq: 1})
	add(&a, Entry{Kind: EntryPanel, PanelID: "p1", PanelName: "design", Recap: "v1", Text: "Old ![image](old.png)", Seq: 1})
	add(&a, Entry{Kind: EntrySystem, ItemID: 1, Text: "Item {{1}} added [policy].", Seq: 1})
	add(&a, Entry{Kind: EntrySystem, ItemID: 2, Text: "Item {{2}} added [check].", Seq: 1})
	add(&a, Entry{Kind: EntrySystem, ItemID: 2, Text: `Item {{2}} user commented [check]; owner quote: "Try again"`, Seq: 2})
	add(&a, Entry{Kind: EntrySystem, ItemID: 3, Text: "Item {{3}} added [check].", Seq: 2})
	add(&a, Entry{Kind: EntrySystem, ItemID: 3, Text: "Item {{3}} answered [check]: yes", Seq: 2})
	add(&a, Entry{Kind: EntrySystem, TopicState: json.RawMessage(`{"v":1,"op":"set","value":"waiting"}`), WaitingOn: waitingPayload([]string{"topic:closed", "owner"}), Text: "waiting", Seq: 3})
	add(&a, Entry{Kind: EntrySystem, AgentEvent: json.RawMessage(`{"v":1,"reply_id":"child","kind":"add","role":"worker"}`), Text: "related agent", Seq: 3})
	add(&a, Entry{Kind: EntrySystem, TopicRelation: json.RawMessage(`{"topic":"b","role":"reference"}`), Text: "related topic", Seq: 3})
	for i := 0; i < 65; i++ {
		add(&a, Entry{Kind: EntrySystem, Text: fmt.Sprintf("old %d", i), Seq: 4})
	}
	add(&a, Entry{Kind: EntryPanel, PanelID: "p1", Recap: "v2", Text: `Changed ![image](new.png) and <ws:wref e="e3"/>`, Seq: 5})
	add(&a, Entry{Kind: EntryAgent, Text: `Current <ws:wref e="e3"/>`, Seq: 5})
	for i := 0; i < 10; i++ {
		add(&a, Entry{Kind: EntrySystem, Text: fmt.Sprintf("middle %d", i), Seq: 6})
	}
	add(&a, Entry{Kind: EntryPanel, PanelID: "p2", PanelName: "active", Recap: "active", Text: "latest-batch panel", Seq: 900})
	for i := 0; i < DisplayTail+8; i++ {
		add(&a, Entry{Kind: EntrySystem, Text: fmt.Sprintf("latest %d", i), Seq: 900})
	}
	b := TopicDoc{Name: "b"}
	add(&b, Entry{Kind: EntryAgent, Text: "Beta current", Seq: 900, Inputs: json.RawMessage(`[{"inbox_id":"input","excerpt":"owner input","chip_ids":["1","2"]}]`)})
	c := TopicDoc{Name: "closed"}
	add(&c, Entry{Kind: EntryPanel, PanelID: "p3", PanelName: "closed-panel", Text: "closed body", Recap: "closed summary", Seq: 1})
	add(&c, Entry{Kind: EntrySystem, Text: "Topic closed: done", Seq: 2})
	s.Topics = []TopicDoc{a, b, c}
	for i := 0; i <= ClosedCap; i++ {
		d := TopicDoc{Name: fmt.Sprintf("closed-%02d", i)}
		add(&d, Entry{Kind: EntryAgent, Text: "closed old summary", Seq: 1})
		s.Topics = append(s.Topics, d)
		s.ClosedTopics = append(s.ClosedTopics, d.Name)
	}
	return s
}

func assertProjectionOracle(t *testing.T, s State, tail int, in ViewInput) {
	t.Helper()
	in.LazyHistory = true
	want := buildViewTail(&s, in, tail)
	got := BuildProjectedView(ProjectState(s, tail), in)
	want.Lang, got.Lang = "ko", "ko"
	wr, wu, err := RenderRegionsWithTopics(want, nil)
	if err != nil {
		t.Fatal(err)
	}
	gr, gu, err := RenderRegionsWithTopics(got, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wr, gr) || !reflect.DeepEqual(wu, gu) {
		for _, w := range wu.Topics {
			for _, g := range gu.Topics {
				if w.ID == g.ID && w.HTML != g.HTML {
					a, b := string(w.HTML), string(g.HTML)
					i := 0
					for i < min(len(a), len(b)) && a[i] == b[i] {
						i++
					}
					t.Fatalf("tail %d topic %s difference at %d\nwant %s\ngot %s", tail, w.ID, i, a[max(0, i-120):min(len(a), i+300)], b[max(0, i-120):min(len(b), i+300)])
				}
			}
		}
		t.Fatalf("tail %d differs in regions/units/shell", tail)
	}
	for _, tv := range got.Topics {
		if expected := slices.IndexFunc(want.Topics, func(v TopicView) bool { return v.Name == tv.Name }); expected >= 0 {
			w := want.Topics[expected]
			if tv.StreamTotal() != w.StreamTotal() || tv.StreamLines() != w.StreamLines() || tv.PanelVersions() != w.PanelVersions() {
				t.Fatal("counts differ")
			}
		}
	}
}

func TestProjectedViewDifferentialOracle(t *testing.T) {
	s := projectionFixture()
	for _, tail := range []int{3, 4, 5, DisplayTail} {
		for _, loc := range []*time.Location{time.UTC, time.FixedZone("reader", 9*3600)} {
			t.Run(fmt.Sprintf("tail%d/%s", tail, loc), func(t *testing.T) {
				assertProjectionOracle(t, s, tail, ViewInput{ReplyID: "fixture", Location: loc, Held: []int{1, 2}})
			})
		}
	}
	// Existing fixtures cover legacy conversion, owner answers and capped shells.
	for _, st := range []*State{streamFixture(), lazyFixture(t), stateBoard(t), {}} {
		assertProjectionOracle(t, *st, 3, ViewInput{ReplyID: "fixture"})
	}
}

func TestProjectionRetainsOnlyTailAndRequiredExtras(t *testing.T) {
	s := projectionFixture()
	p := ProjectState(s, 3)
	for _, topic := range p.topics {
		original := s.topicDoc(topic.Metadata.Name)
		allow := map[string]bool{}
		for _, e := range original.Entries[max(0, len(original.Entries)-3):] {
			allow[e.ID] = true
		}
		f := topic.Facts
		if f.Head != nil {
			allow[f.Head.ID] = true
		}
		if f.Stream.LatestAgent != nil {
			allow[f.Stream.LatestAgent.ID] = true
		}
		for _, panel := range f.Stream.Panels {
			allow[panel.Latest.ID] = true
			allow[panel.Prior.ID] = true
		}
		for _, item := range s.Items {
			if item.Topic == topic.Metadata.Name && item.Status == StatusOpen {
				allow[f.Timeline.FirstAsk[item.ID]] = true
				if c, ok := f.Timeline.Comments[item.ID]; ok {
					allow[c.ID] = true
				}
			}
		}
		for _, e := range topic.Entries {
			if !allow[e.ID] {
				t.Errorf("unnecessary retained entry %s", e.ID)
			}
		}
		delete(allow, "")
		if len(topic.Entries) > len(allow) {
			t.Fatalf("topic %s retained %d, bound %d", topic.Metadata.Name, len(topic.Entries), len(allow))
		}
		if len(original.Entries) > DisplayTail && len(topic.Entries) >= len(original.Entries) {
			t.Fatal("full history retained")
		}
		if len(topic.Facts.Stream.Versions) > len(topic.Entries) {
			t.Fatal("unbounded version metadata")
		}
		if _, err := json.Marshal(topic.Facts); err != nil {
			t.Fatal(err)
		}
	}
	for _, doc := range p.board.Topics {
		if len(doc.Entries) > 0 {
			t.Fatal("metadata retains entries")
		}
	}
	if !slices.Equal(p.imagePaths, FileImagePaths(&s)) {
		t.Fatal("lost historical image watches")
	}
}

func TestProjectedWrefOutsideTailUsesPointLookup(t *testing.T) {
	s := projectionFixture()
	p := ProjectState(s, 3)
	for _, e := range p.topics[0].Entries {
		if e.ID == "e3" {
			t.Fatal("target should be outside selection")
		}
	}
	original := p.lookup
	calls := 0
	p.lookup = func(ids []string) map[string]EntryTarget {
		calls++
		if !slices.Equal(ids, []string{"e3"}) {
			t.Fatalf("point lookup ids %v", ids)
		}
		return original(ids)
	}
	view := BuildProjectedView(p, ViewInput{LazyHistory: true})
	if calls != 1 {
		t.Fatalf("lookup count %d", calls)
	}
	ref := view.References.Resolve(ReferenceToken{Kind: "e", ID: "e3", Valid: true})
	if !ref.Resolved || ref.Summary != "Referenced hidden event" || ref.Topic != topicAnchor("a") {
		t.Fatalf("reference %+v", ref)
	}
	regions, _, err := RenderRegionsWithTopics(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(regions.Board), `href="#e3"`) {
		t.Fatal("reference not rendered")
	}
}

func TestOversizedBatchAndExclusiveGapCursors(t *testing.T) {
	s := State{Seq: 5, Topics: []TopicDoc{{Name: "t"}}}
	d := &s.Topics[0]
	add := func(kind, panel, name string, batch int) {
		s.EntrySeq += 7
		d.Entries = append(d.Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: kind, PanelID: panel, PanelName: name, Seq: batch, Text: "row", At: stateNow.Format(time.RFC3339Nano)})
	}
	add(EntrySystem, "", "", 1)
	add(EntryAgent, "", "", 1)
	add(EntrySystem, "", "", 1)
	add(EntryPanel, "p1", "old", 1)    // Old current panel keeps its gap.
	add(EntryPanel, "p2", "active", 5) // Latest-batch current panel is exempt.
	for i := 0; i < DisplayTail+9; i++ {
		add(EntrySystem, "", "", 5)
	}
	v := BuildView(&s, ViewInput{LazyHistory: true})
	tv := v.Topics[0]
	live := map[string]bool{}
	var gaps []timelinePart
	for _, part := range tv.Timeline {
		if part.Gap {
			gaps = append(gaps, part)
			continue
		}
		for _, row := range part.Rows {
			for _, e := range timelineEntries(row.Page) {
				live[e.ID] = true
			}
		}
	}
	if len(live) != DisplayTail+2 || !live["e14"] || !live["e35"] || live["e28"] {
		t.Fatalf("live anchors %v", live)
	}
	if len(gaps) != 3 {
		t.Fatalf("gaps %+v", gaps)
	}
	want := [][2]int{{0, 14}, {14, 35}, {35, 105}}
	for i, g := range gaps {
		if g.After != want[i][0] || g.Before != want[i][1] {
			t.Fatalf("gap %d bounds %d,%d want %v", i, g.After, g.Before, want[i])
		}
	}
	r, _, err := RenderRegionsWithTopics(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, bound := range want {
		attr := fmt.Sprintf(`data-after="%d" data-before="%d"`, bound[0], bound[1])
		if !strings.Contains(string(r.Board), attr) {
			t.Errorf("missing %s", attr)
		}
	}
	v.LazyHistory = false
	r, _, err = RenderRegionsWithTopics(v, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(r.Board), "data-before=") || strings.Contains(string(r.Board), "data-after=") {
		t.Fatal("eager render gained cursor attributes")
	}
	assertProjectionOracle(t, s, DisplayTail, ViewInput{})
}

func TestProjectedViewConcurrentReaders(t *testing.T) {
	s := projectionFixture()
	p := ProjectState(s, 3)
	before, _ := json.Marshal(p.topics)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := BuildProjectedView(p, ViewInput{LazyHistory: true, Held: []int{1}})
			if _, _, err := RenderRegionsWithTopics(v, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	after, _ := json.Marshal(p.topics)
	if string(before) != string(after) {
		t.Fatal("render mutated projection")
	}
}

// The producer parser consumes a paired token as a whole, including label text
// that happens to look like another opener.
func TestProjectedReferenceParserKeepsPairedToken(t *testing.T) {
	s := projectionFixture()
	s.Topics[0].Body = `<ws:wref e="e3">literal <ws:wref> label</ws:wref>`
	assertProjectionOracle(t, s, 3, ViewInput{})
}

func TestProjectedCurrentPanelDiffWithOldPredecessor(t *testing.T) {
	s := projectionFixture()
	for i := range s.Topics[0].Entries {
		e := &s.Topics[0].Entries[i]
		if e.Kind == EntryPanel && e.PanelID == "p1" && e.PanelName == "" {
			e.Seq = 900
		}
	}
	p := ProjectState(s, 3)
	// L2 can persist and restore the bounded facts without private fields.
	for i := range p.topics {
		raw, err := json.Marshal(p.topics[i].Facts)
		if err != nil {
			t.Fatal(err)
		}
		var restored topicFacts
		if err := json.Unmarshal(raw, &restored); err != nil {
			t.Fatal(err)
		}
		p.topics[i].Facts = restored
	}
	view := BuildProjectedView(p, ViewInput{LazyHistory: true})
	found := false
	for _, topic := range view.Topics {
		for _, part := range topic.Timeline {
			if !part.Gap {
				for _, row := range part.Rows {
					for _, e := range timelineEntries(row.Page) {
						if e.PanelID == "p1" {
							found = true
							if e.Diff == nil || e.Prior.ID != "e6" || e.Version != 2 {
								t.Fatalf("panel metadata %+v", e)
							}
						}
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("latest-batch named panel should stay live outside tail")
	}
	want := buildViewTail(&s, ViewInput{LazyHistory: true}, 3)
	a, au, err := RenderRegionsWithTopics(want, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, bu, err := RenderRegionsWithTopics(view, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(au, bu) {
		t.Fatal("restored facts changed rendered output")
	}
}
