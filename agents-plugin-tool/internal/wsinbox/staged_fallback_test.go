package wsinbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type fallbackFixture struct {
	*stagedFixture
	held StagedFallbacks
}

func newFallbackFixture(t *testing.T) *fallbackFixture {
	f := &fallbackFixture{stagedFixture: newStagedFixture(t)}
	if err := os.MkdirAll(f.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// breakJournal puts a file where the journal wants its directory, so nothing
// can be read or written there on any host.
func (f *fallbackFixture) breakJournal() (repair func()) {
	f.Helper()
	if err := os.WriteFile(stagedPreparedDir(f.dir), nil, 0o600); err != nil {
		f.Fatal(err)
	}
	return func() {
		f.Helper()
		if err := os.Remove(stagedPreparedDir(f.dir)); err != nil {
			f.Fatal(err)
		}
		InvalidateNames()
	}
}

func unpreparedEntry(n int, actions ...StagedAction) StagedDelivery {
	return StagedDelivery{EntryID: stagedID(n), Actions: actions}
}

// pass runs one replay through the fallbacks and checks whether it failed and
// which actions reached the board. Exactly a failed one leaves work pending.
func (f *fallbackFixture) pass(fails bool, unprepared []StagedDelivery, calls ...string) {
	f.Helper()
	f.board.calls = nil
	var err error
	f.failures, err = f.held.Replay(f.dir, unprepared, f.board.apply, f.board.verify)
	if (err != nil) != fails || f.held.Pending() != fails {
		f.Fatalf("err %v, pending %v, want failure %v", err, f.held.Pending(), fails)
	}
	if !slices.Equal(f.board.calls, calls) {
		f.Fatalf("replay handed over %q, want %q", f.board.calls, calls)
	}
}

func retryingOFF(n int, topic string) StagedActionFailure {
	return StagedActionFailure{EntryID: stagedID(n), Topic: topic, Reason: "store", Retrying: true}
}

func TestStagedFallbackPrepare(t *testing.T) {
	unknown := on("A")
	unknown.Kind = "later"
	records := []Record{
		stagedRecord(1),
		stagedRecord(2, on("A"), off("B")),
		{Name: "x", Entry: stagedRecord(3, off("A")).Entry},
		stagedRecord(4, unknown),
		stagedRecord(5, unknown, off("C")),
	}
	prepare := func(f *fallbackFixture, want ...StagedDelivery) error {
		f.Helper()
		got, err := PrepareStagedActionsWithFallback(f.dir, records)
		if !errors.Is(err, ErrInvalid) || !reflect.DeepEqual(got, want) {
			f.Fatalf("unprepared %+v, %v, want %+v", got, err, want)
		}
		return err
	}
	wantPrepared := func(f *fallbackFixture, want ...string) {
		f.Helper()
		if ids, err := PreparedStagedActionIDs(f.dir); err != nil || !slices.Equal(ids, want) {
			f.Fatalf("prepared %q, %v, want %q", ids, err, want)
		}
	}

	t.Run("no journal", func(t *testing.T) {
		f := newFallbackFixture(t)
		repair := f.breakJournal()
		prepare(f, unpreparedEntry(2, on("A"), off("B")), unpreparedEntry(5, off("C")))
		if err := PrepareStagedActions(f.dir, records[1:2]); err == nil {
			t.Fatal("PrepareStagedActions hides the error")
		}
		repair()
		prepare(f)
		wantPrepared(f, stagedID(2), stagedID(5))
	})

	t.Run("one marker", func(t *testing.T) {
		f := newFallbackFixture(t)
		if err := makeStagedDirs(f.dir); err != nil {
			t.Fatal(err)
		}
		loop := filepath.Join(stagedPreparedDir(f.dir), stagedID(2)+".json")
		if err := os.Symlink(loop, loop); err != nil {
			t.Skipf("no symlinks: %v", err)
		}
		prepare(f, unpreparedEntry(2, on("A"), off("B")))
		if err := os.Remove(loop); err != nil {
			t.Fatal(err)
		}
		wantPrepared(f, stagedID(5))
	})
}

func TestStagedFallbackRefusesOn(t *testing.T) {
	f := newFallbackFixture(t)
	// The failed prepare left its marker behind.
	f.prepare(2, on("A"), off("B"))
	f.pass(false, []StagedDelivery{unpreparedEntry(2, on("A"), off("B"))}, "2 B=false")
	f.wantFailures(refusedON(2, "A", "store"))
	if ids, err := PreparedStagedActionIDs(f.dir); err != nil || len(ids) != 0 {
		t.Fatalf("left prepared %q, %v", ids, err)
	}
	f.pass(false, nil)
	f.wantFailures()

	// Nor does a second, durable delivery enable it. It supersedes nothing.
	f.accept(2, on("A"))
	f.pass(false, nil)
	f.wantFailures(refusedON(2, "A", "store"))
	f.accept(1, on("A"))
	f.pass(false, nil, "1 A=true")
	f.wantOn(map[string]bool{"A": true, "B": false})
}

func TestStagedFallbackOutage(t *testing.T) {
	f := newFallbackFixture(t)
	f.board.on["A"] = true
	f.board.fail["A"] = "store"
	repair := f.breakJournal()

	// The board hears of the OFF on every pass, the user of the ON once.
	f.pass(true, []StagedDelivery{unpreparedEntry(2, off("A"), on("B"))}, "2 A=false")
	f.wantFailures(refusedON(2, "B", "store"), retryingOFF(2, "A"))
	f.pass(true, nil, "2 A=false")
	f.wantFailures(retryingOFF(2, "A"))

	// The board recovers first. The OFF is still held, for the older ONs.
	f.board.fail = nil
	f.pass(true, nil, "2 A=false")
	f.wantFailures()
	f.wantOn(map[string]bool{"A": false})
	// A newer ON that fails as well does not drop it.
	f.pass(true, []StagedDelivery{unpreparedEntry(4, on("A"))}, "2 A=false")
	f.wantFailures(refusedON(4, "A", "store"))

	repair()
	f.pass(false, nil, "2 A=false")
	f.wantFailures()
	f.wantWaiting(false)
	f.accept(1, on("A"))
	f.accept(2, on("B"))
	f.accept(4, on("A"))
	f.pass(false, nil)
	f.wantFailures(refusedON(1, "A", "superseded"), refusedON(2, "B", "store"), refusedON(4, "A", "store"))
	f.wantOn(map[string]bool{"A": false})

	f.accept(5, on("A"))
	f.pass(false, nil, "5 A=true")
	f.pass(false, nil)
	f.wantOn(map[string]bool{"A": true})
}

func TestStagedFallbackEntryOrder(t *testing.T) {
	for name, blocked := range map[string]bool{"stored at once": false, "stored later": true} {
		t.Run(name, func(t *testing.T) {
			f := newFallbackFixture(t)
			f.accept(1, on("A"))
			f.accept(3, on("A"))
			f.accept(4, off("B"))
			f.prepare(5, on("C"))
			unprepared := []StagedDelivery{unpreparedEntry(2, off("A"))}
			if blocked {
				// Accepted markers can be read, but nothing can be written.
				restore := blockPath(t, filepath.Join(stagedPreparedDir(f.dir), "replay.tmp"))
				f.pass(true, unprepared, "2 A=false", "4 B=false")
				f.wantFailures(refusedON(1, "A", "superseded"))
				f.wantOn(map[string]bool{"A": false, "B": false})
				restore()
				unprepared = nil
			}
			f.pass(false, unprepared, "2 A=false", "3 A=true", "4 B=false")
			f.wantFailures(refusedON(1, "A", "superseded"))
			f.pass(false, nil)
			f.wantOn(map[string]bool{"A": true, "B": false})
			if ids, err := PreparedStagedActionIDs(f.dir); err != nil || !slices.Equal(ids, []string{stagedID(5)}) {
				t.Fatalf("prepared %q, %v", ids, err)
			}
		})
	}
}

func TestStagedFallbackStoredInPart(t *testing.T) {
	f := newFallbackFixture(t)
	if err := makeStagedDirs(f.dir); err != nil {
		t.Fatal(err)
	}
	restore := blockPath(t, f.acceptedPath(1))
	f.pass(true, []StagedDelivery{unpreparedEntry(1, off("A")), unpreparedEntry(2, off("B"))}, "1 A=false", "2 B=false")
	if len(f.held.offs) != 1 || !HasStagedActions(f.dir) {
		t.Fatalf("still holds %v", f.held.offs)
	}
	restore()

	// An OFF both held and stored reaches the board once in each pass.
	f.accept(1, off("A"))
	restore = blockPath(t, filepath.Join(stagedPreparedDir(f.dir), "replay.tmp"))
	f.pass(true, nil, "1 A=false", "2 B=false")
	restore()
	f.pass(false, nil, "1 A=false", "2 B=false")
	f.pass(false, nil)
}

func TestStagedFallbackIsBounded(t *testing.T) {
	f := newFallbackFixture(t)
	repair := f.breakJournal()
	other := off("A")
	other.Incarnation = "u"
	f.pass(true, []StagedDelivery{unpreparedEntry(1, off("A"), off("B"), other)}, "1 A=false", "1 A=false", "1 B=false")
	for n := 2; n < 9; n++ {
		newest := fmt.Sprintf("%d A=false", n)
		f.pass(true, []StagedDelivery{unpreparedEntry(n, off("A"), on("C"))}, "1 A=false", "1 B=false", newest)
		// One that arrives late does not take over.
		f.pass(true, []StagedDelivery{unpreparedEntry(n-1, off("A"))}, "1 A=false", "1 B=false", newest)
	}
	if len(f.held.offs) != 3 {
		t.Fatalf("holds %v", f.held.offs)
	}
	repair()
	f.pass(false, nil, "1 A=false", "1 B=false", "8 A=false")

	var held, stored stagedFence
	id := func(n int) string { return fmt.Sprintf("%04d", n) }
	for n := range maxStagedFences + 2 {
		held.fail(stagedKey(on(fmt.Sprint(n))), id(n+1))
	}
	for n := range maxStagedTried + 2 {
		held.fail(stagedKey(on("A")), id(1000+n))
		held.fail(stagedKey(on("A")), id(1000+n))
	}
	if !stored.merge(held) || stored.merge(held) || !reflect.DeepEqual(stored, held) {
		t.Fatalf("merged %+v, want %+v", stored, held)
	}
	if got := stored.Topics[stagedKey(on("A"))]; len(stored.Topics) != maxStagedFences || len(got.Tried) != maxStagedTried || got.At != id(1001) {
		t.Fatalf("%d topics, A = %+v", len(stored.Topics), got)
	}
}

func TestStagedFallbackKeepsReplacedOff(t *testing.T) {
	f := newFallbackFixture(t)
	f.board.fail["A"] = "store"
	f.accept(1, off("A"))
	f.accept(2, on("A"))
	f.crash(2, func(d StagedDelivery) []StagedActionFailure {
		if d.EntryID == stagedID(2) {
			f.board.fail = nil
		}
		return f.board.apply(d)
	})
	// The refused ON does not make the OFF that ON 2 replaced look late.
	f.pass(false, []StagedDelivery{unpreparedEntry(3, on("A"))})
	f.wantFailures(refusedON(3, "A", "store"))
	f.wantOn(map[string]bool{"A": true})
}

func TestStagedFallbackUnreadableFence(t *testing.T) {
	f := newFallbackFixture(t)
	if err := errors.Join(makeStagedDirs(f.dir), os.WriteFile(stagedFencePath(f.dir), []byte("{"), 0o600)); err != nil {
		t.Fatal(err)
	}
	f.pass(false, []StagedDelivery{unpreparedEntry(2, on("A"))})
	// The replaced fence may have refused any of the older ONs.
	f.accept(1, on("B"))
	f.accept(3, on("A"))
	f.pass(false, nil, "3 A=true")
	f.wantFailures(refusedON(1, "B", "superseded"))
}

func TestStagedFallbackHealthyPathCostsNothing(t *testing.T) {
	cost := func(replay func(*fallbackFixture)) int64 {
		t.Helper()
		f := newFallbackFixture(t)
		f.accept(1, off("A"), on("B"))
		before := wsstate.FileIOTotal()
		replay(f)
		replay(f)
		f.wantOn(map[string]bool{"A": false, "B": true})
		return int64(wsstate.FileIOTotal() - before)
	}
	direct := cost(func(f *fallbackFixture) {
		if _, err := f.replayWith(f.board.apply); err != nil {
			t.Fatal(err)
		}
	})
	if got := cost(func(f *fallbackFixture) {
		if _, err := f.held.Replay(f.dir, nil, f.board.apply, f.board.verify); err != nil || f.held.Pending() {
			t.Fatal(err)
		}
	}); got != direct {
		t.Fatalf("%d file operations, want %d", got, direct)
	}
}
