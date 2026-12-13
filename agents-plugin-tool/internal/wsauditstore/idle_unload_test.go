package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// handleClosed reports whether f's OS handle was released by Close, with the
// error Stat returned. Unix Stat checks the File first and reports
// os.ErrClosed; Windows Stat skips that check and calls GetFileType on the
// handle, which Close has already replaced with InvalidHandle, so it fails with
// "The handle is invalid" instead. Fd exposes that sentinel directly.
func handleClosed(f *os.File) (bool, error) {
	_, err := f.Stat()
	return errors.Is(err, os.ErrClosed) || runtime.GOOS == "windows" && f.Fd() == ^uintptr(0), err
}

func isRingLoaded(t *testing.T, s *Store, session string) bool {
	t.Helper()
	dir := sessionDirName(wsaudit.NormalizeID(session))
	s.mu.Lock()
	info := s.sessions[dir]
	var inMap bool
	if info != nil {
		_, inMap = s.resident[info]
	}
	s.mu.Unlock()
	if info == nil {
		return false
	}
	return inMap && info.view.Load() != nil && info.led.Load() != nil
}

func TestIdleTTLUnloadsIdleUnpinnedRingsOnly(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	mustAppend(t, s, sourced("s1", 1, wsaudit.KindToolCall))
	mustAppend(t, s, sourced("s2", 1, wsaudit.KindToolCall))
	flush(t, s)
	if got := s.LoadedRings(); got != 2 {
		t.Fatalf("LoadedRings = %d, want 2", got)
	}

	// Capture s1's ring and open segment handle before idle unload so the test
	// observes the actual handle close rather than map state alone.
	var s1Ring *ring
	var s1File *os.File
	if _, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
		s.mu.Lock()
		info := s.sessions[sessionDirName("s1")]
		s.mu.Unlock()
		info.mu.Lock()
		s1Ring = info.ring
		if s1Ring != nil {
			s1File = s1Ring.file
		}
		info.mu.Unlock()
	}}); err != nil {
		t.Fatal(err)
	}
	if s1Ring == nil || s1File == nil {
		t.Fatalf("expected s1 ring and open handle before unload: ring=%v file=%v", s1Ring, s1File)
	}

	// Advance 10m and refresh s2 via Recover; advance another 6m so s1 is 16m
	// idle (>= 15m DefaultIdleTTL) while s2 is 6m idle (< 15m).
	clock.Advance(10 * time.Minute)
	_ = s.Recover("s2", "holder:1")
	clock.Advance(6 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}

	if got := s.LoadedRings(); got != 1 {
		t.Fatalf("LoadedRings after TTL = %d, want 1", got)
	}
	if isRingLoaded(t, s, "s1") {
		t.Fatal("s1 remained loaded past 15m idle TTL")
	}
	if s1Ring.file != nil {
		t.Fatal("s1 ring still references segment *os.File after idle unload")
	}
	if closed, err := handleClosed(s1File); !closed {
		t.Fatalf("s1 segment file was not closed on idle unload: Stat err = %v, want a closed handle", err)
	}
	if !isRingLoaded(t, s, "s2") {
		t.Fatal("s2 was unloaded despite recent Recover activity")
	}

	// Idle unload must delete no data on disk; cold View answers identically
	// without loading s1 back into memory.
	v, err := s.View(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Events) != 1 || v.Events[0].ID != "ev-1" {
		t.Fatalf("cold View of unloaded s1 = %+v, want ev-1", v.Events)
	}
	if isRingLoaded(t, s, "s1") {
		t.Fatal("cold View reloaded s1")
	}
}

func TestIdlePeriodicTickerUnloadsIdleRings(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = 15 * time.Millisecond
	})

	mustAppend(t, s, sourced("tick-s1", 1, wsaudit.KindToolCall))
	flush(t, s)
	if got := s.LoadedRings(); got != 1 {
		t.Fatalf("LoadedRings = %d, want 1", got)
	}

	clock.Advance(16 * time.Minute)
	deadline := time.Now().Add(5 * time.Second)
	for s.LoadedRings() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("periodic idle ticker did not unload ring; LoadedRings = %d", s.LoadedRings())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestIdleLRUCeilingEvictsOldestUnpinnedWithinTTL(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	// Exercise DefaultMaxLoadedRings within DefaultIdleTTL (15m).
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleCheckInterval = -1
	})

	const total = DefaultMaxLoadedRings + 6
	for i := 0; i < total; i++ {
		clock.Advance(time.Second) // all within total seconds, well under 15m TTL
		mustAppend(t, s, sourced(fmt.Sprintf("s%03d", i), 1, wsaudit.KindToolCall))
		flush(t, s)
	}
	if got := s.LoadedRings(); got != DefaultMaxLoadedRings {
		t.Fatalf("LoadedRings = %d, want %d", got, DefaultMaxLoadedRings)
	}
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("s%03d", i)
		if isRingLoaded(t, s, name) {
			t.Fatalf("oldest unpinned ring %s was not evicted by %d-ring LRU ceiling", name, DefaultMaxLoadedRings)
		}
	}
	for i := 6; i < total; i++ {
		name := fmt.Sprintf("s%03d", i)
		if !isRingLoaded(t, s, name) {
			t.Fatalf("recent ring %s was unexpectedly evicted", name)
		}
	}
}

func TestIdlePinnedRingsSkipEvictionAndDrainOnUnpin(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.MaxLoadedRings = 4
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	// Pin 6 rings (>= MaxLoadedRings): all 6 stay loaded even past TTL.
	for i := 0; i < 6; i++ {
		name := fmt.Sprintf("p%d", i)
		s.PinCapture(name)
		clock.Advance(time.Second)
		mustAppend(t, s, sourced(name, 1, wsaudit.KindToolCall))
	}
	flush(t, s)
	if got := s.LoadedRings(); got != 6 {
		t.Fatalf("LoadedRings with 6 pinned = %d, want 6", got)
	}

	// Refcount test: double-pin p5, then unpin once -> still pinned.
	s.PinCapture("p5")
	s.UnpinCapture("p5")

	// Unpinned rings touched while >= MaxLoadedRings are pinned drain to 0.
	for _, u := range []string{"u0", "u1"} {
		clock.Advance(time.Second)
		mustAppend(t, s, sourced(u, 1, wsaudit.KindToolCall))
	}
	flush(t, s)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadedRings(); got != 6 {
		t.Fatalf("LoadedRings with 6 pinned + 2 unpinned = %d, want 6 (unpinned drained to 0)", got)
	}
	for _, u := range []string{"u0", "u1"} {
		if isRingLoaded(t, s, u) {
			t.Fatalf("unpinned ring %s stayed loaded while >= MaxLoadedRings were pinned", u)
		}
	}

	// Advance past TTL: pinned rings still stay loaded.
	clock.Advance(30 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadedRings(); got != 6 {
		t.Fatalf("pinned rings were unloaded past TTL: LoadedRings = %d, want 6", got)
	}

	// Detach p0..p3: total loaded rings automatically drain back down to cap (4).
	for i := 0; i < 4; i++ {
		clock.Advance(time.Second)
		s.UnpinCapture(fmt.Sprintf("p%d", i))
	}
	flush(t, s)
	if got := s.LoadedRings(); got != 4 {
		t.Fatalf("LoadedRings after unpinning 4 of 6 = %d, want 4", got)
	}
	if !isRingLoaded(t, s, "p4") || !isRingLoaded(t, s, "p5") {
		t.Fatal("still-pinned rings p4/p5 were evicted")
	}
	if isRingLoaded(t, s, "p0") || isRingLoaded(t, s, "p1") {
		t.Fatal("oldest unpinned rings p0/p1 were not evicted first")
	}

	// Unpinning p5's final pin allows TTL to unload it once idle.
	s.UnpinCapture("p5")
	clock.Advance(20 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadedRings(); got != 1 || !isRingLoaded(t, s, "p4") {
		t.Fatalf("expected only still-pinned p4 loaded; LoadedRings=%d, p4=%v", got, isRingLoaded(t, s, "p4"))
	}
}

func TestIdleLastActiveRefreshedWithoutMutatingLastSeen(t *testing.T) {
	root := tempRoot(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	clock := &fakeClock{now: t0}
	lim := DefaultLimits()
	lim.Retention = 7 * 24 * time.Hour
	s, _ := openTest(t, root, func(o *Options) {
		o.IsAlive = closedSession
		o.Limits = lim
		o.Now = clock.Now
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	sessions := []string{"rec", "ret", "comp", "pin", "unpin", "app"}
	for _, name := range sessions {
		mustAppend(t, s, sourced(name, 1, wsaudit.KindToolCall))
	}
	flush(t, s)

	// Record initial persisted lastSeen for every ring.
	readLastSeen := func(name string) time.Time {
		var got time.Time
		if _, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
			s.mu.Lock()
			if info := s.sessions[sessionDirName(name)]; info != nil {
				got = info.lastSeen
			}
			s.mu.Unlock()
		}}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, name := range sessions {
		if got := readLastSeen(name); !got.Equal(t0) {
			t.Fatalf("%s initial lastSeen = %v, want %v", name, got, t0)
		}
	}

	// Advance 10m and exercise each activity trigger.
	clock.Advance(10 * time.Minute)
	_ = s.Recover("rec", "holder:1")
	_ = s.Retained("ret", wsaudit.SourceID{Source: "holder:1", Seq: 1})
	if _, _, err := s.RecoverCompactionBaseline(ctx, "comp", "holder:1"); err != nil {
		t.Fatal(err)
	}
	s.PinCapture("pin")
	s.PinCapture("unpin")
	clock.Advance(time.Minute)
	s.UnpinCapture("unpin")
	// Duplicate AppendSourced refreshes lastActive without mutating lastSeen.
	_ = s.AppendSourced(ctx, wsaudit.SourceID{Source: "holder:1", Seq: 1}, wsaudit.SourceID{Source: "holder:1", Seq: 1}, sourced("app", 1, wsaudit.KindToolCall).Envelope)
	flush(t, s)

	// None of these idle activity refreshes may mutate info.lastSeen.
	for _, name := range sessions {
		if got := readLastSeen(name); !got.Equal(t0) {
			t.Fatalf("%s lastSeen mutated by idle activity: got %v, want %v", name, got, t0)
		}
	}

	// Advance 6m (total 17m since t0, 6-7m since each activity): all 6 stay loaded.
	clock.Advance(6 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	for _, name := range sessions {
		if !isRingLoaded(t, s, name) {
			t.Fatalf("%s was unloaded despite recent idle activity", name)
		}
	}

	// Closed data expires despite fresh reader activity.
	s.UnpinCapture("pin")
	clock.Advance(7 * 24 * time.Hour)
	_ = s.Recover("rec", "holder:1")
	if err := s.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if len(events(t, s, "rec")) != 0 {
		t.Fatal("closed events survived despite unchanged data age")
	}
}

func TestIdleUnloadFlushesPendingLinesAndAbortsOnFailure(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)

	origWrite := writeFile
	t.Cleanup(func() { writeFile = origWrite })

	// Inject a write failure while queueing a boundary + loss, flush so the
	// control lines stay buffered in r.pendingLines() at t0, then advance past
	// IdleTTL and attempt idle unload: unload MUST abort and keep the ring
	// loaded and dirty.
	var failWrites atomic.Bool
	var writeFailures atomic.Int32
	failWrites.Store(true)
	writeFile = func(f *os.File, b []byte) (int, error) {
		if failWrites.Load() {
			writeFailures.Add(1)
			return 0, errors.New("injected disk full")
		}
		return origWrite(f, b)
	}

	if err := s.Finalize(ctx, "sess", "holder:1", 5); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordLoss(ctx, "sess", wsaudit.SourceID{Source: "holder:1", Seq: 2}, wsaudit.LossAppendFailed); err != nil {
		t.Fatal(err)
	}
	flush(t, s)

	beforeUnloadFails := writeFailures.Load()
	clock.Advance(20 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if writeFailures.Load() <= beforeUnloadFails {
		t.Fatal("UnloadIdle did not attempt to flush r.pendingLines()")
	}
	if !isRingLoaded(t, s, "sess") {
		t.Fatal("ring unloaded despite pendingLines flush failure")
	}

	// Restore writes; the next UnloadIdle flushes pendingLines and unloads.
	failWrites.Store(false)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if isRingLoaded(t, s, "sess") {
		t.Fatal("ring did not unload after pendingLines flush succeeded")
	}

	// Reopen a fresh store from disk to prove pendingLines landed before unload.
	_ = s.Close()
	s2, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleCheckInterval = -1
	})
	loaded(t, s2, "sess")
	if rec := s2.Recover("sess", "holder:1"); rec.Boundary != 5 || rec.MaxSeq != 1 {
		t.Fatalf("boundary lost across pendingLines flush + unload: %+v", rec)
	}
	if got := lossCount(t, s2, "sess"); got != 1 {
		t.Fatalf("loss count = %d, want 1", got)
	}
}

func TestReopenAfterIdleUnloadUsesOpenAppendWithoutSpuriousRotation(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	for seq := uint64(1); seq <= 3; seq++ {
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolCall))
	}
	flush(t, s)
	ringDir := filepath.Join(root, sessionDirName("sess"))
	before, _, err := listSegments(ringDir)
	if err != nil || len(before) != 1 {
		t.Fatalf("before unload segments = %+v, err = %v", before, err)
	}

	// Idle unload closes the handle and drops the ring.
	clock.Advance(20 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if isRingLoaded(t, s, "sess") {
		t.Fatal("sess not unloaded")
	}

	// Subsequent append reloads the ring and appends to seg-1 via openAppend.
	mustAppend(t, s, sourced("sess", 4, wsaudit.KindToolCall))
	flush(t, s)
	afterUnload, _, err := listSegments(ringDir)
	if err != nil || len(afterUnload) != 1 || afterUnload[0].seq != before[0].seq {
		t.Fatalf("reopen after idle unload rotated spuriously: %+v, err = %v", afterUnload, err)
	}

	// Also exercise ring_write.go's defensive reopen when r.file == nil on a
	// loaded ring without forceRotate.
	if _, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
		s.mu.Lock()
		info := s.sessions[sessionDirName("sess")]
		s.mu.Unlock()
		info.mu.Lock()
		info.ring.close()
		info.mu.Unlock()
	}}); err != nil {
		t.Fatal(err)
	}
	// Closing a reusable append handle must leave the published compact index
	// and its readers alive, including before a later append reopens the file.
	if v := view(t, s, "sess"); len(v.Events) != 4 {
		t.Fatalf("view after append-handle close = %d events, want 4", len(v.Events))
	}
	mustAppend(t, s, sourced("sess", 5, wsaudit.KindToolCall))
	flush(t, s)
	afterClose, _, err := listSegments(ringDir)
	if err != nil || len(afterClose) != 1 || afterClose[0].seq != before[0].seq {
		t.Fatalf("defensive reopen rotated spuriously: %+v, err = %v", afterClose, err)
	}
	evs := events(t, s, "sess")
	if len(evs) != 5 {
		t.Fatalf("events after reopen = %d, want 5", len(evs))
	}
}

func TestColdTombstoneRemoveRingLeavesNoOpenHandle(t *testing.T) {
	root := tempRoot(t)
	lim := Limits{SessionBytes: 4 * mib, TotalBytes: 4 * mib, BodyBytes: 256 * kib, Retention: 30 * 24 * time.Hour}
	clock := &fakeClock{now: time.Now().UTC().Add(time.Hour)}
	ctx := context.Background()

	s, _ := openTest(t, root, func(o *Options) { o.Limits = lim; o.Now = clock.Now; o.IdleCheckInterval = -1 })
	for seq := uint64(1); seq <= 4; seq++ {
		mustAppend(t, s, sourced("old", seq, wsaudit.KindToolCall))
	}
	if err := s.Finalize(ctx, "old", "holder:1", 4); err != nil {
		t.Fatal(err)
	}
	s.Touch("old", clock.Now())
	flush(t, s)
	_ = s.Close()

	clock.Advance(time.Hour)
	s2, logBuf := openTest(t, root, func(o *Options) { o.Limits = lim; o.Now = clock.Now; o.IdleCheckInterval = -1 })
	if got := s2.LoadedRings(); got != 0 {
		t.Fatalf("reopened store loaded %d rings, want 0", got)
	}

	// Track handles while the closed cold tail gains a recovery snapshot.
	mustAppend(t, s2, sourced("new", 1, wsaudit.KindToolCall))
	s2.Touch("new", clock.Now())
	flush(t, s2)

	oldDirPrefix := filepath.Join(root, sessionDirName("old")) + string(filepath.Separator)
	origCreate, origClose := createSegment, closeFile
	t.Cleanup(func() { createSegment, closeFile = origCreate, origClose })
	var handleMu sync.Mutex
	var oldCreated []*os.File
	closedFiles := make(map[*os.File]bool)
	createSegment = func(path string) (*os.File, error) {
		f, err := origCreate(path)
		if err == nil && strings.HasPrefix(path, oldDirPrefix) {
			handleMu.Lock()
			oldCreated = append(oldCreated, f)
			handleMu.Unlock()
		}
		return f, err
	}
	closeFile = func(f *os.File) error {
		err := origClose(f)
		handleMu.Lock()
		closedFiles[f] = true
		handleMu.Unlock()
		return err
	}

	if _, err := s2.call(ctx, job{kind: jobBarrier, fn: func() {
		s2.opts.IsAlive = closedSession
		// Candidate-only retention no longer seals a small, unexpired ring
		// eagerly. Exercise the cold seal itself while tracking its handles.
		if err := s2.sealClosedTail(s2.sessions[sessionDirName("old")]); err != nil {
			t.Error(err)
		}
	}}); err != nil {
		t.Fatal(err)
	}
	handleMu.Lock()
	createdCopy := append([]*os.File(nil), oldCreated...)
	handleMu.Unlock()
	if len(createdCopy) == 0 {
		t.Fatalf("expected cold tombstone eviction to create a tombstone segment under %s\n%s", oldDirPrefix, logBuf.String())
	}
	for _, f := range createdCopy {
		handleMu.Lock()
		wasClosed := closedFiles[f]
		handleMu.Unlock()
		if !wasClosed {
			t.Fatalf("cold-tombstone segment handle %s was never passed to closeFile", f.Name())
		}
		if closed, err := handleClosed(f); !closed {
			t.Fatalf("cold-tombstone segment handle %s still open: Stat err = %v, want a closed handle", f.Name(), err)
		}
	}
	if isRingLoaded(t, s2, "old") {
		t.Fatalf("cold-tombstone eviction left old ring loaded\n%s", logBuf.String())
	}
	if got := s2.LoadedRings(); got != 1 {
		t.Fatalf("LoadedRings = %d, want 1 (only new)\n%s", got, logBuf.String())
	}

	// The cold recovery snapshot has no resident ring or open handle.
	var tombstone, hasRing bool
	if _, err := s2.call(ctx, job{kind: jobBarrier, fn: func() {
		s2.mu.Lock()
		info := s2.sessions[sessionDirName("old")]
		tombstone = info != nil && len(oldCreated) > 0
		hasRing = info != nil && info.ring != nil
		s2.mu.Unlock()
	}}); err != nil {
		t.Fatal(err)
	}
	if !tombstone || hasRing {
		t.Fatalf("old tombstone=%v hasRing=%v, want true/false\n%s", tombstone, hasRing, logBuf.String())
	}

	// Reloading old recovers its persisted tombstone boundary.
	loaded(t, s2, "old")
	if rec := s2.Recover("old", "holder:1"); rec.Boundary != 4 || rec.MaxSeq != 4 {
		t.Fatalf("reloaded cold tombstone recovery = %+v, want boundary=4 maxSeq=4", rec)
	}
}

func TestLedgerRetainedPreservedAfterIdleUnloadAndReload(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	// Retain seq 1 and seq 3 (skip seq 2), then finalize at 3.
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolCall))
	if err := s.Finalize(ctx, "sess", "holder:1", 3); err != nil {
		t.Fatal(err)
	}
	flush(t, s)

	// Unload the idle ring completely.
	clock.Advance(20 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if isRingLoaded(t, s, "sess") {
		t.Fatal("sess did not unload")
	}

	// Replay seq 1 (retained -> duplicate, NOT loss) and seq 2 (not retained,
	// covered by boundary 3 -> loss, NOT appended), plus fresh seq 4.
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolCall))
	mustAppend(t, s, sourced("sess", 4, wsaudit.KindToolCall))
	flush(t, s)

	evs := events(t, s, "sess")
	if got := ids(evs); fmt.Sprint(got) != "[ev-1 ev-3 ev-4]" {
		t.Fatalf("events after unload+replay = %v, want [ev-1 ev-3 ev-4]", got)
	}
	if got := lossCount(t, s, "sess"); got != 1 {
		t.Fatalf("lossCount = %d, want 1 (only seq 2, not retained seq 1)", got)
	}
}

func TestConcurrentViewDuringIdleUnloadViaChanging(t *testing.T) {
	root := tempRoot(t)
	clock := &fakeClock{now: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleTTL = 15 * time.Minute
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	for seq := uint64(1); seq <= 5; seq++ {
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolCall))
	}
	flush(t, s)

	// Hold a View between sampling info/gen and checking info.view.Load(),
	// unload the ring while View is paused there, then release View.
	entered, release := holdGap(t, &viewLookupGap)
	type viewAns struct {
		v   View
		err error
	}
	got := make(chan viewAns, 1)
	go func() {
		v, err := s.View(ctx, "sess")
		got <- viewAns{v, err}
	}()
	<-entered

	clock.Advance(20 * time.Minute)
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
	if isRingLoaded(t, s, "sess") {
		t.Fatal("sess not unloaded")
	}
	release()

	ans := <-got
	if ans.err != nil {
		t.Fatal(ans.err)
	}
	if len(ans.v.Events) != 5 {
		t.Fatalf("View across unload returned %d events, want 5", len(ans.v.Events))
	}

	// Concurrent race stress: writers, idle unloads, View, Recover, Retained,
	// and RecoverCompactionBaseline running concurrently under -race.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				v, err := s.View(ctx, "sess")
				if err != nil {
					t.Errorf("concurrent View: %v", err)
					return
				}
				if len(v.Events) < 5 {
					t.Errorf("concurrent View lost events: got %d", len(v.Events))
					return
				}
				_ = s.Recover("sess", "holder:1")
				_ = s.Retained("sess", wsaudit.SourceID{Source: "holder:1", Seq: 1})
				if _, _, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:1"); err != nil {
					t.Errorf("RecoverCompactionBaseline: %v", err)
					return
				}
			}
		}(g)
	}
	for i := uint64(6); i <= 25; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolCall))
		flush(t, s)
		clock.Advance(20 * time.Minute)
		if err := s.UnloadIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	wg.Wait()
}

func makeSizedRecord(session string, seq uint64, bodyBytes int) item {
	it := sourced(session, seq, wsaudit.KindToolResult)
	half := bodyBytes / 2
	if half > 0 {
		it.In = strings.Repeat("x", half)
		it.Out = strings.Repeat("y", bodyBytes-half)
	}
	return it
}

func writeForeignRing(t *testing.T, root, session string, size int64, modTime time.Time) {
	t.Helper()
	dir := filepath.Join(root, sessionDirName(wsaudit.NormalizeID(session)))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	segPath := filepath.Join(dir, segmentName(1))
	f, err := os.OpenFile(segPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	hdr := fmt.Sprintf(`{"t":%q,"v":%d,"session":%q}`+"\n", lineHeader, RingSchemaVersion+1, session)
	if _, err := f.WriteString(hdr); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(segPath, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func TestInfoColdReloadProtectsTombstoneFromForgetDuringUnloadFlush(t *testing.T) {
	for _, caller := range []string{"Append", "AppendSourced", "RecordLoss", "Finalize", "Events"} {
		t.Run(caller, func(t *testing.T) {
			root := tempRoot(t)
			t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
			clock := &fakeClock{now: t0}
			lim := Limits{SessionBytes: 4 * mib, TotalBytes: 4 * mib, BodyBytes: 256 * kib, Retention: 30 * 24 * time.Hour}

			// Foreign ring holds 3.5 MiB with newer mtime so makeRoom skips it
			// and reaches pick(true) after trimming active.
			writeForeignRing(t, root, "foreign", 3*mib+512*kib, t0.Add(time.Hour))

			s, logBuf := openTest(t, root, func(o *Options) {
				o.Limits = lim
				o.Now = clock.Now
				o.MaxLoadedRings = 1
				o.IdleCheckInterval = -1
			})
			ctx := context.Background()

			// Create "tomb" with ~300 KiB and boundary 1.
			mustAppend(t, s, makeSizedRecord("tomb", 1, 300*int(kib)))
			if err := s.Finalize(ctx, "tomb", "holder:1", 1); err != nil {
				t.Fatal(err)
			}
			flush(t, s)

			// Write ~450 KiB to "active": unloads "tomb" via MaxLoadedRings=1,
			// then total > TotalBytes turns cold "tomb" into a tombstone (~150 B),
			// leaving total ~3.95 MiB <= 4 MiB.
			clock.Advance(time.Minute)
			mustAppend(t, s, makeSizedRecord("active", 1, 450*int(kib)))
			flush(t, s)

			if isRingLoaded(t, s, "tomb") {
				t.Fatalf("expected tomb to be unloaded after active loaded\n%s", logBuf.String())
			}

			// Queue ~80 KiB of pendingLoss on "active" and the reload of "tomb"
			// in the same writer batch so active still holds pendingLines() when
			// s.info("tomb", ...) triggers evictIdleRings(false, tomb) -> unloadRing(active).
			entered := make(chan struct{})
			release := make(chan struct{})
			barrierDone := make(chan error, 1)
			go func() {
				_, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
					close(entered)
					<-release
				}})
				barrierDone <- err
			}()
			<-entered

			reason := strings.Repeat("r", 200)
			for seq := uint64(1); seq <= 350; seq++ {
				if err := s.RecordLoss(ctx, "active", wsaudit.SourceID{Source: "holder:1", Seq: seq}, reason); err != nil {
					t.Fatal(err)
				}
			}

			// Reloading cold tombstone "tomb" exceeds MaxLoadedRings=1 and
			// triggers evictIdleRings(false, tomb) -> unloadRing(active) ->
			// writeLocked -> makeRoom(active, ~80 KiB). makeRoom must skip
			// protected "tomb" rather than calling forgetRing(tomb).
			var eventsDone chan error
			switch caller {
			case "Append":
				ev, err := wsaudit.NewEnvelope("tomb", "claude", clock.Now(), wsaudit.KindToolCall)
				if err != nil {
					t.Fatal(err)
				}
				ev.ID = "ev-2"
				ev.Seq = 2
				if err := s.Append(ctx, ev); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "AppendSourced":
				mustAppend(t, s, sourced("tomb", 2, wsaudit.KindToolCall))
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "RecordLoss":
				if err := s.RecordLoss(ctx, "tomb", wsaudit.SourceID{Source: "holder:1", Seq: 2}, "lost"); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "Finalize":
				if err := s.Finalize(ctx, "tomb", "holder:1", 2); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "Events":
				eventsDone = make(chan error, 1)
				s.qmu.Lock()
				beforeLen := len(s.queue)
				s.qmu.Unlock()
				go func() {
					_, err := s.Events(ctx, "tomb")
					eventsDone <- err
				}()
				for {
					s.qmu.Lock()
					qlen := len(s.queue)
					s.qmu.Unlock()
					if qlen > beforeLen {
						break
					}
					time.Sleep(time.Millisecond)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				if err := <-eventsDone; err != nil {
					t.Fatal(err)
				}
			}

			if !isRingLoaded(t, s, "tomb") {
				t.Fatalf("%s: tomb was evicted/forgotten during its own cold reload\n%s", caller, logBuf.String())
			}
			rec := s.Recover("tomb", "holder:1")
			if rec.Boundary < 1 {
				t.Fatalf("%s: tomb lost its recovery boundary: %+v\n%s", caller, rec, logBuf.String())
			}
		})
	}
}

func TestInfoColdReloadProtectsRetainedEventsFromEvictDuringUnloadFlush(t *testing.T) {
	sc := defaultStress // full scale under -tags heavy
	for _, caller := range []string{"Append", "AppendSourced", "RecordLoss", "Finalize", "Events"} {
		t.Run(caller, func(t *testing.T) {
			root := tempRoot(t)
			t0 := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
			clock := &fakeClock{now: t0}
			lim := sc.lim(Limits{SessionBytes: 4 * mib, TotalBytes: 4 * mib, BodyBytes: 256 * kib, Retention: 30 * 24 * time.Hour})

			s, logBuf := sc.open(t, root, func(o *Options) {
				o.Limits = lim
				o.Now = clock.Now
				o.MaxLoadedRings = 1
				o.IdleCheckInterval = -1
			})
			ctx := context.Background()

			// Create "cold" with one ~450 KiB retained event.
			mustAppend(t, s, makeSizedRecord("cold", 1, int(sc.n(450*kib))))
			flush(t, s)

			// Populate "active" with 4 segments totaling ~3.5 MiB (~890 KiB each),
			// leaving total ~3.95 MiB <= 4 MiB so "cold" stays intact and unloaded.
			clock.Advance(time.Minute)
			for seq := uint64(1); seq <= 8; seq++ {
				mustAppend(t, s, makeSizedRecord("active", seq, int(sc.n(440*kib))))
			}
			flush(t, s)

			if isRingLoaded(t, s, "cold") {
				t.Fatalf("expected cold to be unloaded\n%s", logBuf.String())
			}
			if v, err := s.View(ctx, "cold"); err != nil || len(v.Events) != 1 {
				t.Fatalf("setup: cold View = %+v, err = %v", v.Events, err)
			}

			// Queue ~150 KiB of pendingLoss on "active" and the reload of "cold"
			// in the same writer batch so active still holds pendingLines() when
			// s.info("cold", ...) triggers evictIdleRings(false, cold) -> unloadRing(active).
			entered := make(chan struct{})
			release := make(chan struct{})
			barrierDone := make(chan error, 1)
			go func() {
				_, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
					close(entered)
					<-release
				}})
				barrierDone <- err
			}()
			<-entered

			reason := strings.Repeat("r", 200)
			for seq := uint64(100); seq < 100+uint64(sc.count(600, 300)); seq++ {
				if err := s.RecordLoss(ctx, "active", wsaudit.SourceID{Source: "holder:1", Seq: seq}, reason); err != nil {
					t.Fatal(err)
				}
			}

			// Reloading "cold" triggers evictIdleRings(false, cold) ->
			// unloadRing(active) -> writeLocked -> makeRoom(active, ~100 KiB).
			// Total + 100 KiB > 4 MiB while active + 100 KiB <= 4 MiB, so
			// unpatched makeRoom picks "cold" and wipes its retained event.
			switch caller {
			case "Append":
				ev, err := wsaudit.NewEnvelope("cold", "claude", clock.Now(), wsaudit.KindToolCall)
				if err != nil {
					t.Fatal(err)
				}
				ev.ID = "ev-2"
				ev.Seq = 2
				if err := s.Append(ctx, ev); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "AppendSourced":
				mustAppend(t, s, sourced("cold", 2, wsaudit.KindToolCall))
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "RecordLoss":
				if err := s.RecordLoss(ctx, "cold", wsaudit.SourceID{Source: "holder:1", Seq: 2}, "lost"); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "Finalize":
				if err := s.Finalize(ctx, "cold", "holder:1", 2); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			case "Events":
				type evRes struct {
					evs []wsaudit.Envelope
					err error
				}
				eventsDone := make(chan evRes, 1)
				s.qmu.Lock()
				beforeLen := len(s.queue)
				s.qmu.Unlock()
				go func() {
					evs, err := s.Events(ctx, "cold")
					eventsDone <- evRes{evs, err}
				}()
				for {
					s.qmu.Lock()
					qlen := len(s.queue)
					s.qmu.Unlock()
					if qlen > beforeLen {
						break
					}
					time.Sleep(time.Millisecond)
				}
				close(release)
				if err := <-barrierDone; err != nil {
					t.Fatal(err)
				}
				res := <-eventsDone
				if res.err != nil {
					t.Fatal(res.err)
				}
				if len(res.evs) != 1 || res.evs[0].ID != "ev-1" {
					t.Fatalf("Events lost retained event: got %+v\n%s", res.evs, logBuf.String())
				}
			}

			evs, err := s.Events(ctx, "cold")
			if err != nil {
				t.Fatal(err)
			}
			if len(evs) == 0 || evs[0].ID != "ev-1" {
				t.Fatalf("%s: cold retained event ev-1 was wiped: got %+v\n%s", caller, ids(evs), logBuf.String())
			}
		})
	}
}

func TestConcurrentColdReloadUnloadUnderTotalPressureSmall(t *testing.T) {
	testConcurrentColdReloadUnloadUnderTotalPressure(t, fastStress)
}

func testConcurrentColdReloadUnloadUnderTotalPressure(t *testing.T, sc stressScale) {
	root := tempRoot(t)
	lim := sc.lim(Limits{SessionBytes: 4 * mib, TotalBytes: 4 * mib, BodyBytes: 256 * kib, Retention: 30 * 24 * time.Hour})
	s, _ := sc.open(t, root, func(o *Options) {
		o.Limits = lim
		o.QueueDepth = 64
		o.MaxLoadedRings = 2
		o.IdleTTL = 2 * time.Millisecond
		o.IdleCheckInterval = 2 * time.Millisecond
	})
	ctx := context.Background()

	// Pre-fill ~3.5 MiB across 5 sessions once so the concurrent loop hits
	// TotalBytes eviction pressure without spending minutes redacting under -race.
	sessions := []string{"s0", "s1", "s2", "s3", "s4"}
	for i, sess := range sessions {
		mustAppend(t, s, makeSizedRecord(sess, 1, int(sc.n(500*kib))))
		if i < 2 {
			mustAppend(t, s, makeSizedRecord(sess, 2, int(sc.n(500*kib))))
		}
	}
	flush(t, s)

	var wg sync.WaitGroup
	for i, sess := range sessions {
		wg.Add(1)
		go func(id int, sess string) {
			defer wg.Done()
			for step := uint64(3); step <= 42; step++ {
				if err := s.AppendSourced(ctx, wsaudit.SourceID{Source: "holder:1", Seq: step}, wsaudit.SourceID{Source: "holder:1", Seq: step}, makeSizedRecord(sess, step, int(kib)).Envelope); err != nil && !errors.Is(err, wsaudit.ErrDuplicateSource) && !errors.Is(err, ErrQueueFull) {
					t.Errorf("AppendSourced(%s): %v", sess, err)
					return
				}
				if step%3 == 0 {
					_ = s.Finalize(ctx, sess, "holder:1", step-1)
				}
				if step%4 == 0 {
					_ = s.RecordLoss(ctx, sess, wsaudit.SourceID{Source: "holder:1", Seq: step + 1000}, "stress")
				}
				_ = s.Recover(sess, "holder:1")
				if _, err := s.View(ctx, sess); err != nil {
					t.Errorf("View(%s): %v", sess, err)
					return
				}
				if _, err := s.Events(ctx, sess); err != nil {
					t.Errorf("Events(%s): %v", sess, err)
					return
				}
			}
		}(i, sess)
	}

	wg.Wait()
	flush(t, s)
}

func TestMakeRoomTerminatesWithActiveAndProtectOnly(t *testing.T) {
	root := tempRoot(t)
	lim := Limits{SessionBytes: 4 * mib, TotalBytes: 4 * mib, BodyBytes: 64 * kib, Retention: 30 * 24 * time.Hour}
	s, _ := openTest(t, root, func(o *Options) {
		o.Limits = lim
		o.IdleCheckInterval = -1
	})
	ctx := context.Background()

	mustAppend(t, s, sourced("active", 1, wsaudit.KindToolCall))
	mustAppend(t, s, sourced("protect", 1, wsaudit.KindToolCall))
	flush(t, s)

	done := make(chan error, 1)
	go func() {
		_, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
			s.mu.Lock()
			active := s.sessions[sessionDirName("active")]
			protect := s.sessions[sessionDirName("protect")]
			s.mu.Unlock()
			active.mu.Lock()
			s.makeRoom(active, lim.TotalBytes, protect)
			active.mu.Unlock()
		}})
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("makeRoom did not terminate when only active and protect remained")
	}

	if !isRingLoaded(t, s, "protect") {
		t.Fatal("protect ring was evicted or unloaded")
	}
	evs := events(t, s, "protect")
	if len(evs) != 1 || evs[0].ID != "ev-1" {
		t.Fatalf("protect events = %+v, want ev-1", evs)
	}
}
