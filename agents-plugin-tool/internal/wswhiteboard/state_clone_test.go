package wswhiteboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fullCloneState populates every field of State and of every type reachable
// from it, including the unexported ones (State.shared excepted, which a
// dedicated test covers because a clone deliberately clears it). It builds a
// fresh value each call so a test can compare a mutated original against a
// pristine twin.
func fullCloneState() *State {
	return &State{
		Counter:      9,
		EntrySeq:     8,
		PanelCounter: 7,
		Seq:          6,
		SettleSeq:    5,
		AnswerSeq:    4,
		Items: []Item{
			{ID: 1, Class: ClassPolicy, Topic: "alpha", Title: "t1", Options: []string{"a", "b"}, Recommendation: "a", Rationale: "r",
				Status: StatusAnswered, Answer: "a", AnswerQuote: "q", AnsweredAt: "2026-11-28T00:00:00Z", Links: []string{"{{2}}", "{{3}}"},
				Changed: 3, ChangedAt: "2026-11-28T00:00:01Z", Settled: 2, ReaskedAt: "2026-11-28T00:00:02.000Z", Asked: 1},
			{ID: 2, Class: ClassCheck, Topic: "beta", Title: "t2", Status: StatusOpen, Options: []string{"ok"}, Links: []string{"x"}},
		},
		ClosedTopics: []string{"alpha", "gamma"},
		CloseResults: map[string]string{"alpha": "done", "gamma": "dropped"},
		Topics: []TopicDoc{
			{
				Name: "alpha", Body: "body", Changed: 3, ChangedAt: "2026-11-28T00:00:03Z",
				Marks:         []BlockMark{{Block: 0, Kind: MarkNew}, {Block: 2, Kind: MarkMod}},
				BodyTimeProof: &BodyTimeProof{Version: 1, At: "2026-11-28T00:00:03Z", Changed: 3, Digest: "abc"},
				Recap:         "recap", RecapChanged: 2, RecapAt: "2026-11-28T00:00:04Z",
				Tickets: []string{"260101-feat-a", "260102-bug-b"},
				Entries: []Entry{
					{
						ID: "e1", Kind: "log", Text: "hello", At: "2026-11-28T00:00:05Z",
						TopicState:       json.RawMessage(`{"v":1,"op":"set"}`),
						BoardNotice:      json.RawMessage(`{"v":1}`),
						TopicRelation:    json.RawMessage(`{"topic":"future"}`),
						AgentEvent:       json.RawMessage(`{"v":1}`),
						WaitingOn:        json.RawMessage(`{"v":1,"targets":["a"]}`),
						UnblockedReceipt: json.RawMessage(`{"v":1}`),
						Inputs:           json.RawMessage(`["i1","i2"]`),
						InputsFloor:      "f", Seq: 11, AnswerSentAt: 12345,
						unknown: map[string]json.RawMessage{"future": json.RawMessage(`{"n":[1,2,3]}`), "other": json.RawMessage(`"s"`)},
					},
					{
						ID: "e2", Kind: "panel", PanelID: "p1", PanelName: "main", LegacyContent: true, ItemID: 1, Recap: "r", Text: "<p>x</p>",
						At: "2026-11-28T00:00:06Z", Imported: true,
						Mockup: &MockupMeta{Root: "index.html", SHA256: "deadbeef"},
					},
				},
			},
			{
				Name: "beta", Body: "b2",
				// Opaque evidence carried through round-trips verbatim.
				BodyTimeProof: &BodyTimeProof{Version: 2, raw: json.RawMessage(`{"v":2,"future":true}`)},
			},
		},
		Labels:             map[string]string{"alpha": "Alpha", "beta": "Beta"},
		LastNudgeAt:        "2026-11-28T00:00:07Z",
		MetadataRevision:   13,
		StaleNudgeRevision: "rev",
		LoadedAt:           "2026-11-28T00:00:08.000Z",
	}
}

// mutateCloneEverywhere writes through every reference in c, so an aliased
// original shows the change.
func mutateCloneEverywhere(c *State) {
	c.Counter++
	c.Items[0].Options[0] = "MUT"
	c.Items[0].Links[0] = "MUT"
	c.Items[1].Options[0] = "MUT"
	c.Items[1].Links[0] = "MUT"
	c.Items[0].Title = "MUT"
	c.Items = append(c.Items, Item{ID: 99})
	c.ClosedTopics[0] = "MUT"
	c.CloseResults["alpha"] = "MUT"
	c.CloseResults["new"] = "MUT"
	c.Labels["alpha"] = "MUT"
	delete(c.Labels, "beta")
	for i := range c.Topics {
		d := &c.Topics[i]
		d.Body = "MUT"
		if len(d.Marks) > 0 {
			d.Marks[0].Kind = "MUT"
		}
		if len(d.Tickets) > 0 {
			d.Tickets[0] = "MUT"
		}
		p := d.BodyTimeProof
		p.Digest = "MUT"
		p.At = "MUT"
		if p.raw != nil {
			p.raw[0] = 'X'
		}
		for j := range d.Entries {
			e := &d.Entries[j]
			e.Text = "MUT"
			for _, raw := range []json.RawMessage{e.TopicState, e.BoardNotice, e.AgentEvent, e.TopicRelation, e.WaitingOn, e.UnblockedReceipt, e.Inputs} {
				for k := range raw {
					raw[k] = 'X'
				}
			}
			if e.Mockup != nil {
				e.Mockup.Root, e.Mockup.SHA256 = "MUT", "MUT"
			}
			for key, raw := range e.unknown {
				for k := range raw {
					raw[k] = 'X'
				}
				e.unknown[key+"MUT"] = raw
			}
			delete(e.unknown, "other")
		}
		d.Entries = append(d.Entries, Entry{ID: "MUT"})
		d.Marks = append(d.Marks, BlockMark{Block: 77})
	}
}

func TestStateCloneEquivalenceAndIsolation(t *testing.T) {
	orig := fullCloneState()
	got := orig.clone()

	origJSON, err := json.Marshal(orig)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(origJSON) != string(gotJSON) {
		t.Fatalf("clone JSON differs:\n orig %s\n got  %s", origJSON, gotJSON)
	}
	if !reflect.DeepEqual(orig, got) {
		t.Fatalf("clone not DeepEqual to original")
	}
	// The JSON round-trip the clone replaced must agree on the wire form.
	var viaJSON State
	if err := json.Unmarshal(origJSON, &viaJSON); err != nil {
		t.Fatal(err)
	}
	if viaJSONBytes, _ := json.Marshal(&viaJSON); string(viaJSONBytes) != string(gotJSON) {
		t.Fatalf("clone JSON differs from JSON round-trip:\n via %s\n got %s", viaJSONBytes, gotJSON)
	}
	if !reflect.DeepEqual(&viaJSON, got) {
		t.Fatalf("clone differs in memory from the JSON round-trip it replaced")
	}

	mutateCloneEverywhere(got)
	if !reflect.DeepEqual(orig, fullCloneState()) {
		a, _ := json.Marshal(orig)
		b, _ := json.Marshal(fullCloneState())
		t.Fatalf("mutating the clone changed the original:\n now  %s\n want %s", a, b)
	}

	// And the reverse: mutating the original leaves an earlier clone alone.
	again := fullCloneState()
	cp := again.clone()
	mutateCloneEverywhere(again)
	if !reflect.DeepEqual(cp, fullCloneState()) {
		t.Fatalf("mutating the original changed the clone")
	}
}

func TestStateCloneNilAndEmptySemantics(t *testing.T) {
	if (*State)(nil).clone() != nil {
		t.Fatal("nil State must clone to nil")
	}
	zero := &State{}
	if got := zero.clone(); !reflect.DeepEqual(got, zero) {
		t.Fatalf("zero State clone = %#v", got)
	}
	empty := &State{
		Items:        []Item{{ID: 1, Options: []string{}, Links: nil}},
		ClosedTopics: []string{},
		CloseResults: map[string]string{},
		Topics: []TopicDoc{{
			Name: "t", Entries: []Entry{}, Marks: []BlockMark{}, Tickets: []string{},
		}, {
			Name:    "u",
			Entries: []Entry{{ID: "e1", TopicState: json.RawMessage{}, Inputs: nil, unknown: map[string]json.RawMessage{}}},
		}},
		Labels: map[string]string{},
	}
	// Every one of these fields is omitempty, so the JSON round-trip the clone
	// replaced turned each empty value into nil; callers compare clones with
	// DeepEqual against decoded states and depend on that.
	got := empty.clone()
	ga, _ := json.Marshal(got)
	wa, _ := json.Marshal(empty)
	if string(ga) != string(wa) {
		t.Fatalf("JSON differs: %s vs %s", ga, wa)
	}
	var decoded State
	if err := json.Unmarshal(wa, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, &decoded) {
		t.Fatalf("empty shape differs from the JSON round-trip:\n got  %#v\n want %#v", got, &decoded)
	}
	if got.Items[0].Options != nil || got.ClosedTopics != nil || got.CloseResults != nil || got.Labels != nil ||
		got.Topics[0].Entries != nil || got.Topics[0].Marks != nil || got.Topics[0].Tickets != nil ||
		got.Topics[1].Entries[0].TopicState != nil || got.Topics[1].Entries[0].unknown != nil {
		t.Fatal("empty collections must clone to nil")
	}
}

func TestStateCloneClearsShared(t *testing.T) {
	orig := fullCloneState()
	orig.shared = true
	got := orig.clone()
	if got.shared {
		t.Fatal("a clone owns its data and must not be marked shared")
	}
	got.shared = true
	if !reflect.DeepEqual(orig, got) {
		t.Fatal("clone differs beyond shared")
	}
}

// TestStateCloneSharesNothing guards clone against fields added later. It
// walks a fully populated State and its clone side by side and fails on any
// non-nil pointer, non-empty slice, or non-nil map the two share, and on any
// reference-typed field that the fixture leaves empty (which would let a new
// field slip through unchecked).
func TestStateCloneSharesNothing(t *testing.T) {
	orig := fullCloneState()
	got := orig.clone()

	populated := map[string]bool{}
	var shared []string
	var walk func(path string, o, c reflect.Value)
	walk = func(path string, o, c reflect.Value) {
		switch o.Kind() {
		case reflect.Pointer:
			if o.IsNil() {
				return
			}
			if o.Pointer() == c.Pointer() {
				shared = append(shared, path+" (pointer)")
				return
			}
			walk(path, o.Elem(), c.Elem())
		case reflect.Slice:
			if o.IsNil() || o.Len() == 0 {
				return
			}
			if o.Pointer() == c.Pointer() {
				shared = append(shared, path+" (slice)")
				return
			}
			for i := 0; i < o.Len(); i++ {
				walk(fmt.Sprintf("%s[]", path), o.Index(i), c.Index(i))
			}
		case reflect.Map:
			if o.IsNil() {
				return
			}
			if o.Pointer() == c.Pointer() {
				shared = append(shared, path+" (map)")
				return
			}
			for _, key := range o.MapKeys() {
				walk(path+"{}", o.MapIndex(key), c.MapIndex(key))
			}
		case reflect.Struct:
			for i := 0; i < o.NumField(); i++ {
				field := o.Type().Field(i)
				fpath := path + "." + field.Name
				switch field.Type.Kind() {
				case reflect.Pointer, reflect.Slice, reflect.Map:
					if !o.Field(i).IsZero() && !(field.Type.Kind() == reflect.Slice && o.Field(i).Len() == 0) {
						populated[o.Type().Name()+"."+field.Name] = true
					}
				}
				walk(fpath, o.Field(i), c.Field(i))
			}
		case reflect.Interface:
			if !o.IsNil() {
				shared = append(shared, path+" (interface: unsupported by the guard; handle it in clone)")
			}
		case reflect.Array:
			for i := 0; i < o.Len(); i++ {
				walk(fmt.Sprintf("%s[]", path), o.Index(i), c.Index(i))
			}
		}
	}
	walk("State", reflect.ValueOf(orig).Elem(), reflect.ValueOf(got).Elem())
	if len(shared) != 0 {
		t.Fatalf("clone aliases the original at:\n  %s", strings.Join(shared, "\n  "))
	}

	// Every reference-typed field of every reachable struct must be populated
	// by fullCloneState, so the walk above actually exercised it.
	seen := map[reflect.Type]bool{}
	var missing []string
	var types func(rt reflect.Type)
	types = func(rt reflect.Type) {
		switch rt.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			types(rt.Elem())
		case reflect.Struct:
			if seen[rt] {
				return
			}
			seen[rt] = true
			for i := 0; i < rt.NumField(); i++ {
				f := rt.Field(i)
				switch f.Type.Kind() {
				case reflect.Pointer, reflect.Slice, reflect.Map:
					if !populated[rt.Name()+"."+f.Name] {
						missing = append(missing, rt.Name()+"."+f.Name)
					}
				}
				types(f.Type)
			}
		}
	}
	types(reflect.TypeOf(orig))
	if len(missing) != 0 {
		t.Fatalf("fullCloneState leaves reference fields unpopulated, so the guard cannot see them: %s", strings.Join(missing, ", "))
	}
}

func TestCoWCloneSharesClippedEntriesAndClonesContainers(t *testing.T) {
	if (*State)(nil).cloneCoW() != nil {
		t.Fatal("nil State must cloneCoW to nil")
	}

	orig := fullCloneState()
	orig.shared = true
	padded := make([]Entry, len(orig.Topics[0].Entries), len(orig.Topics[0].Entries)+2)
	copy(padded, orig.Topics[0].Entries)
	origFull := padded[:cap(padded)]
	origFull[len(orig.Topics[0].Entries)] = Entry{ID: "spare-sentinel"}
	orig.Topics[0].Entries = padded
	orig.Topics = append(orig.Topics, TopicDoc{Name: "empty-entries", Entries: []Entry{}})

	cow := orig.cloneCoW()
	if cow.shared {
		t.Fatal("cloneCoW must clear shared")
	}
	if cow.Topics[2].Entries != nil {
		t.Fatalf("empty Entries must normalize to nil, got %#v", cow.Topics[2].Entries)
	}
	if unsafe.SliceData(cow.Topics[0].Entries) != unsafe.SliceData(orig.Topics[0].Entries) {
		t.Fatal("cloneCoW did not share TopicDoc.Entries backing")
	}
	if gotCap, gotLen := cap(cow.Topics[0].Entries), len(cow.Topics[0].Entries); gotCap != gotLen {
		t.Fatalf("cloneCoW Entries cap = %d, want clipped len %d", gotCap, gotLen)
	}

	cow.Topics[0].Entries = append(cow.Topics[0].Entries, Entry{ID: "appended"})
	if unsafe.SliceData(cow.Topics[0].Entries) == unsafe.SliceData(orig.Topics[0].Entries) {
		t.Fatal("append on clipped CoW Entries aliased source backing")
	}
	if origFull[len(orig.Topics[0].Entries)].ID != "spare-sentinel" {
		t.Fatalf("append on CoW Entries overwrote source spare capacity: %+v", origFull[len(orig.Topics[0].Entries)])
	}

	// Non-entry containers must remain deep-copied and isolated from orig.
	cow.Counter++
	cow.Items[0].Options[0] = "MUT"
	cow.Items[0].Links[0] = "MUT"
	cow.ClosedTopics[0] = "MUT"
	cow.CloseResults["alpha"] = "MUT"
	cow.Labels["alpha"] = "MUT"
	cow.Topics[0].Marks[0].Kind = "MUT"
	cow.Topics[0].Tickets[0] = "MUT"
	cow.Topics[0].BodyTimeProof.Digest = "MUT"
	cow.Topics[1].BodyTimeProof.raw[0] = 'X'

	want := fullCloneState()
	orig.shared = false
	orig.Topics = orig.Topics[:2]
	if !reflect.DeepEqual(orig, want) {
		t.Fatal("mutating non-entry containers on cloneCoW mutated original")
	}
}

func TestCoWMutableEntriesIsolation(t *testing.T) {
	if ((*TopicDoc)(nil)).MutableEntries() != nil {
		t.Fatal("nil TopicDoc.MutableEntries must return nil")
	}
	emptyDoc := TopicDoc{Name: "empty", Entries: []Entry{}}
	if emptyDoc.MutableEntries() != nil || emptyDoc.Entries != nil {
		t.Fatal("empty TopicDoc.MutableEntries must normalize Entries to nil")
	}
	if ((*State)(nil)).MutableTopicEntries("alpha") != nil {
		t.Fatal("nil State.MutableTopicEntries must return nil")
	}
	if (&State{}).MutableTopicEntries("missing") != nil {
		t.Fatal("missing topic MutableTopicEntries must return nil")
	}

	orig := fullCloneState()
	orig.Topics = append(orig.Topics, TopicDoc{
		Name:    "gamma",
		Entries: []Entry{{ID: "e9", Kind: EntryAgent, Text: "keep"}},
	})
	cow := orig.cloneCoW()
	if unsafe.SliceData(cow.Topics[0].Entries) != unsafe.SliceData(orig.Topics[0].Entries) ||
		unsafe.SliceData(cow.Topics[2].Entries) != unsafe.SliceData(orig.Topics[2].Entries) {
		t.Fatal("expected shared Entries backing before first write")
	}

	entries := cow.MutableTopicEntries("alpha")
	if len(entries) != len(orig.Topics[0].Entries) || cap(entries) != len(entries) {
		t.Fatalf("MutableTopicEntries len=%d cap=%d, want %d", len(entries), cap(entries), len(orig.Topics[0].Entries))
	}
	if unsafe.SliceData(entries) == unsafe.SliceData(orig.Topics[0].Entries) {
		t.Fatal("MutableTopicEntries did not allocate a fresh backing slice")
	}
	if unsafe.SliceData(cow.Topics[0].Entries) != unsafe.SliceData(entries) {
		t.Fatal("MutableTopicEntries return value does not match TopicDoc.Entries")
	}
	pristine := fullCloneState().Topics[0].Entries
	sibling := orig.cloneCoW()
	mutateEntryPayloadsInPlace(entries)
	entries[0].WaitingOn = json.RawMessage(`{"v":1,"targets":["other"]}`)

	if !reflect.DeepEqual(orig.Topics[0].Entries, pristine) {
		t.Fatalf("mutating MutableTopicEntries mutated original\nwant %s\ngot  %s", folderJSON(pristine), folderJSON(orig.Topics[0].Entries))
	}
	if !reflect.DeepEqual(sibling.Topics[0].Entries, pristine) {
		t.Fatalf("mutating MutableTopicEntries mutated a CoW sibling\nwant %s\ngot  %s", folderJSON(pristine), folderJSON(sibling.Topics[0].Entries))
	}
	if unsafe.SliceData(cow.Topics[2].Entries) != unsafe.SliceData(orig.Topics[2].Entries) {
		t.Fatal("untouched topic lost shared Entries backing")
	}

	// TopicDoc.MutableEntries on a by-value copy detaches every nested payload too.
	doc := sibling.Topics[0]
	detached := doc.MutableEntries()
	if len(detached) != len(pristine) || cap(detached) != len(detached) {
		t.Fatalf("MutableEntries len=%d cap=%d, want %d", len(detached), cap(detached), len(pristine))
	}
	mutateEntryPayloadsInPlace(detached)
	if !reflect.DeepEqual(sibling.Topics[0].Entries, pristine) || !reflect.DeepEqual(orig.Topics[0].Entries, pristine) {
		t.Fatal("mutating MutableEntries reached the source TopicDoc's entries")
	}
}

// mutateEntryPayloadsInPlace writes through every reference-typed field of
// fullCloneState's alpha entries without replacing any slice header or pointer.
func mutateEntryPayloadsInPlace(entries []Entry) {
	e := &entries[0]
	e.Text = "MUT"
	for _, raw := range []json.RawMessage{e.TopicState, e.BoardNotice, e.TopicRelation, e.AgentEvent, e.WaitingOn, e.UnblockedReceipt, e.Inputs} {
		raw[0] = 'X'
	}
	e.unknown["future"][0] = 'X'
	e.unknown["added"] = json.RawMessage(`1`)
	entries[1].Mockup.Root = "mut"
	entries[1].Mockup.SHA256 = "mut"
}

func TestCoalesceCreatedSkipsUnmutatedTopics(t *testing.T) {
	st := &State{
		Topics: []TopicDoc{
			{
				Name: "unchanged",
				Entries: []Entry{
					{ID: "e1", Kind: EntrySystem, Text: "keep-1"},
					{ID: "e2", Kind: EntrySystem, Text: "keep-2"},
				},
			},
			{
				Name: "nonconsec",
				Entries: []Entry{
					{ID: "e3", Kind: EntrySystem, ItemID: 1, Text: "Item {{1}} added [policy]: a"},
					{ID: "e4", Kind: EntryAgent, Text: "middle"},
					{ID: "e5", Kind: EntrySystem, ItemID: 2, Text: "Item {{2}} added [check]: b"},
				},
			},
			{
				Name: "batch",
				Entries: []Entry{
					{ID: "e6", Kind: EntryAgent, Text: "lead"},
					{ID: "e7", Kind: EntrySystem, ItemID: 3, Text: "Item {{3}} added [policy]: c"},
					{ID: "e8", Kind: EntrySystem, ItemID: 4, Text: "Item {{4}} added [check]: d"},
				},
			},
		},
	}

	p0 := unsafe.SliceData(st.Topics[0].Entries)
	p1 := unsafe.SliceData(st.Topics[1].Entries)
	p2 := unsafe.SliceData(st.Topics[2].Entries)

	coalesceCreated(st, map[string]Item{"e3": {ID: 1, Class: ClassPolicy}})
	if unsafe.SliceData(st.Topics[0].Entries) != p0 || unsafe.SliceData(st.Topics[1].Entries) != p1 || unsafe.SliceData(st.Topics[2].Entries) != p2 {
		t.Fatal("coalesceCreated reallocated slices when len(created) < 2")
	}

	coalesceCreated(st, map[string]Item{
		"e3": {ID: 1, Class: ClassPolicy},
		"e5": {ID: 2, Class: ClassCheck},
		"e7": {ID: 3, Class: ClassPolicy},
		"e8": {ID: 4, Class: ClassCheck},
	})
	if unsafe.SliceData(st.Topics[0].Entries) != p0 {
		t.Fatal("coalesceCreated replaced unmutated topic Entries slice")
	}
	if unsafe.SliceData(st.Topics[1].Entries) != p1 {
		t.Fatal("coalesceCreated replaced non-consecutive created topic Entries slice")
	}
	batch := st.Topics[2].Entries
	if len(batch) != 2 || cap(batch) != 2 {
		t.Fatalf("coalesced batch len=%d cap=%d, want 2", len(batch), cap(batch))
	}
	if batch[0].ID != "e6" || batch[1].ID != "e7" || batch[1].ItemID != 0 || batch[1].Text != "Items added: policy {{3}}, check {{4}}." {
		t.Fatalf("unexpected coalesced batch: %+v", batch)
	}
}

// rollbackCheck asks the concurrent reader to run check while the requester
// is parked, for example inside an update callback that holds the board lock.
type rollbackCheck struct {
	check func() error
	err   error
	done  chan struct{}
}

// mutateOtherInPlace rewrites the "other" topic's committed entries directly
// (no MutableTopicEntries) and through their nested payloads, returning a
// function that restores them.
func mutateOtherInPlace(work *State) func() {
	for i := range work.Topics {
		if work.Topics[i].Name != "other" {
			continue
		}
		entries := work.Topics[i].Entries
		text, input, root := entries[0].Text, entries[0].Inputs[0], entries[1].Mockup.Root
		entries[0].Text = "corrupted-in-work"
		entries[0].Inputs[0] = 'X'
		entries[1].Mockup.Root = "mut"
		return func() {
			entries[0].Text = text
			entries[0].Inputs[0] = input
			entries[1].Mockup.Root = root
		}
	}
	return func() {}
}

func TestCoWBoardDBUpdateRollbackRace(t *testing.T) {
	dir := t.TempDir()
	fixture := boardDBFixture()
	fixture.Topics = append(fixture.Topics, TopicDoc{
		Name: "other",
		Entries: []Entry{
			{ID: "e3", Kind: EntryAgent, Text: "other-log", At: "2026-11-19T01:02:05Z", Inputs: json.RawMessage(`["other-in"]`)},
			{ID: "e4", Kind: EntryPanel, PanelID: "p2", PanelName: "other-panel", Recap: "other", Text: "<p>other</p>", At: "2026-11-19T01:02:06Z",
				Mockup: &MockupMeta{Root: "index.html", SHA256: strings.Repeat("b", 64)}},
		},
	})
	fixture.EntrySeq = 4
	fixture.PanelCounter = 2
	fixture.Labels["other"] = "Other"
	makeLegacyBoard(t, dir, fixture)

	var failCommit atomic.Bool
	errFault := errors.New("injected before-commit failure")
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{
		Fault: func(stage string) error {
			if stage == "transaction-before-commit" && failCommit.Load() {
				return errFault
			}
			return nil
		},
	})
	before := board.State()
	ids := stateEntryIDs(before)
	wantLookup := cloneTargets(board.LookupEntries(ids))
	liveLookup := board.LookupEntries(ids)
	proj, _, _ := board.DisplayProjection()
	if proj == nil || board.displayRead.Load() == nil {
		t.Fatal("display projection is not warm")
	}
	wantDisplay := projectionEntries(proj)
	if _, ok := wantDisplay["e3"]; !ok {
		t.Fatalf("display projection lacks the other topic: %v", wantDisplay)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	// Stop and join every goroutine before any assertion can end the test.
	readerStop := make(chan struct{})
	spinStop := make(chan struct{})
	var readerOnce, spinOnce sync.Once
	var readerWG, spinWG sync.WaitGroup
	stopSpinners := func() {
		spinOnce.Do(func() { close(spinStop) })
		spinWG.Wait()
	}
	t.Cleanup(func() {
		stopSpinners()
		readerOnce.Do(func() { close(readerStop) })
		readerWG.Wait()
	})

	requests := make(chan *rollbackCheck, 1)
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-readerStop:
				return
			case req := <-requests:
				req.err = req.check()
				close(req.done)
			}
		}
	}()
	ask := func(label string, check func() error) {
		t.Helper()
		req := &rollbackCheck{check: check, done: make(chan struct{})}
		select {
		case requests <- req:
		case <-readerStop:
			t.Fatalf("%s: reader stopped", label)
		}
		wstestutil.WaitSignal(t, "concurrent reader verified "+label, req.done)
		if req.err != nil {
			t.Fatalf("%s: %v", label, req.err)
		}
	}
	// verifyLockFree reads only data that needs no board lock: the captured
	// lookup and projection, and the warm published projection.
	verifyLockFree := func(label string, current *BoardDB) func() error {
		return func() error {
			for _, id := range []string{"e3", "e4"} {
				if got := liveLookup[id]; !reflect.DeepEqual(got, wantLookup[id]) {
					return fmt.Errorf("%s: captured lookup %s changed: %+v", label, id, got.Entry)
				}
			}
			if got := projectionEntries(proj); !reflect.DeepEqual(got, wantDisplay) {
				return fmt.Errorf("%s: captured projection changed: %+v", label, got)
			}
			cur, _, _ := current.DisplayProjection()
			if got := projectionEntries(cur); !reflect.DeepEqual(got, wantDisplay) {
				return fmt.Errorf("%s: published projection changed: %+v", label, got)
			}
			return nil
		}
	}
	assertRolledBack := func(label string) {
		t.Helper()
		if got := board.State(); !reflect.DeepEqual(got, before) {
			t.Fatalf("%s: committed State changed\nwant %s\ngot  %s", label, folderJSON(before), folderJSON(got))
		}
		if got := board.LookupEntries(ids); !reflect.DeepEqual(got, wantLookup) {
			t.Fatalf("%s: lookup changed: %+v", label, got)
		}
		ask(label, verifyLockFree(label, board))
	}

	var wantOther []Entry
	for _, doc := range before.Topics {
		if doc.Name == "other" {
			wantOther = doc.Entries
		}
	}
	for g := 0; g < 2; g++ {
		spinWG.Add(1)
		go func() {
			defer spinWG.Done()
			for {
				select {
				case <-spinStop:
					return
				default:
				}
				snap, _ := board.Snapshot()
				if snap == nil {
					continue
				}
				for _, doc := range snap.Topics {
					if doc.Name == "other" && !reflect.DeepEqual(doc.Entries, wantOther) {
						t.Errorf("concurrent snapshot observed mutated other topic: %s", folderJSON(doc.Entries))
						return
					}
				}
				_, _, _ = board.DisplayProjection()
			}
		}()
	}

	errCallback := errors.New("callback rollback")
	errStamp := errors.New("afterApply rollback")
	mutatePayload := `<wb:topic name="work">` +
		`<wb:state value="waiting" on="topic:other"/>` +
		`<wb:add class="policy"><wb:title>p1</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add>` +
		`<wb:add class="check"><wb:title>c1</wb:title></wb:add>` +
		`<wb:reply panel="status">reply-body</wb:reply>` +
		`</wb:topic>`

	for round := 0; round < 3; round++ {
		label := fmt.Sprintf("UpdateWithBundles callback error round %d", round)
		err := board.UpdateWithBundles(func(work *State) ([]MockupBundle, error) {
			if out, problems := Apply(work, mutatePayload, Env{Now: now}); len(problems) > 0 || out.Accepted == 0 {
				return nil, fmt.Errorf("unexpected apply refusal: %v", problems)
			}
			mutateOtherInPlace(work)
			ask("during "+label, verifyLockFree("during "+label, board))
			return nil, errCallback
		})
		if !errors.Is(err, errCallback) {
			t.Fatalf("%s: err = %v", label, err)
		}
		assertRolledBack("after " + label)
	}

	failCommit.Store(true)
	for round := 0; round < 2; round++ {
		label := fmt.Sprintf("UpdateWithBundles before-commit fault round %d", round)
		err := board.UpdateWithBundles(func(work *State) ([]MockupBundle, error) {
			out, problems := Apply(work, mutatePayload, Env{Now: now})
			if len(problems) > 0 || out.Accepted == 0 {
				return nil, fmt.Errorf("unexpected apply refusal: %v", problems)
			}
			restore := mutateOtherInPlace(work)
			ask("during "+label, verifyLockFree("during "+label, board))
			restore()
			work.appendEntry("other", Entry{Kind: EntryAgent, Text: "before-commit"}, now)
			return out.MockupBundles, nil
		})
		if !errors.Is(err, errFault) {
			t.Fatalf("%s: err = %v", label, err)
		}
		assertRolledBack("after " + label)

		label = fmt.Sprintf("Apply before-commit fault round %d", round)
		_, _, committed, err := board.Apply(mutatePayload, Env{Now: now}, func(ApplyInputContext, []Entry) error {
			ask("during "+label, verifyLockFree("during "+label, board))
			return nil
		})
		if committed || !errors.Is(err, errFault) {
			t.Fatalf("%s: committed %v err %v", label, committed, err)
		}
		assertRolledBack("after " + label)
	}
	failCommit.Store(false)

	for round := 0; round < 3; round++ {
		label := fmt.Sprintf("Apply afterApply error round %d", round)
		_, _, committed, err := board.Apply(mutatePayload, Env{Now: now}, func(ctx ApplyInputContext, fresh []Entry) error {
			for k := range fresh {
				fresh[k].Text = "stamped"
				fresh[k].Inputs = json.RawMessage(`["stamp"]`)
			}
			ask("during "+label, verifyLockFree("during "+label, board))
			return errStamp
		})
		if committed || !errors.Is(err, errStamp) {
			t.Fatalf("%s: committed %v err %v", label, committed, err)
		}
		assertRolledBack("after " + label)
	}

	stopSpinners()
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if got := reopened.State(); !reflect.DeepEqual(got, before) {
		t.Fatalf("rolled-back writes reached disk\nwant %s\ngot  %s", folderJSON(before), folderJSON(got))
	}
	if got := reopened.LookupEntries(ids); !reflect.DeepEqual(got, wantLookup) {
		t.Fatalf("reopened lookup changed: %+v", got)
	}
	ask("after reopen", verifyLockFree("after reopen", reopened))

	if _, problems, committed, err := reopened.Apply(mutatePayload, Env{Now: now}, nil); err != nil || !committed || len(problems) > 0 {
		t.Fatalf("post-rollback valid Apply = committed %v problems %v err %v", committed, problems, err)
	}
}
