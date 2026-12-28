package wsinbox

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// stagedBoard stands in for the board: it applies desired states and fails the
// topics named in fail with that reason.
type stagedBoard struct {
	on    map[string]bool
	fail  map[string]string
	calls []string // "<id second> <topic>=<on>" for every action it was handed
}

func (b *stagedBoard) apply(d StagedDelivery) []StagedActionFailure {
	var failures []StagedActionFailure
	for _, a := range d.Actions {
		b.calls = append(b.calls, fmt.Sprintf("%s %s=%v", d.EntryID[14:15], a.Topic, *a.On))
		if reason := b.fail[a.Topic]; reason != "" {
			failures = append(failures, StagedActionFailure{EntryID: d.EntryID, Topic: a.Topic, On: *a.On, Reason: reason, Retrying: reason == "store" && !*a.On})
			continue
		}
		b.on[a.Topic] = *a.On
	}
	return failures
}

type stagedFixture struct {
	*testing.T
	dir   string
	board stagedBoard
}

func newStagedFixture(t *testing.T) *stagedFixture {
	return &stagedFixture{T: t, dir: Dir(t.TempDir()), board: stagedBoard{on: map[string]bool{}, fail: map[string]string{}}}
}

// stagedID is the ID of an entry sent at second n, for n below 10.
func stagedID(n int) string { return fmt.Sprintf("20261228T00000%d.000000000Z-0000000%d", n, n) }

func stagedRecord(n int, actions ...StagedAction) Record {
	return Record{Name: stagedID(n) + ".json", Entry: Entry{Parts: []string{"go"}, StagedActions: actions}}
}

func (f *stagedFixture) prepare(n int, actions ...StagedAction) {
	f.Helper()
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		f.Fatal(err)
	}
	if err := PrepareStagedActions(f.dir, []Record{stagedRecord(n, actions...)}); err != nil {
		f.Fatal(err)
	}
}

func (f *stagedFixture) accept(n int, actions ...StagedAction) {
	f.Helper()
	f.prepare(n, actions...)
	if err := AcceptStagedActions(f.dir, []string{stagedID(n)}); err != nil {
		f.Fatal(err)
	}
}

// replay runs one replay and checks which actions reached the board.
func (f *stagedFixture) replay(calls ...string) {
	f.Helper()
	f.board.calls = nil
	if err := ReplayStagedActions(f.dir, f.board.apply); err != nil {
		f.Fatal(err)
	}
	if !slices.Equal(f.board.calls, calls) {
		f.Fatalf("replay handed over %q, want %q", f.board.calls, calls)
	}
}

func (f *stagedFixture) wantOn(want map[string]bool) {
	f.Helper()
	if !maps.Equal(f.board.on, want) {
		f.Fatalf("board = %v, want %v", f.board.on, want)
	}
}

func (f *stagedFixture) wantWaiting(want bool) {
	f.Helper()
	if got := HasStagedActions(f.dir); got != want {
		f.Fatalf("HasStagedActions = %v, want %v", got, want)
	}
}

func (f *stagedFixture) acceptedPath(n int) string {
	return filepath.Join(stagedAcceptedDir(f.dir), stagedID(n)+".json")
}

func on(topic string) StagedAction  { return rubberStamp(topic, true, "t") }
func off(topic string) StagedAction { return rubberStamp(topic, false, "t") }

func TestStagedActionJournalAppliesOnlyAccepted(t *testing.T) {
	f := newStagedFixture(t)
	sent, _, err := Send(f.dir, Entry{Parts: []string{"approve it"}, StagedActions: []StagedAction{on("A")}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Steer(f.dir, sent); err != nil {
		t.Fatal(err)
	}
	records, err := Drain(f.dir)
	if err != nil || len(records) != 1 || records[0].Name == sent {
		t.Fatalf("drained %+v, %v", records, err)
	}
	id := records[0].ID()
	f.replay()

	// Claimed is not delivered.
	if err := PrepareStagedActions(f.dir, records); err != nil {
		t.Fatal(err)
	}
	f.wantWaiting(false)
	f.replay()
	if ids, err := PreparedStagedActionIDs(f.dir); err != nil || !slices.Equal(ids, []string{id}) {
		t.Fatalf("prepared %q, %v", ids, err)
	}

	for range 2 {
		if err := AcceptStagedActions(f.dir, []string{id, stagedID(9)}); err != nil {
			t.Fatal(err)
		}
	}
	f.wantWaiting(true)
	if ids, err := PreparedStagedActionIDs(f.dir); err != nil || len(ids) != 0 {
		t.Fatalf("prepared after accept %q, %v", ids, err)
	}
	var got []StagedDelivery
	if err := ReplayStagedActions(f.dir, func(d StagedDelivery) []StagedActionFailure {
		got = append(got, d)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := StagedDelivery{EntryID: id, Actions: []StagedAction{on("A")}, Quote: "approve it"}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("applied %+v, want %+v", got, want)
	}
	f.wantWaiting(false)
	f.replay()
}

func TestStagedActionJournalDiscard(t *testing.T) {
	f := newStagedFixture(t)
	discard := func(n int) {
		t.Helper()
		for range 2 {
			if err := DiscardStagedActions(f.dir, []string{stagedID(n)}); err != nil {
				t.Fatal(err)
			}
		}
		if err := AcceptStagedActions(f.dir, []string{stagedID(n)}); err != nil {
			t.Fatal(err)
		}
	}
	f.prepare(1, on("A"))
	f.prepare(2, off("A"))
	discard(1)
	discard(2)
	f.replay()

	// Neither a prepared nor a dropped ON displaces the accepted OFF.
	f.board.on["A"] = true
	f.board.fail["A"] = "store"
	f.accept(3, off("A"))
	f.replay("3 A=false")
	f.prepare(4, on("A"))
	f.replay("3 A=false")
	discard(4)
	f.wantWaiting(true)
	f.board.fail = nil
	f.replay("3 A=false")
	f.wantOn(map[string]bool{"A": false})

	// An accepted marker is past discarding.
	f.accept(5, on("A"))
	if err := DiscardStagedActions(f.dir, []string{stagedID(5)}); err != nil {
		t.Fatal(err)
	}
	f.replay("5 A=true")
}

func TestStagedActionJournalAcceptDiscardRace(t *testing.T) {
	for i := range 100 {
		f := newStagedFixture(t)
		f.prepare(1, off("A"))
		var wg sync.WaitGroup
		var errs [2]error
		start := make(chan struct{})
		for c, call := range []func(string, []string) error{AcceptStagedActions, DiscardStagedActions} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[c] = call(f.dir, []string{stagedID(1)})
			}()
		}
		close(start)
		wg.Wait()
		if err := errors.Join(errs[:]...); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if ids, err := PreparedStagedActionIDs(f.dir); err != nil || len(ids) != 0 {
			t.Fatalf("run %d: still prepared %q, %v", i, ids, err)
		}
		// An accept that won left a whole marker.
		var want []string
		if HasStagedActions(f.dir) {
			want = []string{"1 A=false"}
		}
		f.replay(want...)
	}
}

func TestStagedActionJournalEntryOrder(t *testing.T) {
	f := newStagedFixture(t)
	// Accepted out of order, applied in entry order; the ON an OFF overtook
	// never reaches the board.
	f.accept(3, on("B"), off("C"))
	f.accept(2, off("A"), on("C"))
	f.accept(1, on("A"), off("B"))
	f.replay("1 B=false", "2 A=false", "3 B=true", "3 C=false")
	f.wantOn(map[string]bool{"A": false, "B": true, "C": false})
	f.replay()
}

func TestStagedActionJournalSupersedesWaitingOff(t *testing.T) {
	for name, tc := range map[string]struct {
		next   StagedAction
		reason string // of the newer action
		retry  []string
		on     bool // after the store recovered
	}{
		"applied ON":         {on("A"), "", nil, true},
		"ON store error":     {on("A"), "store", []string{"1 A=false"}, false},
		"ON refused":         {on("A"), "stale", []string{"1 A=false"}, false},
		"applied OFF":        {off("A"), "", nil, false},
		"OFF waiting too":    {off("A"), "store", []string{"2 A=false"}, false},
		"OFF refused":        {off("A"), "stale", []string{"1 A=false"}, false},
		"other topic":        {on("B"), "", []string{"1 A=false"}, false},
		"other topic failed": {on("B"), "store", []string{"1 A=false"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStagedFixture(t)
			f.board.on["A"] = true
			f.accept(1, off("A"))
			f.board.fail["A"] = "store"
			f.replay("1 A=false")
			f.wantWaiting(true)

			f.accept(2, tc.next)
			if err := ReplayStagedActions(f.dir, func(d StagedDelivery) []StagedActionFailure {
				f.board.fail = map[string]string{"A": "store"}
				if d.EntryID == stagedID(2) {
					f.board.fail = map[string]string{tc.next.Topic: tc.reason}
				}
				return f.board.apply(d)
			}); err != nil {
				t.Fatal(err)
			}
			f.board.fail = nil
			f.wantWaiting(len(tc.retry) > 0)
			f.replay(tc.retry...)
			if f.board.on["A"] != tc.on {
				t.Fatalf("A = %v, want %v", f.board.on["A"], tc.on)
			}
			f.replay()
		})
	}
}

func TestStagedActionJournalKeepsOnlyRetryingOffs(t *testing.T) {
	f := newStagedFixture(t)
	f.board.on = map[string]bool{"A": true, "B": true}
	f.board.fail = map[string]string{"A": "store", "B": "store", "C": "store", "D": "closed", "E": "closed"}
	f.accept(1, off("A"), off("B"), on("C"), on("D"), off("E"), on("F"))
	f.replay("1 A=false", "1 B=false", "1 C=true", "1 D=true", "1 E=false", "1 F=true")

	// Unchanged retries write nothing.
	replaced := wsstate.FileIOCounters()["file_io_atomic_replace"]
	f.replay("1 A=false", "1 B=false")
	f.replay("1 A=false", "1 B=false")
	if got := wsstate.FileIOCounters()["file_io_atomic_replace"] - replaced; got != 0 {
		t.Fatalf("a repeated retry wrote %d files", got)
	}

	// A newer ON takes over one topic of the marker, the other keeps waiting.
	delete(f.board.fail, "A")
	f.accept(2, on("A"))
	f.board.fail["A"] = ""
	f.replay("1 A=false", "1 B=false", "2 A=true")
	f.replay("1 B=false")
	f.board.fail = nil
	f.replay("1 B=false")
	f.replay()
	f.wantOn(map[string]bool{"A": true, "B": false, "F": true})
}

func TestStagedActionJournalLateDelivery(t *testing.T) {
	f := newStagedFixture(t)
	f.prepare(1, on("A"), on("B"))
	f.accept(3, off("A"))
	f.replay("3 A=false")

	// The older send is delivered after the OFF settled.
	if err := AcceptStagedActions(f.dir, []string{stagedID(1)}); err != nil {
		t.Fatal(err)
	}
	f.replay("1 B=true")
	f.wantOn(map[string]bool{"A": false, "B": true})

	// Preparing and accepting an entry again brings back nothing either.
	f.accept(1, on("A"))
	f.replay()

	// A newer ON grants again, and a late OFF still revokes.
	f.accept(4, on("A"))
	f.replay("4 A=true")
	f.accept(2, off("A"))
	f.replay("2 A=false")
	f.wantOn(map[string]bool{"A": false, "B": true})
}

func TestStagedActionJournalPrepareKeepsReducedMarker(t *testing.T) {
	f := newStagedFixture(t)
	f.board.fail["A"] = "store"
	f.accept(1, off("A"), on("B"))
	f.replay("1 A=false", "1 B=true")
	f.accept(1, off("A"), on("B"))
	f.replay("1 A=false")
}

func TestStagedActionJournalFenceIsBounded(t *testing.T) {
	var fence stagedFence
	id := func(n int) string { return fmt.Sprintf("%04d", n) }
	for n := range maxStagedFences + 2 {
		if !fence.raise(fmt.Sprint(n), id(n+1)) {
			t.Fatalf("fence %d not raised", n)
		}
	}
	if len(fence.Off) != maxStagedFences || fence.Floor != id(2) {
		t.Fatalf("%d fences, floor %q", len(fence.Off), fence.Floor)
	}
	if !fence.refuses(on("dropped"), id(1)) || fence.refuses(on("dropped"), id(3)) || fence.refuses(off("dropped"), id(1)) {
		t.Fatal("the floor must refuse exactly the older ONs")
	}
}

// blockPath puts a non-empty directory where the journal wants a file, so
// neither removing nor replacing that file can succeed on any host.
func blockPath(t *testing.T, path string) (restore func()) {
	t.Helper()
	raw, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		t.Fatal(err)
	}
	if err := errors.Join(os.RemoveAll(path), os.MkdirAll(filepath.Join(path, "x"), 0o700)); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		err := os.RemoveAll(path)
		if err == nil && !missing {
			err = os.WriteFile(path, raw, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		InvalidateNames()
	}
}

func TestStagedActionJournalFileErrorsFailClosed(t *testing.T) {
	// replayBlocked makes entry 1's marker unwritable once it was applied.
	replayBlocked := func(f *stagedFixture, calls ...string) (restore func()) {
		f.Helper()
		f.board.calls = nil
		err := ReplayStagedActions(f.dir, func(d StagedDelivery) []StagedActionFailure {
			if d.EntryID == stagedID(1) {
				restore = blockPath(f.T, f.acceptedPath(1))
			}
			return f.board.apply(d)
		})
		if err == nil || !slices.Equal(f.board.calls, calls) {
			f.Fatalf("err %v, handed over %q, want %q", err, f.board.calls, calls)
		}
		return restore
	}

	t.Run("removal", func(t *testing.T) {
		f := newStagedFixture(t)
		f.accept(1, off("A"))
		f.accept(2, on("A"))
		f.accept(3, off("B"))
		// The ON must not settle ahead of the OFF it follows; the OFF of
		// another topic is not delayed.
		restore := replayBlocked(f, "1 A=false", "3 B=false")
		f.wantOn(map[string]bool{"A": false, "B": false})
		restore()
		f.replay("1 A=false", "2 A=true", "3 B=false")
		f.wantOn(map[string]bool{"A": true, "B": false})
		f.replay()
	})

	t.Run("rewrite", func(t *testing.T) {
		f := newStagedFixture(t)
		f.board.fail["A"] = "store"
		f.accept(1, off("A"), on("B"))
		restore := replayBlocked(f, "1 A=false", "1 B=true")
		restore()
		f.replay("1 A=false", "1 B=true")
		f.replay("1 A=false")
	})

	t.Run("fence", func(t *testing.T) {
		f := newStagedFixture(t)
		f.accept(1, off("A"))
		f.accept(2, on("B"))
		restore := blockPath(t, stagedFencePath(f.dir))
		for range 2 {
			f.board.calls = nil
			if err := ReplayStagedActions(f.dir, f.board.apply); err == nil || !slices.Equal(f.board.calls, []string{"1 A=false"}) {
				t.Fatalf("err %v, handed over %q", err, f.board.calls)
			}
		}
		restore()
		f.replay("1 A=false", "2 B=true")
		f.replay()
	})
}

func TestStagedActionJournalRejectsForeignFailure(t *testing.T) {
	for name, bad := range map[string]StagedActionFailure{
		"entry": {EntryID: stagedID(9), Topic: "A", Reason: "store", Retrying: true},
		"topic": {EntryID: stagedID(1), Topic: "Z", Reason: "store", Retrying: true},
		"state": {EntryID: stagedID(1), Topic: "A", On: true, Reason: "store"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStagedFixture(t)
			f.accept(1, off("A"))
			f.accept(2, on("B"))
			calls := 0
			if err := ReplayStagedActions(f.dir, func(StagedDelivery) []StagedActionFailure {
				calls++
				return []StagedActionFailure{bad}
			}); err == nil || calls != 1 {
				t.Fatalf("err %v after %d calls", err, calls)
			}
			f.replay("1 A=false", "2 B=true")
		})
	}
}

func TestStagedActionJournalCrashRemnants(t *testing.T) {
	f := newStagedFixture(t)
	f.accept(1, on("A"))
	f.accept(2, off("B"))
	f.prepare(5, on("C"))
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		InvalidateNames()
	}
	temp := filepath.Join(stagedPreparedDir(f.dir), ".tmp-123")
	write(temp, `{"entryId":`)
	write(filepath.Join(stagedAcceptedDir(f.dir), "notes.txt"), "stray")
	write(f.acceptedPath(3), `{"entryId":`)
	// A newer binary's action is dropped, the OFF beside it is not. The file
	// name decides the entry.
	write(f.acceptedPath(4), `{"entryId":"../../x","actions":[{"kind":"later","topic":"D"},{"kind":"topic_rubber_stamp","topic":"D","on":false},{"kind":"topic_rubber_stamp","topic":"E"}]}`)

	if ids, err := PreparedStagedActionIDs(f.dir); err != nil || !slices.Equal(ids, []string{stagedID(5)}) {
		t.Fatalf("prepared %q, %v", ids, err)
	}
	if _, err := os.Stat(temp); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file remains: %v", err)
	}
	// The unreadable marker may have revoked A, so the older ON is refused.
	f.board.fail["D"] = "store"
	f.replay("2 B=false", "4 D=false")
	f.replay("4 D=false")
	f.board.fail = nil
	f.replay("4 D=false")
	f.wantWaiting(false)

	// A fence that does not parse refuses all but the newest entry.
	write(stagedFencePath(f.dir), "{")
	f.accept(6, on("A"))
	f.accept(7, on("B"))
	f.replay("7 B=true")
	f.accept(8, on("A"))
	f.replay("8 A=true")
}

func TestStagedActionJournalValidation(t *testing.T) {
	f := newStagedFixture(t)
	f.prepare(1, off("A"))
	bad := []string{"", "..", "../" + stagedID(1), stagedID(1) + ".json", "accepted/" + stagedID(1), "off-fence"}
	for name, call := range map[string]func(string, []string) error{"accept": AcceptStagedActions, "discard": DiscardStagedActions} {
		for _, id := range bad {
			if err := call(f.dir, []string{id}); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s %q: %v", name, id, err)
			}
		}
	}
	for _, name := range []string{"", "../" + stagedID(2) + ".json", stagedID(2), stagedID(2) + ".json.json"} {
		if err := PrepareStagedActions(f.dir, []Record{{Name: name, Entry: Entry{StagedActions: []StagedAction{on("A")}}}}); !errors.Is(err, ErrInvalid) {
			t.Errorf("prepare %q: %v", name, err)
		}
	}
	unknown, missing := on("A"), on("A")
	unknown.Kind, missing.On = "later", nil
	for name, actions := range map[string][]StagedAction{
		"unknown kind": {unknown},
		"no state":     {missing},
		"long topic":   {on(strings.Repeat("x", maxTopicLen+1))},
		"too many":     slices.Repeat([]StagedAction{on("A")}, maxTopics+1),
	} {
		if err := PrepareStagedActions(f.dir, []Record{stagedRecord(2, actions...)}); !errors.Is(err, ErrInvalid) {
			t.Errorf("prepare with %s: %v", name, err)
		}
	}
	if ids, err := PreparedStagedActionIDs(f.dir); err != nil || !slices.Equal(ids, []string{stagedID(1)}) {
		t.Fatalf("prepared %q, %v", ids, err)
	}

	// One bad record, action or ID does not hold back the valid ones.
	if err := PrepareStagedActions(f.dir, []Record{{Name: "x", Entry: stagedRecord(2, on("A")).Entry}, stagedRecord(3, unknown, off("B"))}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := AcceptStagedActions(f.dir, []string{"..", stagedID(1), stagedID(3)}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	f.replay("1 A=false", "3 B=false")
}

func TestStagedActionJournalPlainMessagesCostNothing(t *testing.T) {
	f := newStagedFixture(t)
	send(t, f.dir, "plain")
	records, err := Drain(f.dir)
	if err != nil || len(records) != 1 {
		t.Fatalf("drained %+v, %v", records, err)
	}
	HasStagedActions(f.dir) // fills the listing lease
	before := wsstate.FileIOTotal()
	if err := errors.Join(
		PrepareStagedActions(f.dir, records),
		AcceptStagedActions(f.dir, nil),
		DiscardStagedActions(f.dir, nil),
	); err != nil || HasStagedActions(f.dir) {
		t.Fatalf("plain message: %v", err)
	}
	if got := wsstate.FileIOTotal() - before; got != 0 {
		t.Fatalf("a plain message cost %d file operations", got)
	}

	// Passing the plain IDs as well costs one stat, not one per ID.
	before = wsstate.FileIOTotal()
	if err := AcceptStagedActions(f.dir, []string{records[0].ID(), stagedID(1), stagedID(2)}); err != nil {
		t.Fatal(err)
	}
	if got := wsstate.FileIOTotal() - before; got > 1 {
		t.Fatalf("accepting plain messages cost %d file operations", got)
	}
	if _, err := os.Stat(stagedPreparedDir(f.dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a plain message created the journal: %v", err)
	}
}
