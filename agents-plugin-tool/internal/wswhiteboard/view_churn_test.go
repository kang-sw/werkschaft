package wswhiteboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// churnState builds one implementing topic (with a Run), one waiting topic
// and one diagnostic topic through the public command surface.
func churnState(t *testing.T) *State {
	t.Helper()
	s := &State{}
	mustApply(t, s, `<wb:topic name="Work"><wb:log>summary</wb:log><wb:state value="implementing" owner="executor" eta_minutes="7"/><wb:log>working</wb:log></wb:topic>`)
	mustApply(t, s, `<wb:topic name="Blocker"><wb:log>blocker</wb:log></wb:topic>`+
		`<wb:topic name="Waiter"><wb:log>waiting log</wb:log><wb:state value="waiting" on="topic:Blocker owner"/></wb:topic>`+
		`<wb:topic name="Diag"><wb:log>diag log</wb:log></wb:topic>`)
	stateRaw(s, "Diag", fmt.Sprintf("e%d", s.EntrySeq+1), `{"v":1,"op":"set","value":"nonsense"}`)
	return s
}

func churnOpenBoard(t *testing.T, s *State) *BoardDB {
	t.Helper()
	return openTestBoardDB(t, createDisplayDB(t, *s), nil, BoardDBOptions{})
}

// churnCommittedFacts collects facts for the actual committed b.state under
// b.mu. b.State() returns a detached clone, which would bypass the cached
// parsed-events path collectTopicFactsLocked exists to exercise.
func churnCommittedFacts(t *testing.T, b *BoardDB) map[string]topicFacts {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureFullLocked(); err != nil {
		t.Fatal(err)
	}
	return b.collectTopicFactsLocked(b.state)
}

func churnTopic(t *testing.T, v View, name string) TopicView {
	t.Helper()
	for _, topic := range v.Topics {
		if topic.Name == name {
			return topic
		}
	}
	t.Fatalf("no topic %q in view", name)
	return TopicView{}
}

func churnStreamEntry(t *testing.T, topic TopicView, id string) EntryView {
	t.Helper()
	for _, page := range topic.Older {
		for _, e := range pageEntries(page) {
			if e.ID == id {
				return e
			}
		}
	}
	for _, e := range pageEntries(topic.Stream) {
		if e.ID == id {
			return e
		}
	}
	for _, e := range topic.PanelRecaps {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("entry %s not in stream/older/recaps of %s", id, topic.Name)
	return EntryView{}
}

// (6857)=a: a full committed state reuses the cached parsed events, the
// nested TopicState/Run/Diagnostic/Targets graphs handed out as facts are
// deep copies of that fold, and any other state (detached clone here)
// derives facts from its own argument, never the committed cache.
func TestViewChurnCommittedParsedReuseAndNestedIsolation(t *testing.T) {
	b := churnOpenBoard(t, churnState(t))
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureFullLocked(); err != nil {
		t.Fatal(err)
	}
	st := b.state
	if st == nil || !b.full {
		t.Fatalf("fixture board is not a full committed board: full=%v hasState=%v", b.full, st != nil)
	}
	// Clear the parsed-events cache under the lock so the first committed
	// call below must compute it exactly once; every later call in this
	// test (committed, detached, nil, mutated) must reuse it as-is.
	b.stateEventsCache = nil
	computesBefore := b.stateEventsComputes
	baseline := collectTopicFacts(st)
	work, waiter, diag := baseline["Work"], baseline["Waiter"], baseline["Diag"]
	if work.State.State == nil || work.State.State.Run == nil || work.State.State.Run.Owner != "executor" {
		t.Fatalf("fixture Work lacks a run: %+v", work.State)
	}
	if len(waiter.Waiting.Targets) == 0 || diag.State.Diagnostic == nil || diag.State.Diagnostic.Code != "malformed" {
		t.Fatalf("fixture waiter/diag facts: %+v %+v", waiter.Waiting, diag.State.Diagnostic)
	}

	got := b.collectTopicFactsLocked(st)
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("first committed call stateEventsComputes = %d, want %d (exactly one compute)", b.stateEventsComputes, computesBefore+1)
	}
	for name, want := range baseline {
		if !reflect.DeepEqual(got[name].State, want.State) || !reflect.DeepEqual(got[name].Waiting, want.Waiting) {
			t.Fatalf("%s committed-reuse facts differ from direct fold:\ngot  %+v %+v\nwant %+v %+v",
				name, got[name].State, got[name].Waiting, want.State, want.Waiting)
		}
	}

	// A nil state yields nil facts and must not touch the parsed cache.
	if v := b.collectTopicFactsLocked(nil); v != nil {
		t.Fatalf("nil-state facts = %v, want nil", v)
	}
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("nil-state call used the parsed cache: stateEventsComputes = %d, want %d", b.stateEventsComputes, computesBefore+1)
	}

	// Mutate every nested graph handed out; neither the cached parsed fold
	// nor a later collection may observe any of it.
	got["Work"].State.State.Value = "MUTATED"
	got["Work"].State.State.Run.Owner = "MUTATED"
	got["Work"].State.State.Run.ID = "MUTATED"
	got["Diag"].State.Diagnostic.Code = "MUTATED"
	waiterGot := got["Waiter"]
	waiterGot.Waiting.Targets[0] = "MUTATED"
	waiterGot.Waiting.Entry = "MUTATED"
	got["Waiter"] = waiterGot

	again := b.collectTopicFactsLocked(st)
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("repeated committed call recomputed parsed events: stateEventsComputes = %d, want %d", b.stateEventsComputes, computesBefore+1)
	}
	if !reflect.DeepEqual(again["Work"].State, work.State) ||
		!reflect.DeepEqual(again["Diag"].State.Diagnostic, diag.State.Diagnostic) ||
		!reflect.DeepEqual(again["Waiter"].Waiting, waiter.Waiting) {
		t.Fatalf("fact mutation reached the parsed fold:\nWork %+v\nDiag %+v\nWaiter %+v",
			again["Work"].State, again["Diag"].State.Diagnostic, again["Waiter"].Waiting)
	}

	// Sentinel: seed one field of the cached parsed fold, then prove the
	// committed path consumes that cache (a direct fold would still read
	// the real owner) without recomputing, and restore it afterwards.
	parsed := b.stateEventsCache.parsed
	if parsed == nil || parsed.topicStates["Work"].State == nil || parsed.topicStates["Work"].State.Run == nil {
		t.Fatal("committed call left no parsed cache for Work")
	}
	sentinelOrig := parsed.topicStates["Work"].State.Run.Owner
	parsed.topicStates["Work"].State.Run.Owner = "SENTINEL"
	if v := collectTopicFacts(st)["Work"].State.State.Run.Owner; v != sentinelOrig {
		t.Fatalf("sentinel leaked into a direct fold: owner = %q, want %q", v, sentinelOrig)
	}
	seeded := b.collectTopicFactsLocked(st)["Work"]
	if seeded.State.State == nil || seeded.State.State.Run == nil || seeded.State.State.Run.Owner != "SENTINEL" {
		t.Fatalf("committed facts did not consume the cached parsed events: %+v", seeded.State.State)
	}
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("sentinel call recomputed parsed events: stateEventsComputes = %d, want %d", b.stateEventsComputes, computesBefore+1)
	}
	parsed.topicStates["Work"].State.Run.Owner = sentinelOrig
	if v := b.collectTopicFactsLocked(st)["Work"].State.State.Run.Owner; v != sentinelOrig {
		t.Fatalf("restored committed facts owner = %q, want %q", v, sentinelOrig)
	}
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("restored call recomputed parsed events: stateEventsComputes = %d, want %d", b.stateEventsComputes, computesBefore+1)
	}

	// A detached clone is neither b.state nor full-committed: its facts must
	// come from the clone itself, while the committed state stays put.
	clone := st.clone()
	mustApply(t, clone, `<wb:topic name="Work"><wb:state value="discussing"/></wb:topic>`)
	if v := b.collectTopicFactsLocked(clone)["Work"].State.State; v == nil || v.Value != StateDiscussing {
		t.Fatalf("detached clone facts not derived from the clone: %+v", v)
	}
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("detached clone call used/recomputed the committed cache: stateEventsComputes = %d, want %d", b.stateEventsComputes, computesBefore+1)
	}
	if v := b.collectTopicFactsLocked(st)["Work"].State.State; v == nil || v.Value != StateImplementing {
		t.Fatalf("detached clone leaked into committed facts: %+v", v)
	}
	if b.stateEventsComputes != computesBefore+1 {
		t.Fatalf("committed calls after detached clone recomputed parsed events: stateEventsComputes = %d, want %d", b.stateEventsComputes, computesBefore+1)
	}
}

// (6857)=a: facts for an uncommitted Update work state (and its display
// projection) derive from that work state; a rolled-back callback leaves
// the committed facts untouched, and a committed one publishes them.
func TestViewChurnUncommittedUpdateFactsDeriveFromWork(t *testing.T) {
	s := &State{}
	mustApply(t, s, `<wb:topic name="Work"><wb:log>summary</wb:log><wb:state value="discussing"/></wb:topic>`)
	b := churnOpenBoard(t, s)

	applyState := func(t *testing.T, work *State, cmd string) {
		t.Helper()
		if _, problems := Apply(work, cmd, Env{Now: stateNow}); len(problems) > 0 {
			t.Fatalf("Apply on work: %v", problems)
		}
	}

	var inside topicFacts
	var insideDisplay topicFacts
	err := b.Update(func(work *State) error {
		applyState(t, work, `<wb:topic name="Work"><wb:state value="implementing" owner="executor" eta_minutes="5"/></wb:topic>`)
		inside = b.collectTopicFactsLocked(work)["Work"]
		insideDisplay = buildBoardDisplay(work, nil, nil).Topics["Work"].Facts
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if inside.State.State == nil || inside.State.State.Value != StateImplementing || inside.State.State.Run == nil || inside.State.State.Run.Owner != "executor" {
		t.Fatalf("uncommitted facts do not derive from work: %+v", inside.State.State)
	}
	if !reflect.DeepEqual(insideDisplay.State, inside.State) {
		t.Fatalf("display projection facts differ from the shared fold:\n%+v\n%+v", insideDisplay.State, inside.State)
	}
	committed := churnCommittedFacts(t, b)["Work"]
	if !reflect.DeepEqual(committed.State, inside.State) {
		t.Fatalf("committed facts differ from the uncommitted fold:\n%+v\n%+v", committed.State, inside.State)
	}

	abort := errors.New("abort update")
	var rolled topicFacts
	err = b.Update(func(work *State) error {
		applyState(t, work, `<wb:topic name="Work"><wb:state value="waiting" on="owner"/></wb:topic>`)
		rolled = b.collectTopicFactsLocked(work)["Work"]
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("rollback update err = %v", err)
	}
	if rolled.State.State == nil || rolled.State.State.Value != StateWaiting || len(rolled.Waiting.Targets) == 0 {
		t.Fatalf("rolled-back work facts not derived from work: %+v %+v", rolled.State.State, rolled.Waiting)
	}
	if v := churnCommittedFacts(t, b)["Work"].State.State; v == nil || v.Value != StateImplementing {
		t.Fatalf("rolled-back work leaked into committed facts: %+v", v)
	}
	if v := b.display.Topics["Work"].Facts.State.State; v == nil || v.Value != StateImplementing {
		t.Fatalf("rolled-back work leaked into the display cache: %+v", v)
	}
}

// (6857)=a: an archive swap rebuilds the display from the loaded state, so
// its facts match a direct fold of that state, not the replaced board's
// cached parsed events.
func TestViewChurnArchiveProjectionFacts(t *testing.T) {
	source := churnOpenBoard(t, churnState(t))
	zipBytes, err := source.ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(path, zipBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	targetState := &State{}
	mustApply(t, targetState, `<wb:topic name="Work"><wb:log>other</wb:log><wb:state value="discussing"/></wb:topic>`)
	b := churnOpenBoard(t, targetState)
	if _, _, err := b.LoadArchive(path, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	loaded := b.State()
	want := collectTopicFacts(loaded)
	p, _, _, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, topic := range p.topics {
		name := topic.Metadata.Name
		w, ok := want[name]
		if !ok {
			continue
		}
		seen[name] = true
		if !reflect.DeepEqual(topic.Facts.State, w.State) || !reflect.DeepEqual(topic.Facts.Waiting, w.Waiting) {
			t.Fatalf("archive projection %s facts differ from loaded fold:\ngot  %+v %+v\nwant %+v %+v",
				name, topic.Facts.State, topic.Facts.Waiting, w.State, w.Waiting)
		}
	}
	if !seen["Work"] || !seen["Waiter"] {
		t.Fatalf("archive projection missing topics, seen %v", seen)
	}
	if run := want["Work"].State.State.Run; want["Work"].State.State == nil || run == nil || run.Owner != "executor" {
		t.Fatalf("archive fixture lacks the source run: %+v", want["Work"].State)
	}
}

// Batch headers resolve once across the board, then each topic referencing
// the shared Seq gets its own detached clone; unrelated topics never gain
// the header.
func TestViewChurnCrossTopicInputsDetach(t *testing.T) {
	at := stateNow.Format(time.RFC3339Nano)
	header := func(id, excerpt string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`[{"inbox_id":%q,"sent_at":1797210000000,"excerpt":%q,"chip_ids":["1","2"]}]`, id, excerpt))
	}
	s := &State{Seq: 9, EntrySeq: 3, Topics: []TopicDoc{
		{Name: "alpha", Entries: []Entry{{ID: "e1", Kind: EntryAgent, Seq: 5, Text: "a", At: at, Inputs: header("in-5", "shared header")}}},
		{Name: "beta", Entries: []Entry{{ID: "e2", Kind: EntryAgent, Seq: 5, Text: "b", At: at}}},
		{Name: "gamma", Entries: []Entry{{ID: "e3", Kind: EntryAgent, Seq: 9, Text: "g", At: at, Inputs: header("in-9", "gamma only")}}},
	}}
	facts := collectTopicFacts(s)
	shared := boardInputs(s)[5]
	if len(shared) == 0 {
		t.Fatal("fixture has no shared Seq 5 header")
	}
	alpha, beta, gamma := facts["alpha"], facts["beta"], facts["gamma"]
	if !reflect.DeepEqual(alpha.Inputs[5], shared) || !reflect.DeepEqual(beta.Inputs[5], shared) {
		t.Fatalf("shared header not resolved to both topics: alpha %v beta %v want %v", alpha.Inputs, beta.Inputs, shared)
	}
	if len(alpha.Inputs) != 1 || len(beta.Inputs) != 1 || len(gamma.Inputs) != 1 {
		t.Fatalf("unrelated headers replicated: alpha %v beta %v gamma %v", alpha.Inputs, beta.Inputs, gamma.Inputs)
	}
	if _, ok := gamma.Inputs[5]; ok {
		t.Fatalf("gamma gained the shared header: %v", gamma.Inputs)
	}

	alpha.Inputs[5][0].Excerpt = "MUTATED"
	alpha.Inputs[5][0].ChipIDs[0] = "MUTATED"
	if !reflect.DeepEqual(beta.Inputs[5], shared) {
		t.Fatalf("alpha input mutation reached beta: %v", beta.Inputs[5])
	}
	if again := collectTopicFacts(s)["alpha"]; !reflect.DeepEqual(again.Inputs[5], shared) {
		t.Fatalf("alpha input mutation reached a recollection: %v", again.Inputs[5])
	}
}

// churnPanelState is the stream-cache fixture: a two-version panel with a
// paired reply on the latest version and a settled item transition.
func churnPanelState() *State {
	at := stateNow.Format(time.RFC3339Nano)
	panel := func(id, text string, seq int) Entry {
		return Entry{ID: id, Kind: EntryPanel, PanelID: "p1", PanelName: "plan", Recap: id, Text: text, At: at, Seq: seq}
	}
	reply := pairingReply("e3", "p1", "e2", 2)
	reply.At = at
	return &State{
		Seq: 4, EntrySeq: 5, PanelCounter: 1, Counter: 1,
		Labels: map[string]string{"t": "Topic"},
		Topics: []TopicDoc{{Name: "t", Changed: 4, Entries: []Entry{
			panel("e1", "alpha one\n\nshared tail", 1),
			panel("e2", "alpha two\n\nshared tail", 2),
			reply,
			{ID: "e4", Kind: EntrySystem, ItemID: 1, Text: "Item {{1}} answered [policy]: A", At: at, Seq: 3},
			{ID: "e5", Kind: EntryAgent, Text: "latest log", At: at, Seq: 4},
		}}},
		Items: []Item{{ID: 1, Topic: "t", Class: ClassPolicy, Status: StatusAnswered, Title: "Pick", Options: []string{"A", "B"}, Answer: "A"}},
	}
}

func churnFindStream(t *testing.T, v View, topic, id string) EntryView {
	t.Helper()
	return churnStreamEntry(t, churnTopic(t, v, topic), id)
}

// (6860): the second BuildProjectedView serves the stream from the warm
// cache master, hits are deep clones (Diff edits, PairedReply and Item
// included), and rev/loc/hold/closed mismatches miss. A commit that moves
// the entry revision serves fresh facts instead of the old master.
func TestViewChurnStreamCacheWarmHitIsolationAndInvalidation(t *testing.T) {
	b := churnOpenBoard(t, churnPanelState())
	p, _, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	in := ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held, Location: time.UTC}
	computes := func() uint64 { return b.timelineViewComputes.Load() }

	first := BuildProjectedView(p, in)
	ev := churnFindStream(t, first, "t", "e2")
	itemEv := churnFindStream(t, first, "t", "e4")
	if ev.Diff == nil || ev.PairedReply == nil || ev.PairedReply.Text != "summary" {
		t.Fatalf("fixture stream lacks diff/paired reply: %+v", ev)
	}
	if itemEv.Item == nil || itemEv.Item.Title != "Pick" {
		t.Fatalf("fixture stream lacks the projected item: %+v", itemEv.Item)
	}
	wantDiff, wantKind := [3]int{ev.Diff.Added, ev.Diff.Modified, ev.Diff.Removed}, ""
	if len(ev.Diff.edits) > 0 {
		wantKind = ev.Diff.edits[0].Kind
	}

	rev := p.topicRevs["t"]
	master := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.UTC, rev, false)
	if master == nil {
		t.Fatal("first build did not retain a stream master")
	}
	afterFirst := computes()

	// Mutate the miss view deeply; the master and every later hit are clean.
	for _, topic := range first.Topics {
		for i := range topic.Stream.Runs {
			e := &topic.Stream.Runs[i].Entry
			if e.ID == "e2" {
				e.Text = "MUTATED"
				if e.Diff != nil && len(e.Diff.edits) > 0 {
					e.Diff.edits[0].Kind = "MUTATED"
				}
				if e.PairedReply != nil {
					e.PairedReply.Text = "MUTATED"
				}
			}
			if e.ID == "e4" && e.Item != nil {
				e.Item.Title = "MUTATED"
				if len(e.Item.Options) > 0 {
					e.Item.Options[0].Text = "MUTATED"
				}
			}
		}
	}
	latest, stream, _ := master.cloneOut()
	if len(latest) == 0 || latest[0].Text == "MUTATED" || (latest[0].Diff != nil && len(latest[0].Diff.edits) > 0 && latest[0].Diff.edits[0].Kind == "MUTATED") {
		t.Fatalf("view mutation reached the stream master: %+v", latest)
	}
	foundReply, foundItem := false, false
	for _, e := range pageEntries(stream) {
		if e.ID == "e2" && e.PairedReply != nil && e.PairedReply.Text == "summary" {
			foundReply = true
		}
		if e.ID == "e4" && e.Item != nil && e.Item.Title == "Pick" && e.Item.Options[0].Text == "A" {
			foundItem = true
		}
	}
	if !foundReply || !foundItem {
		t.Fatal("stream master lost its paired reply or item")
	}

	second := BuildProjectedView(p, in)
	if got := computes() - afterFirst; got != 0 {
		t.Fatalf("warm repeat recomputed %d timelines, want 0", got)
	}
	ev2 := churnFindStream(t, second, "t", "e2")
	if ev2.Text == "MUTATED" || ev2.PairedReply == nil || ev2.PairedReply.Text != "summary" ||
		ev2.Diff == nil || [3]int{ev2.Diff.Added, ev2.Diff.Modified, ev2.Diff.Removed} != wantDiff ||
		(len(ev2.Diff.edits) > 0 && ev2.Diff.edits[0].Kind != wantKind) {
		t.Fatalf("warm hit mutated or stale: %+v", ev2)
	}
	if item2 := churnFindStream(t, second, "t", "e4").Item; item2 == nil || item2.Title != "Pick" || item2.Options[0].Text != "A" {
		t.Fatalf("warm hit item mutated: %+v", item2)
	}
	// The hit equals a fresh uncached build of the same state.
	fresh := BuildView(b.State(), in)
	freshEv := churnFindStream(t, fresh, "t", "e2")
	if freshEv.Diff == nil || ev2.Diff == nil || !reflect.DeepEqual(freshEv.Diff.edits, ev2.Diff.edits) || freshEv.Text != ev2.Text {
		t.Fatalf("warm hit differs from fresh build:\nhit   %+v\nfresh %+v", ev2, freshEv)
	}

	// Revision, location, closed and hold mismatches all miss.
	if cs := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.UTC, topicRevision{entryRev: rev.entryRev + 1, itemsRev: rev.itemsRev}, false); cs != nil {
		t.Fatal("entryRev change hit the old stream master")
	}
	if cs := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.UTC, topicRevision{entryRev: rev.entryRev, itemsRev: rev.itemsRev + 1}, false); cs != nil {
		t.Fatal("itemsRev change hit the old stream master")
	}
	if cs := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.FixedZone("reader", 9*3600), rev, false); cs != nil {
		t.Fatal("foreign location hit the stream master")
	}
	if cs := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.UTC, rev, true); cs != nil {
		t.Fatal("closed flip hit the open stream master")
	}
	cp := *p
	cp.holdRev++
	if cs := cp.lookupStreamCached(cp.loadWarmSnapshot(), "t", time.UTC, rev, false); cs != nil {
		t.Fatal("holdRev change hit the old stream master")
	}
	// A nil location normalizes to time.Local on both the build and lookup.
	nilIn := in
	nilIn.Location = nil
	_ = BuildProjectedView(p, nilIn)
	if cs := p.lookupStreamCached(p.loadWarmSnapshot(), "t", nil, rev, false); cs == nil {
		t.Fatal("nil location did not normalize to the time.Local master")
	} else if local := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.Local, rev, false); local != cs {
		t.Fatal("nil and time.Local lookups resolved different masters")
	}

	// A commit moves the entry revision: the next projection serves the new
	// entry, and the old master no longer resolves under its revs.
	if err := b.Update(func(work *State) error {
		work.Seq++
		work.appendEntry("t", Entry{Kind: EntryAgent, Seq: work.Seq, Text: "after commit"}, stateNow.Add(time.Minute))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p2, _, held2, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	next := BuildProjectedView(p2, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held2, Location: time.UTC})
	if churnFindStream(t, next, "t", "e6").Text != "after commit" {
		t.Fatalf("next generation missed the committed entry: %+v", churnFindStream(t, next, "t", "e6"))
	}
	if cs := p2.lookupStreamCached(p2.loadWarmSnapshot(), "t", time.UTC, rev, false); cs != nil {
		t.Fatal("old-revision stream master survived the commit")
	}
}

// (6860), (11087) admission budgets: an oversized stream is never retained,
// a full base evicts its oldest entry to admit a new stream under the
// combined cap, a closed location set admits nothing (stream included), and
// a harvest across generations carries the master pointer unchanged while
// dropping revision-moved entries. Shown topics are admitted; deferred
// closed topics are not.
func TestViewChurnStreamCacheBudgetsAndHarvest(t *testing.T) {
	at := stateNow.Format(time.RFC3339Nano)
	latest := []EntryView{{Entry: Entry{ID: "e2", Kind: EntryPanel, PanelID: "p1", Text: "alpha two", At: at}, Diff: diffPanel("alpha one", "alpha two")}}
	stream := EntryPage{Count: 1, Runs: []EntryRun{{Entry: latest[0]}}}
	est := estimateStreamBytes(latest, stream, nil)
	cs := newCachedStreamView(latest, stream, nil, false, est)
	if cs == nil || cs.estBytes != est {
		t.Fatalf("stream master not retained or misestimated: %+v est %d", cs, est)
	}
	if newCachedStreamView(latest, stream, nil, false, maxCachedTimelineBytes+1) != nil {
		t.Fatal("oversized stream estimate retained a master")
	}
	// Admission cloned on the way in; hits clone on the way out.
	latest[0].Text = "MUTATED"
	if out, _, _ := cs.cloneOut(); len(out) == 0 || out[0].Text != "alpha two" {
		t.Fatalf("caller mutation reached the master: %+v", out)
	}
	out1, _, _ := cs.cloneOut()
	out1[0].Text = "MUTATED"
	if out2, _, _ := cs.cloneOut(); out2[0].Text != "alpha two" {
		t.Fatalf("cloneOut mutation reached the master: %+v", out2)
	}

	mkEntry := func(size int, master *cachedStreamView) *cachedTimelineView {
		return &cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: size, stream: master}
	}
	key := timelineTopicLocKey{topic: "t", loc: time.UTC}

	// Warm admission publishes the very master that was offered.
	p := &BoardDisplayProjection{warm: &timelineWarmCache{}}
	p.storeWarmedTimeline(time.UTC, []timelineAdmission{{topic: "t", view: mkEntry(est, cs)}})
	if got := p.lookupStreamCached(p.loadWarmSnapshot(), "t", time.UTC, topicRevision{1, 1}, false); got != cs {
		t.Fatalf("warm lookup = %v, want the admitted master", got)
	}

	// A base already at the entry cap evicts its oldest entry under the
	// combined cap to admit the new stream entry without mutating base.
	base := newTimelineCacheSet()
	for i := 0; i < maxCachedTimelineEntries; i++ {
		base.add(timelineTopicLocKey{topic: fmt.Sprintf("base%03d", i), loc: time.UTC},
			&cachedTimelineView{entryRev: 1, itemsRev: 1, estBytes: 100, admitSeq: uint64(i + 1)})
	}
	full := &BoardDisplayProjection{warm: &timelineWarmCache{}}
	full.setTimelineBase(base)
	full.storeWarmedTimeline(time.UTC, []timelineAdmission{{topic: "late", view: mkEntry(100, cs)}})
	all := timelineCacheResidency(full)
	if len(all) != maxCachedTimelineEntries {
		t.Fatalf("full base residency = %d, want %d", len(all), maxCachedTimelineEntries)
	}
	if all[timelineTopicLocKey{topic: "base000", loc: time.UTC}] != nil {
		t.Fatal("oldest base entry base000 was not evicted when admitting late stream entry")
	}
	if got := full.lookupStreamCached(full.loadWarmSnapshot(), "late", time.UTC, topicRevision{1, 1}, false); got != cs {
		t.Fatalf("full base late stream lookup = %v, want admitted master", got)
	}

	// Four locations are the closed limit: a fifth location admits nothing.
	locs := []*time.Location{time.UTC}
	for i := 0; i < maxCachedTimelineLocs-1; i++ {
		locs = append(locs, time.FixedZone(fmt.Sprintf("loc%d", i), i*3600))
	}
	limited := &BoardDisplayProjection{warm: &timelineWarmCache{}}
	limited.setTimelineBase(nil, locs...)
	limited.storeWarmedTimeline(time.FixedZone("fifth", 5*3600), []timelineAdmission{{topic: "t", view: mkEntry(100, cs)}})
	if snap := limited.loadWarmSnapshot(); snap != nil && len(snap.entries) > 0 {
		t.Fatalf("fifth location admitted %d entries", len(snap.entries))
	}

	// Harvest carries an unchanged-revision master by pointer (no recopy)
	// and drops the entry once its revision moves.
	prev := &BoardDisplayProjection{}
	prevSet := newTimelineCacheSet()
	prevEntry := mkEntry(est, cs)
	prevEntry.admitSeq = 7
	prevSet.add(key, prevEntry)
	prev.setTimelineBase(prevSet)
	next, _ := harvestTimelineCache(prev, &State{}, map[string]topicRevision{"t": {1, 1}}, 0)
	if got := next.entries[key]; got == nil || got.stream != cs {
		t.Fatalf("harvest did not carry the stream master unchanged: %+v", got)
	}
	moved, _ := harvestTimelineCache(prev, &State{}, map[string]topicRevision{"t": {2, 1}}, 0)
	if moved.entries[key] != nil {
		t.Fatal("harvest carried a revision-moved stream master")
	}

	// Deferred closed topics are computed for link discovery but never
	// admitted; the newest shown closed topic is.
	s := &State{Seq: 1, LoadedAt: "2026-12-14T00:00:00.000Z", CloseResults: map[string]string{}}
	for i := 0; i <= ClosedCap+1; i++ {
		name := fmt.Sprintf("c%02d", i)
		s.EntrySeq++
		s.Topics = append(s.Topics, TopicDoc{Name: name, Entries: []Entry{{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryAgent, Text: "closed " + name, At: at}}})
		s.ClosedTopics = append(s.ClosedTopics, name)
		s.CloseResults[name] = "Done."
	}
	b := churnOpenBoard(t, s)
	dp, _, held, err := b.DisplayProjectionErr()
	if err != nil {
		t.Fatal(err)
	}
	_ = BuildProjectedView(dp, ViewInput{ReplyID: "fixture", LazyHistory: true, Held: held, Location: time.UTC})
	shown := fmt.Sprintf("c%02d", ClosedCap+1)
	deferred := "c00"
	revOf := func(name string) topicRevision { return dp.topicRevs[name] }
	if cs := dp.lookupStreamCached(dp.loadWarmSnapshot(), shown, time.UTC, revOf(shown), true); cs == nil {
		t.Fatal("shown closed topic stream was not admitted")
	}
	if cs := dp.lookupStreamCached(dp.loadWarmSnapshot(), deferred, time.UTC, revOf(deferred), true); cs != nil {
		t.Fatal("deferred closed topic stream was admitted")
	}
}

// (6877): moving the latest panel past HistoryWindow keeps its Diff/Prior
// in the Older pages and PanelRecaps, while its superseded predecessor
// stays Historical with a nil Diff.
func TestViewChurnOlderRetainsLatestDiffHistoricalNil(t *testing.T) {
	at := stateNow.Format(time.RFC3339Nano)
	st := &State{EntrySeq: HistoryWindow + 7, PanelCounter: 1, Topics: []TopicDoc{{Name: "t"}}}
	add := func(id string, kind, text string) {
		panelID := ""
		if kind == EntryPanel {
			panelID = "p1"
		}
		st.Topics[0].Entries = append(st.Topics[0].Entries, Entry{ID: id, Kind: kind, PanelID: panelID, Text: text, At: at})
	}
	add("e1", EntryPanel, "alpha one")
	add("e2", EntryPanel, "alpha two")
	for i := 3; i <= HistoryWindow+7; i++ {
		add(fmt.Sprintf("e%d", i), EntryAgent, fmt.Sprintf("log %d", i))
	}
	tv := churnTopic(t, BuildView(st, ViewInput{Layout: LayoutFull, ReplyID: "r", Location: time.UTC}), "t")
	if len(tv.Older) == 0 {
		t.Fatal("fixture did not push entries into Older pages")
	}
	for _, e := range pageEntries(tv.Stream) {
		if e.ID == "e1" || e.ID == "e2" {
			t.Fatalf("older panel %s leaked into the live stream page", e.ID)
		}
	}
	latest := churnStreamEntry(t, tv, "e2")
	if latest.Historical || latest.Diff == nil || latest.Prior.ID != "e1" {
		t.Fatalf("latest panel in Older lost its diff/prior: %+v diff=%v", latest, latest.Diff)
	}
	historical := churnStreamEntry(t, tv, "e1")
	if !historical.Historical || historical.Diff != nil {
		t.Fatalf("historical panel gained a diff: %+v diff=%v", historical, historical.Diff)
	}
	foundRecap := false
	for _, recap := range tv.PanelRecaps {
		if recap.ID == "e2" && recap.Diff != nil && recap.Prior.ID == "e1" {
			foundRecap = true
		}
	}
	if !foundRecap {
		t.Fatal("PanelRecaps lost the latest panel diff/prior")
	}
}

// Concurrent BuildView/BuildProjectedView over one state and one
// projection must stay race-clean and produce the sequential diff; a
// mutated returned diff never reaches another goroutine's copy.
func TestViewChurnConcurrentBuildView(t *testing.T) {
	st := churnPanelState()
	proj := ProjectState(*st, DisplayTail)
	in := ViewInput{ReplyID: "fixture", LazyHistory: true, Location: time.UTC}
	oracle := churnFindStream(t, BuildView(st, in), "t", "e2")
	if oracle.Diff == nil {
		t.Fatal("oracle lacks a diff")
	}
	wantCounts := [3]int{oracle.Diff.Added, oracle.Diff.Modified, oracle.Diff.Removed}

	var wg sync.WaitGroup
	var failures atomic.Int32
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				for _, v := range []View{BuildView(st, in), BuildProjectedView(proj, in)} {
					ev := churnFindStream(t, v, "t", "e2")
					if ev.Diff == nil || [3]int{ev.Diff.Added, ev.Diff.Modified, ev.Diff.Removed} != wantCounts || ev.Text != "alpha two\n\nshared tail" {
						failures.Add(1)
						return
					}
					if len(ev.Diff.edits) > 0 {
						ev.Diff.edits[0].Kind = "MUTATED"
					}
					if ev.PairedReply != nil {
						ev.PairedReply.Text = "MUTATED"
					}
				}
			}
		}()
	}
	wg.Wait()
	if failures.Load() != 0 {
		t.Fatal("concurrent builds diverged from the sequential diff")
	}
	if ev := churnFindStream(t, BuildView(st, in), "t", "e2"); ev.Diff == nil || len(ev.Diff.edits) == 0 || ev.Diff.edits[0].Kind == "MUTATED" || !strings.Contains(ev.Text, "alpha two") {
		t.Fatalf("concurrent mutation reached a later build: %+v", ev)
	}
}
