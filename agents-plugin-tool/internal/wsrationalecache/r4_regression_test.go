package wsrationalecache

import (
	"context"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Only run the hook at load's initial context check. Other Err calls may
// come from Git or SQLite, including while locks are held.
type loadEntryContext struct {
	context.Context
	beforeLoad func()
}

func (c *loadEntryContext) Err() error {
	var pcs [1]uintptr
	runtime.Callers(2, pcs[:])
	frame, _ := runtime.CallersFrames(pcs[:]).Next()
	if strings.HasSuffix(frame.Function, ".(*store).load") {
		c.beforeLoad()
	}
	return c.Context.Err()
}

func TestLoadLimitsPendingTrimEvictedDuringLoad(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	a, b := makeRepo(t, 3), makeRepo(t, 3)
	m := newTestManager(t, "", Options{MaxHistoryCommits: 2, TrimBatch: 1, LazyBackfill: true})
	q := wsrationale.CommitQuery{}
	// Seed the older history outside each capped window. Fetching the
	// current window inline will then cross the stale-row threshold.
	seed := func(root string) (*store, staleKey, []wsrationale.Commit) {
		t.Helper()
		want := expectedCommits(t, root)
		st, dir := limitStore(t, m, root)
		if err := st.syncShallow(ctx, noShallow); err != nil {
			t.Fatal(err)
		}
		if err := st.insert(ctx, noShallow, want[2:]); err != nil {
			t.Fatal(err)
		}
		return st, newStaleKey(dir, root, want[0].Hash, noShallow, want[1].Hash), want[:2]
	}
	st, keyA, windowA := seed(a)
	_, keyB, windowB := seed(b)
	if !m.claim() {
		t.Fatal("expected idle maintenance slot")
	}
	assertServedWindow(t, m.Source(nil), a, q, windowA, 2)
	initial := m.staleGeneration(keyA)
	if initial == 0 {
		t.Fatal("first probe did not queue A")
	}
	for i := 1; i < maxNegativeEntries; i++ {
		m.markStale(staleKey{dir: fmt.Sprint(i)})
	}
	if _, err := st.db.ExecContext(ctx, "DELETE FROM commits WHERE oid = ?", keyA.head); err != nil {
		t.Fatal(err)
	}

	// A's repair refreshes the oldest FIFO entry in place. Run B on the
	// same goroutine before A opens its read snapshot, then free the slot.
	evicted := false
	caller := &loadEntryContext{Context: ctx, beforeLoad: func() {
		if got := m.staleGeneration(keyA); got <= initial {
			t.Fatalf("repair did not refresh A: generation %d, initial %d", got, initial)
		}
		assertServedWindow(t, m.Source(nil), b, q, windowB, 2)
		if ga, gb := m.staleGeneration(keyA), m.staleGeneration(keyB); ga != 0 || gb == 0 {
			t.Fatalf("B did not evict A: generations A=%d B=%d", ga, gb)
		}
		evicted = true
		m.unclaim()
	}}
	r := &lazyGateRunner{g: newGate()}
	defer r.g.release()
	got, ok, err := m.Source(r).Commits(caller, a, q)
	if !evicted || err != nil || !ok || got.TruncatedAt != 2 || !reflect.DeepEqual(got.Commits, windowA) {
		t.Fatalf("A after eviction: evicted=%v rows=%v truncatedAt=%d ok=%v err=%v", evicted, hashes(got.Commits), got.TruncatedAt, ok, err)
	}
	if !m.backfillRunning() {
		t.Fatal("served repair lost its positive stale probe after eviction")
	}
	wstestutil.WaitSignal(t, "A lazy prepare", r.g.entered)
	if n, gen := trimRows(t, m, a), m.staleGeneration(keyA); n != 3 || gen != 0 {
		t.Fatalf("before lazy check: A rows=%d generation=%d, want 3 and 0", n, gen)
	}
	if _, err := st.db.ExecContext(ctx, `CREATE TRIGGER reject_insert BEFORE INSERT ON commits
		BEGIN SELECT RAISE(ABORT, 'insert during lazy trim'); END`); err != nil {
		t.Fatal(err)
	}
	r.g.release()
	waitLazyIdle(t, m)
	if n, gen := trimRows(t, m, a), m.staleGeneration(keyA); n != 2 || gen != 0 {
		t.Fatalf("after lazy check: A rows=%d generation=%d, want 2 and 0", n, gen)
	}
	if fetched := fedOIDs(r.logStdins()); !slices.Equal(fetched, []string{keyA.head}) {
		t.Fatalf("fetched %v, want only A's inline HEAD repair", fetched)
	}
}

func TestLoadLimitsRefusalFIFOTargetedOverflow(t *testing.T) {
	m := newTestManager(t, "", Options{})
	target := staleKey{dir: "clone", head: "head"}
	first := m.refusalKey(target.dir, target.head, "2026-09-01")
	second := m.refusalKey(target.dir, target.head, "2026-09-02")
	otherDir := m.refusalKey("sibling", target.head, first.since)
	otherHead := m.refusalKey(target.dir, "other", second.since)
	// A small ring puts a matching date and a survivor on each side
	// of the wrap. Pending trims still use the full production limit.
	const capacity = 4
	m.checkedRefusals = newFIFOMap[refusalKey, struct{}](capacity)
	add := func(keys ...refusalKey) {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, k := range keys {
			m.checkedRefusals.set(k, struct{}{})
		}
	}
	requireOrder := func(want ...refusalKey) {
		t.Helper()
		m.mu.Lock()
		defer m.mu.Unlock()
		f := &m.checkedRefusals
		if len(f.entries) != len(want) || len(f.ring) != len(want) || len(f.ring) > capacity {
			t.Fatalf("entries=%d ring=%d, want %d each", len(f.entries), len(f.ring), len(want))
		}
		for i, k := range want {
			got := f.ring[(f.head+i)%len(f.ring)]
			if _, ok := f.get(k); !ok || got != k {
				t.Fatalf("FIFO[%d]=%+v, want %+v (present=%v)", i, got, k, ok)
			}
		}
	}
	x := m.refusalKey("x", "head", "")
	y := m.refusalKey("y", "head", "")
	add(x, y, otherDir, first, otherHead, second)
	requireOrder(otherDir, first, otherHead, second)
	m.markStale(target)
	for i := 0; i < maxNegativeEntries; i++ {
		m.markStale(staleKey{dir: fmt.Sprint(i)})
	}
	requireChecked(t, m, first, false)
	requireChecked(t, m, second, false)
	requireOrder(otherDir, otherHead)

	add(first, second)
	requireOrder(otherDir, otherHead, first, second)
	add(x)
	requireOrder(otherHead, first, second, x)
	add(y)
	requireOrder(first, second, x, y)
}

func TestTerminalResetDrainsTwoAdmittedInserts(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	m := newTestManager(t, "", Options{})
	h := &handle{dir: "clone"}
	done := make(chan struct{})
	var resetErr error
	var ran bool
	err := m.withInsertGate(ctx, h, func() error {
		var drain chan struct{}
		err := m.withInsertGate(ctx, h, func() error {
			go func() {
				defer close(done)
				resetErr = m.withResetGate(ctx, h, func() error {
					ran = true
					return nil
				})
			}()
			t.Cleanup(func() { wstestutil.WaitSignal(t, "join reset", done) })
			wstestutil.Wait(t, "reset barred new batches", func() (bool, string) {
				m.mu.Lock()
				defer m.mu.Unlock()
				drain = h.resetDrain
				return drain != nil, "reset has not closed admission"
			})
			return nil
		})
		if err != nil {
			return err
		}
		// The inner batch's deferred decrement has run synchronously.
		// Check the drain itself so a slow reset cannot hide early closure.
		select {
		case <-drain:
			t.Fatal("reset drain closed with the outer batch still admitted")
		default:
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "reset after both inserts", done)
	if resetErr != nil || !ran || h.resetDrain != nil {
		t.Fatalf("reset=%v ran=%v drain=%v", resetErr, ran, h.resetDrain)
	}
}
