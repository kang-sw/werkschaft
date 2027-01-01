package wswhiteboard

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Request history names backwards to exercise canonical order in both builders.
func assertTopicOrderViews(t *testing.T, b *BoardDB, want ...string) []TopicView {
	t.Helper()
	s := b.State()
	in := ViewInput{ReplyID: "fixture", Location: time.UTC, LazyHistory: true}
	full := BuildView(s, in)
	check := func(label string, view View) {
		t.Helper()
		var names []string
		for i, topic := range view.Topics {
			names = append(names, topic.Name)
			if i < len(full.Topics) {
				oracle := full.Topics[i]
				if topic.OrderSeq != oracle.OrderSeq || topic.OrderMs != oracle.OrderMs || topic.UpdatedMs != oracle.UpdatedMs || topic.Closed != oracle.Closed {
					t.Fatalf("%s topic %s ordering/recency/partition differs", label, topic.Name)
				}
			}
		}
		if !slices.Equal(names, want) {
			t.Fatalf("%s order %v, want %v", label, names, want)
		}
	}
	check("full", full)
	check("memory tail", BuildProjectedView(ProjectState(*s, DisplayTail), in))
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	check("live", BuildProjectedView(p, in))
	requested := slices.Clone(want)
	slices.Reverse(requested)
	for _, tail := range []int{0, 1} {
		p, _, _, err := b.HistoryTopics(requested, tail)
		if err != nil {
			t.Fatal(err)
		}
		check(fmt.Sprintf("history tail=%d", tail), BuildProjectedView(p, in))
	}
	return full.Topics
}

func applyTopicOrderDB(t *testing.T, b *BoardDB, xml string, at time.Time) {
	t.Helper()
	if err := b.Update(func(s *State) error {
		env := relateEnv()
		env.Now = at
		if _, problems := Apply(s, xml, env); len(problems) > 0 {
			return fmt.Errorf("Apply(%s): %v", xml, problems)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTopicOrderOrdinaryOperationsLiveHistory(t *testing.T) {
	s := State{}
	mustApply(t, &s, topicXML("older", "initial")+topicXML("newer", "later"))
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	initial := assertTopicOrderViews(t, b, "newer", "older")[1]
	operations := []struct{ name, xml string }{
		{"ask", addXML(ClassPolicy, "older", "choose", "x", "y")},
		{"answer", `<wb:answer id="1" value="a">approved</wb:answer>`},
		{"patch", `<wb:patch id="1"><wb:title>reworded</wb:title></wb:patch>`},
		{"reply", `<wb:topic name="older"><wb:reply>reply</wb:reply></wb:topic>`},
		{"panel", panelXML("older", "panel", "details")},
		{"log", logXML("older", "progress")},
		{"body", topicXML("older", "revised")},
		{"recap", `<wb:topic name="older" recap="new summary"/>`},
		{"state", `<wb:topic name="older"><wb:state value="waiting"/></wb:topic>`},
		{"waiting_on", `<wb:topic name="older"><wb:state value="waiting" on="topic:newer"/></wb:topic>`},
		{"relate_topic", relateXML("older", `topic="newer" role="context"`)},
		{"relate_agent", relateXML("older", `agent="id:child"`)},
	}
	for i, op := range operations {
		// These are sequential operations in one lifecycle, not independent subtests.
		before := b.State().EntrySeq
		applyTopicOrderDB(t, b, op.xml, testNow.Add(time.Duration(i+1)*time.Minute))
		if op.name == "recap" {
			if b.State().TopicRecap("older") != "new summary" || b.State().topicDoc("older").RecapChanged != b.State().Seq {
				t.Fatal("recap did not update content/recency")
			}
		} else if b.State().EntrySeq <= before {
			t.Fatalf("%s did not record a durable transition", op.name)
		}
		got := assertTopicOrderViews(t, b, "newer", "older")[1]
		if got.OrderSeq != initial.OrderSeq || got.OrderMs != initial.OrderMs {
			t.Fatalf("%s moved creation boundary", op.name)
		}
		if got.UpdatedMs <= initial.UpdatedMs {
			t.Fatalf("%s lost recency metadata", op.name)
		}
	}
	sent := 0
	before := b.State().EntrySeq
	if _, err := b.Notify("lead", testNow.Add(2*time.Hour), func() bool { return true }, func(string) error { sent++; return nil }, func() {}); err != nil {
		t.Fatal(err)
	}
	if sent == 0 || b.State().EntrySeq <= before {
		t.Fatal("notification fixture did not append a nudge receipt")
	}
	got := assertTopicOrderViews(t, b, "newer", "older")[1]
	if got.OrderSeq != initial.OrderSeq || got.OrderMs != initial.OrderMs {
		t.Fatal("nudge changed the creation boundary")
	}
	applyTopicOrderDB(t, b, logXML("newest", "created"), testNow.Add(-time.Hour))
	top := assertTopicOrderViews(t, b, "newest", "newer", "older")[0]
	if top.OrderSeq <= initial.OrderSeq || top.OrderMs >= initial.OrderMs {
		t.Fatal("new-topic sequence must win despite backward clock skew")
	}
}

func TestTopicOrderCloseAndReopenOperations(t *testing.T) {
	for _, op := range []struct{ name, xml string }{
		{"ask", addXML(ClassTechnical, "old", "again")},
		{"reply", `<wb:topic name="old"><wb:reply>again</wb:reply></wb:topic>`},
		{"panel", panelXML("old", "again", "")},
		{"log", logXML("old", "again")},
		{"body", topicXML("old", "changed")},
	} {
		t.Run(op.name, func(t *testing.T) {
			s := State{}
			mustApply(t, &s, addXML(ClassTechnical, "old", "original")+topicXML("middle", "middle")+topicXML("new", "new"))
			b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
			applyTopicOrderDB(t, b, `<wb:topic name="middle"><wb:close/></wb:topic>`, testNow)
			assertTopicOrderViews(t, b, "new", "old", "middle")
			applyTopicOrderDB(t, b, `<wb:topic name="old"><wb:close/></wb:topic>`, testNow)
			closed := assertTopicOrderViews(t, b, "new", "old", "middle")
			if !closed[1].Closed || !closed[2].Closed || closed[0].Closed {
				t.Fatal("close partition is not reverse close order")
			}
			copy := b.State().clone()
			refused(t, copy, `<wb:topic name="old"><wb:state value="waiting"/></wb:topic>`)
			// Item re-ask is not a topic reopen: its system event leaves
			// the close mark intact even while an open item stays live.
			boundary := closed[1].OrderSeq
			applyTopicOrderDB(t, b, `<wb:patch id="1" status="open"/>`, testNow)
			reasked := assertTopicOrderViews(t, b, "new", "old", "middle")[1]
			if !reasked.Closed || reasked.OrderSeq != boundary {
				t.Fatal("item re-ask invented a topic reopen boundary")
			}
			before := b.State().EntrySeq
			at := testNow.Add(-24 * time.Hour).Add(123456789 * time.Nanosecond)
			applyTopicOrderDB(t, b, op.xml, at)
			top := assertTopicOrderViews(t, b, "old", "new", "middle")[0]
			var reopen Entry
			for _, e := range b.State().topicDoc("old").Entries {
				if e.Kind == EntrySystem && e.Text == topicReopenedText {
					reopen = e
				}
			}
			if top.Closed || top.OrderSeq != folderNumber(reopen.ID, "e") || top.OrderSeq <= before || top.OrderMs != at.UnixMilli() {
				t.Fatalf("accepted reopen did not win: boundary %s, seq=%d ms=%d", reopen.ID, top.OrderSeq, top.OrderMs)
			}
			applyTopicOrderDB(t, b, logXML("old", "ordinary after reopen"), testNow.Add(time.Hour))
			if after := assertTopicOrderViews(t, b, "old", "new", "middle")[0]; after.OrderSeq != top.OrderSeq || after.OrderMs != top.OrderMs {
				t.Fatal("post-reopen activity changed the winning entry")
			}
		})
	}
}

func TestTopicOrderLegacyFirstEntryTransition(t *testing.T) {
	s := State{Counter: 9000, EntrySeq: 10,
		Items: []Item{{ID: 9000, Topic: "item-only", Class: ClassTechnical, Status: StatusAnswered}},
		Topics: []TopicDoc{
			{Name: "entry-less", Body: "legacy"},
			{Name: "positive", Entries: []Entry{{ID: "e10", Kind: EntryAgent, Text: "created", Seq: 1, At: testNow.Format(time.RFC3339)}}},
		}}
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	topics := assertTopicOrderViews(t, b, "positive", "item-only", "entry-less")
	for _, topic := range topics[1:] {
		if topic.OrderSeq != 0 || topic.OrderMs != 0 {
			t.Fatal("legacy fallback leaked into the durable-entry axis")
		}
	}
	applyTopicOrderDB(t, b, logXML("entry-less", "first durable entry"), testNow)
	assertTopicOrderViews(t, b, "entry-less", "positive", "item-only")
	applyTopicOrderDB(t, b, logXML("item-only", "first durable entry"), testNow)
	assertTopicOrderViews(t, b, "item-only", "entry-less", "positive")
	applyTopicOrderDB(t, b, logXML("entry-less", "second entry"), testNow.Add(time.Hour))
	assertTopicOrderViews(t, b, "item-only", "entry-less", "positive")
}

func TestTopicOrderSeparateFallbackTieKeys(t *testing.T) {
	s := State{
		Items:  []Item{{ID: 90000, Topic: "item-later"}, {ID: 2, Topic: "item-first"}, {ID: 1, Topic: "durable"}},
		Topics: []TopicDoc{{Name: "body-first"}, {Name: "body-second"}, {Name: "durable"}},
	}
	facts := map[string]topicFacts{"durable": {OrderSeq: 1}}
	want := []string{"durable", "item-first", "item-later", "body-first", "body-second", "alpha", "zeta"}
	for i := range want {
		names := append(slices.Clone(want[i:]), want[:i]...)
		slices.Reverse(names)
		got, closed := orderTopics(names, &s, facts)
		if !slices.Equal(got, want) || len(closed) != 0 {
			t.Fatalf("independent counters/stored order/name tie: %v; closed %v", got, closed)
		}
	}
}

func TestTopicOrderAllDurableIDsAndImmutableTime(t *testing.T) {
	at := testNow.Add(234567891 * time.Nanosecond)
	s := State{EntrySeq: 200, Topics: []TopicDoc{
		{Name: "hidden-first", Entries: []Entry{
			{ID: "e2", Kind: EntrySystem, Seq: 9999, Text: "receipt", BoardNotice: []byte(`{"stale_revision":"hidden"}`), At: at.Format(time.RFC3339Nano)},
			{ID: "e200", Kind: EntryAgent, Seq: 88888, Text: "later", At: testNow.Add(24 * time.Hour).Format(time.RFC3339Nano)},
		}},
		{Name: "nine", Entries: []Entry{{ID: "e9", Kind: EntryAgent, Seq: 99999, Text: "nine", At: testNow.Format(time.RFC3339Nano)}}},
		{Name: "ten", Entries: []Entry{
			{ID: "e10", Kind: EntrySystem, Seq: 1, Text: "created", At: testNow.Add(-time.Hour).Format(time.RFC3339Nano)},
			{ID: "e100", Kind: EntryAgent, Seq: 1, Text: topicReopenedText, At: testNow.Format(time.RFC3339Nano)},
		}},
	}}
	// The in-memory builder must derive numeric minimums even before the
	// DB has canonicalized the physical entry order.
	slices.Reverse(s.Topics[0].Entries)
	wantTopicOrder(t, &s, "ten", "nine", "hidden-first")
	if raw := topicView(t, &s, LayoutFull, "hidden-first"); raw.OrderSeq != 2 || raw.OrderMs != at.UnixMilli() {
		t.Fatal("in-memory order used physical entry position")
	}
	// Durable stores require increasing IDs; restore that persistence invariant.
	slices.Reverse(s.Topics[0].Entries)
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	got := assertTopicOrderViews(t, b, "ten", "nine", "hidden-first")
	for i, seq := range []int{10, 9, 2} {
		if got[i].OrderSeq != seq {
			t.Fatalf("numeric durable ID (including hidden system entry), got %d want %d", got[i].OrderSeq, seq)
		}
	}
	if got[2].OrderMs != at.UnixMilli() || got[2].UpdatedMs <= got[2].OrderMs || got[0].OrderMs >= got[1].OrderMs {
		t.Fatal("order time must come from winning entry, independently of recency/clock skew")
	}
}

func topicOrderLongHistoryFixture(t *testing.T) State {
	t.Helper()
	s := State{}
	mustApply(t, &s, logXML("reopened", "origin")+logXML("created", "origin")+
		`<wb:topic name="reopened"><wb:close/></wb:topic>`+logXML("reopened", "first reopen")+
		`<wb:topic name="reopened"><wb:close/></wb:topic>`+logXML("reopened", "latest reopen"))
	var logs strings.Builder
	for i := 0; i < DisplayTail+10; i++ {
		logs.WriteString(logXML("created", fmt.Sprintf("created history %d", i)))
		logs.WriteString(logXML("reopened", fmt.Sprintf("reopened history %d", i)))
	}
	applyAt(t, &s, logs.String(), testNow.Add(time.Hour))
	return s
}

func TestTopicOrderWholeHistorySurvivesTail(t *testing.T) {
	s := topicOrderLongHistoryFixture(t)
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	want := assertTopicOrderViews(t, b, "reopened", "created")
	var lastReopen string
	for _, e := range s.topicDoc("reopened").Entries {
		if e.Text == topicReopenedText {
			lastReopen = e.ID
		}
	}
	if want[0].OrderSeq != folderNumber(lastReopen, "e") {
		t.Fatal("latest reopen did not replace earlier reopen boundary")
	}
	for _, tail := range []int{1, DisplayTail} {
		p, _, _, err := b.HistoryTopics([]string{"created", "reopened"}, tail)
		if err != nil {
			t.Fatal(err)
		}
		for _, topic := range p.topics {
			f := topic.Facts
			if slices.ContainsFunc(topic.Entries, func(e Entry) bool { return folderNumber(e.ID, "e") == f.OrderSeq }) {
				t.Fatalf("%s tail still contains ordering entry", topic.Metadata.Name)
			}
			for _, oracle := range want {
				if oracle.Name == topic.Metadata.Name && (f.OrderSeq != oracle.OrderSeq || f.OrderAt != testNow.Format(time.RFC3339)) {
					t.Fatalf("selected facts lost whole-history boundary: %+v", f)
				}
			}
		}
	}
}

func TestTopicOrderShellAndRevisionFieldsIndependent(t *testing.T) {
	s := State{}
	mustApply(t, &s, logXML("topic", "origin"))
	base := BuildView(&s, ViewInput{ReplyID: "fixture"}).Topics[0]
	page := revisionPage()
	dependency := func(topic TopicView) string {
		value, _ := page.nodeDependencies("topic", topicData{TopicView: topic})
		return projectionHash(value)
	}
	revision := checkTopicRevision(t, base, revisionPage())
	for _, field := range []string{"OrderSeq", "OrderMs"} {
		t.Run(field, func(t *testing.T) {
			changed := base
			if field == "OrderSeq" {
				changed.OrderSeq++
			} else {
				changed.OrderMs++
			}
			if dependency(changed) == dependency(base) {
				t.Fatalf("%s missing from shell dependency", field)
			}
			if checkTopicRevision(t, changed, revisionPage()) == revision {
				t.Fatalf("%s missing from topic revision", field)
			}
			fragments, err := RenderTopicFragments(View{ReplyID: "fixture", Topics: []TopicView{changed}}, []string{changed.Name})
			if err != nil {
				t.Fatal(err)
			}
			if len(fragments) != 1 || !strings.Contains(string(fragments[0].HTML), fmt.Sprintf(`data-order-seq="%d" data-order-at="%d"`, changed.OrderSeq, changed.OrderMs)) {
				t.Fatal("rendered shell lost ordering coordinates")
			}
		})
	}
	base.OrderSeq, base.OrderMs = 0, 0
	fragments, err := RenderTopicFragments(View{ReplyID: "fixture", Topics: []TopicView{base}}, []string{base.Name})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(fragments[0].HTML), "data-order-") {
		t.Fatal("entry-less shell must omit order attributes")
	}
}

func TestTopicOrderCleanupAdoptionAndMetadata(t *testing.T) {
	s := State{Topics: []TopicDoc{{Name: "empty"}}, ClosedTopics: []string{"empty", "adopted"}}
	s.dropTopicDoc("empty")
	if s.topicKnown("empty") || s.topicClosed("empty") {
		t.Fatal("empty cleanup left a surviving topic/close boundary")
	}
	mustApply(t, &s, logXML("Old title", "original")+logXML("newer", "newer"))
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	initial := assertTopicOrderViews(t, b, "newer", "Old title")[1]
	applyTopicOrderDB(t, b, `<wb:topic name="adopted" label="Old title"/>`, testNow)
	if b.State().topicClosed("adopted") {
		t.Fatal("stale destination close mark survived adoption")
	}
	after := assertTopicOrderViews(t, b, "newer", "adopted")[1]
	if after.OrderSeq != initial.OrderSeq || after.OrderMs != initial.OrderMs {
		t.Fatal("adoption invented a creation/reopen boundary")
	}
	applyTopicOrderDB(t, b, `<wb:topic name="adopted"><wb:close result="done"/></wb:topic>`, testNow)
	before := b.State().clone()
	for _, xml := range []string{
		`<wb:topic name="adopted" label="Renamed"/>`,
		`<wb:topic name="adopted" tickets="261112-feat-fixture"/>`,
		`<wb:topic name="adopted" tickets=""/>`,
	} {
		applyTopicOrderDB(t, b, xml, testNow.Add(time.Hour))
		topics := assertTopicOrderViews(t, b, "newer", "adopted")
		state := b.State()
		if !topics[1].Closed || state.EntrySeq != before.EntrySeq || !reflect.DeepEqual(state.topicDoc("adopted").Entries, before.topicDoc("adopted").Entries) || topics[1].OrderSeq != initial.OrderSeq || topics[1].OrderMs != initial.OrderMs {
			t.Fatal("quiet metadata changed closed history/order")
		}
	}
}
