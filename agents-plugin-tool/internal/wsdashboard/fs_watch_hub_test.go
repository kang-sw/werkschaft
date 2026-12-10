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
