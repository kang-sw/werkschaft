package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// boardIndexFixture builds a board whose topics exercise every (6134)
// selection source: active states, latest-change sources (item ChangedAt,
// doc ChangedAt/RecapAt, cached entry UpdatedAt), summaryless and item-only
// topics, label-only topics, and closed topics both touched and untouched.
//
// Latest-change map (minutes after stateNow): beta 50 (entry), alpha 40
// (open item; doc 20, entries 30), gamma 35 (doc RecapAt), delta 30 (item),
// closedone 25, closedother 55 (newest overall, but closed), epsilon/zeta 0.
func boardIndexFixture() State {
	at := func(min int) string { return stateNow.Add(time.Duration(min) * time.Minute).Format(time.RFC3339Nano) }
	s := State{
		Seq:          100,
		Counter:      6,
		PanelCounter: 11,
		Labels:       map[string]string{"alpha": "Alpha Topic", "beta": "Beta Topic", "epsilon": "Epsilon Label", "zeta": "Zeta Label"},
		ClosedTopics: []string{"closedone", "closedother"},
		CloseResults: map[string]string{"closedone": "done", "closedother": "done"},
		LoadedAt:     "2026-11-15T00:00:00.000Z",
	}
	s.Items = []Item{
		{ID: 1, Topic: "alpha", Class: ClassPolicy, Status: StatusOpen, Title: "Pick one", Changed: 40, ChangedAt: at(40)},
		{ID: 2, Topic: "alpha", Class: ClassCheck, Status: StatusOpen, Title: "Verify it", Changed: 15, ChangedAt: at(15)},
		{ID: 3, Topic: "alpha", Class: ClassCheck, Status: StatusAnswered, Title: "Settled check", Answer: "ok", Changed: 11, ChangedAt: at(11)},
		{ID: 4, Topic: "alpha", Class: ClassPolicy, Status: StatusAssumed, Title: "Assumed ask", Changed: 12, ChangedAt: at(12)},
		{ID: 5, Topic: "delta", Class: ClassTechnical, Status: StatusOpen, Title: "Delta question", Changed: 30, ChangedAt: at(30)},
		{ID: 6, Topic: "gamma", Class: ClassCheck, Status: StatusAnswered, Title: "Gamma done", Answer: "yes", Changed: 6, ChangedAt: at(6)},
	}
	add := func(d *TopicDoc, e Entry) {
		s.EntrySeq++
		e.ID = fmt.Sprintf("e%d", s.EntrySeq)
		d.Entries = append(d.Entries, e)
	}

	alpha := TopicDoc{Name: "alpha", Body: "alpha body", Changed: 20, ChangedAt: at(20), Recap: "alpha recap"}
	add(&alpha, Entry{Kind: EntryPanel, PanelID: "p2", PanelName: "second", Text: "PANEL-BODY-SECOND", Recap: "v1", At: at(1)})
	add(&alpha, Entry{Kind: EntryPanel, PanelID: "p1", PanelName: "first", Text: "PANEL-BODY-FIRST", Recap: "v1", At: at(2)})
	add(&alpha, Entry{Kind: EntryPanel, PanelID: "p1", PanelName: "renamed", Text: "PANEL-BODY-RENAMED", Recap: "v2", At: at(20)})
	add(&alpha, Entry{Kind: EntryPanel, PanelID: "p1", Text: "PANEL-BODY-LATEST", Recap: "v3", At: at(21)})
	add(&alpha, Entry{Kind: EntrySystem, TopicState: json.RawMessage(`{"v":1,"op":"set","value":"researching","owner":"lead","eta_minutes":30}`), Text: "researching", At: at(22)})
	add(&alpha, Entry{Kind: EntryPanel, PanelID: "p10", PanelName: "tenth", Text: "PANEL-BODY-TENTH", Recap: "v1", At: at(30)})

	beta := TopicDoc{Name: "beta"}
	add(&beta, Entry{Kind: EntryPanel, PanelID: "p7", PanelName: "beta-panel", Text: "PANEL-BODY-BETA", Recap: "beta", At: at(48)})
	// An implementing set record carries its run (id/started_at bound to this
	// entry, the eighth); top-level owner/eta belong to researching only.
	add(&beta, Entry{Kind: EntrySystem, TopicState: json.RawMessage(fmt.Sprintf(`{"v":1,"op":"set","value":"implementing","run":{"id":"e8","started_at":%q,"owner":"lead","initial_eta_minutes":45,"eta_minutes":45,"extension_count":0}}`, at(49))), Text: "implementing", At: at(49)})
	add(&beta, Entry{Kind: EntryAgent, Text: "LOG-BODY-BETA", At: at(50)})

	gamma := TopicDoc{Name: "gamma", Changed: 5, ChangedAt: at(5), Recap: "gamma recap", RecapChanged: 35, RecapAt: at(35)}
	add(&gamma, Entry{Kind: EntrySystem, Text: "gamma marker", At: at(5)})

	closedone := TopicDoc{Name: "closedone"}
	add(&closedone, Entry{Kind: EntryPanel, PanelID: "p9", PanelName: "closed-panel", Text: "PANEL-BODY-CLOSED", Recap: "closed", At: at(25)})
	add(&closedone, Entry{Kind: EntrySystem, TopicState: json.RawMessage(`{"v":1,"op":"set","value":"researching","owner":"lead","eta_minutes":10}`), Text: "researching", At: at(24)})

	closedother := TopicDoc{Name: "closedother"}
	add(&closedother, Entry{Kind: EntryPanel, PanelID: "p11", PanelName: "other-closed", Text: "PANEL-BODY-OTHER", Recap: "other", At: at(55)})

	s.Topics = []TopicDoc{alpha, beta, gamma, closedone, closedother}
	return s
}

func indexTopicKeys(idx BoardIndex) []string {
	keys := make([]string, len(idx.Topics))
	for i, topic := range idx.Topics {
		keys[i] = topic.Topic
	}
	return keys
}

func indexTopic(t *testing.T, idx BoardIndex, key string) IndexTopic {
	t.Helper()
	for _, topic := range idx.Topics {
		if topic.Topic == key {
			return topic
		}
	}
	t.Fatalf("topic %q missing from index %v", key, indexTopicKeys(idx))
	return IndexTopic{}
}

func TestBoardIndexRestoreOrderStatesAndMetadata(t *testing.T) {
	dir := createDisplayDB(t, boardIndexFixture())
	var obs displayObserver
	b := openTestBoardDB(t, dir, nil, obs.options())
	if b.full {
		t.Fatal("cold open unexpectedly loaded full history")
	}

	idx := b.BoardIndex(nil)
	// Active (implementing/researching) first by latest change desc, then
	// the rest by latest change desc; zero-change label-only topics tie-break
	// by canonical key. Untouched closed topics never appear, even though
	// closedother has the newest change on the board.
	want := []string{"beta", "alpha", "gamma", "delta", "epsilon", "zeta"}
	if got := indexTopicKeys(idx); !slices.Equal(got, want) {
		t.Fatalf("restore order = %v, want %v", got, want)
	}
	if idx.OmittedTopics != 0 {
		t.Fatalf("omitted topics = %d, want 0", idx.OmittedTopics)
	}
	for topic, wantState := range map[string]string{
		"beta": "implementing", "alpha": "researching", "gamma": "open",
		"delta": "open", "epsilon": "open", "zeta": "open",
	} {
		if got := indexTopic(t, idx, topic).State; got != wantState {
			t.Fatalf("topic %s state = %q, want %q", topic, got, wantState)
		}
	}
	if got := indexTopic(t, idx, "alpha").Title; got != "Alpha Topic" {
		t.Fatalf("alpha title = %q, want its label", got)
	}
	if got := indexTopic(t, idx, "delta").Title; got != "delta" {
		t.Fatalf("stemless delta title = %q, want its key", got)
	}
	if got := indexTopic(t, idx, "epsilon").Title; got != "Epsilon Label" {
		t.Fatalf("label-only epsilon title = %q", got)
	}

	alpha := indexTopic(t, idx, "alpha")
	wantPanels := []IndexPanel{
		{ID: "p10", Title: "tenth"},
		{ID: "p1", Title: "renamed"},
		{ID: "p2", Title: "second"},
	}
	if !reflect.DeepEqual(alpha.Panels, wantPanels) {
		t.Fatalf("alpha panels = %+v, want latest-per-ID %+v", alpha.Panels, wantPanels)
	}
	wantItems := []IndexItem{
		{ID: 1, Kind: ClassPolicy, Title: "Pick one"},
		{ID: 2, Kind: ClassCheck, Title: "Verify it"},
	}
	if !reflect.DeepEqual(alpha.OpenItems, wantItems) {
		t.Fatalf("alpha open items = %+v, want %+v (answered/assumed excluded)", alpha.OpenItems, wantItems)
	}
	if got := indexTopic(t, idx, "delta").OpenItems; len(got) != 1 || got[0].ID != 5 {
		t.Fatalf("item-only delta open items = %+v, want item 5", got)
	}
	if got := indexTopic(t, idx, "gamma").OpenItems; len(got) != 0 {
		t.Fatalf("gamma has no open items, got %+v", got)
	}

	raw, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"PANEL-BODY", "LOG-BODY", "alpha body", "closedother"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("board index leaked %q: %s", leak, raw)
		}
	}

	// Warm repeat: identical result, no entry-row reads, no full load.
	rows := obs.readRows()
	again := b.BoardIndex(nil)
	if !reflect.DeepEqual(again, idx) {
		t.Fatalf("warm repeat differs:\nfirst %+v\nagain %+v", idx, again)
	}
	if obs.readRows() != rows || obs.count("entries-full-load") != 0 || obs.count("display-summary-rebuild") != 0 || b.full {
		t.Fatalf("warm BoardIndex read rows or loaded history (full=%v)", b.full)
	}
}

func TestBoardIndexTouchedClosedCanonicalAndOrder(t *testing.T) {
	dir := createDisplayDB(t, boardIndexFixture())
	b := openTestBoardDB(t, dir, nil, BoardDBOptions{})

	// "Alpha Topic" is alpha's label: canonicalization resolves it to the stem.
	idx := b.BoardIndex(map[string]bool{"Alpha Topic": true, "gamma": true, "closedone": true})
	want := []string{"alpha", "gamma", "closedone", "beta", "delta", "epsilon", "zeta"}
	if got := indexTopicKeys(idx); !slices.Equal(got, want) {
		t.Fatalf("touched order = %v, want %v", got, want)
	}
	closed := indexTopic(t, idx, "closedone")
	if closed.State != "closed" {
		t.Fatalf("touched closed topic state = %q, want explicit closed", closed.State)
	}
	if len(closed.Panels) != 1 || closed.Panels[0].ID != "p9" || closed.Panels[0].Title != "closed-panel" {
		t.Fatalf("closedone panels = %+v", closed.Panels)
	}
	if strings.Contains(fmt.Sprint(indexTopicKeys(idx)), "closedother") {
		t.Fatal("untouched closed topic entered the touched index")
	}

	// A non-nil but empty touched set is the execute view with no touched
	// topics: other open topics only, exactly like restore.
	if got := indexTopicKeys(b.BoardIndex(map[string]bool{})); !slices.Equal(got, []string{"beta", "alpha", "gamma", "delta", "epsilon", "zeta"}) {
		t.Fatalf("empty touched order = %v", got)
	}
}

func TestBoardIndexTopicCapAndNestedTails(t *testing.T) {
	at := func(min int) string { return stateNow.Add(time.Duration(min) * time.Minute).Format(time.RFC3339Nano) }
	s := State{Seq: 1000, Counter: 70, PanelCounter: 90, LoadedAt: "2026-11-15T00:00:00.000Z"}
	for i := 0; i < 20; i++ {
		name := fmt.Sprintf("topic-%02d", i)
		doc := TopicDoc{Name: name}
		s.EntrySeq++
		doc.Entries = append(doc.Entries, Entry{
			ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", i+1), PanelName: "only",
			Text: "body", Recap: "r", At: at(i),
		})
		s.Topics = append(s.Topics, doc)
	}
	big := TopicDoc{Name: "big"}
	for p := 1; p <= 70; p++ {
		s.EntrySeq++
		big.Entries = append(big.Entries, Entry{
			ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", 20+p),
			PanelName: fmt.Sprintf("panel-%d", p), Text: "body", Recap: "r", At: at(100 + p),
		})
	}
	s.Topics = append(s.Topics, big)
	for id := 1; id <= 70; id++ {
		s.Items = append(s.Items, Item{
			ID: id, Topic: "big", Class: ClassCheck, Status: StatusOpen,
			Title: fmt.Sprintf("item-%d", id), Changed: id, ChangedAt: at(200 + id),
		})
	}
	// Touching "big" puts it first despite 21 candidates for 15 slots.
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})
	idx := b.BoardIndex(map[string]bool{"big": true})
	if len(idx.Topics) != 15 || idx.OmittedTopics != 6 {
		t.Fatalf("topics = %d omitted = %d, want 15/6", len(idx.Topics), idx.OmittedTopics)
	}
	top := indexTopic(t, idx, "big")
	if len(top.Panels) != boardIndexMaxPanelsPerTopic || top.OmittedPanels != 70-boardIndexMaxPanelsPerTopic {
		t.Fatalf("big panels kept %d omitted %d", len(top.Panels), top.OmittedPanels)
	}
	if top.Panels[0].ID != "p90" || top.Panels[len(top.Panels)-1].ID != "p43" {
		t.Fatalf("big panel tail = %s..%s, want newest-first p90..p43", top.Panels[0].ID, top.Panels[len(top.Panels)-1].ID)
	}
	if len(top.OpenItems) != boardIndexMaxOpenItemsPerTopic || top.OmittedOpenItems != 70-boardIndexMaxOpenItemsPerTopic {
		t.Fatalf("big items kept %d omitted %d", len(top.OpenItems), top.OmittedOpenItems)
	}
	if top.OpenItems[0].ID != 1 || top.OpenItems[len(top.OpenItems)-1].ID != boardIndexMaxOpenItemsPerTopic {
		t.Fatalf("big items = %d..%d, want ID-ascending head", top.OpenItems[0].ID, top.OpenItems[len(top.OpenItems)-1].ID)
	}
	// Untouched remainder is latest-first: topic-19 down to topic-06 fill the
	// last 14 slots after touched big; topic-00..05 are the omitted six.
	keys := indexTopicKeys(idx)
	if keys[1] != "topic-19" || keys[14] != "topic-06" {
		t.Fatalf("cap survivors = %v", keys)
	}
}

func TestBoardIndexColdWarmParityMutationFreshnessAndAliases(t *testing.T) {
	fixture := displayDBFixture(true)
	dir := createDisplayDB(t, fixture)
	var obs displayObserver
	cold := openTestBoardDB(t, dir, nil, obs.options())
	coldIdx := cold.BoardIndex(nil)
	rows, fullLoads := obs.readRows(), obs.count("entries-full-load")
	if cold.full || obs.count("display-summary-rebuild") != 0 {
		t.Fatal("cold BoardIndex loaded full history")
	}
	if again := cold.BoardIndex(nil); !reflect.DeepEqual(again, coldIdx) {
		t.Fatal("cold warm repeat differs")
	}
	if obs.readRows() != rows || obs.count("entries-full-load") != fullLoads {
		t.Fatal("warm BoardIndex repeats decoded entry rows")
	}
	if err := cold.Close(); err != nil {
		t.Fatal(err)
	}

	// The same generation on a warm full-resident board (display facts built
	// in memory at create) projects the same index: cold persisted facts and
	// rebuilt facts agree.
	warm, err := CreateBoardDB(t.TempDir(), &fixture, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = warm.Close() })
	if !warm.full {
		t.Fatal("warm board is not full-resident")
	}
	if idx := warm.BoardIndex(nil); !reflect.DeepEqual(idx, coldIdx) {
		t.Fatalf("warm projection differs from cold:\ncold %+v\nwarm %+v", coldIdx, idx)
	}

	// Mutations are fresh on the next read: a renamed panel version, a new
	// open item, and a close (via the real write paths).
	before := warm.BoardIndex(map[string]bool{"a": true})
	alphaAt := stateNow.Add(3 * time.Hour)
	if err := warm.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("a", Entry{Kind: EntryPanel, PanelID: "p1", PanelName: "renamed-again", Text: "new body", Recap: "v9"}, alphaAt)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, problems, _, err := warm.Apply(addXML(ClassCheck, "a", "Fresh check"), Env{Now: alphaAt}, nil); err != nil || len(problems) > 0 {
		t.Fatalf("add item: %v %v", problems, err)
	}
	after := warm.BoardIndex(map[string]bool{"a": true})
	aBefore, aAfter := indexTopic(t, before, "a"), indexTopic(t, after, "a")
	foundRename := false
	for _, p := range aAfter.Panels {
		if p.ID == "p1" && p.Title == "renamed-again" {
			foundRename = true
		}
	}
	if !foundRename {
		t.Fatalf("renamed panel not fresh: before %+v after %+v", aBefore.Panels, aAfter.Panels)
	}
	if len(aAfter.OpenItems) != len(aBefore.OpenItems)+1 {
		t.Fatalf("open items before %d after %d, want +1", len(aBefore.OpenItems), len(aAfter.OpenItems))
	}
	if _, problems, _, err := warm.Apply(`<wb:topic name="long-00"><wb:close result="done"/></wb:topic>`, Env{Now: alphaAt}, nil); err != nil || len(problems) > 0 {
		t.Fatalf("close long-00: %v %v", problems, err)
	}
	if idx := warm.BoardIndex(nil); slices.Contains(indexTopicKeys(idx), "long-00") {
		t.Fatal("newly closed long-00 still in restore index")
	}
	closedIdx := warm.BoardIndex(map[string]bool{"long-00": true})
	if got := indexTopic(t, closedIdx, "long-00").State; got != "closed" {
		t.Fatalf("touched newly-closed long-00 state = %q", got)
	}

	// Returned values are detached: corrupting them cannot reach the board
	// or later reads.
	leaked := warm.BoardIndex(nil)
	leaked.Topics[0].Title = "CORRUPT"
	if len(leaked.Topics[0].Panels) > 0 {
		leaked.Topics[0].Panels[0].Title = "CORRUPT"
	}
	if len(leaked.Topics[0].OpenItems) > 0 {
		leaked.Topics[0].OpenItems[0].Title = "CORRUPT"
	}
	leaked.Topics = leaked.Topics[:0]
	fresh := warm.BoardIndex(nil)
	if len(fresh.Topics) == 0 || fresh.Topics[0].Title == "CORRUPT" {
		t.Fatalf("caller mutation reached later reads: %+v", fresh.Topics)
	}
	for _, topic := range fresh.Topics {
		for _, p := range topic.Panels {
			if p.Title == "CORRUPT" {
				t.Fatal("panel title mutation leaked into board")
			}
		}
		for _, item := range topic.OpenItems {
			if item.Title == "CORRUPT" {
				t.Fatal("item title mutation leaked into board")
			}
		}
	}
}
