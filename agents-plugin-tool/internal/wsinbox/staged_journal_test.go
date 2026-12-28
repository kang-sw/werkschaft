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
	on       map[string]bool
	fail     map[string]string
	receipts map[string]string // entry ID of each topic's ON
	offline  bool              // it cannot tell about receipts
	calls    []string          // "<id second> <topic>=<on>" for every action it was handed
	asked    []string          // "<id second> <topic>" for every receipt it was asked for
}

func (b *stagedBoard) verify(id string, a StagedAction) (committed, available bool) {
	b.asked = append(b.asked, id[14:15]+" "+a.Topic)
	return !b.offline && b.receipts[a.Topic] == id, !b.offline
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
		delete(b.receipts, a.Topic)
		if *a.On {
			b.receipts[a.Topic] = d.EntryID
		}
	}
	return failures
}

type stagedFixture struct {
	*testing.T
	dir      string
	board    stagedBoard
	failures []StagedActionFailure // of the last replay
}

func newStagedFixture(t *testing.T) *stagedFixture {
	return &stagedFixture{T: t, dir: Dir(t.TempDir()), board: stagedBoard{on: map[string]bool{}, fail: map[string]string{}, receipts: map[string]string{}}}
}

func (f *stagedFixture) replayWith(apply func(StagedDelivery) []StagedActionFailure) ([]StagedActionFailure, error) {
	return ReplayStagedActionsWithReceipts(f.dir, apply, f.board.verify)
}

// crash runs a replay that dies once apply returned for entry n.
func (f *stagedFixture) crash(n int, apply func(StagedDelivery) []StagedActionFailure) {
	f.Helper()
	died := false
	func() {
		defer func() { died = recover() != nil }()
		_, _ = f.replayWith(func(d StagedDelivery) []StagedActionFailure {
			failures := apply(d)
			if d.EntryID == stagedID(n) {
				panic("crash")
			}
			return failures
		})
	}()
	if !died {
		f.Fatalf("entry %d never reached the board", n)
	}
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
	var err error
	if f.failures, err = f.replayWith(f.board.apply); err != nil {
		f.Fatal(err)
	}
	if !slices.Equal(f.board.calls, calls) {
		f.Fatalf("replay handed over %q, want %q", f.board.calls, calls)
	}
}

// wantFailures checks what the last replay returned.
func (f *stagedFixture) wantFailures(want ...StagedActionFailure) {
	f.Helper()
	if !slices.Equal(f.failures, want) {
		f.Fatalf("replay returned %+v, want %+v", f.failures, want)
	}
}

// refusedON is the failure of entry n's ON.
func refusedON(n int, topic, reason string) StagedActionFailure {
	return StagedActionFailure{EntryID: stagedID(n), Topic: topic, On: true, Reason: reason}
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
	if _, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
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
	f.wantFailures(refusedON(1, "A", "superseded"), refusedON(2, "C", "superseded"))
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
			if _, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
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
	f.wantFailures(refusedON(1, "A", "superseded"))
	f.wantOn(map[string]bool{"A": false, "B": true})

	// Preparing and accepting an entry again brings back nothing either. An
	// ON that did succeed is not reported as refused.
	f.accept(1, on("A"), on("B"))
	f.replay()
	f.wantFailures(refusedON(1, "A", "superseded"))

	// A newer ON grants again, and a late OFF still revokes.
	f.accept(4, on("A"))
	f.replay("4 A=true")
	f.accept(2, off("A"))
	f.replay("2 A=false")
	f.wantFailures()
	f.wantOn(map[string]bool{"A": false, "B": true})

	// Nor does the ON it revoked come back when its entry is delivered twice.
	f.accept(4, on("A"))
	f.replay()
	f.wantFailures()
	f.wantOn(map[string]bool{"A": false, "B": true})
}

func TestStagedActionJournalLateOnKeepsNewerQuote(t *testing.T) {
	f := newStagedFixture(t)
	quotes := map[string]string{}
	apply := func(d StagedDelivery) []StagedActionFailure {
		for _, a := range d.Actions {
			quotes[a.Topic] = d.Quote
		}
		return f.board.apply(d)
	}
	accept := func(n int, quote string, actions ...StagedAction) {
		t.Helper()
		rec := stagedRecord(n, actions...)
		rec.Entry.Parts = []string{quote}
		if err := errors.Join(os.MkdirAll(f.dir, 0o755), PrepareStagedActions(f.dir, []Record{rec}), AcceptStagedActions(f.dir, []string{rec.ID()})); err != nil {
			t.Fatal(err)
		}
	}
	replay := func(want ...StagedActionFailure) {
		t.Helper()
		var err error
		if f.failures, err = f.replayWith(apply); err != nil {
			t.Fatal(err)
		}
		f.wantFailures(want...)
	}

	accept(3, "newer", on("A"))
	replay()
	accept(2, "older", on("A"), on("B"))
	replay(refusedON(2, "A", "superseded"))
	if want := map[string]string{"A": "newer", "B": "older"}; !maps.Equal(quotes, want) {
		t.Fatalf("quotes %q, want %q", quotes, want)
	}
	f.wantWaiting(false)

	// Waiting together, both apply in entry order.
	accept(5, "last", on("A"))
	accept(4, "first", on("A"))
	replay()
	if quotes["A"] != "last" {
		t.Fatalf("quote %q, want the newest", quotes["A"])
	}
}

func TestStagedActionJournalFailedOnStaysOff(t *testing.T) {
	f := newStagedFixture(t)
	f.board.fail["A"] = "store"
	f.accept(3, on("A"))
	f.accept(4, on("A"))
	f.replay("3 A=true", "4 A=true")
	f.wantFailures(refusedON(3, "A", "store"), refusedON(4, "A", "store"))
	f.wantWaiting(false)

	// Delivered twice, neither is tried again on the recovered store.
	f.board.fail = nil
	f.accept(3, on("A"))
	f.accept(4, on("A"))
	f.replay()
	f.wantFailures(refusedON(3, "A", "store"), refusedON(4, "A", "store"))
	f.wantOn(map[string]bool{})

	// A failed ON supersedes nothing: an older one may still apply once.
	f.accept(2, on("A"))
	f.replay("2 A=true")
	f.accept(4, on("A"))
	f.replay()
	f.accept(5, on("A"))
	f.replay("5 A=true")
	f.wantFailures()
}

func TestStagedActionJournalLateOffWaits(t *testing.T) {
	f := newStagedFixture(t)
	f.accept(3, on("A"))
	f.replay("3 A=true")

	// The late OFF hits a store error. Neither the settled ON nor its second
	// delivery takes over from it.
	f.board.fail["A"] = "store"
	f.accept(2, off("A"))
	f.accept(3, on("A"))
	f.replay("2 A=false")
	f.wantFailures(StagedActionFailure{EntryID: stagedID(2), Topic: "A", Reason: "store", Retrying: true})
	f.wantWaiting(true)
	f.board.fail = nil
	f.replay("2 A=false")
	f.wantOn(map[string]bool{"A": false})
	f.wantWaiting(false)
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
	id := func(n int) string { return fmt.Sprintf("%04d", n) }
	check := func(fence *stagedFence, topic string, n int, want string) {
		t.Helper()
		got := "accepted"
		if reason, refused := fence.refuses(on(topic), id(n)); refused {
			got = reason
		}
		if got != want {
			t.Errorf("ON %d of %s: %q, want %q", n, topic, got, want)
		}
		if _, refused := fence.refuses(off(topic), id(n)); refused {
			t.Errorf("OFF %d of %s refused", n, topic)
		}
	}

	for name, record := range map[string]func(*stagedFence, string, string){
		"settled": func(f *stagedFence, key, id string) { f.settle(key, id) },
		"tried":   func(f *stagedFence, key, id string) { f.try(key, id, "") },
	} {
		var fence stagedFence
		for n := range maxStagedFences + 2 {
			record(&fence, fmt.Sprint(n), id(n+1))
		}
		if len(fence.Topics) != maxStagedFences || fence.Floor != id(2) {
			t.Fatalf("%s: %d topics, floor %q", name, len(fence.Topics), fence.Floor)
		}
		check(&fence, "dropped", 1, "superseded")
		check(&fence, "dropped", 2, "superseded")
		check(&fence, "dropped", 3, "accepted")
	}

	var fence stagedFence
	key := stagedKey(on("A"))
	for n := range maxStagedTried + 2 {
		fence.try(key, id(2*n+2), "")
	}
	if got := fence.Topics[key]; len(got.Tried) != maxStagedTried || got.At != id(4) {
		t.Fatalf("tried %q, at %q", got.Tried, got.At)
	}
	check(&fence, "A", 2, "superseded")
	check(&fence, "A", 4, "")
	check(&fence, "A", 5, "accepted")
	check(&fence, "A", 6, "store")
	fence.settle(key, id(8))
	check(&fence, "A", 6, "superseded")
	check(&fence, "A", 10, "store")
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
		_, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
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
		// B took effect, so the marker's second pass leaves it alone.
		f.replay("1 A=false")
		f.wantFailures(StagedActionFailure{EntryID: stagedID(1), Topic: "A", Reason: "store", Retrying: true})
		f.replay("1 A=false")
	})

	t.Run("failed ON", func(t *testing.T) {
		f := newStagedFixture(t)
		f.board.fail["A"] = "store"
		f.accept(1, on("A"))
		restore := replayBlocked(f, "1 A=true")
		restore()
		// The user was told it did not apply, so it must not apply now.
		f.board.fail = nil
		f.replay()
		f.wantFailures(refusedON(1, "A", "store"))
		f.wantOn(map[string]bool{})
		f.wantWaiting(false)
	})

	t.Run("partial result", func(t *testing.T) {
		f := newStagedFixture(t)
		f.accept(3, off("A"))
		f.replay("3 A=false")
		f.board.fail["B"] = "store"
		f.accept(1, off("B"))
		f.accept(2, on("A"))
		f.accept(4, on("C"))
		// The refused ON cannot be removed, so the newer one must wait.
		var restore func()
		f.board.calls = nil
		got, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
			if d.EntryID == stagedID(1) {
				restore = blockPath(t, f.acceptedPath(2))
			}
			return f.board.apply(d)
		})
		want := []StagedActionFailure{{EntryID: stagedID(1), Topic: "B", Reason: "store", Retrying: true}, refusedON(2, "A", "superseded")}
		if err == nil || !slices.Equal(got, want) || !slices.Equal(f.board.calls, []string{"1 B=false"}) {
			t.Fatalf("err %v, returned %+v, handed over %q", err, got, f.board.calls)
		}
		restore()
		f.replay("1 B=false", "4 C=true")
		f.wantFailures(want...)
	})

	t.Run("fence before ON", func(t *testing.T) {
		f := newStagedFixture(t)
		f.board.fail["B"] = "store"
		f.accept(1, off("B"))
		f.accept(2, on("A"))
		f.accept(3, off("C"))
		// The waiting OFF writes nothing, so recording the ON is what fails.
		var restore func()
		_, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
			if d.EntryID == stagedID(1) {
				restore = blockPath(t, stagedFencePath(f.dir))
			}
			return f.board.apply(d)
		})
		if err == nil || !slices.Equal(f.board.calls, []string{"1 B=false", "3 C=false"}) {
			t.Fatalf("err %v, handed over %q", err, f.board.calls)
		}
		restore()
		f.board.fail = nil
		f.replay("1 B=false", "2 A=true", "3 C=false")
		f.wantFailures()
	})

	t.Run("fence", func(t *testing.T) {
		f := newStagedFixture(t)
		f.accept(1, off("A"))
		f.accept(2, on("B"))
		restore := blockPath(t, stagedFencePath(f.dir))
		for range 2 {
			f.board.calls = nil
			if _, err := f.replayWith(f.board.apply); err == nil || !slices.Equal(f.board.calls, []string{"1 A=false"}) {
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
			if _, err := f.replayWith(func(StagedDelivery) []StagedActionFailure {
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
	f.wantFailures(refusedON(1, "A", "superseded"), StagedActionFailure{EntryID: stagedID(4), Topic: "D", Reason: "store", Retrying: true})
	f.replay("4 D=false")
	f.board.fail = nil
	f.replay("4 D=false")
	f.wantWaiting(false)

	// A fence that does not parse refuses every ON accepted by then: one of
	// them may have failed before.
	write(stagedFencePath(f.dir), "{")
	f.accept(6, on("A"))
	f.accept(7, on("B"))
	f.replay()
	f.wantFailures(refusedON(6, "A", "superseded"), refusedON(7, "B", "superseded"))
	f.accept(8, on("A"))
	f.replay("8 A=true")
}

func TestStagedActionJournalValidation(t *testing.T) {
	f := newStagedFixture(t)
	f.prepare(1, off("A"))
	bad := []string{"", "..", "../" + stagedID(1), stagedID(1) + ".json", "accepted/" + stagedID(1), "fence"}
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

func TestStagedActionJournalCommittedOnSurvivesCrash(t *testing.T) {
	f := newStagedFixture(t)
	f.accept(3, on("A"))
	f.crash(3, f.board.apply)
	if len(f.board.asked) != 0 {
		t.Fatalf("a first replay asked for %q", f.board.asked)
	}

	// The committed ON is neither repeated nor reported, and it keeps out the
	// older one that arrives with it.
	f.accept(2, on("A"), on("B"))
	f.replay("2 B=true")
	f.wantFailures(refusedON(2, "A", "superseded"))
	if !slices.Equal(f.board.asked, []string{"3 A"}) || f.board.receipts["A"] != stagedID(3) {
		t.Fatalf("asked for %q, A was set by %q", f.board.asked, f.board.receipts["A"])
	}
	f.wantWaiting(false)

	// A late OFF beside the marker of a crashed ON still revokes it.
	f.accept(5, on("A"))
	f.crash(5, f.board.apply)
	f.accept(4, off("A"))
	f.replay("4 A=false")
	f.wantFailures()
	f.accept(5, on("A"))
	f.replay()
	f.wantFailures()
	f.wantOn(map[string]bool{"A": false, "B": true})
}

func TestStagedActionJournalCommittedOnReplacesWaitingOff(t *testing.T) {
	for name, blocked := range map[string]bool{"crash": false, "crash and file error": true} {
		t.Run(name, func(t *testing.T) {
			f := newStagedFixture(t)
			f.board.fail = map[string]string{"A": "store", "B": "store"}
			f.accept(1, off("A"), off("B"))
			f.accept(2, on("A"))
			f.crash(2, func(d StagedDelivery) []StagedActionFailure {
				if d.EntryID == stagedID(2) {
					delete(f.board.fail, "A")
				}
				return f.board.apply(d)
			})
			if blocked {
				restore := blockPath(t, filepath.Join(stagedPreparedDir(f.dir), "replay.tmp"))
				f.board.calls = nil
				if _, err := f.replayWith(f.board.apply); err == nil || !slices.Equal(f.board.calls, []string{"1 B=false"}) {
					t.Fatalf("err %v, handed over %q", err, f.board.calls)
				}
				restore()
			}
			// The OFF was waiting when the ON took over, so it is not a late one.
			f.replay("1 B=false")
			f.board.fail = nil
			f.replay("1 B=false")
			f.wantOn(map[string]bool{"A": true, "B": false})
			f.wantWaiting(false)
		})
	}
}

func TestStagedActionJournalUncommittedOnStaysOff(t *testing.T) {
	f := newStagedFixture(t)
	f.accept(3, on("A"))
	f.crash(3, func(StagedDelivery) []StagedActionFailure { return nil })
	for range 2 {
		f.replay()
		f.wantFailures(refusedON(3, "A", "store"))
		f.wantOn(map[string]bool{})
		f.accept(3, on("A"))
	}
	// It failed for certain, so it supersedes nothing.
	f.accept(2, on("A"))
	f.replay("2 A=true")
	f.wantFailures(refusedON(3, "A", "store"))
}

func TestStagedActionJournalUnconfirmedOn(t *testing.T) {
	for name, together := range map[string]bool{"older ON in the same replay": true, "older ON later": false} {
		t.Run(name, func(t *testing.T) {
			f := newStagedFixture(t)
			f.accept(3, on("A"))
			f.crash(3, f.board.apply)
			f.board.offline = true
			if together {
				f.accept(2, on("A"))
				f.replay()
				f.wantFailures(refusedON(2, "A", "superseded"), refusedON(3, "A", "unconfirmed"))
			} else {
				f.replay()
				f.wantFailures(refusedON(3, "A", "unconfirmed"))
			}
			f.wantWaiting(false)

			// Consumed, it is not tried again and still keeps the older one out.
			f.board.offline = false
			f.accept(2, on("A"))
			f.accept(3, on("A"))
			f.replay()
			f.wantFailures(refusedON(2, "A", "superseded"))
			if got := f.board.receipts["A"]; got != stagedID(3) {
				t.Fatalf("A was set by %q", got)
			}
			f.accept(1, off("A"))
			f.replay("1 A=false")
			f.accept(4, on("A"))
			f.replay("4 A=true")
			f.wantFailures()
		})
	}

	t.Run("newer OFF", func(t *testing.T) {
		f := newStagedFixture(t)
		f.accept(1, on("A"))
		f.crash(1, f.board.apply)
		f.board.offline = true
		f.accept(2, off("A"))
		f.replay("2 A=false")
		f.wantFailures(refusedON(1, "A", "superseded"))
	})
}

func TestStagedActionJournalStartupKeepsLiveReplayFiles(t *testing.T) {
	f := newStagedFixture(t)
	f.accept(1, off("A"))

	// Startup lists the directory between a replay's write and its rename.
	if err := publishStagedFile(func(dir string) (*os.File, error) {
		tmp, err := createReplayTemp(dir)
		if err == nil {
			_, err = PreparedStagedActionIDs(dir)
		}
		return tmp, err
	}, f.dir, stagedFencePath(f.dir), stagedFence{Floor: stagedID(0)}); err != nil {
		t.Fatal(err)
	}

	// What a crashed replay left is overwritten by the next one.
	left := filepath.Join(stagedPreparedDir(f.dir), "replay.tmp")
	if err := os.WriteFile(left, []byte(strings.Repeat("x", 4096)), 0o600); err != nil {
		t.Fatal(err)
	}
	f.replay("1 A=false")
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary file remains: %v", err)
	}

	stop, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				stopped <- nil
				return
			default:
				if _, err := PreparedStagedActionIDs(f.dir); err != nil {
					stopped <- err
					return
				}
			}
		}
	}()
	var failed error
	for n := range 100 {
		failed = errors.Join(failed, publishStagedFile(createReplayTemp, f.dir, stagedFencePath(f.dir), stagedFence{Floor: fmt.Sprint(n)}))
	}
	close(stop)
	if err := errors.Join(failed, <-stopped); err != nil {
		t.Fatal(err)
	}
}

// loopLink replaces path by a link to itself: a name that is listed but cannot
// be read, whoever runs the test.
func loopLink(t *testing.T, path string) (restore func()) {
	t.Helper()
	if err := os.Rename(path, path+".aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	InvalidateNames()
	return func() {
		t.Helper()
		if err := errors.Join(os.Remove(path), os.Rename(path+".aside", path)); err != nil {
			t.Fatal(err)
		}
		InvalidateNames()
	}
}

func (f *stagedFixture) writeAccepted(n int, text string) {
	f.Helper()
	if err := errors.Join(makeStagedDirs(f.dir), os.WriteFile(f.acceptedPath(n), []byte(text), 0o600)); err != nil {
		f.Fatal(err)
	}
	InvalidateNames()
}

// Only a marker nobody read leaves unknown what was asked for. A file error
// that hides none of them does not.
func TestStagedActionJournalReportsUnreadable(t *testing.T) {
	for name, tc := range map[string]struct {
		block      func(*stagedFixture) (restore func())
		calls      []string
		unreadable bool
	}{
		"marker":  {func(f *stagedFixture) func() { return loopLink(f.T, f.acceptedPath(3)) }, []string{"2 B=false"}, true},
		"listing": {func(f *stagedFixture) func() { return loopLink(f.T, stagedAcceptedDir(f.dir)) }, nil, true},
		"fence":   {func(f *stagedFixture) func() { return blockPath(f.T, stagedFencePath(f.dir)) }, []string{"2 B=false", "3 A=false"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStagedFixture(t)
			f.accept(1, on("A"))
			f.accept(2, off("B"))
			f.accept(3, off("A"))
			restore := tc.block(f)
			_, err := f.replayWith(f.board.apply)
			if err == nil || errors.Is(err, ErrStagedUnreadable) != tc.unreadable || !slices.Equal(f.board.calls, tc.calls) {
				t.Fatalf("err %v, handed over %q, want %q", err, f.board.calls, tc.calls)
			}
			restore()
			f.replay("2 B=false", "3 A=false")
			f.wantFailures(refusedON(1, "A", "superseded"))
			f.wantWaiting(false)
		})
	}
}

func TestStagedActionJournalOpaqueMarker(t *testing.T) {
	for name, text := range map[string]string{
		"cut off":  `{"entryId":`,
		"empty":    `{}`,
		"no state": `{"actions":[{"kind":"topic_rubber_stamp","topic":"A"}]}`,
		"no kind":  `{"actions":[{"topic":"A","on":false}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newStagedFixture(t)
			f.writeAccepted(2, text)
			f.accept(3, on("B"))
			keep := true
			pass := func(want ...string) {
				t.Helper()
				f.board.calls = nil
				failures, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
					if len(d.Actions) > 0 {
						return f.board.apply(d)
					}
					f.board.calls = append(f.board.calls, d.EntryID[14:15]+" opaque")
					if keep {
						return []StagedActionFailure{{EntryID: d.EntryID, Reason: "store", Retrying: true}}
					}
					return nil
				})
				if err != nil || len(failures) != 0 || !slices.Equal(f.board.calls, want) {
					t.Fatalf("failures %+v, err %v, handed over %q, want %q", failures, err, f.board.calls, want)
				}
			}
			// It is asked about last and holds back no newer ON.
			pass("3 B=true", "2 opaque")
			pass("2 opaque")
			f.wantWaiting(true)
			keep = false
			pass("2 opaque")
			f.wantWaiting(false)
			pass()
			// It may have been an OFF, so an older ON stays refused.
			f.accept(1, on("C"))
			f.replay()
			f.wantFailures(refusedON(1, "C", "superseded"))
		})
	}

	t.Run("only foreign kinds", func(t *testing.T) {
		f := newStagedFixture(t)
		f.writeAccepted(2, `{"actions":[{"kind":"later","topic":"A"}]}`)
		if _, err := f.replayWith(func(d StagedDelivery) []StagedActionFailure {
			t.Errorf("handed over %+v", d)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		f.wantWaiting(false)
	})
}

func TestStagedActionJournalAcceptRetry(t *testing.T) {
	accept := func(f *stagedFixture, failed bool, ids []string, want ...string) {
		f.Helper()
		if got, err := AcceptStagedActionsWithRetry(f.dir, ids); (err != nil) != failed || !slices.Equal(got, want) {
			f.Fatalf("unresolved %q, err %v; want %q", got, err, want)
		}
	}
	all := []string{stagedID(1), stagedID(2), stagedID(3)} // the last has no marker

	t.Run("one move", func(t *testing.T) {
		f := newStagedFixture(t)
		f.prepare(1, off("A"))
		f.prepare(2, off("B"))
		restore := blockPath(t, f.acceptedPath(1))
		accept(f, true, all, stagedID(1))
		f.replay("2 B=false")
		restore()
		accept(f, false, []string{stagedID(1)})
		f.replay("1 A=false")
		accept(f, false, all)
		f.replay()
	})

	t.Run("listing", func(t *testing.T) {
		f := newStagedFixture(t)
		f.prepare(1, off("A"))
		restore := loopLink(t, stagedPreparedDir(f.dir))
		accept(f, true, append(all, "x"), all...)
		restore()
		accept(f, false, all)
		f.replay("1 A=false")
	})

	t.Run("invalid ID", func(t *testing.T) {
		accept(newStagedFixture(t), true, []string{"x"})
	})
}
