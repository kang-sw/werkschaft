package wslive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type ringAppendIdleFixture struct {
	dir     string
	rm      *ringMem
	q       *appendIdleQueue
	release func() error
	next    int
}

func newRingAppendIdleFixture(t *testing.T, q *appendIdleQueue) *ringAppendIdleFixture {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ring")
	release := PinRing(dir)
	wstestutil.CloseBeforeTempDir(t, release)
	rm := pinnedRing(dir)
	rm.mu.Lock()
	rm.idle.queue = q // Bind only this fixture before it opens a handle.
	rm.mu.Unlock()
	return &ringAppendIdleFixture{dir: dir, rm: rm, q: q, release: release}
}

func (f *ringAppendIdleFixture) entries(n int) []RingEntry {
	entries := make([]RingEntry, n)
	for i := range entries {
		f.next++
		entries[i] = RingEntry{Kind: RingUser, Text: "resident message", ringStamp: time.Unix(1800000000+int64(f.next), 0)}
	}
	return entries
}

func (f *ringAppendIdleFixture) append(t *testing.T, n int) {
	t.Helper()
	if got, err := AppendRingN(f.dir, f.entries(n)); err != nil || got != n {
		t.Fatalf("append committed %d/%d: %v", got, n, err)
	}
}

type ringAppendIdleState struct {
	refs        int
	loaded      bool
	closed      bool
	records     []RingRecord
	segments    []ringSegMeta
	ctx         *ctxAcc
	seq         uint64
	entries     int
	bytes       int64
	maxName     string
	gen         uint64
	tornTail    bool
	forceRotate bool
}

func ringAppendIdleCapture(rm *ringMem) ringAppendIdleState {
	ringPinsMu.Lock()
	refs := rm.refs
	ringPinsMu.Unlock()
	rm.mu.Lock()
	defer rm.mu.Unlock()
	return ringAppendIdleState{
		refs: refs, loaded: rm.loaded, closed: rm.closed,
		records: append([]RingRecord(nil), rm.records...), segments: append([]ringSegMeta(nil), rm.segments...),
		ctx: rm.ctx, seq: rm.segSeq, entries: rm.segEntries, bytes: rm.segBytes,
		maxName: rm.segMaxName, gen: rm.gen, tornTail: rm.tornTail, forceRotate: rm.forceRotate,
	}
}

// Make disk fallback fail without replacing any package-wide I/O seam.
func ringAppendIdleHideDisk(t *testing.T, dir string) func() {
	t.Helper()
	saved := dir + "-hidden"
	if err := os.Rename(dir, saved); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	restore := func() {
		once.Do(func() {
			if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Error(err)
			}
			if err := os.Rename(saved, dir); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(restore)
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	return restore
}

func TestRingAppendIdlePreservesResidentStateAndReopens(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	f := newRingAppendIdleFixture(t, q)
	f.append(t, 2)
	before := ringAppendIdleCapture(f.rm)
	breakdown := ContextBreakdownFor(f.dir, nil)
	if before.ctx == nil || breakdown == nil || !breakdown.HasData {
		t.Fatal("fixture has no resident context accumulator")
	}
	file := f.rm.file
	path := file.Name()
	prefix, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	used := f.rm.idle.used
	clock.advance(2*time.Minute - time.Nanosecond)
	// Poll the resident views and refresh ownership just before eligibility.
	refresh := PinRing(f.dir)
	wstestutil.CloseBeforeTempDir(t, refresh)
	if _, err := ReadRing(f.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := RingFingerprint(f.dir); err != nil {
		t.Fatal(err)
	}
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if f.rm.file != file || !f.rm.idle.used.Equal(used) {
		t.Fatal("read/pin refresh changed last use or closed the handle early")
	}
	clock.advance(time.Nanosecond)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if f.rm.file != nil || f.rm.idle.entry != nil || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("idle append handle remains registered")
	}
	if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("expired descriptor is still usable: %v", err)
	}
	if after := ringAppendIdleCapture(f.rm); !reflect.DeepEqual(after, before) {
		t.Fatalf("idle close changed resident state:\nbefore: %+v\nafter: %+v", before, after)
	}
	if !RingPinned(f.dir) || !reflect.DeepEqual(ContextBreakdownFor(f.dir, nil), breakdown) {
		t.Fatal("idle close discarded ownership or context contents")
	}
	restore := ringAppendIdleHideDisk(t, f.dir)
	if tail, ok := ReadPinnedRingTail(f.dir, 2); !ok || !reflect.DeepEqual(tail, before.records) {
		t.Fatalf("resident tail unavailable with disk inaccessible: %+v, %v", tail, ok)
	}
	if records, err := ReadRingRecords(f.dir); err != nil || !reflect.DeepEqual(records, before.records) {
		t.Fatalf("resident read fell back to disk: %+v, %v", records, err)
	}
	if !reflect.DeepEqual(ContextBreakdownFor(f.dir, nil), breakdown) {
		t.Fatal("context read changed after handle expiry")
	}
	restore()
	f.append(t, 1)
	if f.rm.file == nil || f.rm.file == file || f.rm.segSeq != before.seq || appendIdleTestQueueLen(q) != 1 {
		t.Fatal("append did not lazily reopen the same fitting segment")
	}
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(raw, prefix) {
		t.Fatalf("reopen changed prior segment bytes: %v", err)
	}
	records, _, torn, err := readSegmentFile(path, false)
	if err != nil || torn || len(records) != 3 {
		t.Fatalf("reopened segment: records=%d torn=%v error=%v", len(records), torn, err)
	}
	if err := f.release(); err != nil {
		t.Fatal(err)
	}
	if RingPinned(f.dir) || ContextBreakdownFor(f.dir, nil) != nil || f.rm.file != nil || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("final release leaked a pin, context, or descriptor registration")
	}
}

func TestRingAppendIdleRotation(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	f := newRingAppendIdleFixture(t, q)
	f.append(t, ringSegmentEntries-1)
	clock.advance(2 * time.Minute)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	f.append(t, 2)
	if f.rm.segSeq != 2 || len(f.rm.segments) != 2 || f.rm.segEntries != 1 || appendIdleTestQueueLen(q) != 1 {
		t.Fatalf("rotation after idle: seq=%d segments=%+v entries=%d", f.rm.segSeq, f.rm.segments, f.rm.segEntries)
	}
	for seq, want := range map[uint64]int{1: ringSegmentEntries, 2: 1} {
		records, _, torn, err := readSegmentFile(filepath.Join(f.dir, ringSegmentName(seq)), false)
		if err != nil || torn || len(records) != want {
			t.Fatalf("segment %d: records=%d want=%d torn=%v error=%v", seq, len(records), want, torn, err)
		}
	}
}

func TestRingAppendIdleRecoveryFlags(t *testing.T) {
	for _, torn := range []bool{true, false} {
		name := "force-rotation"
		if torn {
			name = "torn-tail"
		}
		t.Run(name, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newRingAppendIdleFixture(t, q)
			f.append(t, 1)
			if torn {
				if _, err := f.rm.file.Write([]byte(`{"name":`)); err != nil {
					t.Fatal(err)
				}
			}
			f.rm.mu.Lock()
			f.rm.tornTail, f.rm.forceRotate = torn, !torn
			f.rm.mu.Unlock()
			before := ringAppendIdleCapture(f.rm)
			clock.advance(2 * time.Minute)
			if err := q.expire(clock.now()); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ringAppendIdleCapture(f.rm), before) {
				t.Fatal("idle close changed pending recovery state")
			}
			if !torn {
				if err := os.Remove(filepath.Join(f.dir, ringSegmentName(1))); err != nil {
					t.Fatal(err)
				}
			}
			f.append(t, 1)
			seq, want := uint64(2), 1
			if torn {
				seq, want = 1, 2
			}
			records, _, stillTorn, err := readSegmentFile(filepath.Join(f.dir, ringSegmentName(seq)), false)
			if err != nil || stillTorn || len(records) != want || f.rm.tornTail || f.rm.forceRotate || appendIdleTestQueueLen(q) != 1 {
				t.Fatalf("recovery after idle: seq=%d records=%d torn=%v error=%v", f.rm.segSeq, len(records), stillTorn, err)
			}
		})
	}
}

func TestRingAppendIdleFailuresAndRetry(t *testing.T) {
	for _, operation := range []string{"idle-close", "write", "open"} {
		t.Run(operation, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			f := newRingAppendIdleFixture(t, q)
			f.append(t, 1)
			before := ringAppendIdleCapture(f.rm)
			clock.advance(2 * time.Minute)
			switch operation {
			case "idle-close", "write":
				if err := f.rm.file.Close(); err != nil {
					t.Fatal(err)
				}
				if operation == "idle-close" {
					if err := q.expire(clock.now()); !errors.Is(err, os.ErrClosed) {
						t.Fatalf("idle close error = %v, want closed descriptor", err)
					}
				} else {
					if n, err := AppendRingN(f.dir, f.entries(1)); n != 0 || !errors.Is(err, os.ErrClosed) {
						t.Fatalf("failed write: committed=%d error=%v", n, err)
					}
					if !f.rm.idle.used.Equal(clock.now()) {
						t.Fatal("failed write attempt did not record last use")
					}
				}
			case "open":
				if err := q.expire(clock.now()); err != nil {
					t.Fatal(err)
				}
				restore := ringAppendIdleHideDisk(t, f.dir)
				if n, err := AppendRingN(f.dir, f.entries(1)); n != 0 || err == nil {
					t.Fatalf("unavailable directory: committed=%d error=%v", n, err)
				}
				restore()
			}
			if f.rm.file != nil || f.rm.idle.entry != nil || appendIdleTestQueueLen(q) != 0 {
				t.Fatal("failed operation retained a handle or registration")
			}
			if !reflect.DeepEqual(ringAppendIdleCapture(f.rm), before) {
				t.Fatal("failed operation discarded resident state")
			}
			if err := q.expire(clock.now()); err != nil {
				t.Fatalf("repeat expiry after failure: %v", err)
			}
			f.append(t, 1)
			if f.rm.file == nil || appendIdleTestQueueLen(q) != 1 {
				t.Fatal("retry failed to register a fresh append handle")
			}
			records, _, torn, err := readSegmentFile(f.rm.file.Name(), false)
			if err != nil || torn || len(records) != 2 {
				t.Fatalf("retry segment: records=%d torn=%v error=%v", len(records), torn, err)
			}
		})
	}
}

func TestRingAppendIdleTakeoverDuringSelectedSweep(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	blocker := newAppendIdleTestWriter(t, q)
	f := newRingAppendIdleFixture(t, q)
	f.append(t, 1)
	oldCtx := f.rm.ctx
	entered, release := make(chan struct{}), make(chan struct{})
	blocker.close = func() error { close(entered); <-release; return nil }
	sweepDone, progressDone := make(chan struct{}), make(chan struct{})
	var sweepErr, progressErr error
	var replacement *ringMem
	var releaseNew func() error
	var unblock sync.Once
	progressStarted := false
	t.Cleanup(func() {
		unblock.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "takeover sweep joined", sweepDone)
		if progressStarted {
			wstestutil.WaitSignal(t, "takeover writer joined", progressDone)
		}
		if releaseNew != nil {
			if err := releaseNew(); err != nil {
				t.Error(err)
			}
		}
	})
	go func() { sweepErr = q.expire(clock.now().Add(2 * time.Minute)); close(sweepDone) }()
	wstestutil.WaitSignal(t, "sweep has selected old ring registration", entered)
	progressStarted = true
	go func() {
		DropRing(f.dir)
		releaseNew = PinRing(f.dir)
		replacement = pinnedRing(f.dir)
		replacement.mu.Lock()
		replacement.idle.queue = q
		replacement.mu.Unlock()
		progressErr = AppendRing(f.dir, f.entries(1))
		progressErr = errors.Join(progressErr, f.release())
		close(progressDone)
	}()
	wstestutil.WaitSignal(t, "drop, re-pin, append and stale release progress during sweep", progressDone)
	unblock.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "takeover sweep completes", sweepDone)
	if sweepErr != nil || progressErr != nil {
		t.Fatalf("sweep=%v takeover=%v", sweepErr, progressErr)
	}
	if replacement == f.rm || pinnedRing(f.dir) != replacement || replacement.file == nil || replacement.ctx == oldCtx || ctxAccFor(f.dir, false) != replacement.ctx {
		t.Fatal("stale sweep/release disturbed replacement ownership, context or handle")
	}
	if !f.rm.closed || f.rm.file != nil || f.rm.idle.entry != nil || appendIdleTestQueueLen(q) != 1 {
		t.Fatal("takeover leaked old descriptor registration")
	}
	if err := releaseNew(); err != nil {
		t.Fatal(err)
	}
	if err := f.release(); err != nil {
		t.Fatal(err)
	}
	if err := q.expire(clock.now().Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if RingPinned(f.dir) || ContextBreakdownFor(f.dir, nil) != nil || replacement.file != nil || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("shutdown leaked replacement ownership or descriptor registration")
	}
}
