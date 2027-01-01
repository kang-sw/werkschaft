package wsauditstore

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestPinnedAppendIdleExpiryPreservesViewAndReopensFittingTail(t *testing.T) {
	s, clock := lazySegmentStore(t)
	s.PinCapture("sess")
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	r := s.sessions["sess"].view.Load()
	want := view(t, s, "sess")
	assertStoreInventory(t, s, Inventory{ResidentRings: 1, PinnedRings: 1, OpenAppendHandles: 1, TrackedSessions: 1})
	var appendFile *os.File
	var seq, revision uint64
	var cached *View
	windowWriter(t, s, func() error {
		appendFile, seq = r.file, r.writeSeq
		r.view.RLock()
		cached, revision = r.cached, r.revision
		r.view.RUnlock()
		return nil
	})
	if appendFile == nil || cached == nil {
		t.Fatal("fixture needs an open append file and a cached view")
	}
	clock.Advance(2*time.Minute - time.Nanosecond)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		if r.file != appendFile {
			return fmt.Errorf("pinned append expired before two minutes")
		}
		return nil
	})
	assertStoreInventory(t, s, Inventory{ResidentRings: 1, PinnedRings: 1, OpenAppendHandles: 1, TrackedSessions: 1})
	clock.Advance(time.Nanosecond)
	// jobUnloadIdle calls the same evictIdleRings(true, nil) idle turn as the
	// writer ticker, while the injected clock makes the boundary exact.
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		if r.file != nil || r.appendIdle.entry != nil {
			return fmt.Errorf("idle pinned append handle remains registered")
		}
		r.view.RLock()
		defer r.view.RUnlock()
		if r.cached != cached || r.revision != revision || r.writeSeq != seq {
			return fmt.Errorf("append expiry changed published state")
		}
		return nil
	})
	lazySegmentAssertClosed(t, appendFile)
	assertStoreInventory(t, s, Inventory{ResidentRings: 1, PinnedRings: 1, TrackedSessions: 1})
	if !isRingLoaded(t, s, "sess") {
		t.Fatal("append expiry unloaded a pinned ring")
	}
	before := wsstate.FileIOCounters()
	got := view(t, s, "sess")
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(got, want) || after["file_io_total"] != before["file_io_total"] {
		t.Fatal("idle pinned view changed or touched disk")
	}
	before = wsstate.FileIOCounters()
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
	flush(t, s)
	after = wsstate.FileIOCounters()
	assertStoreInventory(t, s, Inventory{ResidentRings: 1, PinnedRings: 1, OpenAppendHandles: 1, TrackedSessions: 1})
	if opens := after["file_io_open_file"] - before["file_io_open_file"]; opens != 1 {
		t.Fatalf("fitting append opens=%d want one tail reopen", opens)
	}
	windowWriter(t, s, func() error {
		if r.file == nil || r.file == appendFile || r.writeSeq != seq || len(r.segs) != 1 {
			return fmt.Errorf("fitting append rotated or failed to reopen the existing tail")
		}
		r.view.RLock()
		defer r.view.RUnlock()
		if r.cached != nil || r.revision == revision {
			return fmt.Errorf("append failed to invalidate the cached view")
		}
		return nil
	})
	if got := view(t, s, "sess"); !reflect.DeepEqual(windowIDs(got.Events), []string{"ev-1", "ev-2"}) {
		t.Fatalf("view after reopened append: %+v", got)
	}
	before = wsstate.FileIOCounters()
	for seq := uint64(3); seq <= 6; seq++ {
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolResult))
	}
	flush(t, s)
	after = wsstate.FileIOCounters()
	if opens := after["file_io_open_file"] - before["file_io_open_file"]; opens != 0 {
		t.Fatalf("steady writes after reopen opened %d files", opens)
	}
}

func TestPinnedAppendIdleResumesBatchPastUnpinnedAndRefreshed(t *testing.T) {
	s, clock := lazySegmentStore(t)
	const unpinned, count = 2, 37
	rings := make([]*ring, count)
	files := make([]*os.File, count)
	for i := range rings {
		session := fmt.Sprintf("sess-%02d", i)
		if i >= unpinned {
			s.PinCapture(session)
		}
		mustAppend(t, s, sourced(session, 1, wsaudit.KindToolResult))
		flush(t, s) // Fix queue order independently of writer batch grouping.
		rings[i] = s.sessions[session].view.Load()
	}
	windowWriter(t, s, func() error {
		if s.appendIdle.open.Len() != count {
			return fmt.Errorf("open queue=%d want %d", s.appendIdle.open.Len(), count)
		}
		for i, r := range rings {
			files[i] = r.file
			if r.file == nil {
				return fmt.Errorf("fixture ring %d has no append handle", i)
			}
		}
		return nil
	})
	clock.Advance(2 * time.Minute)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		for i, r := range rings {
			closed := i >= unpinned && i < 32
			if (r.file == nil) != closed {
				return fmt.Errorf("first 32-entry pass: ring %d file=%v", i, r.file)
			}
		}
		if s.appendIdle.next != rings[32].appendIdle.entry {
			return fmt.Errorf("idle pass did not preserve its continuation")
		}
		return nil
	})
	for i := unpinned; i < 32; i++ {
		lazySegmentAssertClosed(t, files[i])
	}
	// Refresh exactly the continuation entry through a real append; removing
	// it from the cursor must not strand the expired entries that follow it.
	mustAppend(t, s, sourced("sess-32", 2, wsaudit.KindToolResult))
	flush(t, s)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	check := func(refreshedExpired bool) {
		t.Helper()
		windowWriter(t, s, func() error {
			for i, r := range rings {
				open := i < unpinned || (i == 32 && !refreshedExpired)
				if (r.file != nil) != open {
					return fmt.Errorf("ring %d open=%v want %v", i, r.file != nil, open)
				}
				if open && r.file != files[i] {
					return fmt.Errorf("live ring %d changed handles", i)
				}
			}
			want := unpinned
			if !refreshedExpired {
				want++
			}
			if s.appendIdle.open.Len() != want {
				return fmt.Errorf("queue retained %d handles want %d", s.appendIdle.open.Len(), want)
			}
			return nil
		})
	}
	check(false)
	for i := 33; i < count; i++ {
		lazySegmentAssertClosed(t, files[i])
	}
	// Revisit skipped entries once while the refreshed tail is still young.
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	check(false)
	clock.Advance(2 * time.Minute)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	check(true)
	lazySegmentAssertClosed(t, files[32])
	for i := 0; i < unpinned; i++ {
		if closed, err := handleClosed(files[i]); closed || err != nil {
			t.Fatalf("pinned expiry closed live unpinned ring %d: %v", i, err)
		}
	}
	if s.LoadedRings() != count {
		t.Fatal("pinned handle expiry unloaded live rings")
	}
}
