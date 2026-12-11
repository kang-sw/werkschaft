package wsdashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fileWatchTestClock struct{ *fakeGuideClock }

func (c fileWatchTestClock) AfterFunc(d time.Duration, f func()) fileWatchTimer {
	return c.fakeGuideClock.AfterFunc(d, f)
}

type fileWatchHarness struct {
	h             *fileWatchHub
	clock         *fakeGuideClock
	starts, stops atomic.Int32
	// Existence and callbacks are protected by h.mu.
	exists, parent  bool
	stats           []string
	changed, failed func()
}

func newFileWatchHarness(t *testing.T) *fileWatchHarness {
	t.Helper()
	x := &fileWatchHarness{h: newFileWatchHub(), clock: newFakeGuideClock(), exists: true, parent: true}
	x.h.clock = fileWatchTestClock{x.clock}
	x.h.start = func(_ string, changed, failed func()) (func(), error) {
		x.starts.Add(1)
		x.changed, x.failed = changed, failed
		return func() { x.stops.Add(1) }, nil
	}
	x.h.lstat = func(path string) (os.FileInfo, error) {
		x.h.mu.Lock()
		defer x.h.mu.Unlock()
		x.stats = append(x.stats, path)
		present := x.exists
		if path == filepath.Dir("file") {
			present = x.parent
		}
		if !present {
			return nil, os.ErrNotExist
		}
		return nil, nil
	}
	return x
}
func (x *fileWatchHarness) subscribe(t *testing.T) (*fileWatchSubscription, func()) {
	t.Helper()
	sub, release, err := x.h.subscribe("file")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return sub, release
}
func (x *fileWatchHarness) raw(t *testing.T) {
	t.Helper()
	x.h.mu.Lock()
	cb := x.changed
	x.h.mu.Unlock()
	cb()
	wstestutil.Wait(t, "debounce armed", func() (bool, string) {
		x.h.mu.Lock()
		defer x.h.mu.Unlock()
		e := x.h.entries["file"]
		return e != nil && e.debounce != nil && len(e.changed) == 0, "pending burst"
	})
}
func assertFileWatchQuiet(t *testing.T, sub *fileWatchSubscription) {
	t.Helper()
	select {
	case <-sub.change:
		t.Fatal("unexpected change")
	default:
	}
	select {
	case reason := <-sub.end:
		t.Fatalf("unexpected end: %s", reason)
	default:
	}
}
func receiveFileWatchEnd(t *testing.T, sub *fileWatchSubscription, want string) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case reason := <-sub.end:
		if reason != want {
			t.Fatalf("end = %q, want %q", reason, want)
		}
	case <-timer.C:
		t.Fatal("waiting for watch end")
	}
}

func TestFileWatchDedupeCapAndRelease(t *testing.T) {
	x := newFileWatchHarness(t)
	x.h.maxPaths = 1
	_, first := x.subscribe(t)
	_, second := x.subscribe(t)
	if x.starts.Load() != 1 {
		t.Fatal("duplicate native watch")
	}
	if _, _, err := x.h.subscribe("second"); err != errFileWatchCap {
		t.Fatalf("cap: %v", err)
	}
	first()
	if x.stops.Load() != 0 {
		t.Fatal("stopped with a subscriber")
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); second() }()
	}
	wg.Wait()
	if x.stops.Load() != 1 {
		t.Fatalf("stop count %d", x.stops.Load())
	}
	x.h.mu.Lock()
	defer x.h.mu.Unlock()
	if len(x.h.entries) != 0 || len(x.stats) != 0 {
		t.Fatalf("idle hub: entries=%d stats=%v", len(x.h.entries), x.stats)
	}
}

func TestFileWatchFixedDebounce(t *testing.T) {
	x := newFileWatchHarness(t)
	sub, _ := x.subscribe(t)
	x.raw(t)
	x.clock.Advance(fileWatchDebounce / 2)
	x.raw(t)
	x.raw(t)
	assertFileWatchQuiet(t, sub)
	x.clock.Advance(fileWatchDebounce / 2)
	wstestutil.WaitSignal(t, "fixed-window change", sub.change)
	assertFileWatchQuiet(t, sub)
	x.h.mu.Lock()
	if len(x.stats) != 1 {
		t.Errorf("stats=%v", x.stats)
	}
	x.h.mu.Unlock()
	x.raw(t)
	x.clock.Advance(fileWatchDebounce)
	wstestutil.WaitSignal(t, "next continuous-write window", sub.change)
}

func TestFileWatchRecreateGrace(t *testing.T) {
	for _, rawRecreate := range []bool{false, true} {
		t.Run(fmt.Sprint(rawRecreate), func(t *testing.T) {
			x := newFileWatchHarness(t)
			sub, _ := x.subscribe(t)
			x.h.mu.Lock()
			x.exists = false
			x.h.mu.Unlock()
			x.raw(t)
			x.clock.Advance(fileWatchDebounce)
			assertFileWatchQuiet(t, sub)
			x.h.mu.Lock()
			x.exists = true
			x.h.mu.Unlock()
			if rawRecreate {
				x.raw(t)
				x.clock.Advance(fileWatchDebounce)
			} else {
				x.clock.Advance(fileWatchGrace)
			}
			wstestutil.WaitSignal(t, "recreated file change", sub.change)
			x.clock.Advance(fileWatchGrace)
			assertFileWatchQuiet(t, sub)
			x.h.mu.Lock()
			if len(x.stats) != 2 {
				t.Errorf("stats=%v", x.stats)
			}
			x.h.mu.Unlock()
		})
	}
}

func TestFileWatchDeletedAndFreshSubscription(t *testing.T) {
	x := newFileWatchHarness(t)
	sub, _ := x.subscribe(t)
	x.h.mu.Lock()
	x.exists = false
	x.h.mu.Unlock()
	x.raw(t)
	x.clock.Advance(fileWatchDebounce)
	x.clock.Advance(fileWatchGrace)
	receiveFileWatchEnd(t, sub, fileWatchEndDeleted)
	wstestutil.Wait(t, "ended native watch stopped", func() (bool, string) { return x.stops.Load() == 1, fmt.Sprint(x.stops.Load()) })
	x.h.mu.Lock()
	if len(x.h.entries) != 0 || len(x.stats) != 2 {
		t.Errorf("ended hub: entries=%d stats=%v", len(x.h.entries), x.stats)
	}
	x.h.mu.Unlock()
	_, release := x.subscribe(t)
	if x.starts.Load() != 2 {
		t.Fatal("terminal entry reused")
	}
	release()
}

func TestFileWatchFailedParent(t *testing.T) {
	for _, parent := range []bool{false, true} {
		t.Run(fmt.Sprint(parent), func(t *testing.T) {
			x := newFileWatchHarness(t)
			sub, _ := x.subscribe(t)
			x.h.mu.Lock()
			x.parent = parent
			failed := x.failed
			x.h.mu.Unlock()
			failed()
			want := fileWatchEndFailed
			if !parent {
				want = fileWatchEndDeleted
			}
			receiveFileWatchEnd(t, sub, want)
			x.h.mu.Lock()
			if len(x.stats) != 1 || x.stats[0] != filepath.Dir("file") {
				t.Errorf("stats=%v", x.stats)
			}
			x.h.mu.Unlock()
		})
	}
}

func TestFileWatchReleaseCancelsTimers(t *testing.T) {
	x := newFileWatchHarness(t)
	sub, release := x.subscribe(t)
	x.raw(t)
	release()
	x.clock.Advance(fileWatchDebounce + fileWatchGrace)
	assertFileWatchQuiet(t, sub)
	x.h.mu.Lock()
	defer x.h.mu.Unlock()
	if len(x.stats) != 0 {
		t.Errorf("released timer performed I/O: %v", x.stats)
	}
}

func TestFileWatchConcurrentSubscribers(t *testing.T) {
	x := newFileWatchHarness(t)
	_, hold := x.subscribe(t)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, release, err := x.h.subscribe("file")
			if err != nil {
				t.Error(err)
				return
			}
			release()
		}()
	}
	wg.Wait()
	hold()
	if x.starts.Load() != 1 || x.stops.Load() != 1 {
		t.Fatalf("starts=%d stops=%d", x.starts.Load(), x.stops.Load())
	}
}

// A scanner-delayed start must reserve capacity without serializing other paths.
func TestFileWatchBlockedStart(t *testing.T) {
	h := newFileWatchHub()
	h.maxPaths = 2
	entered, unblock, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(unblock) })
	h.start = func(path string, changed, failed func()) (func(), error) {
		if path == "slow" {
			close(entered)
			<-unblock
			return nil, os.ErrPermission
		}
		return func() {}, nil
	}
	go func() {
		defer close(finished)
		_, _, err := h.subscribe("slow")
		if err != os.ErrPermission {
			t.Errorf("start error: %v", err)
		}
	}()
	wstestutil.WaitSignal(t, "start entered", entered)
	waiterDone := make(chan struct{})
	go func() {
		defer close(waiterDone)
		_, _, err := h.subscribe("slow")
		if err != os.ErrPermission {
			t.Errorf("shared start error: %v", err)
		}
	}()
	wstestutil.Wait(t, "second subscriber reserved", func() (bool, string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.entries["slow"].subscribers) == 2, "waiting for shared reservation"
	})
	fast, release, err := h.subscribe("fast")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.subscribe("third"); err != errFileWatchCap {
		t.Fatalf("in-flight cap: %v", err)
	}
	h.lstat = func(string) (os.FileInfo, error) { return nil, nil }
	h.mu.Lock()
	e := h.entries["fast"]
	pending := &fileWatchPending{}
	e.debounce = pending
	h.mu.Unlock()
	h.burst(e, pending)
	wstestutil.WaitSignal(t, "change during other start", fast.change)

	release()
	once.Do(func() { close(unblock) })
	wstestutil.WaitSignal(t, "failed start returned", finished)
	wstestutil.WaitSignal(t, "shared start returned", waiterDone)
	h.mu.Lock()
	n := len(h.entries)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("rollback left %d entries", n)
	}
}

func TestFileWatchBlockedStat(t *testing.T) {
	for _, boundary := range []string{"burst", "expire", "failed"} {
		t.Run(boundary, func(t *testing.T) {
			h := newFileWatchHub()
			clock := newFakeGuideClock()
			h.clock = fileWatchTestClock{clock}
			h.start = func(string, func(), func()) (func(), error) { return func() {}, nil }
			entered, unblock, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			defer once.Do(func() { close(unblock) })
			h.lstat = func(path string) (os.FileInfo, error) {
				if path == "slow" || path == "." {
					close(entered)
					<-unblock
				}
				return nil, nil
			}
			slow, release, err := h.subscribe("slow")
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			h.mu.Lock()
			e := h.entries["slow"]
			pending := &fileWatchPending{}
			pending.timer = clock.AfterFunc(time.Hour, func() {})
			if boundary == "expire" {
				e.grace = pending
			} else {
				e.debounce = pending
			}
			h.mu.Unlock()
			go func() {
				defer close(finished)
				switch boundary {
				case "burst":
					h.burst(e, pending)
				case "expire":
					h.expire(e, pending)
				case "failed":
					fileWatchSignal(e.failed)
					<-e.done
				}
			}()
			wstestutil.WaitSignal(t, "stat entered", entered)
			fast, fastRelease, err := h.subscribe("fast")
			if err != nil {
				t.Fatal(err)
			}
			defer fastRelease()
			h.mu.Lock()
			f := h.entries["fast"]
			fp := &fileWatchPending{timer: clock.AfterFunc(time.Hour, func() {})}
			f.debounce = fp
			h.mu.Unlock()
			h.burst(f, fp)
			wstestutil.WaitSignal(t, "unrelated change", fast.change)
			fastRelease()
			release()
			once.Do(func() { close(unblock) })
			wstestutil.WaitSignal(t, "stat finished", finished)
			assertFileWatchQuiet(t, slow)
		})
	}
}

func TestFileWatchNewEventWinsBlockedStat(t *testing.T) {
	for _, expiry := range []bool{false, true} {
		t.Run(fmt.Sprint(expiry), func(t *testing.T) {
			h := newFileWatchHub()
			clock := newFakeGuideClock()
			h.clock = fileWatchTestClock{clock}
			stopped := make(chan struct{})
			h.start = func(string, func(), func()) (func(), error) {
				return func() { close(stopped) }, nil
			}

			entered, unblock, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once

			var stats atomic.Int32
			h.lstat = func(string) (os.FileInfo, error) {
				if stats.Add(1) == 1 {
					close(entered)
					<-unblock
					return nil, os.ErrNotExist
				}
				return nil, nil
			}
			sub, release, err := h.subscribe("file")
			if err != nil {
				t.Fatal(err)
			}
			h.mu.Lock()
			e := h.entries["file"]
			h.mu.Unlock()
			var quiesceOnce sync.Once
			quiesce := func() {
				quiesceOnce.Do(func() {
					// Once changed has been received, stopping and joining run proves
					// that its entire event handler completed, including the no-op
					// debounce branch which installs no observable timer.
					close(e.done)
					wstestutil.WaitSignal(t, "event loop stopped", stopped)
					// run is joined. Give release an unused done channel so its normal
					// entry removal can close it without closing the joined loop twice.
					e.done = make(chan struct{})
				})
			}
			t.Cleanup(func() {
				once.Do(func() { close(unblock) })
				wstestutil.WaitSignal(t, "observation finished before removal", finished)
				quiesce()
				release()
			})
			h.mu.Lock()
			pending := &fileWatchPending{timer: clock.AfterFunc(time.Hour, func() {})}
			if expiry {
				e.grace = pending
			} else {
				e.debounce = pending
			}
			h.mu.Unlock()
			go func() {
				defer close(finished)
				if expiry {
					h.expire(e, pending)
				} else {
					h.burst(e, pending)
				}
			}()
			wstestutil.WaitSignal(t, "old observation entered", entered)
			e.generation.Add(1)
			fileWatchSignal(e.changed)
			wstestutil.Wait(t, "new event received", func() (bool, string) {
				return len(e.changed) == 0, "waiting for run to receive the event"
			})
			// Keep the blocked stat outstanding until the real event handler has
			// completed. No event-loop work can install timers after this barrier.
			quiesce()
			assertFileWatchQuiet(t, sub)
			once.Do(func() { close(unblock) })
			wstestutil.WaitSignal(t, "old observation discarded", finished)
			// Joining establishes the reschedule boundary. Advance invokes fresh
			// stat callbacks synchronously, including callbacks within its window.
			assertFileWatchQuiet(t, sub)
			clock.Advance(h.debounce)
			wstestutil.WaitSignal(t, "fresh observation change", sub.change)
			// Drain even the original fixture timer before checking for duplicates.
			clock.Advance(time.Hour)
			h.mu.Lock()
			if e.debounce != nil || e.grace != nil {
				t.Error("pending observation after timer drain")
			}
			h.mu.Unlock()
			assertFileWatchQuiet(t, sub)
		})
	}
}
