package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestStateEventsHotPathNumericOrderFilterAndBacking(t *testing.T) {
	s := &State{Topics: []TopicDoc{{Name: "closed"}, {Name: "open"}}, ClosedTopics: []string{"closed"}}
	ids := []string{"e10", "e2", "e9", "e01", "e+1", "e0", "e-1", "other", "e999999999999999999999999999999", "e" + strconv.Itoa(int(^uint(0)>>1))}
	var want []stateEvent
	for i, id := range ids {
		doc := &s.Topics[i%2]
		doc.Entries = append(doc.Entries, Entry{ID: id, Kind: EntrySystem})
	}
	s.Topics[1].Entries = append(s.Topics[1].Entries,
		Entry{ID: "e3", Kind: EntryAgent}, Entry{ID: "e4", Kind: EntryPanel},
		Entry{ID: "e5", Kind: EntrySystem, Imported: true}, Entry{ID: "e6", Kind: EntrySystem, ItemID: 1})
	for i := range s.Topics {
		doc := &s.Topics[i]
		for j := range doc.Entries {
			e := &doc.Entries[j]
			if e.Kind == EntrySystem && !e.Imported && e.ItemID == 0 {
				want = append(want, stateEvent{topic: doc.Name, entry: e})
			}
		}
	}
	// Keep the old comparator as an oracle, including noncanonical IDs' zero
	// keys and ties. Topic order and closed status must not change membership.
	slices.SortFunc(want, func(a, b stateEvent) int {
		return folderNumber(a.entry.ID, "e") - folderNumber(b.entry.ID, "e")
	})
	got := s.stateEvents()
	if len(got) != len(ids) || cap(got) != len(got) {
		t.Fatalf("events len/cap = %d/%d, want %d", len(got), cap(got), len(ids))
	}
	for i := range got {
		if got[i].topic != want[i].topic || got[i].entry != want[i].entry || got[i].number != folderNumber(want[i].entry.ID, "e") {
			t.Fatalf("event %d differs in order, topic, backing pointer or numeric key: %+v / %+v", i, got[i], want[i])
		}
	}
	for _, empty := range []*State{nil, {}, {Topics: []TopicDoc{{Entries: []Entry{{Kind: EntryAgent}}}}}} {
		if events := empty.stateEvents(); events != nil {
			t.Fatalf("empty events = %v, want nil", events)
		}
	}
}

func TestStateEventsHotPathSortAllocations(t *testing.T) {
	const count = 256
	s := &State{Topics: []TopicDoc{{Name: "history", Entries: make([]Entry, count)}}}
	for i := range s.Topics[0].Entries {
		s.Topics[0].Entries[i] = Entry{ID: fmt.Sprintf("e%d", 1000+count-i), Kind: EntrySystem}
	}
	allocs := testing.AllocsPerRun(5, func() {
		if got := len(s.stateEvents()); got != count {
			t.Fatalf("events = %d, want %d", got, count)
		}
	})
	// folderNumber formats each canonical numeric ID. Allow one allocation
	// per event and the collection, never per comparison during sorting.
	if allocs > count+3 {
		t.Fatalf("stateEvents allocations = %.0f, want <= %d", allocs, count+3)
	}
	t.Logf("%d matching events: %.0f allocations", count, allocs)
}

func hotPathStateFixture(t *testing.T) *State {
	t.Helper()
	s := stateBoard(t)
	stateApply(t, s, stateCommand(StateImplementing, `owner="worker" eta_minutes="10"`), stateNow)
	stateApply(t, s, `<wb:topic name="Wait"><wb:log>Blocked</wb:log><wb:state value="waiting" on="topic:Work owner"/></wb:topic>`, stateNow)
	return s
}

func TestStateEventsHotPathFoldWaitingParity(t *testing.T) {
	s := &State{}
	stateRaw(s, "Wait", "e9", `{"v":1,"op":"set","value":"waiting"}`)
	s.Topics[0].Entries[0].WaitingOn = waitingPayload([]string{"owner"})
	stateRaw(s, "Work", "e2", `{"v":1,"op":"set","value":"discussing"}`)
	s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: "e10", Kind: EntrySystem, WaitingOn: waitingPayload([]string{"topic:Work"})})
	for _, tc := range []struct {
		name  string
		entry *Entry
		value string
		decl  string
	}{
		{name: "numeric", value: StateWaiting, decl: "e10"},
		{name: "malformed newest declaration", entry: &Entry{ID: "e11", Kind: EntrySystem, WaitingOn: json.RawMessage(`{"v":1,"targets":["bad"]}`)}, value: StateWaiting},
		{name: "old close clears waiting", entry: &Entry{ID: "e12", Kind: EntrySystem, Text: "Topic closed: done"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := s.clone()
			if tc.entry != nil {
				// Each case owns its input; the malformed declaration and close
				// independently follow the same waiting declaration history.
				work.Topics[0].Entries = append(work.Topics[0].Entries, *tc.entry)
			}
			fold := foldTopicStateEventsMode(work.stateEvents(), true, false)
			if !reflect.DeepEqual(fold.states, work.TopicStates()) || !reflect.DeepEqual(fold.waiting, work.waitingDeclarations()) {
				t.Fatal("combined fold differs from separate state/waiting folds")
			}
			view := fold.states["Wait"]
			if tc.value == "" {
				if view.State != nil {
					t.Fatal("close retained state")
				}
			} else if view.State == nil || view.State.Value != tc.value || view.State.Entry != "e9" {
				t.Fatalf("state = %+v, want %s at e9", view, tc.value)
			}
			if d := fold.waiting["Wait"]; d.Entry != tc.decl || tc.decl != "" && !slices.Equal(d.Targets, []string{"topic:Work"}) {
				t.Fatalf("waiting = %+v, want declaration %q", d, tc.decl)
			}
		})
	}
}

func TestStateEventsHotPathParsedResultsOwnData(t *testing.T) {
	s := hotPathStateFixture(t)
	parsed := buildParsedStateEvents(s)
	wantStates := s.TopicStates()
	wantWaiting := s.waitingDeclarations()
	for i := range s.Topics {
		for j := range s.Topics[i].Entries {
			e := &s.Topics[i].Entries[j]
			clear(e.TopicState)
			clear(e.WaitingOn)
		}
	}
	if !reflect.DeepEqual(parsed.topicStates, wantStates) || !reflect.DeepEqual(parsed.waitingDecls, wantWaiting) {
		t.Fatal("retained parsed results alias mutable entry payloads")
	}
	facts := collectTopicFactsFromParsed(s, parsed)
	facts["Work"].State.State.Run.Owner = "changed"
	facts["Wait"].Waiting.Targets[0] = "exec:changed"
	if !reflect.DeepEqual(parsed.topicStates, wantStates) || !reflect.DeepEqual(parsed.waitingDecls, wantWaiting) {
		t.Fatal("detached display facts mutated the parsed cache")
	}
}

func TestStateEventsHotPathConcurrentBareReads(t *testing.T) {
	s := hotPathStateFixture(t)
	want := foldTopicStateEvents(s.stateEvents())
	waiting := s.WaitingTopics(nil)
	before := s.clone()
	var wg sync.WaitGroup
	start, done := make(chan struct{}), make(chan struct{})
	errs := make(chan string, 8)
	for i := 0; i < cap(errs); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 8; j++ {
				if got := foldTopicStateEvents(s.stateEvents()); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(s.WaitingTopics(nil), waiting) {
					errs <- "concurrent bare fold changed results"
					return
				}
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "concurrent bare state reads complete", done)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if !reflect.DeepEqual(s, before) {
		t.Fatal("read-only folds mutated the bare state")
	}
}

func TestAuditSnapshotStateEventsCacheReuseAndInvalidation(t *testing.T) {
	dir := createDisplayDB(t, *hotPathStateFixture(t))
	fullLoads := 0
	b, err := OpenBoardDBLazy(dir, nil, BoardDBOptions{Observe: func(stage string) {
		if stage == "entries-full-load" {
			fullLoads++
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.full || b.stateEventsCache != nil {
		t.Fatal("cold board eagerly loaded full state or parsed events")
	}
	first, revision, err := b.AuditSnapshot("Wait")
	if err != nil {
		t.Fatal(err)
	}
	parsed := b.stateEventsCache.parsed
	if fullLoads != 1 || b.stateEventsComputes != 1 || !b.full {
		t.Fatalf("cold audit: full loads=%d parses=%d full=%v", fullLoads, b.stateEventsComputes, b.full)
	}
	if _, _, err := b.PeekNotify("lead", stateNow); err != nil {
		t.Fatal(err)
	}
	if err := b.Update(func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	again, againRevision, err := b.AuditSnapshot("Wait")
	if err != nil || againRevision != revision || !bytes.Equal(first, again) || b.stateEventsCache.parsed != parsed || b.stateEventsComputes != 1 {
		t.Fatalf("warm audit/notice/no-op lost cache reuse: revision=%d computes=%d err=%v", againRevision, b.stateEventsComputes, err)
	}
	_, problems, committed, err := b.Apply(`<wb:topic name="Wait"><wb:state value="waiting" on="owner"/></wb:topic>`, Env{Now: stateNow}, nil)
	if err != nil || len(problems) != 0 || !committed {
		t.Fatalf("update: committed=%v problems=%v err=%v", committed, problems, err)
	}
	if b.stateEventsCache != nil {
		t.Fatal("commit retained old parsed cache")
	}
	data, nextRevision, err := b.AuditSnapshot("Wait")
	if err != nil {
		t.Fatal(err)
	}
	var doc auditDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if nextRevision != revision+1 || doc.Revision != nextRevision || len(doc.Topics) != 1 || doc.Topics[0].State != StateWaiting || !slices.Equal(doc.Topics[0].On, []string{"owner"}) {
		t.Fatalf("audit lost current waiting authority: %+v", doc)
	}
	if b.stateEventsComputes != 2 || b.stateEventsCache.parsed == parsed || fullLoads != 1 || !slices.Equal(parsed.waitingDecls["Wait"].Targets, []string{"topic:Work", "owner"}) {
		t.Fatalf("commit invalidation or old parsed ownership failed: computes=%d full loads=%d", b.stateEventsComputes, fullLoads)
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	errs := make(chan error, 8)
	for i := 0; i < cap(errs); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 8; j++ {
				got, rev, err := b.AuditSnapshot("Wait")
				if err != nil || rev != nextRevision || !bytes.Equal(got, data) {
					errs <- fmt.Errorf("concurrent audit: revision=%d err=%v", rev, err)
					return
				}
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "concurrent cached audit reads complete", done)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if b.stateEventsComputes != 2 {
		t.Fatalf("concurrent reads recomputed parsed events %d times", b.stateEventsComputes)
	}
}
