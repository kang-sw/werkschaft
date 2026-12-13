package wsauditstore

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func closedSession(string) bool { return false }

func TestRetentionRuntimeWriterCoalescesPressure(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), func(o *Options) { o.IdleCheckInterval = -1 })
	mustAppend(t, s, sourced("parked", 1, wsaudit.KindToolResult))
	flush(t, s)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	var start uint64
	var heldErr error
	go func() {
		defer close(done)
		_, heldErr = s.call(context.Background(), job{kind: jobBarrier, fn: func() {
			s.limits.RawBytes = 1 // deliberate soft excess for every queued write
			start = s.retentionPasses.Load()
			close(entered)
			<-release
		}})
	}()
	defer func() { free(); <-done }()
	wstestutil.WaitSignal(t, "writer held before queued burst", entered)
	for seq := uint64(2); seq <= 101; seq++ {
		mustAppend(t, s, sourced("parked", seq, wsaudit.KindToolResult))
	}
	free()
	wstestutil.WaitSignal(t, "writer released", done)
	if heldErr != nil {
		t.Fatal(heldErr)
	}
	windowWriter(t, s, func() error {
		if passes := s.retentionPasses.Load() - start; passes != 1 {
			return fmt.Errorf("100 cap-crossing appends ran %d passes, want 1", passes)
		}
		return nil
	})
	if len(events(t, s, "parked")) != 101 {
		t.Fatal("coalesced pressure lost protected records")
	}
	retentionAccounting(t, s)
}

func TestRetentionRuntimeHardSessionCapWithTiersSmall(t *testing.T) {
	testRetentionRuntimeHardSessionCapWithTiers(t, fastStress)
}

func testRetentionRuntimeHardSessionCapWithTiers(t *testing.T, sc stressScale) {
	for _, windows := range []bool{false, true} {
		t.Run(fmt.Sprint(windows), func(t *testing.T) {
			s, _ := sc.open(t, tempRoot(t), func(o *Options) {
				o.Limits = sc.lim(Limits{SessionBytes: 4 * mib, TotalBytes: 6 * mib, RawBytes: mib, BodyBytes: 256 * kib, Retention: 365 * 24 * time.Hour})
				o.IdleCheckInterval = -1
			})
			for seq := uint64(1); seq <= 40; seq++ {
				retentionPayloadSized(t, s, sc.n(250*1024), "sess", seq, windows && seq%4 == 0)
				if seq%4 == 0 {
					flush(t, s)
				}
			}
			flush(t, s)
			h := s.historyState("sess")
			if diskBytes(t, filepath.Join(s.opts.Root, "sess")) > s.limits.EffectiveSessionBytes() {
				t.Fatal("hard session cap was bypassed by RAW soft excess")
			}
			if !h.Known || h.Cut == windows || (h.ArchiveSegments > 0) != windows {
				t.Fatalf("windowed=%v history=%+v", windows, h)
			}
			v := view(t, s, "sess")
			if len(v.Events) == 0 || v.Events[len(v.Events)-1].Seq != 40 {
				t.Fatal("session cap lost its newest recovery segment")
			}
			retentionAccounting(t, s)
		})
	}
}

func TestRetentionRuntimeHistorySurvivesUnloadAndReopen(t *testing.T) {
	root := tempRoot(t)
	opts := func(o *Options) {
		o.Limits = Limits{SessionBytes: 8 * mib, TotalBytes: 64 * mib, RawBytes: mib, BodyBytes: 256 * kib, Retention: 365 * 24 * time.Hour}
		o.IdleCheckInterval = -1
	}
	s, _ := openTest(t, root, opts)
	for seq := uint64(1); seq <= 12; seq++ {
		retentionPayload(t, s, "sess", seq, seq%4 == 2)
		flush(t, s)
	}
	assertHistory := func(s *Store, cut bool) {
		t.Helper()
		loaded(t, s, "sess")
		h := s.historyState("sess")
		if !h.Known || h.Cut != cut || (!cut && !h.ArchivedPrefix) || !h.WindowKnown {
			t.Fatalf("history=%+v want cut=%v", h, cut)
		}
		historyUnload(t, s)
		if h := s.historyState("sess"); !h.Known || h.Cut != cut {
			t.Fatalf("unloaded history=%+v want cut=%v", h, cut)
		}
		historyAssertView(t, s, cut)
	}
	assertHistory(s, false)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, opts)
	assertHistory(reopened, false)
	// Real total-cap deletion of archived copies must remain a cut through a
	// cold writer pass and another restart, unlike a representation change.
	windowWriter(t, reopened, func() error {
		reopened.limits.TotalBytes = 1
		reopened.retentionPending = true
		return nil
	})
	flush(t, reopened)
	assertHistory(reopened, true)
	retentionAccounting(t, reopened)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	final, _ := openTest(t, root, opts)
	assertHistory(final, true)
}

func TestRetentionRuntimeAliveCloseAndParkedProtection(t *testing.T) {
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	var closed atomic.Bool
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.Limits = Limits{SessionBytes: 8 * mib, TotalBytes: 64 * mib, RawBytes: mib, BodyBytes: 256 * kib, Retention: 24 * time.Hour}
		o.Now = clock.Now
		o.IsAlive = func(id string) bool { return id != "closing" || !closed.Load() }
		o.IdleCheckInterval = -1
	})
	for seq := uint64(1); seq <= 10; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	retentionPayload(t, s, "closing", 1, false)
	flush(t, s)
	if s.historyState("closing").ArchiveSegments != 0 {
		t.Fatal("alive current tail frozen")
	}
	clock.Advance(time.Hour)
	s.Touch("closing", clock.Now()) // lifecycle activity cannot change data age
	flush(t, s)
	closed.Store(true)
	if err := s.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h := s.historyState("closing"); !h.ArchivedPrefix || h.Cut {
		t.Fatalf("closed history=%+v", h)
	}
	if s.historyState("parked").ArchiveSegments != 0 || len(events(t, s, "parked")) != 10 {
		t.Fatal("parked pre-first-cut window lost protection")
	}
	windowWriter(t, s, func() error {
		if r := s.sessions["closing"].ring; r != nil && r.file != nil {
			return fmt.Errorf("closed append handle remains open")
		}
		return nil
	})
	retentionAccounting(t, s)
}

func TestRetentionRuntimeHeldReaderDefersUnlinkUntilSweep(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	held.Store(true)
	var once sync.Once
	free := func() { once.Do(func() { held.Store(false); close(release) }) }
	originalRead, originalRemove := readRecord, removeFile
	var borrowed atomic.Bool
	var attempts atomic.Int64
	rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))
	readRecord = func(f *os.File, b []byte, off int64) (int, error) {
		if f.Name() == rawPath && borrowed.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return originalRead(f, b, off)
	}
	// Model Windows/AV refusal while a snapshot owns the RAW handle, on every
	// test platform. The actual held reader must still finish from that handle.
	removeFile = func(path string) error {
		if path == rawPath {
			attempts.Add(1)
			if held.Load() {
				return fs.ErrPermission
			}
		}
		return originalRemove(path)
	}
	var got View
	var readErr error
	go func() { defer close(done); got, readErr = s.View(context.Background(), "sess") }()
	defer func() { free(); <-done; readRecord, removeFile = originalRead, originalRemove }()
	wstestutil.WaitSignal(t, "snapshot borrowed RAW handle", entered)
	windowWriter(t, s, func() error { s.limits.RawBytes = 1; return nil })
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s)
	if raw, zip := retentionHasSeq(s, "sess", first.id.seq); !raw || !zip || attempts.Load() != 1 {
		t.Fatalf("failed unlink RAW=%v archive=%v attempts=%d", raw, zip, attempts.Load())
	}
	free()
	wstestutil.WaitSignal(t, "borrowed snapshot completed", done)
	if readErr != nil || len(got.Events) != 2 || got.Cut {
		t.Fatalf("borrowed view=%+v err=%v", got, readErr)
	}
	mustAppend(t, s, sourced("sess", 4, wsaudit.KindToolResult))
	flush(t, s)
	if attempts.Load() != 1 {
		t.Fatal("pressure append reset unlink backoff")
	}
	if err := s.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if raw, zip := retentionHasSeq(s, "sess", first.id.seq); raw || !zip {
		t.Fatal("sweep did not finish deferred unlink")
	}
	if h := s.historyState("sess"); h.Cut || !h.ArchivedPrefix {
		t.Fatalf("dual-copy history=%+v", h)
	}
	retentionAccounting(t, s)
}

func TestRetentionRuntimeSteadyAppendAndInteractiveIO(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), func(o *Options) { o.IdleCheckInterval = -1 })
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	windowWriter(t, s, func() error { s.limits.RawBytes = 1; return nil })
	before := wsstate.FileIOCounters()
	for seq := uint64(2); seq <= 12; seq++ {
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolResult))
		flush(t, s)
	}
	after := wsstate.FileIOCounters()
	if writes, ops := after["file_io_write"]-before["file_io_write"], after["file_io_total"]-before["file_io_total"]; writes != 11 || ops != 11 {
		t.Fatalf("11 appends with retention active: writes=%d operations=%d", writes, ops)
	}
	_ = view(t, s, "sess") // warm the existing body cache
	before = wsstate.FileIOCounters()
	_ = s.Recover("sess", "holder:1")
	_ = s.Retained("sess", wsaudit.SourceID{Source: "holder:1", Seq: 1})
	_ = s.historyState("sess")
	_ = view(t, s, "sess")
	if n := wsstate.FileIOCounters()["file_io_total"] - before["file_io_total"]; n != 0 {
		t.Fatalf("interactive cached reads performed %d file operations", n)
	}
	windowWriter(t, s, func() error {
		if s.retentionPending {
			return fmt.Errorf("interactive reads scheduled retention")
		}
		return nil
	})
}

func TestRetentionRuntimeStartupRunsOnePassAfterRegistryGate(t *testing.T) {
	for _, deferred := range []bool{false, true} {
		t.Run(fmt.Sprint(deferred), func(t *testing.T) {
			seed, _, _ := archiveSeed(t, nil)
			root := seed.opts.Root
			if err := seed.Close(); err != nil {
				t.Fatal(err)
			}
			s, _ := openTest(t, root, func(o *Options) {
				o.DeferFirstSweep = deferred
				o.IsAlive = closedSession
				o.IdleCheckInterval = -1
			})
			windowWriter(t, s, func() error {
				want := uint64(1)
				if deferred {
					want = 0
				}
				if passes := s.retentionPasses.Load(); passes != want {
					return fmt.Errorf("startup passes=%d want=%d", passes, want)
				}
				return nil
			})
			if deferred {
				if len(events(t, s, "sess")) != 2 {
					t.Fatal("registry gate changed data")
				}
				if err := s.Sweep(context.Background()); err != nil {
					t.Fatal(err)
				}
				windowWriter(t, s, func() error {
					if passes := s.retentionPasses.Load(); passes != 1 {
						return fmt.Errorf("first registry refresh ran %d passes", passes)
					}
					return nil
				})
			}
		})
	}
}

func TestRetentionRuntimeSweepWaitsForDeferredInventoryPass(t *testing.T) {
	seed, _, _ := archiveSeed(t, nil)
	root := seed.opts.Root
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	defer free()
	s, err := Open(Options{
		Root: root, SweepInterval: -1, IdleCheckInterval: -1, DeferFirstSweep: true,
		scanBefore: func(ctx context.Context, dir string) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	wstestutil.WaitSignal(t, "scanner held before inventory completion", entered)
	done := make(chan struct{})
	var sweepErr error
	go func() { defer close(done); sweepErr = s.Sweep(context.Background()) }()
	defer func() { free(); <-done }()
	// Observe the actual writer dispatch while the scanner is held. Access
	// writer-owned flags only inside its barrier callback.
	wstestutil.Wait(t, "sweep deferred behind initial inventory", func() (bool, string) {
		var deferred bool
		windowWriter(t, s, func() error {
			deferred = s.sweepDeferred && s.retentionStarted && !s.inventoryReady
			if s.retentionPasses.Load() != 0 {
				return fmt.Errorf("pass ran before inventory readiness")
			}
			return nil
		})
		return deferred, fmt.Sprintf("deferred=%v", deferred)
	})
	select {
	case <-done:
		t.Fatal("Sweep returned before the deferred pass")
	default:
	}
	free()
	wstestutil.WaitSignal(t, "Sweep acknowledged ready-inventory retention", done)
	if sweepErr != nil {
		t.Fatal(sweepErr)
	}
	windowWriter(t, s, func() error {
		if passes := s.retentionPasses.Load(); !s.inventoryReady || s.sweepDeferred || passes != 1 {
			return fmt.Errorf("Sweep acknowledgment: ready=%v deferred=%v passes=%d", s.inventoryReady, s.sweepDeferred, passes)
		}
		return nil
	})
}

func assertRetentionRecoveryHeader(t *testing.T, dir string) {
	t.Helper()
	segs, _, err := listSegments(dir)
	if err != nil || len(segs) == 0 {
		t.Fatalf("missing recovery tail: %v", err)
	}
	head, err := readHead(filepath.Join(dir, segmentName(segs[len(segs)-1].seq)), int(HeaderBound)+1)
	if err != nil || !completeHeader(head) {
		t.Fatalf("invalid recovery snapshot: %v", err)
	}
}

// Retiring a segment can preserve one cold copy or delete it under total
// pressure. Both replace whole-ring eviction without repeating work.
func assertRetentionRetiredOnce(t *testing.T, s *Store, session string, seq uint64, log string) {
	t.Helper()
	entries, _ := s.segments.snapshot(session)
	for _, seg := range entries {
		if seg.id.seq == seq {
			if seg.raw || len(seg.archiveCopies) != 1 {
				t.Fatalf("retired segment=%+v", seg)
			}
			return
		}
	}
	if n := strings.Count(log, fmt.Sprintf("delete segment %d of session %s", seq, session)); n != 1 {
		t.Fatalf("old segment retired %d times: %s", n, log)
	}
}
