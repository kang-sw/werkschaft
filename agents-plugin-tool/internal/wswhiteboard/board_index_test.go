package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// boardIndexFixture builds a board whose topics exercise every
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
	// Short names fit the byte budget whole: all 70 panels and items are
	// kept, newest-first for panels and ID-ascending for items.
	top := indexTopic(t, idx, "big")
	if len(top.Panels) != 70 || top.OmittedPanels != 0 {
		t.Fatalf("big panels kept %d omitted %d, want 70/0", len(top.Panels), top.OmittedPanels)
	}
	if top.Panels[0].ID != "p90" || top.Panels[len(top.Panels)-1].ID != "p21" {
		t.Fatalf("big panel tail = %s..%s, want newest-first p90..p21", top.Panels[0].ID, top.Panels[len(top.Panels)-1].ID)
	}
	if len(top.OpenItems) != 70 || top.OmittedOpenItems != 0 {
		t.Fatalf("big items kept %d omitted %d, want 70/0", len(top.OpenItems), top.OmittedOpenItems)
	}
	if top.OpenItems[0].ID != 1 || top.OpenItems[len(top.OpenItems)-1].ID != 70 {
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

// boardIndexCostEstimate restates the documented compact cost model
// (field lengths plus separators) independently of the implementation.
func boardIndexCostEstimate(idx BoardIndex) int {
	cost := 0
	for _, topic := range idx.Topics {
		cost += len(topic.Topic) + len(topic.Title) + len(topic.State) + 3
		for _, panel := range topic.Panels {
			cost += len(panel.ID) + len(panel.Title) + 2
		}
		for _, item := range topic.OpenItems {
			cost += len(fmt.Sprint(item.ID)) + len(item.Kind) + len(item.Title) + 3
		}
		for _, agent := range topic.Agents {
			cost += len("id:"+agent.ReplyID) + len(agent.Role) + 2
		}
	}
	return cost
}

func TestBoardIndexAgentRelations(t *testing.T) {
	fixture := boardIndexFixture()
	env := Env{Now: stateNow, RelatableAgent: func(string) bool { return true }}
	if _, problems := Apply(&fixture, `<wb:topic name="alpha"><wb:relate agent="id:z"/><wb:relate agent="id:a" role="design"/></wb:topic><wb:topic name="beta"><wb:relate agent="id:b" role="build"/></wb:topic>`, env); len(problems) > 0 {
		t.Fatal(problems)
	}
	var obs displayObserver
	b := openTestBoardDB(t, createDisplayDB(t, fixture), nil, obs.options())
	touched := map[string]bool{"Alpha Topic": true}
	check := func(want []TopicAgentLink) {
		t.Helper()
		links := b.TopicAgentRelations()
		if !slices.Equal(links["alpha"], want) {
			t.Fatalf("committed links = %v, want %v", links, want)
		}
		for _, selection := range []map[string]bool{nil, touched} {
			idx := b.BoardIndex(selection)
			for _, name := range []string{"alpha", "beta"} {
				got := indexTopic(t, idx, name)
				expected := links[name]
				if selection != nil && name == "beta" {
					expected = nil
				}
				if !slices.Equal(got.Agents, expected) || got.OmittedAgents != 0 {
					t.Fatalf("%s (%v) links = %v, omitted %d, want %v", name, selection, got.Agents, got.OmittedAgents, expected)
				}
			}
			indexTopic(t, idx, "alpha").Agents[0].Role = "mutated"
			if !slices.Equal(indexTopic(t, b.BoardIndex(selection), "alpha").Agents, want) {
				t.Fatal("mutating a result reached the memo")
			}
		}
	}
	rows := obs.readRows()
	want := []TopicAgentLink{{ReplyID: "a", Role: "design"}, {ReplyID: "z"}}
	check(want)
	if b.full || obs.readRows() != rows {
		t.Fatal("cold index loaded history")
	}
	apply := func(command string) {
		t.Helper()
		if _, problems, _, err := b.Apply(`<wb:topic name="alpha">`+command+`</wb:topic>`, env, nil); err != nil || len(problems) > 0 {
			t.Fatalf("apply: %v %v", problems, err)
		}
	}
	apply(`<wb:relate agent="id:a" role="review"/>`)
	want[0].Role = "review"
	check(want)
	apply(`<wb:unrelate agent="id:z"/>`)
	check(want[:1])
}

func TestBoardIndexAgentBudget(t *testing.T) {
	fixture := boardIndexFixture()
	const count = 120
	for i := count - 1; i >= 0; i-- {
		fixture.appendAgentEvent("alpha", AgentEvent{Kind: "add", ReplyID: fmt.Sprintf("child%03d", i), Role: strings.Repeat("界", 20)}, "linked", stateNow)
	}
	b := openTestBoardDB(t, createDisplayDB(t, fixture), nil, BoardDBOptions{})
	idx := b.BoardIndex(map[string]bool{"alpha": true})
	links := b.TopicAgentRelations()["alpha"]
	got := indexTopic(t, idx, "alpha")
	n := len(got.Agents)
	if len(got.Panels) != 3 || len(got.OpenItems) != 2 || n == 0 || got.OmittedAgents == 0 ||
		n+got.OmittedAgents != count || !slices.Equal(got.Agents, links[:n]) {
		t.Fatalf("unexpected agent prefix or priority: %+v", got)
	}
	if cost := boardIndexCostEstimate(idx); cost > 4096 || cost+len("id:child000=")+60+1 <= 4096 {
		t.Fatalf("wrong compact cost for %d links: %d", n, cost)
	}
}

func TestBoardIndexByteBudgetCountsOversizeTails(t *testing.T) {
	at := func(min int) string { return stateNow.Add(time.Duration(min) * time.Minute).Format(time.RFC3339Nano) }
	s := State{Seq: 1000, Counter: 80, PanelCounter: 80, LoadedAt: "2026-11-15T00:00:00.000Z"}
	big := TopicDoc{Name: "big"}
	for p := 1; p <= 80; p++ {
		s.EntrySeq++
		big.Entries = append(big.Entries, Entry{
			ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryPanel, PanelID: fmt.Sprintf("p%d", p),
			PanelName: strings.Repeat("x", 60), Text: "body", Recap: "r", At: at(p),
		})
	}
	s.Topics = []TopicDoc{big}
	for id := 1; id <= 80; id++ {
		s.Items = append(s.Items, Item{
			ID: id, Topic: "big", Class: ClassCheck, Status: StatusOpen,
			Title: strings.Repeat("y", 60), Changed: id, ChangedAt: at(100 + id),
		})
	}
	b := openTestBoardDB(t, createDisplayDB(t, s), nil, BoardDBOptions{})

	idx := b.BoardIndex(nil)
	top := indexTopic(t, idx, "big")
	kept := len(top.Panels)
	if kept == 0 || kept >= 80 {
		t.Fatalf("panels kept = %d, want a proper newest-first prefix of 80", kept)
	}
	if top.OmittedPanels != 80-kept {
		t.Fatalf("omitted panels = %d, want %d", top.OmittedPanels, 80-kept)
	}
	for i, panel := range top.Panels {
		if want := fmt.Sprintf("p%d", 80-i); panel.ID != want {
			t.Fatalf("panels[%d] = %s, want %s (contiguous newest-first prefix)", i, panel.ID, want)
		}
	}
	// Panels spend the budget before items, so every long-titled item is
	// omitted and counted.
	if len(top.OpenItems) != 0 || top.OmittedOpenItems != 80 {
		t.Fatalf("items kept %d omitted %d, want 0/80", len(top.OpenItems), top.OmittedOpenItems)
	}
	cost := boardIndexCostEstimate(idx)
	if cost > 4096 {
		t.Fatalf("compact cost = %d, want <= 4096", cost)
	}
	nextID := fmt.Sprintf("p%d", 80-kept)
	if cost+len(nextID)+60+2 <= 4096 {
		t.Fatalf("cost %d left room for next panel %s; kept prefix is not maximal", cost, nextID)
	}

	// The summary caches only a bounded prefix (never all 80 panels) plus
	// the exact total, and repeats share it without re-sorting.
	capturePrefix := func() (*IndexPanel, int) {
		b.mu.Lock()
		defer b.mu.Unlock()
		summary := b.display.Topics["big"]
		if summary == nil || !summary.indexPanelsReady {
			t.Fatal("panel prefix not cached on summary")
		}
		if summary.indexPanelTotal != 80 {
			t.Fatalf("cached panel total = %d, want 80", summary.indexPanelTotal)
		}
		return &summary.indexPanels[0], len(summary.indexPanels)
	}
	firstElem, prefixLen := capturePrefix()
	if prefixLen < kept || prefixLen >= 80 {
		t.Fatalf("cached prefix len = %d (kept %d), want kept <= prefix < 80", prefixLen, kept)
	}
	if again := b.BoardIndex(nil); !reflect.DeepEqual(again, idx) {
		t.Fatal("oversize repeat differs")
	}
	if elem, _ := capturePrefix(); elem != firstElem {
		t.Fatal("warm repeat rebuilt the cached panel prefix")
	}
}

func TestBoardIndexMemoRepeatAndMutationInvalidation(t *testing.T) {
	capture := func(db *BoardDB) (*boardDisplayCache, *BoardIndex, *BoardIndex, []string) {
		db.mu.Lock()
		defer db.mu.Unlock()
		return db.display, db.display.indexBase, db.display.indexTouched, slices.Clone(db.display.indexTouchedKey)
	}

	dir := createDisplayDB(t, boardIndexFixture())
	var obs displayObserver
	b := openTestBoardDB(t, dir, nil, obs.options())
	first := b.BoardIndex(nil)
	displayPtr, baseMaster, _, _ := capture(b)
	if baseMaster == nil {
		t.Fatal("restore memo not stored on the display cache")
	}
	rows, fullLoads := obs.readRows(), obs.count("entries-full-load")

	// Unchanged repeats are served from the memo: same master, no entry
	// rows read, no history load.
	second := b.BoardIndex(nil)
	if !reflect.DeepEqual(second, first) {
		t.Fatal("memoized repeat differs from first read")
	}
	if displayNow, baseNow, _, _ := capture(b); displayNow != displayPtr || baseNow != baseMaster {
		t.Fatal("unchanged repeat rebuilt the restore memo")
	}
	if obs.readRows() != rows || obs.count("entries-full-load") != fullLoads {
		t.Fatal("unchanged repeat read entry rows or loaded history")
	}
	// An empty touched set is the restore view and shares the base memo.
	if got := b.BoardIndex(map[string]bool{}); !reflect.DeepEqual(got, first) {
		t.Fatal("empty touched differs from restore memo")
	}
	if _, baseNow, _, _ := capture(b); baseNow != baseMaster {
		t.Fatal("empty touched rebuilt instead of sharing the restore memo")
	}

	// Returned values are detached from the memo master.
	second.Topics[0].Title = "CORRUPT"
	if len(second.Topics[0].Panels) > 0 {
		second.Topics[0].Panels[0].Title = "CORRUPT"
	}
	third := b.BoardIndex(nil)
	for _, topic := range third.Topics {
		if topic.Title == "CORRUPT" {
			t.Fatal("caller mutation reached the memo master")
		}
		for _, panel := range topic.Panels {
			if panel.Title == "CORRUPT" {
				t.Fatal("caller panel mutation reached the memo master")
			}
		}
	}
	if _, baseNow, _, _ := capture(b); baseNow != baseMaster {
		t.Fatal("detached repeat rebuilt the restore memo")
	}

	// One touched slot: canonical repeats hit it (label and stem alike),
	// a different touched set replaces it.
	touched1 := b.BoardIndex(map[string]bool{"Alpha Topic": true})
	_, _, touchedMaster, touchedKey := capture(b)
	if touchedMaster == nil || !slices.Equal(touchedKey, []string{"alpha"}) {
		t.Fatalf("touched memo key = %v, want [alpha]", touchedKey)
	}
	touched2 := b.BoardIndex(map[string]bool{"alpha": true})
	if !reflect.DeepEqual(touched2, touched1) {
		t.Fatal("canonical touched repeat differs")
	}
	if _, _, touchedMaster2, _ := capture(b); touchedMaster2 != touchedMaster {
		t.Fatal("canonical touched repeat rebuilt the touched memo")
	}
	touched3 := b.BoardIndex(map[string]bool{"gamma": true})
	if got := indexTopicKeys(touched3); len(got) == 0 || got[0] != "gamma" {
		t.Fatalf("gamma touched order = %v, want gamma first", got)
	}
	_, _, touchedMaster3, touchedKey3 := capture(b)
	if touchedMaster3 == touchedMaster || !slices.Equal(touchedKey3, []string{"gamma"}) {
		t.Fatalf("touched memo not replaced by single gamma slot (key %v)", touchedKey3)
	}
	if obs.readRows() != rows || obs.count("entries-full-load") != fullLoads || b.full {
		t.Fatal("touched repeats read entry rows or loaded history")
	}

	// A real mutation publishes a fresh display cache, which invalidates
	// both memos: the next read rebuilds and shows the new panel name.
	fixture := boardIndexFixture()
	warm, err := CreateBoardDB(t.TempDir(), &fixture, BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = warm.Close() })
	_ = warm.BoardIndex(map[string]bool{"alpha": true})
	warmDisplay, _, warmTouched, _ := capture(warm)
	if warmTouched == nil {
		t.Fatal("warm touched memo not stored")
	}
	alphaAt := stateNow.Add(3 * time.Hour)
	if err := warm.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("alpha", Entry{Kind: EntryPanel, PanelID: "p1", PanelName: "renamed-again", Text: "new body", Recap: "v9"}, alphaAt)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after := warm.BoardIndex(map[string]bool{"alpha": true})
	found := false
	for _, panel := range indexTopic(t, after, "alpha").Panels {
		if panel.ID == "p1" && panel.Title == "renamed-again" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mutation not fresh after memo invalidation: %+v", indexTopic(t, after, "alpha").Panels)
	}
	warmDisplayAfter, _, warmTouchedAfter, _ := capture(warm)
	if warmDisplayAfter == warmDisplay {
		t.Fatal("mutation kept the previous display cache (memo would be stale)")
	}
	if warmTouchedAfter == nil || warmTouchedAfter == warmTouched {
		t.Fatal("mutation did not rebuild the touched memo on the new cache")
	}
	// The rebuilt memo is itself stable across unchanged repeats.
	if again := warm.BoardIndex(map[string]bool{"alpha": true}); !reflect.DeepEqual(again, after) {
		t.Fatal("post-mutation repeat differs")
	}
	if _, _, stable, _ := capture(warm); stable != warmTouchedAfter {
		t.Fatal("post-mutation repeat rebuilt the touched memo")
	}
}

// TestBoardIndexHeldItemsAndHoldInvalidation pins IndexItem.Held from the
// in-memory holds and the memo drop on hold-only writes, which keep the
// display cache.
func TestBoardIndexHeldItemsAndHoldInvalidation(t *testing.T) {
	b, _ := createHoldTestBoard(t, `<wb:topic name="t"><wb:add class="check"><wb:title>One</wb:title></wb:add><wb:add class="check"><wb:title>Two</wb:title></wb:add></wb:topic>`)
	heldOf := func(index BoardIndex) []bool {
		t.Helper()
		if len(index.Topics) != 1 || len(index.Topics[0].OpenItems) != 2 {
			t.Fatalf("index = %+v", index)
		}
		return []bool{index.Topics[0].OpenItems[0].Held, index.Topics[0].OpenItems[1].Held}
	}
	touched := map[string]bool{"t": true}
	if got := heldOf(b.BoardIndex(nil)); !slices.Equal(got, []bool{false, false}) {
		t.Fatalf("unheld restore = %v", got)
	}
	if got := heldOf(b.BoardIndex(touched)); !slices.Equal(got, []bool{false, false}) {
		t.Fatalf("unheld touched = %v", got)
	}
	if _, err := b.SetHold(2, true); err != nil {
		t.Fatal(err)
	}
	if got := heldOf(b.BoardIndex(nil)); !slices.Equal(got, []bool{false, true}) {
		t.Fatalf("held restore = %v (stale memo?)", got)
	}
	if got := heldOf(b.BoardIndex(touched)); !slices.Equal(got, []bool{false, true}) {
		t.Fatalf("held touched = %v (stale memo?)", got)
	}
	if _, _, err := b.SetHolds([]int{2}, false); err != nil {
		t.Fatal(err)
	}
	if got := heldOf(b.BoardIndex(nil)); !slices.Equal(got, []bool{false, false}) {
		t.Fatalf("released restore = %v", got)
	}
	if indexItemCost(IndexItem{ID: 1, Kind: "check", Title: "One", Held: true}) <= indexItemCost(IndexItem{ID: 1, Kind: "check", Title: "One"}) {
		t.Fatal("held item costs no budget")
	}
}

func TestBoardIndexRevisionsTrackHoldsAndStampOnlyChanges(t *testing.T) {
	b, _ := createHoldTestBoard(t, "<wb:topic name=\"t\"><wb:add class=\"check\"><wb:title>Check</wb:title></wb:add></wb:topic>")
	r, h, s := b.BoardIndexRevisions()
	if r != b.Revision() {
		t.Fatal("index generation differs from board revision")
	}
	if _, err := b.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	r2, h2, s2 := b.BoardIndexRevisions()
	if r2 != r || h2 <= h || s2 != s {
		t.Fatalf("hold signal: (%d,%d,%d) -> (%d,%d,%d)", r, h, s, r2, h2, s2)
	}
	hygiene := b.HygieneRevision()
	before := b.BoardIndex(nil)
	on := true
	failures, err := b.ApplyStagedActions(wsinbox.StagedDelivery{
		EntryID: "index-revisions", Quote: "private standing quote",
		Actions: []wsinbox.StagedAction{{Kind: wsinbox.ActionTopicRubberStamp, Topic: "t", On: &on, Incarnation: b.State().LoadedAt}},
	})
	if err != nil || len(failures) != 0 {
		t.Fatalf("stamp: failures=%v err=%v", failures, err)
	}
	assertStampSignal := func(previous uint64, stamped bool) uint64 {
		t.Helper()
		r3, h3, s3 := b.BoardIndexRevisions()
		if r3 != r || h3 != h2 || s3 <= previous || b.HygieneRevision() != hygiene {
			t.Fatalf("stamp-only signal changed board/hold/hygiene counters or stayed stale: (%d,%d,%d)", r3, h3, s3)
		}
		after := indexTopic(t, b.BoardIndex(nil), "t")
		if after.RubberStamp != stamped || len(after.OpenItems) != 1 || !after.OpenItems[0].Held {
			t.Fatalf("index not refreshed from separate counters: %+v", after)
		}
		return s3
	}
	last := assertStampSignal(s2, true)
	b.MaskRubberStamps(true)
	last = assertStampSignal(last, false)
	b.MaskRubberStamps(false)
	last = assertStampSignal(last, true)
	b.MaskRubberStamps(false)
	_, _, unchanged := b.BoardIndexRevisions()
	if unchanged != last || indexTopic(t, before, "t").RubberStamp {
		t.Fatal("no-op advanced signal or old detached index changed")
	}
}
