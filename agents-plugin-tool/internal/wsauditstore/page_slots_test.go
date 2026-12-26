package wsauditstore

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// slotStore is scanStore with the given slot count (0 for the default). Each
// receive from the returned channel is one attempt that found every slot taken.
func slotStore(t *testing.T, archives, slots int, mutate func(*Options)) (*Store, chan struct{}) {
	t.Helper()
	waiting := make(chan struct{}, 64)
	s := scanStore(t, archives, func(o *Options) {
		o.archiveScanSlots = slots
		o.archiveSlotWaiting = func() { waiting <- struct{}{} }
		if mutate != nil {
			mutate(o)
		}
	})
	return s, waiting
}

// slotMiss is flightMiss under its own flight key for each n.
func slotMiss(n int) EventReadQuery {
	q := flightMiss()
	q.MaxRecords = 10 + n
	return q
}

func assertSlots(t *testing.T, s *Store, held int) {
	t.Helper()
	if got := len(s.archiveSlots); got != held {
		t.Fatalf("held slots=%d want %d", got, held)
	}
}

// fillSlots takes every slot, as that many running scans would.
func fillSlots(s *Store) {
	for range cap(s.archiveSlots) {
		s.archiveSlots <- struct{}{}
	}
}

// slotFlight returns the running scan of q.
func slotFlight(t *testing.T, s *Store, q EventReadQuery) *pageFlight {
	t.Helper()
	want, err := json.Marshal(q.normalized())
	if err != nil {
		t.Fatal(err)
	}
	s.scans.mu.Lock()
	defer s.scans.mu.Unlock()
	for key, fl := range s.scans.running {
		if key.query == string(want) {
			return fl
		}
	}
	t.Fatal("no running scan of the query")
	return nil
}

func TestArchiveSlotsBlockTheNextDistinctScan(t *testing.T) {
	s, waiting := slotStore(t, 1, 0, nil)
	if cap(s.archiveSlots) != archiveScanSlots {
		t.Fatalf("slots=%d want %d", cap(s.archiveSlots), archiveScanSlots)
	}
	// With one archive, every scan opens exactly once, and parks there.
	entered, pass := make(chan struct{}, archiveScanSlots+1), make(chan struct{})
	var opens atomic.Int32
	var once sync.Once
	passAll := func() { once.Do(func() { close(pass) }) }
	orig := openGzip
	swapOpenGzip(t, s, func(r io.Reader) (*gzip.Reader, error) {
		opens.Add(1)
		entered <- struct{}{}
		<-pass
		return orig(r)
	})
	t.Cleanup(passAll)

	var reads []*flightRead
	for i := range archiveScanSlots {
		q := slotMiss(i)
		if i%2 == 1 {
			q.Scan = ScanWholeHistory
		}
		reads = append(reads, startRead(t, s, q))
	}
	for range archiveScanSlots {
		wstestutil.WaitSignal(t, "a scan holds its archive", entered)
	}
	last := slotMiss(archiveScanSlots)
	last.Scan = ScanWholeHistory
	reads = append(reads, startRead(t, s, last))
	wstestutil.WaitSignal(t, "the next scan found no slot", waiting)
	if got := opens.Load(); got != archiveScanSlots {
		t.Fatalf("archive opens=%d want %d", got, archiveScanSlots)
	}
	raw := startRead(t, s, EventReadQuery{MaxRecords: 100}).wait(t)
	if raw.err != nil || len(raw.page.Events) == 0 {
		t.Fatalf("RAW-only read events=%d err=%v", len(raw.page.Events), raw.err)
	}

	pass <- struct{}{} // one scan finishes
	wstestutil.WaitSignal(t, "the waiting scan opened its archive", entered)
	passAll()
	for _, r := range reads {
		if r.wait(t); r.err != nil || r.counted().ArchivesOpened != 1 {
			t.Fatalf("stats=%+v err=%v", r.counted(), r.err)
		}
	}
	assertSlots(t, s, 0)
}

// The second scan opens nothing between the opens of the first, and one attempt
// opening many archives needs one slot only.
func TestArchiveSlotIsHeldForTheWholeAttempt(t *testing.T) {
	const archives = 3
	var ended atomic.Int32
	s, waiting := slotStore(t, archives, 1, func(o *Options) {
		indexOnly(o)                                     // both scans open every archive
		o.pageReuseObserved = func(int) { ended.Add(1) } // still under the slot
	})
	entered, released := make(chan struct{}, 2*archives), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(released) }) }
	endedAtOpen := make(chan int32, 2*archives)
	orig := openGzip
	swapOpenGzip(t, s, func(r io.Reader) (*gzip.Reader, error) {
		endedAtOpen <- ended.Load()
		entered <- struct{}{}
		<-released
		return orig(r)
	})
	t.Cleanup(release)
	first := startRead(t, s, slotMiss(0))
	wstestutil.WaitSignal(t, "first scan holds an archive", entered)
	second := startRead(t, s, slotMiss(1))
	wstestutil.WaitSignal(t, "second scan found no slot", waiting)
	release()
	first.wait(t)
	second.wait(t)
	if first.err != nil || second.err != nil {
		t.Fatalf("first err=%v second err=%v", first.err, second.err)
	}
	close(endedAtOpen)
	var got []int32
	for n := range endedAtOpen {
		got = append(got, n)
	}
	if !slices.Equal(got, []int32{0, 0, 0, 1, 1, 1}) {
		t.Fatalf("attempts ended at each open=%v", got)
	}
	assertSlots(t, s, 0)
}

func TestArchiveSlotIsTakenOnlyToOpenAnArchive(t *testing.T) {
	const id = "the-call"
	s := scanStore(t, 2, func(o *Options) { o.archiveScanSlots = 1 }, callEvent(3, "call", id))
	readCounted(t, s, flightAll())  // caches a page and the metadata
	readCounted(t, s, slotMiss(99)) // the same metadata, no match
	var waits atomic.Int32
	waiting := make(chan struct{}, 1)
	s.opts.archiveSlotWaiting = func() { waits.Add(1); waiting <- struct{}{} }
	fillSlots(s)
	for name, q := range map[string]EventReadQuery{
		"raw only":        {MaxRecords: 100},
		"page cache":      flightAll(),
		"cached metadata": slotMiss(0),
		"live call":       {IncludeArchived: true, WithContext: true, CallID: id},
	} {
		r := startRead(t, s, q).wait(t)
		if r.err != nil || r.counted().ArchivesOpened != 0 || waits.Load() != 0 {
			t.Fatalf("%s: stats=%+v waits=%d err=%v", name, r.counted(), waits.Load(), r.err)
		}
	}
	// Cached metadata selects archived records; decoding them opens an archive.
	q := flightAll()
	q.MaxRecords++
	decode := startRead(t, s, q)
	wstestutil.WaitSignal(t, "the decode pass found no slot", waiting)
	<-s.archiveSlots
	if decode.wait(t); decode.err != nil || decode.counted().ArchivesOpened != 2 {
		t.Fatalf("stats=%+v err=%v", decode.counted(), decode.err)
	}
	assertSlots(t, s, 0)
}

func TestArchiveSlotWaiterCancelled(t *testing.T) {
	s, waiting := slotStore(t, 1, 1, nil)
	hold := holdGzip(t, s, nil)
	first := startRead(t, s, slotMiss(0))
	wstestutil.WaitSignal(t, "scan holds the archive", hold.entered)
	waiter := startRead(t, s, slotMiss(1))
	wstestutil.WaitSignal(t, "the waiter found no slot", waiting)
	fl := slotFlight(t, s, slotMiss(1))
	waiter.cancel()
	if waiter.wait(t); !errors.Is(waiter.err, context.Canceled) {
		t.Fatalf("cancelled waiter err=%v", waiter.err)
	}
	wstestutil.WaitSignal(t, "the waiting scan ended", fl.done)
	if !errors.Is(fl.err, context.Canceled) || hold.opens.Load() != 1 {
		t.Fatalf("waiting scan err=%v opens=%d", fl.err, hold.opens.Load())
	}
	assertSlots(t, s, 1)
	hold.release()
	if first.wait(t); first.err != nil {
		t.Fatal(first.err)
	}
	assertSlots(t, s, 0)
	scanCold(s)
	if _, got := readCounted(t, s, slotMiss(2)); got.ArchivesOpened != 1 {
		t.Fatalf("read after a cancelled waiter stats=%+v", got)
	}
}

func TestArchiveSlotWaiterEndsWithStoreClose(t *testing.T) {
	s, waiting := slotStore(t, 1, 1, nil)
	hold := holdGzip(t, s, nil)
	first := startRead(t, s, slotMiss(0))
	wstestutil.WaitSignal(t, "scan holds the archive", hold.entered)
	waiter := startRead(t, s, slotMiss(1))
	wstestutil.WaitSignal(t, "the waiter found no slot", waiting)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = s.Close()
	}()
	// The slot is still held: only the close can end the waiter.
	if waiter.wait(t); !errors.Is(waiter.err, ErrClosed) {
		t.Fatalf("waiter err=%v", waiter.err)
	}
	hold.release()
	wstestutil.WaitSignal(t, "Close returned", closed)
	if first.wait(t); !errors.Is(first.err, ErrClosed) || hold.opens.Load() != 1 {
		t.Fatalf("holder err=%v opens=%d", first.err, hold.opens.Load())
	}
	assertSlots(t, s, 0)
}

func TestArchiveSlotReleasedByFailedScan(t *testing.T) {
	broken := errors.New("broken archive reader")
	for name, tc := range map[string]struct {
		fail func() (*gzip.Reader, error)
		want error
	}{
		"panic": {func() (*gzip.Reader, error) { panic(broken) }, errPageScanPanic},
		"error": {func() (*gzip.Reader, error) { return nil, broken }, broken},
	} {
		t.Run(name, func(t *testing.T) {
			s, waiting := slotStore(t, 1, 1, func(o *Options) { o.Log = &syncBuffer{} })
			entered, released := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(released) }) }
			var opens atomic.Int32
			orig := openGzip
			swapOpenGzip(t, s, func(r io.Reader) (*gzip.Reader, error) {
				if opens.Add(1) > 1 {
					return orig(r)
				}
				close(entered)
				<-released
				return tc.fail()
			})
			t.Cleanup(release)
			failing := startRead(t, s, slotMiss(0))
			wstestutil.WaitSignal(t, "scan holds the archive", entered)
			waiter := startRead(t, s, slotMiss(1))
			wstestutil.WaitSignal(t, "the waiter found no slot", waiting)
			release()
			if failing.wait(t); !errors.Is(failing.err, tc.want) {
				t.Fatalf("failing read err=%v", failing.err)
			}
			if waiter.wait(t); waiter.err != nil || waiter.counted().ArchivesOpened != 1 {
				t.Fatalf("waiter stats=%+v err=%v", waiter.counted(), waiter.err)
			}
			assertSlots(t, s, 0)
		})
	}
}

// The holder waits on the writer to publish coverage while another scan of the
// same session waits for its slot.
func TestArchiveSlotHolderPublishesCoverage(t *testing.T) {
	s := coverageStore(t)
	waiting := make(chan struct{}, 8)
	s.archiveSlots = make(chan struct{}, 1)
	s.opts.archiveSlotWaiting = func() { waiting <- struct{}{} }
	hold := holdGzip(t, s, nil)
	learner := startRead(t, s, coverageQuery())
	wstestutil.WaitSignal(t, "scan holds the archive", hold.entered)
	other := startRead(t, s, EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindUser}, MaxRecords: 1})
	wstestutil.WaitSignal(t, "the other scan found no slot", waiting)
	hold.release()
	learner.wait(t)
	other.wait(t)
	if learner.err != nil || learner.page.HistoryUnknown || learner.counted().Attempts != 1 {
		t.Fatalf("learner page=%+v stats=%+v err=%v", learner.page, learner.counted(), learner.err)
	}
	if other.err != nil || other.page.HistoryUnknown {
		t.Fatalf("other page=%+v err=%v", other.page, other.err)
	}
	assertSlots(t, s, 0)
}
