package wsauditstore

import (
	"context"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertStoreInventory(t *testing.T, s *Store, want Inventory) {
	t.Helper()
	if got := s.Inventory(); got != want {
		t.Fatalf("inventory = %+v, want %+v", got, want)
	}
}

// A queued barrier can hold a detached batch ahead of its appends without
// replacing the writer or its I/O. Cleanup releases it before the store closes.
func storeInventoryGate(t *testing.T, s *Store) (<-chan struct{}, func()) {
	t.Helper()
	entered, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	if err := s.control(job{kind: jobBarrier, fn: func() {
		close(entered)
		<-gate
	}}); err != nil {
		t.Fatal(err)
	}
	return entered, release
}

func TestStoreInventoryPinsResidencyAndForget(t *testing.T) {
	assertStoreInventory(t, nil, Inventory{})
	s, clock := lazySegmentStore(t)
	assertStoreInventory(t, s, Inventory{})
	s.PinCapture("sess")
	s.PinCapture("sess")
	s.PinCapture("unknown")
	assertStoreInventory(t, s, Inventory{}) // Pins alone create no resident or metadata.
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	mustAppend(t, s, sourced("other", 1, wsaudit.KindToolResult))
	flush(t, s)
	want := Inventory{ResidentRings: 2, PinnedRings: 1, OpenAppendHandles: 2, TrackedSessions: 2}
	assertStoreInventory(t, s, want)
	s.UnpinCapture("sess")
	assertStoreInventory(t, s, want) // Duplicate references count as one ring.
	s.UnpinCapture("sess")
	s.UnpinCapture("sess")
	want.PinnedRings = 0
	assertStoreInventory(t, s, want)
	clock.Advance(s.opts.IdleTTL + time.Minute)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	want = Inventory{TrackedSessions: 2}
	assertStoreInventory(t, s, want)
	s.PinCapture("sess")
	s.PinCapture("sess")
	assertStoreInventory(t, s, want) // A known unloaded ring is still excluded.

	entered, release := storeInventoryGate(t, s)
	wstestutil.WaitSignal(t, "writer held before inventory reads", entered)
	beforeIO, beforeCounters := wsstate.FileIOCounters(), s.Counters()
	for i := 0; i < 100; i++ {
		assertStoreInventory(t, s, want)
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, beforeIO) {
		t.Fatalf("inventory performed file I/O: before=%v after=%v", beforeIO, after)
	}
	if after := s.Counters(); after != beforeCounters {
		t.Fatalf("inventory changed counters: before=%+v after=%+v", beforeCounters, after)
	}
	release()
	flush(t, s)
	assertStoreInventory(t, s, want) // Reads queued no deferred cold loads either.
	s.Preload("sess")
	flush(t, s)
	want = Inventory{ResidentRings: 1, PinnedRings: 1, OpenAppendHandles: 1, TrackedSessions: 2}
	assertStoreInventory(t, s, want)
	if err := s.DeleteSession(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	assertStoreInventory(t, s, Inventory{TrackedSessions: 1})
	// Explicit deletion leaves capture ownership intact; recreating the ring
	// must restore the pinned-resident intersection exactly once.
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
	flush(t, s)
	assertStoreInventory(t, s, want)
	s.UnpinCapture("sess")
	assertStoreInventory(t, s, want)
	s.UnpinCapture("sess")
	want.PinnedRings = 0
	assertStoreInventory(t, s, want)
}

func TestStoreInventoryQueueExcludesControlsAndDetachedBatch(t *testing.T) {
	s, _ := lazySegmentStore(t)
	first, releaseFirst := storeInventoryGate(t, s)
	wstestutil.WaitSignal(t, "first writer barrier entered", first)
	second, releaseSecond := storeInventoryGate(t, s)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
	if err := s.Finalize(context.Background(), "sess", "holder:1", 2); err != nil {
		t.Fatal(err)
	}
	assertStoreInventory(t, s, Inventory{QueuedAppends: 2})
	releaseFirst()
	wstestutil.WaitSignal(t, "second barrier holds detached append batch", second)
	assertStoreInventory(t, s, Inventory{})
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	assertStoreInventory(t, s, Inventory{QueuedAppends: 1})
	releaseSecond()
	flush(t, s)
	assertStoreInventory(t, s, Inventory{ResidentRings: 1, OpenAppendHandles: 1, TrackedSessions: 1})
	if got := view(t, s, "sess"); len(got.Events) != 3 {
		t.Fatalf("writer lost detached or queued appends: %+v", got.Events)
	}
}

func TestStoreInventoryConcurrentAppendsAndExpiry(t *testing.T) {
	s, clock := lazySegmentStore(t)
	s.PinCapture("sess")
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	started, stop, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	failures := make(chan Inventory, 1)
	var once sync.Once
	join := func() {
		once.Do(func() { close(stop) })
		wstestutil.WaitSignal(t, "inventory reader joined", done)
	}
	t.Cleanup(join)
	go func() {
		defer close(done)
		first := true
		for {
			got := s.Inventory()
			// Resident/pin/metadata counts share one lock. Handle and queue
			// counts are independent samples, so only their own bounds apply.
			if got.ResidentRings != 1 || got.TrackedSessions != 1 || got.PinnedRings < 0 || got.PinnedRings > got.ResidentRings || got.OpenAppendHandles < 0 || got.OpenAppendHandles > 1 || got.QueuedAppends < 0 || got.QueuedAppends > 1 {
				select {
				case failures <- got:
				default:
				}
				return
			}
			if first {
				close(started)
				first = false
			}
			select {
			case <-stop:
				return
			default:
				runtime.Gosched()
			}
		}
	}()
	wstestutil.WaitSignal(t, "inventory reader sampled initial state", started)
	for seq := uint64(2); seq <= 33; seq++ {
		s.PinCapture("sess")
		s.UnpinCapture("sess")
		clock.Advance(appendIdleTTL)
		if err := s.UnloadIdle(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertStoreInventory(t, s, Inventory{ResidentRings: 1, PinnedRings: 1, TrackedSessions: 1})
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolResult))
		flush(t, s)
		assertStoreInventory(t, s, Inventory{ResidentRings: 1, PinnedRings: 1, OpenAppendHandles: 1, TrackedSessions: 1})
	}
	join()
	select {
	case got := <-failures:
		t.Fatalf("invalid concurrent inventory: %+v", got)
	default:
	}
}
