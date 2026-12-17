package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Use the initial listing path but start the background worker only when
// requested. registrationIndex holds listener rereads at the scheduling seam.
func pendingFragmentIndex(t *testing.T, ids ...string) *Index {
	t.Helper()
	dir, project := t.TempDir(), t.TempDir()
	x := registrationIndex(t, dir)
	for _, id := range ids {
		reg := register(t, dir, id, project, testNow.Add(-time.Hour))
		sweep := &RefreshSweep{initial: true, sequences: x.snapshotRegistrations()}
		x.refreshListed(reg, wsstate.DirStamp{}, true, false, sweep)
		if !x.hydrationPending(id) {
			t.Fatalf("%s was not deferred", id)
		}
	}
	x.loaded.Store(true)
	return x
}

// awaitFragment first evaluates Done in the select after admission. A
// capacity wake or replacement may take the same caller through it again.
type fragmentWaiter struct {
	context.Context
	waiting func()
	cancel  context.CancelFunc
	done    chan struct{}
	row     fragmentRow
	err     error
}

func (w *fragmentWaiter) Done() <-chan struct{} {
	w.waiting()
	return w.Context.Done()
}

func joinFragment(t *testing.T, x *Index, id string) *fragmentWaiter {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	w := &fragmentWaiter{
		Context: ctx, cancel: cancel, done: make(chan struct{}),
		waiting: sync.OnceFunc(func() { close(entered) }),
	}
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "fragment waiter exited for "+id, w.done)
	})
	go func() {
		w.row, w.err = x.awaitFragment(w, id)
		close(w.done)
	}()
	wstestutil.WaitSignal(t, "fragment waiting for "+id, entered)
	return w
}

func (w *fragmentWaiter) result(t *testing.T) (fragmentRow, error) {
	t.Helper()
	wstestutil.WaitSignal(t, "fragment result", w.done)
	return w.row, w.err
}

func TestIndexFragmentSharedRead(t *testing.T) {
	const id = "shared"
	for _, tc := range []struct {
		name             string
		background, fail bool
	}{
		{"demand", false, false},
		{"background", true, false},
		{"demand_failure", false, true},
		{"background_failure", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := pendingFragmentIndex(t, id)
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var reads atomic.Int32
			x.opts.Source = stubSource(func(Registration) (SessionData, bool, error) {
				if reads.Add(1) == 1 {
					close(entered)
					<-release
					if tc.fail {
						return SessionData{}, false, errors.New("store unavailable")
					}
				}
				return SessionData{HasBoard: true}, true, nil
			})
			if tc.background {
				x.startHydration([]string{id})
				wstestutil.WaitSignal(t, "background in source", entered)
			}
			first := joinFragment(t, x, id)
			wstestutil.WaitSignal(t, "store read entered", entered)
			if tc.background {
				wstestutil.Wait(t, "demand joined background lane", func() (bool, string) {
					x.lanesMu.Lock()
					defer x.lanesMu.Unlock()
					return x.lanes[id].refs == 2, fmt.Sprintf("holders=%d", x.lanes[id].refs)
				})
			}
			x.mu.Lock()
			d := x.fragmentDemands[id]
			x.mu.Unlock()
			second := joinFragment(t, x, id)
			cancelled := joinFragment(t, x, id)
			cancelled.cancel()
			if _, err := cancelled.result(t); !errors.Is(err, context.Canceled) {
				t.Fatalf("joined cancellation = %v", err)
			}
			x.mu.Lock()
			shared := d != nil && x.fragmentDemands[id] == d
			x.mu.Unlock()
			if !shared {
				t.Fatal("joined cancellation lost the shared demand")
			}
			unblock()
			wstestutil.WaitSignal(t, "shared demand finished", d.done)
			for _, w := range []*fragmentWaiter{first, second} {
				row, err := w.result(t)
				if row != x.fragmentRow(id) || row.pending != tc.fail || (err != nil) != tc.fail || errors.Is(err, context.Canceled) {
					t.Fatalf("shared result = %+v, %v, want failure=%v", row, err, tc.fail)
				}
			}
			if reads.Load() != 1 || (x.readError(id) != nil) != tc.fail {
				t.Fatalf("reads=%d, store error=%v before retry", reads.Load(), x.readError(id))
			}
			// Only a new request retries a real failure. A warm request skips I/O.
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			row, err := x.awaitFragment(ctx, id)
			want := int32(1)
			if tc.fail {
				want++
			}
			s, ok := x.PeekSession(id)
			if err != nil || row.pending || !ok || !s.HasBoard || x.readError(id) != nil || reads.Load() != want {
				t.Fatalf("next demand = %+v, %v, board=%v, reads=%d, want %d", row, err, s.HasBoard, reads.Load(), want)
			}
		})
	}
}

func TestIndexFragmentCapacity(t *testing.T) {
	ids := make([]string, maxConcurrentReads)
	for i := range ids {
		ids[i] = fmt.Sprintf("active%d", i)
	}
	for _, mode := range []string{"resume", "close", "daemon_stop"} {
		t.Run(mode, func(t *testing.T) {
			x := pendingFragmentIndex(t, append(ids, "queued", "cancelled")...)
			stop := make(chan struct{})
			x.hydrationStop = stop
			full, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var reads atomic.Int32
			x.opts.Source = stubSource(func(Registration) (SessionData, bool, error) {
				if reads.Add(1) == maxConcurrentReads {
					close(full)
				}
				<-release
				return SessionData{HasBoard: true}, true, nil
			})
			var callers []*fragmentWaiter
			for _, id := range ids {
				callers = append(callers, joinFragment(t, x, id))
			}
			// Every producer must reach its source concurrently. Reserving a
			// second readSem slot for admission would stall before this barrier.
			wstestutil.WaitSignal(t, "all source reads entered", full)
			if n := len(x.readSem); n != maxConcurrentReads {
				t.Fatalf("disk permits in use = %d", n)
			}
			queued := joinFragment(t, x, "queued")
			cancelled := joinFragment(t, x, "cancelled")
			x.mu.Lock()
			wake, n := x.fragmentCapacity, len(x.fragmentDemands)
			extra := x.fragmentDemands["queued"] != nil || x.fragmentDemands["cancelled"] != nil
			x.mu.Unlock()
			x.lanesMu.Lock()
			inflight := x.inflight
			x.lanesMu.Unlock()
			if wake == nil || extra || n != maxConcurrentReads || inflight != maxConcurrentReads {
				t.Fatalf("over capacity: wake=%v extra=%v demands=%d inflight=%d", wake, extra, n, inflight)
			}
			cancelled.cancel()
			if _, err := cancelled.result(t); !errors.Is(err, context.Canceled) {
				t.Fatalf("queued cancellation = %v", err)
			}

			callers = append(callers, queued)
			if mode == "resume" {
				unblock()
				wstestutil.WaitSignal(t, "capacity available", wake)
				for _, w := range callers {
					if row, err := w.result(t); err != nil || row.pending || row.entry == nil {
						t.Fatalf("resumed result = %+v, %v", row, err)
					}
				}
				if reads.Load() != maxConcurrentReads+1 || !x.hydrationPending("cancelled") {
					t.Fatalf("reads after capacity wake = %d", reads.Load())
				}
				return
			}

			join := x.Close
			if mode == "daemon_stop" {
				close(stop)
				join = x.Settle
			}
			joined := make(chan struct{})
			t.Cleanup(func() { wstestutil.WaitSignal(t, "shutdown exited", joined) })
			go func() {
				join()
				close(joined)
			}()
			if mode == "close" {
				wstestutil.WaitSignal(t, "Close started", x.flushC)
			}
			for _, w := range callers {
				if _, err := w.result(t); !errors.Is(err, context.Canceled) {
					t.Fatalf("shutdown waiter = %v", err)
				}
			}
			// Close drops lanesMu in idle.Wait. Reacquiring it after flushC
			// proves Close has reached its join while the reads are held.
			x.lanesMu.Lock()
			closed, active := x.closed, x.inflight
			x.lanesMu.Unlock()
			if closed || active != maxConcurrentReads {
				t.Fatalf("before release: closed=%v inflight=%d", closed, active)
			}
			unblock()
			wstestutil.WaitSignal(t, "shutdown joined producers", joined)
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if _, err := x.awaitFragment(ctx, "queued"); !errors.Is(err, context.Canceled) {
				t.Fatalf("new demand after shutdown = %v", err)
			}
			x.mu.Lock()
			remaining := len(x.fragmentDemands)
			x.mu.Unlock()
			if remaining != 0 || reads.Load() != maxConcurrentReads || !x.hydrationPending("queued") || len(x.readSem) != 0 {
				t.Fatalf("shutdown demands=%d reads=%d permits=%d", remaining, reads.Load(), len(x.readSem))
			}
		})
	}
}

func TestIndexFragmentReplacement(t *testing.T) {
	const id = "replaced"
	x := pendingFragmentIndex(t, id)
	old := x.fragmentRow(id)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var reads atomic.Int32
	x.opts.Source = stubSource(func(reg Registration) (SessionData, bool, error) {
		if reads.Add(1) == 1 {
			close(entered)
			<-release
		}
		return SessionData{HasBoard: reg.RegisteredAt != old.registeredAt}, true, nil
	})
	w := joinFragment(t, x, id)
	wstestutil.WaitSignal(t, "old registration in source", entered)
	next := register(t, x.opts.Dir, id, old.project, testNow)
	unblock()
	row, err := w.result(t)
	s, ok := x.PeekSession(id)
	if err != nil || row != x.fragmentRow(id) || row.pending || row.sequence == old.sequence ||
		row.registeredAt != next.RegisteredAt || !ok || !s.HasBoard || reads.Load() != 2 {
		t.Fatalf("replacement = %+v, %v, board=%v, reads=%d", row, err, s.HasBoard, reads.Load())
	}
}
