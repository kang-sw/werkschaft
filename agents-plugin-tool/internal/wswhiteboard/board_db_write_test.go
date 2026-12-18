// Tests for board db write.
package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

func TestBoardDBUpdateDeltaUnchangedAndTornTransaction(t *testing.T) {
	dir := t.TempDir()
	makeLegacyBoard(t, dir, boardDBFixture())
	var mu sync.Mutex
	var stages []string
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{Observe: func(stage string) {
		mu.Lock()
		stages = append(stages, stage)
		mu.Unlock()
	}})
	walBefore := folderRead(t, filepath.Join(dir, boardDBName+"-wal"))
	if err := board.Update(func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if walAfter := folderRead(t, filepath.Join(dir, boardDBName+"-wal")); !bytes.Equal(walBefore, walAfter) {
		t.Fatal("unchanged update wrote WAL frames")
	}
	mu.Lock()
	gotStages := append([]string(nil), stages...)
	mu.Unlock()
	if slicesContains(gotStages, "transaction-begin") {
		t.Fatalf("unchanged update opened transaction: %v", gotStages)
	}
	if err := board.Update(func(state *State) error {
		state.EntrySeq++
		state.Topics[0].Entries = append(state.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", state.EntrySeq), Kind: EntryAgent, Text: "delta", At: "2026-11-19T01:03:00Z"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	var crashed = errors.New("before commit")
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{Fault: func(stage string) error {
		if stage == "transaction-before-commit" {
			return crashed
		}
		return nil
	}})
	before := reopened.State()
	if err := reopened.Update(func(state *State) error { state.Seq += 100; return nil }); !errors.Is(err, crashed) {
		t.Fatalf("fault = %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	last := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if got := last.State(); !reflect.DeepEqual(got, before) {
		t.Fatalf("torn transaction escaped\nwant %s\ngot  %s", folderJSON(before), folderJSON(got))
	}
}

func TestBoardDBRejectsEntryRewriteOrRemoval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*State)
	}{
		{name: "rewrite", mutate: func(state *State) { state.Topics[0].Entries[0].Text = "changed" }},
		{name: "rewrite-mutable", mutate: func(state *State) { state.Topics[0].MutableEntries()[0].Text = "changed" }},
		{name: "remove", mutate: func(state *State) { state.Topics[0].Entries = state.Topics[0].Entries[1:] }},
		{name: "move", mutate: func(state *State) {
			moved := state.Topics[0].Entries[1]
			state.Topics[0].Entries = state.Topics[0].Entries[:1]
			state.Topics = append(state.Topics, TopicDoc{Name: "other", Entries: []Entry{moved}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			makeLegacyBoard(t, dir, boardDBFixture())
			board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			if err := board.Update(func(state *State) error { tc.mutate(state); return nil }); err == nil || !strings.Contains(err.Error(), "append-only") {
				t.Fatalf("mutation accepted: %v", err)
			}
		})
	}
}

// nestedBoardFixture is boardDBFixture with nested reference payloads on the
// committed entries: a mockup on the e1 panel and inputs on the e2 log.
func nestedBoardFixture() *State {
	s := boardDBFixture()
	s.Topics[0].Entries[0].Mockup = &MockupMeta{Root: "index.html", SHA256: strings.Repeat("a", 64)}
	s.Topics[0].Entries[1].Inputs = json.RawMessage(`["in-a"]`)
	s.Topics[0].Entries[1].InputsFloor = "f1"
	return s
}

// boardView is a detached copy of everything a reader can observe.
type boardView struct {
	state    *State
	revision uint64
	lookup   map[string]EntryTarget
	display  map[string]Entry
}

func stateEntryIDs(s *State) []string {
	var ids []string
	for _, doc := range s.Topics {
		for _, e := range doc.Entries {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func cloneTargets(in map[string]EntryTarget) map[string]EntryTarget {
	out := make(map[string]EntryTarget, len(in))
	for id, target := range in {
		out[id] = EntryTarget{Topic: target.Topic, Entry: target.Entry.clone()}
	}
	return out
}

func projectionEntries(p *BoardDisplayProjection) map[string]Entry {
	out := map[string]Entry{}
	if p == nil {
		return out
	}
	for _, topic := range p.topics {
		for _, e := range topic.Entries {
			out[e.ID] = e.clone()
		}
	}
	return out
}

func captureBoardView(t *testing.T, board *BoardDB) boardView {
	t.Helper()
	snap, rev := board.Snapshot()
	if snap == nil {
		t.Fatal("nil snapshot")
	}
	p, _, _ := board.DisplayProjection()
	if p == nil {
		t.Fatal("nil display projection")
	}
	return boardView{state: snap, revision: rev, lookup: cloneTargets(board.LookupEntries(stateEntryIDs(snap))), display: projectionEntries(p)}
}

func assertBoardView(t *testing.T, label string, board *BoardDB, want boardView) {
	t.Helper()
	snap, rev := board.Snapshot()
	if !reflect.DeepEqual(snap, want.state) {
		t.Fatalf("%s: snapshot changed\nwant %s\ngot  %s", label, folderJSON(want.state), folderJSON(snap))
	}
	if rev != want.revision {
		t.Fatalf("%s: revision = %d, want %d", label, rev, want.revision)
	}
	if got := board.LookupEntries(stateEntryIDs(want.state)); !reflect.DeepEqual(got, want.lookup) {
		t.Fatalf("%s: lookup changed\nwant %+v\ngot  %+v", label, want.lookup, got)
	}
	p, _, _ := board.DisplayProjection()
	if got := projectionEntries(p); !reflect.DeepEqual(got, want.display) {
		t.Fatalf("%s: display projection changed\nwant %+v\ngot  %+v", label, want.display, got)
	}
}

func assertReopenedState(t *testing.T, dir string, board *BoardDB, want *State) {
	t.Helper()
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if got := reopened.State(); !reflect.DeepEqual(got, want) {
		t.Fatalf("reopened board diverged\nwant %s\ngot  %s", folderJSON(want), folderJSON(got))
	}
}

var boardUpdateModes = []struct {
	name string
	run  func(*BoardDB, func(*State) error) error
}{
	{name: "Update", run: func(b *BoardDB, fn func(*State) error) error { return b.Update(fn) }},
	{name: "UpdateWithBundles", run: func(b *BoardDB, fn func(*State) error) error {
		return b.UpdateWithBundles(func(s *State) ([]MockupBundle, error) { return nil, fn(s) })
	}},
}

// Unrestricted callbacks rewrite committed entries directly and through
// nested payloads; append-only validation or the callback error must reject
// them without touching any reader-visible copy.
func TestBoardDBUnrestrictedUpdateIsolation(t *testing.T) {
	errCallback := errors.New("callback failed")
	for _, mode := range boardUpdateModes {
		for _, tc := range []struct {
			name    string
			mutate  func(*State)
			fail    bool
			wantErr string
		}{
			{name: "text", mutate: func(s *State) { s.Topics[0].Entries[0].Text = "changed" }, wantErr: "append-only"},
			{name: "inputs-bytes", mutate: func(s *State) { s.Topics[0].Entries[1].Inputs[0] = 'X' }, wantErr: "append-only"},
			{name: "mockup-pointer", mutate: func(s *State) { s.Topics[0].Entries[0].Mockup.Root = "mut" }, wantErr: "append-only"},
			{name: "callback-error", fail: true, mutate: func(s *State) {
				s.Topics[0].Entries[0].Text = "changed"
				s.Topics[0].Entries[1].Inputs[0] = 'X'
				s.Topics[0].Entries[0].Mockup.Root = "mut"
				s.Topics[0].Entries[1].Text = "changed"
				s.EntrySeq++
				s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryAgent, Text: "lost"})
			}},
		} {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				makeLegacyBoard(t, dir, nestedBoardFixture())
				board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
				want := captureBoardView(t, board)
				err := mode.run(board, func(s *State) error {
					tc.mutate(s)
					if tc.fail {
						return errCallback
					}
					return nil
				})
				switch {
				case tc.fail && !errors.Is(err, errCallback):
					t.Fatalf("err = %v, want callback error", err)
				case !tc.fail && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				assertBoardView(t, "after rejected update", board, want)
				assertReopenedState(t, dir, board, want.state)
			})
		}
	}
}

// A callback's working copy, retained and mutated after Update returns, must
// never reach the committed board, whether the update was a no-op or a commit.
func TestBoardDBUpdateRetainedWorkIsolation(t *testing.T) {
	for _, mode := range boardUpdateModes {
		for _, commit := range []bool{false, true} {
			name := mode.name + "/noop"
			if commit {
				name = mode.name + "/commit"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				makeLegacyBoard(t, dir, nestedBoardFixture())
				board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
				revBefore := board.Revision()
				var kept *State
				if err := mode.run(board, func(s *State) error {
					kept = s
					if commit {
						s.EntrySeq++
						s.Topics[0].Entries = append(s.Topics[0].Entries, Entry{
							ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: EntryAgent, Text: "appended",
							At: "2026-11-19T01:03:00Z", Inputs: json.RawMessage(`["in-b"]`),
						})
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				want := captureBoardView(t, board)
				if commit == (want.revision == revBefore) {
					t.Fatalf("revision %d -> %d with commit %v", revBefore, want.revision, commit)
				}
				entries := kept.Topics[0].Entries
				inputs := entries[1].Inputs
				mockup := entries[0].Mockup
				entries[0].Text = "retained"
				inputs[0] = 'X'
				mockup.Root = "mut"
				if commit {
					entries[len(entries)-1].Inputs[0] = 'Y'
					entries[len(entries)-1].Text = "retained-new"
				}
				kept.Topics[0].Entries = entries[:1]
				kept.Topics = nil
				kept.EntrySeq = 999
				assertBoardView(t, "after retained mutation", board, want)
				assertReopenedState(t, dir, board, want.state)
			})
		}
	}
}

func TestBoardDBUpdateNoopKeepsRevision(t *testing.T) {
	for _, mode := range boardUpdateModes {
		t.Run(mode.name, func(t *testing.T) {
			dir := t.TempDir()
			makeLegacyBoard(t, dir, nestedBoardFixture())
			board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			want := captureBoardView(t, board)
			if err := mode.run(board, func(*State) error { return nil }); err != nil {
				t.Fatal(err)
			}
			assertBoardView(t, "after no-op", board, want)
		})
	}
}

var applyTestNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

// stampTestInputs is a deterministic afterApply that records the context it
// was given on every fresh entry.
func stampTestInputs(ctx ApplyInputContext, fresh []Entry) error {
	for k := range fresh {
		payload, err := json.Marshal([]string{fmt.Sprintf("seq=%d", ctx.Seq), fmt.Sprintf("prior=%v/%d/%s", ctx.PriorHasInputs, len(ctx.PriorInputs), ctx.PriorFloor), fresh[k].ID})
		if err != nil {
			return err
		}
		fresh[k].Inputs = payload
		fresh[k].InputsFloor = "stamp-" + fresh[k].ID
	}
	return nil
}

// referenceApply runs package Apply on a detached copy and stamps its fresh
// entries the way BoardDB.Apply hands them to afterApply.
func referenceApply(t *testing.T, base *State, commands string, stamp func(ApplyInputContext, []Entry) error) (*State, Outcome) {
	t.Helper()
	ref := base.clone()
	before := ref.EntrySeq
	ctx := ApplyInputContext{}
	for _, doc := range base.Topics {
		for _, e := range doc.Entries {
			if e.Inputs != nil {
				ctx.PriorHasInputs = true
				ctx.PriorInputs = append(ctx.PriorInputs, string(e.Inputs))
			}
			if e.InputsFloor > ctx.PriorFloor {
				ctx.PriorFloor = e.InputsFloor
			}
		}
	}
	out, problems := Apply(ref, commands, Env{Now: applyTestNow})
	if len(problems) > 0 {
		t.Fatalf("reference apply problems: %v", problems)
	}
	ctx.Seq = ref.Seq
	if stamp != nil {
		var fresh []*Entry
		for ti := range ref.Topics {
			for ei := range ref.Topics[ti].Entries {
				if folderNumber(ref.Topics[ti].Entries[ei].ID, "e") > before {
					fresh = append(fresh, &ref.Topics[ti].Entries[ei])
				}
			}
		}
		slices.SortFunc(fresh, func(a, c *Entry) int { return folderNumber(a.ID, "e") - folderNumber(c.ID, "e") })
		copies := make([]Entry, len(fresh))
		for k, e := range fresh {
			copies[k] = *e
		}
		if err := stamp(ctx, copies); err != nil {
			t.Fatal(err)
		}
		for k, e := range fresh {
			*e = copies[k]
		}
	}
	return ref, out
}

func assertTopicsEqual(t *testing.T, label string, got, want *State) {
	t.Helper()
	if !reflect.DeepEqual(got.Topics, want.Topics) || !reflect.DeepEqual(got.Items, want.Items) || got.EntrySeq != want.EntrySeq || got.Seq != want.Seq {
		t.Fatalf("%s: board diverged from reference\nwant %s\ngot  %s", label, folderJSON(want), folderJSON(got))
	}
}

func TestBoardDBApplyAcceptsAndStamps(t *testing.T) {
	dir := t.TempDir()
	makeLegacyBoard(t, dir, nestedBoardFixture())
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	before := board.State()
	revBefore := board.Revision()
	commands := `<wb:topic name="work"><wb:log>first</wb:log></wb:topic><wb:topic name="fresh"><wb:log>second</wb:log></wb:topic>`
	want, wantOut := referenceApply(t, before, commands, stampTestInputs)

	var gotCtx ApplyInputContext
	var kept []Entry
	var keptInputs []json.RawMessage
	out, problems, committed, err := board.Apply(commands, Env{Now: applyTestNow}, func(ctx ApplyInputContext, fresh []Entry) error {
		gotCtx = ctx
		if err := stampTestInputs(ctx, fresh); err != nil {
			return err
		}
		kept = fresh
		for _, e := range fresh {
			keptInputs = append(keptInputs, e.Inputs)
		}
		return nil
	})
	if err != nil || !committed || len(problems) > 0 {
		t.Fatalf("Apply = committed %v, problems %v, err %v", committed, problems, err)
	}
	if out.Accepted != wantOut.Accepted || out.Accepted == 0 {
		t.Fatalf("accepted = %d, want %d", out.Accepted, wantOut.Accepted)
	}
	if gotCtx.Seq != want.Seq || !gotCtx.PriorHasInputs || !reflect.DeepEqual(gotCtx.PriorInputs, []string{`["in-a"]`}) || gotCtx.PriorFloor != "f1" {
		t.Fatalf("afterApply context = %+v", gotCtx)
	}
	if len(kept) < 2 || folderNumber(kept[0].ID, "e") != before.EntrySeq+1 {
		t.Fatalf("fresh entries = %+v", kept)
	}
	for k := 1; k < len(kept); k++ {
		if folderNumber(kept[k].ID, "e") <= folderNumber(kept[k-1].ID, "e") {
			t.Fatalf("fresh entries out of ID order: %s before %s", kept[k-1].ID, kept[k].ID)
		}
	}
	if board.Revision() == revBefore {
		t.Fatal("accepted Apply did not advance the revision")
	}
	got := board.State()
	assertTopicsEqual(t, "after Apply", got, want)
	view := captureBoardView(t, board)

	// The fresh slice and its payload bytes stay the caller's.
	kept[0].Text = "mutated"
	kept[1].ID = "e999"
	keptInputs[0][0] = 'X'
	assertBoardView(t, "after fresh mutation", board, view)

	// Nothing committed aliases the afterApply copies.
	for _, doc := range got.Topics {
		committed, _ := lockedTopicEntries(board, doc.Name)
		for i := range committed {
			for _, held := range keptInputs {
				if len(committed[i].Inputs) > 0 && unsafe.SliceData(committed[i].Inputs) == unsafe.SliceData(held) {
					t.Fatalf("committed entry %s aliases afterApply bytes", committed[i].ID)
				}
			}
		}
	}
	assertReopenedState(t, dir, board, view.state)
}

func TestBoardDBApplyRefusalCommitsNothing(t *testing.T) {
	for _, tc := range []struct {
		name          string
		commands      string
		unpartitioned bool
	}{
		{name: "zero-accepted", commands: `<wb:patch id="999" status="open"/>`},
		{name: "unpartitioned", commands: `<wb:topic name="work"><wb:log>x</wb:log></wb:topic><wb:topic name="work"><wb:log>y`, unpartitioned: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			makeLegacyBoard(t, dir, nestedBoardFixture())
			board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			want := captureBoardView(t, board)
			called := false
			out, problems, committed, err := board.Apply(tc.commands, Env{Now: applyTestNow}, func(ApplyInputContext, []Entry) error {
				called = true
				return nil
			})
			if err != nil || committed || len(problems) == 0 || called {
				t.Fatalf("refused Apply = committed %v problems %v err %v afterApply %v", committed, problems, err, called)
			}
			if tc.unpartitioned != out.Unpartitioned || (!out.Unpartitioned && out.Accepted != 0) {
				t.Fatalf("outcome = unpartitioned %v accepted %d", out.Unpartitioned, out.Accepted)
			}
			assertBoardView(t, "after refusal", board, want)
		})
	}
}

func TestBoardDBApplyAfterApplyRejections(t *testing.T) {
	errStamp := errors.New("stamp failed")
	for _, tc := range []struct {
		name    string
		after   func(ApplyInputContext, []Entry) error
		wantErr func(error) bool
	}{
		{name: "error", after: func(ctx ApplyInputContext, fresh []Entry) error {
			_ = stampTestInputs(ctx, fresh)
			return errStamp
		}, wantErr: func(err error) bool { return errors.Is(err, errStamp) }},
		{name: "id-tamper", after: func(ctx ApplyInputContext, fresh []Entry) error {
			fresh[0].ID = "e1"
			return nil
		}, wantErr: func(err error) bool { return err != nil && strings.Contains(err.Error(), "e1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			makeLegacyBoard(t, dir, nestedBoardFixture())
			board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
			want := captureBoardView(t, board)
			_, _, committed, err := board.Apply(`<wb:topic name="work"><wb:log>first</wb:log></wb:topic>`, Env{Now: applyTestNow}, tc.after)
			if committed || !tc.wantErr(err) {
				t.Fatalf("Apply = committed %v err %v", committed, err)
			}
			assertBoardView(t, "after rejected afterApply", board, want)
			assertReopenedState(t, dir, board, want.state)
		})
	}
}

// One batch with a waiting state, a panel reply and input stamping on a long
// topic matches the package Apply reference and leaves every prior entry's
// payload shared: no step re-copies the whole topic.
func TestBoardDBApplyLongTopicSharesPriorEntries(t *testing.T) {
	const n = 500
	state := &State{Seq: 5, PanelCounter: 1, Labels: map[string]string{"work": "Work"}}
	work := TopicDoc{Name: "work", Body: "body"}
	work.Entries = append(work.Entries, Entry{ID: "e1", Kind: EntryPanel, PanelID: "p1", PanelName: "status", Recap: "r", Text: "<p>panel</p>", At: "2026-11-19T01:02:03Z"})
	for i := 2; i <= n; i++ {
		work.Entries = append(work.Entries, Entry{ID: fmt.Sprintf("e%d", i), Kind: EntryAgent, Text: fmt.Sprintf("log %d", i), At: "2026-11-19T01:02:04Z", Inputs: json.RawMessage(fmt.Sprintf(`["in-%d"]`, i))})
	}
	state.Topics = []TopicDoc{work, {Name: "other", Entries: []Entry{{ID: fmt.Sprintf("e%d", n+1), Kind: EntryAgent, Text: "other", At: "2026-11-19T01:02:05Z"}}}}
	state.EntrySeq = n + 1
	dir := t.TempDir()
	makeLegacyBoard(t, dir, state)
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	before := board.State()
	commands := `<wb:topic name="work"><wb:state value="waiting" on="topic:other"/><wb:reply panel="status">reply</wb:reply><wb:log>x</wb:log></wb:topic>`
	want, _ := referenceApply(t, before, commands, stampTestInputs)

	prior, priorLen := lockedTopicEntries(board, "work")
	priorInputs := make([]*byte, priorLen)
	for i, e := range prior[:priorLen] {
		priorInputs[i] = unsafe.SliceData(e.Inputs)
	}

	_, problems, committed, err := board.Apply(commands, Env{Now: applyTestNow}, stampTestInputs)
	if err != nil || !committed || len(problems) > 0 {
		t.Fatalf("Apply = committed %v problems %v err %v", committed, problems, err)
	}
	got := board.State()
	assertTopicsEqual(t, "long-topic Apply", got, want)
	var entries []Entry
	for _, doc := range got.Topics {
		if doc.Name == "work" {
			entries = doc.Entries
		}
	}
	if len(entries) != priorLen+3 {
		t.Fatalf("work entries = %d, want %d", len(entries), priorLen+3)
	}
	var waiting, reply bool
	for _, e := range entries[priorLen:] {
		if e.TopicState != nil && e.WaitingOn != nil {
			waiting = true
		}
		if e.ForPanel == "p1" && e.ForEntry == "e1" {
			reply = true
		}
		if !strings.HasPrefix(e.InputsFloor, "stamp-") {
			t.Fatalf("fresh entry %s not stamped: %+v", e.ID, e)
		}
	}
	if !waiting || !reply {
		t.Fatalf("fresh entries missing waiting state (%v) or reply pairing (%v): %s", waiting, reply, folderJSON(entries[priorLen:]))
	}

	committedEntries, _ := lockedTopicEntries(board, "work")
	for i := 0; i < priorLen; i++ {
		if priorInputs[i] != nil && unsafe.SliceData(committedEntries[i].Inputs) != priorInputs[i] {
			t.Fatalf("prior entry %s payload was re-copied", committedEntries[i].ID)
		}
	}
	if len(prior) != priorLen {
		t.Fatalf("previous board grew to %d entries", len(prior))
	}
	if unsafe.SliceData(prior) == unsafe.SliceData(committedEntries) {
		t.Fatal("batch appended into the previous board's backing array")
	}
}

// lockedTopicEntries returns the committed board's own entries slice for a
// topic (not a copy) and its length, releasing the lock before any assertion.
func lockedTopicEntries(board *BoardDB, name string) ([]Entry, int) {
	board.mu.Lock()
	defer board.mu.Unlock()
	for _, doc := range board.state.Topics {
		if doc.Name == name {
			return doc.Entries, len(doc.Entries)
		}
	}
	return nil, 0
}

func TestBoardDBAdoptionPrefersHistoryDirectoryAndReceiptsDoNotRegress(t *testing.T) {
	dir := t.TempDir()
	fixture := boardDBFixture()
	fixture.ClosedTopics = []string{"destination"}
	makeLegacyBoard(t, dir, fixture)
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{})
	sourceDir := board.topicDirs["work"]
	staleDir := board.topicDirs["destination"]
	if sourceDir == "" || staleDir == "" || sourceDir == staleDir {
		t.Fatalf("fixture mappings = %#v", board.topicDirs)
	}
	if err := board.Update(func(state *State) error {
		state.Topics[0].Name = "destination"
		state.Items[0].Topic = "destination"
		state.ClosedTopics = nil
		delete(state.Labels, "work")
		state.Labels["destination"] = "Work"
		state.MetadataRevision = 8
		state.StaleNudgeRevision = "receipt-8"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := board.topicDirs["destination"]; got != sourceDir {
		t.Fatalf("adoption used %q, want history dir %q (stale %q)", got, sourceDir, staleDir)
	}
	if err := board.Update(func(state *State) error {
		state.MetadataRevision = 1
		state.StaleNudgeRevision = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := board.State()
	if got.MetadataRevision != 8 || got.StaleNudgeRevision != "receipt-8" {
		t.Fatalf("receipt regressed: %s", folderJSON(got))
	}
	if err := board.Update(func(state *State) error { state.Seq++; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := board.Close(); err != nil {
		t.Fatal(err)
	}
	board = openTestBoardDB(t, dir, nil, BoardDBOptions{})
	if err := board.Update(func(state *State) error {
		state.MetadataRevision = 9
		state.StaleNudgeRevision = "receipt-9"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := board.db.QueryRow(`SELECT count(*) FROM revision_receipts WHERE metadata_revision IN (8,9)`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("receipts did not alternate across ordinary update/reopen: count=%d, %v", count, err)
	}
}

func TestBoardDBLoadFloorNeverRegresses(t *testing.T) {
	originalNow := archiveLoadNow
	archiveLoadNow = func() time.Time { return time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { archiveLoadNow = originalNow })
	dir := t.TempDir()
	fixture := boardDBFixture()
	fixture.LoadedAt = "2026-11-21T12:00:00.000Z"
	makeLegacyBoard(t, dir, fixture)
	board := openTestBoardDB(t, dir, nil, BoardDBOptions{})

	loadDir := t.TempDir()
	makeLegacyBoard(t, loadDir, boardDBFixture())
	archive, err := (FolderStore{Dir: loadDir}).ExportArchive()
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "board.zip")
	if err := os.WriteFile(zipPath, archive, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := board.LoadArchive(zipPath, time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if got := board.State().LoadedAt; got != "2026-11-21T12:00:00.001Z" {
		t.Fatalf("LoadedAt regressed: %q", got)
	}
}
