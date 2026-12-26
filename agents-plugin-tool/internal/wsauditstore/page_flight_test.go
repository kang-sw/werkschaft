package wsauditstore

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// gzipHold parks the first archive open made after it is installed; later
// opens pass.
type gzipHold struct {
	entered, released chan struct{}
	free              sync.Once
	opens             atomic.Int32
}

func holdGzip(t *testing.T, s *Store, then func()) *gzipHold {
	t.Helper()
	h := &gzipHold{entered: make(chan struct{}), released: make(chan struct{})}
	orig := openGzip
	swapOpenGzip(t, s, func(r io.Reader) (*gzip.Reader, error) {
		if h.opens.Add(1) == 1 {
			close(h.entered)
			<-h.released
			if then != nil {
				then()
			}
		}
		return orig(r)
	})
	t.Cleanup(h.release)
	return h
}

func (h *gzipHold) release() { h.free.Do(func() { close(h.released) }) }

type flightRead struct {
	page   EventPage
	err    error
	stats  ReadCollector
	cancel context.CancelFunc
	done   chan struct{}
}

func startRead(t *testing.T, s *Store, q EventReadQuery) *flightRead {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &flightRead{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.page, r.err = s.ReadPage(WithReadCollector(ctx, &r.stats), "sess", q)
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "reader joined", r.done) })
	return r
}

func (r *flightRead) wait(t *testing.T) *flightRead {
	t.Helper()
	wstestutil.WaitSignal(t, "read completed", r.done)
	return r
}

func (r *flightRead) counted() ReadStats {
	got := r.stats.Snapshot()
	got.QueueWait = 0 // clock-dependent
	return got
}

// waitFlight waits until the only running scan has n waiting callers.
func waitFlight(t *testing.T, s *Store, n int) *pageFlight {
	t.Helper()
	var only *pageFlight
	wstestutil.Wait(t, fmt.Sprintf("one scan with %d callers", n), func() (bool, string) {
		s.scans.mu.Lock()
		defer s.scans.mu.Unlock()
		for _, fl := range s.scans.running {
			only = fl
		}
		if len(s.scans.running) != 1 || only.waiters != n {
			return false, fmt.Sprintf("running=%d", len(s.scans.running))
		}
		return true, ""
	})
	return only
}

func assertNoFlights(t *testing.T, s *Store) {
	t.Helper()
	s.scans.mu.Lock()
	defer s.scans.mu.Unlock()
	if len(s.scans.running) != 0 {
		t.Fatalf("finished scans still registered: %d", len(s.scans.running))
	}
}

// flightMiss matches nothing, so a cold scan opens every archive exactly once.
func flightMiss() EventReadQuery {
	return EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindUser}, MaxRecords: 10}
}

func flightAll() EventReadQuery { return EventReadQuery{IncludeArchived: true, MaxRecords: 100} }

func TestPageFlightSharesIdenticalColdReads(t *testing.T) {
	const archives = 3
	s := scanStore(t, archives, nil)
	_, alone := readCounted(t, s, flightMiss())
	scanCold(s)
	hold := holdGzip(t, s, nil)
	starter := startRead(t, s, flightMiss())
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	joiner := startRead(t, s, flightMiss())
	waitFlight(t, s, 2)
	hold.release()
	starter.wait(t)
	joiner.wait(t)
	if starter.err != nil || joiner.err != nil || !reflect.DeepEqual(starter.page, joiner.page) {
		t.Fatalf("starter=%+v/%v joiner=%+v/%v", starter.page, starter.err, joiner.page, joiner.err)
	}
	if got := hold.opens.Load(); got != archives {
		t.Fatalf("archive opens=%d want %d", got, archives)
	}
	if starter.counted() != alone || joiner.counted() != (ReadStats{}) {
		t.Fatalf("starter stats=%+v want %+v, joiner stats=%+v want none", starter.counted(), alone, joiner.counted())
	}
	assertNoFlights(t, s)
}

// parkWriter holds the writer goroutine until the returned func runs.
func parkWriter(t *testing.T, s *Store) (release func()) {
	t.Helper()
	entered, released := make(chan struct{}), make(chan struct{})
	if err := s.control(job{kind: jobReadHistory, fn: func() { close(entered); <-released }}); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() { close(released) })
	t.Cleanup(release)
	wstestutil.WaitSignal(t, "writer parked", entered)
	return release
}

func waitQueued(t *testing.T, s *Store, kind jobKind) {
	t.Helper()
	wstestutil.Wait(t, "job queued behind the writer", func() (bool, string) {
		s.qmu.Lock()
		defer s.qmu.Unlock()
		return len(s.queue) == 1 && s.queue[0].kind == kind, fmt.Sprintf("queue=%d", len(s.queue))
	})
}

func TestReadStatsQueueWaitBehindWriter(t *testing.T) {
	s := scanStore(t, 1, nil)
	release := parkWriter(t, s)
	r := startRead(t, s, flightAll())
	waitQueued(t, s, jobFlushRead)
	release()
	r.wait(t)
	if got := r.stats.Snapshot(); r.err != nil || got.Attempts != 1 || got.QueueWait <= 0 {
		t.Fatalf("stats=%+v err=%v", got, r.err)
	}
}

// A read that joins a scan reports its own wait and none of the scan's work.
func TestReadStatsQueueWaitOfJoinedRead(t *testing.T) {
	s := scanStore(t, 1, nil)
	hold := holdGzip(t, s, nil)
	starter := startRead(t, s, flightMiss())
	wstestutil.WaitSignal(t, "scan holds the archive", hold.entered)
	release := parkWriter(t, s)
	joiner := startRead(t, s, flightMiss())
	waitQueued(t, s, jobFlushRead)
	release()
	waitFlight(t, s, 2)
	hold.release()
	starter.wait(t)
	joiner.wait(t)
	if got := joiner.stats.Snapshot(); starter.err != nil || joiner.err != nil || got.QueueWait <= 0 || joiner.counted() != (ReadStats{}) {
		t.Fatalf("joiner stats=%+v errors=%v/%v", got, starter.err, joiner.err)
	}
}

// The attempt is called directly, because ReadPage would add its read barrier's
// wait to the one for publishing the learned coverage.
func TestReadStatsQueueWaitOfCoveragePublication(t *testing.T) {
	s := coverageStore(t)
	info := s.sessions["sess"]
	fence := s.pageFence(info, 0)
	entries, _, inventory := s.segments.snapshotWithSessionRev("sess")
	fence.inventory = inventory
	release := parkWriter(t, s)
	var stats ReadStats
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err = s.pageAttempt(context.Background(), "sess", info, entries, &fence, coverageQuery(), &stats)
	}()
	t.Cleanup(func() { release(); wstestutil.WaitSignal(t, "attempt joined", done) })
	waitQueued(t, s, jobReadHistory)
	release()
	wstestutil.WaitSignal(t, "attempt completed", done)
	if err != nil || !s.historyState("sess").Known || stats.QueueWait <= 0 {
		t.Fatalf("stats=%+v err=%v", stats, err)
	}
}

func TestPageFlightKeysDoNotShare(t *testing.T) {
	s := scanStore(t, 2, nil)
	hold := holdGzip(t, s, nil)
	held := startRead(t, s, flightMiss())
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	// Completes while the other query's scan is parked.
	other := startRead(t, s, flightAll()).wait(t)
	if other.err != nil || len(other.page.Events) == 0 || other.counted().Attempts != 1 {
		t.Fatalf("other query stats=%+v events=%d err=%v", other.counted(), len(other.page.Events), other.err)
	}
	hold.release()
	if held.wait(t); held.err != nil || len(held.page.Events) != 0 {
		t.Fatalf("held query events=%d err=%v", len(held.page.Events), held.err)
	}
}

func TestPageFlightSurvivesStarterCancellation(t *testing.T) {
	s := scanStore(t, 2, nil)
	hold := holdGzip(t, s, nil)
	starter := startRead(t, s, flightAll())
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	joiner := startRead(t, s, flightAll())
	fl := waitFlight(t, s, 2)
	starter.cancel()
	if starter.wait(t); !errors.Is(starter.err, context.Canceled) {
		t.Fatalf("cancelled starter err=%v", starter.err)
	}
	if waitFlight(t, s, 1) != fl {
		t.Fatal("the joined scan was replaced")
	}
	hold.release()
	if joiner.wait(t); joiner.err != nil || len(joiner.page.Events) == 0 {
		t.Fatalf("joiner events=%d err=%v", len(joiner.page.Events), joiner.err)
	}
	// Nobody receives the counters of a scan whose starter left.
	if starter.counted() != (ReadStats{}) || joiner.counted() != (ReadStats{}) {
		t.Fatalf("starter stats=%+v joiner stats=%+v want none", starter.counted(), joiner.counted())
	}
}

func TestPageFlightStopsWithoutCallers(t *testing.T) {
	s := scanStore(t, 3, nil)
	hold := holdGzip(t, s, nil)
	readers := []*flightRead{startRead(t, s, flightMiss()), startRead(t, s, flightMiss())}
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	fl := waitFlight(t, s, 2)
	for _, r := range readers {
		r.cancel()
		if r.wait(t); !errors.Is(r.err, context.Canceled) {
			t.Fatalf("cancelled reader err=%v", r.err)
		}
	}
	assertNoFlights(t, s)
	// The abandoned scan is still parked: a new caller must not join it.
	late := startRead(t, s, flightMiss()).wait(t)
	if late.err != nil || late.counted().Attempts != 1 {
		t.Fatalf("late reader stats=%+v err=%v", late.counted(), late.err)
	}
	opens := hold.opens.Load()
	hold.release()
	wstestutil.WaitSignal(t, "abandoned scan ended", fl.done)
	if !errors.Is(fl.err, context.Canceled) || hold.opens.Load() != opens {
		t.Fatalf("abandoned scan err=%v opened %d more archives", fl.err, hold.opens.Load()-opens)
	}
}

func TestPageFlightCallersOwnTheirPages(t *testing.T) {
	const id = "own"
	s := scanStore(t, 1, nil, scanEvent{seg: 1, id: id, kind: wsaudit.KindToolResult, edit: func(e *wsaudit.Envelope) {
		e.Meta = map[string]any{"nested": map[string]any{"k": "v"}}
	}})
	hold := holdGzip(t, s, nil)
	q := EventReadQuery{IncludeArchived: true, WithContext: true, EventID: id, MaxRecords: 1}
	first := startRead(t, s, q)
	wstestutil.WaitSignal(t, "scan holds the archive", hold.entered)
	second := startRead(t, s, q)
	waitFlight(t, s, 2)
	hold.release()
	first.wait(t)
	second.wait(t)
	if first.err != nil || second.err != nil || len(first.page.Events) != 1 || len(first.page.Origins) != 1 {
		t.Fatalf("first=%+v/%v second err=%v", first.page, first.err, second.err)
	}
	want := clonePage(second.page)
	first.page.Events[0].Meta["nested"].(map[string]any)["k"] = "changed"
	first.page.Events[0].ID = "changed"
	first.page.Origins[0].Position = "changed"
	if !reflect.DeepEqual(second.page, want) {
		t.Fatal("two callers share a page")
	}
	if cached, _ := readCounted(t, s, q); !reflect.DeepEqual(cached, want) {
		t.Fatal("a caller shares the cached page")
	}
}

func TestPageFlightReadsOwnWrite(t *testing.T) {
	s := scanStore(t, 2, nil)
	hold := holdGzip(t, s, nil)
	first := startRead(t, s, flightAll())
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	ev := sourced("sess", 100, wsaudit.KindToolResult)
	ev.ID = "own-write"
	mustAppend(t, s, ev)
	flush(t, s)
	second := startRead(t, s, flightAll()).wait(t) // while the older scan is parked
	if second.err != nil || !slices.Contains(windowIDs(second.page.Events), "own-write") {
		t.Fatalf("second events=%v err=%v", windowIDs(second.page.Events), second.err)
	}
	hold.release()
	if first.wait(t); first.err != nil {
		t.Fatal(first.err)
	}
}

// A joiner keeps its fence when the scan it shares learns coverage, so it
// rejects that result, then reads the page the scan has cached.
func TestPageFlightJoinerAfterLearnedCoverage(t *testing.T) {
	s := coverageStore(t)
	hold := holdGzip(t, s, nil)
	starter := startRead(t, s, coverageQuery())
	wstestutil.WaitSignal(t, "scan holds the archive", hold.entered)
	joiner := startRead(t, s, coverageQuery())
	waitFlight(t, s, 2)
	hold.release()
	starter.wait(t)
	joiner.wait(t)
	if starter.err != nil || joiner.err != nil || starter.page.HistoryUnknown || !reflect.DeepEqual(starter.page, joiner.page) {
		t.Fatalf("starter=%+v/%v joiner=%+v/%v", starter.page, starter.err, joiner.page, joiner.err)
	}
	if starter.counted().Attempts != 1 || joiner.counted() != (ReadStats{}) || int(hold.opens.Load()) != starter.counted().ArchivesOpened {
		t.Fatalf("starter stats=%+v joiner stats=%+v opens=%d", starter.counted(), joiner.counted(), hold.opens.Load())
	}
}

func TestPageFlightPanicFailsEveryCaller(t *testing.T) {
	log := &syncBuffer{}
	s := scanStore(t, 2, func(o *Options) { o.Log = log })
	hold := holdGzip(t, s, func() { panic("broken archive reader") })
	readers := []*flightRead{startRead(t, s, flightMiss()), startRead(t, s, flightMiss())}
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	waitFlight(t, s, 2)
	hold.release()
	for _, r := range readers {
		if r.wait(t); !errors.Is(r.err, errPageScanPanic) || !errors.Is(r.err, ErrUnavailable) {
			t.Fatalf("reader err=%v", r.err)
		}
	}
	if got := log.String(); !strings.Contains(got, "broken archive reader") || !strings.Contains(got, "page_flight.go") {
		t.Fatalf("panic and stack not logged: %q", got)
	}
	assertNoFlights(t, s)
	if after, _ := readCounted(t, s, flightAll()); len(after.Events) == 0 {
		t.Fatal("no events after a failed scan")
	}
}

func TestPageFlightEndsWithStoreClose(t *testing.T) {
	s := scanStore(t, 2, nil)
	hold := holdGzip(t, s, nil)
	reader := startRead(t, s, flightMiss())
	wstestutil.WaitSignal(t, "scan holds the first archive", hold.entered)
	fl := waitFlight(t, s, 1)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = s.Close()
	}()
	wstestutil.WaitSignal(t, "Close cancelled the scan", s.scans.base.Done())
	hold.release()
	wstestutil.WaitSignal(t, "Close returned", closed)
	select {
	case <-fl.done:
	default:
		t.Fatal("Close returned before the scan ended")
	}
	if reader.wait(t); !errors.Is(reader.err, ErrClosed) {
		t.Fatalf("reader err=%v", reader.err)
	}
	if _, err := s.ReadPage(context.Background(), "sess", flightMiss()); !errors.Is(err, ErrClosed) {
		t.Fatalf("read after Close err=%v", err)
	}
}
