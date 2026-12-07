package wslock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestQueuedCancelAcquisitionBoundary(t *testing.T) {
	for _, cancelWins := range []bool{false, true} {
		name := "acquire-wins"
		if cancelWins {
			name = "dequeue-wins"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			var cancelErr error
			var attempted bool
			l := testLock(t, filepath.Join(root, "heavy"), Options{QueuedCancel: true, Event: func(e Event) {
				boundary := "Acquired"
				if cancelWins {
					boundary = "held"
				}
				if e.Kind == "QueueCancelled" {
					cancel()
				}
				if e.Kind == boundary {
					attempted = true
					cancelErr = CancelQueued(root, "heavy", e.Attempt)
				}
			}})
			d := newFake(l)
			var lease *Lease
			var released bool
			t.Cleanup(func() {
				if lease != nil && !released {
					_ = d.Fence(context.Background())
					_ = lease.Release()
				}
			})
			before := l.CountFileIO()
			var err error
			lease, err = l.Acquire(ctx, d)
			if !attempted {
				t.Fatal("cancellation never reached the admission boundary")
			}
			if cancelWins {
				if cancelErr != nil || !errors.Is(err, context.Canceled) || !d.empty || lease != nil {
					t.Fatalf("cancel=%v acquire=%v empty=%v lease=%v", cancelErr, err, d.empty, lease)
				}
			} else {
				if !errors.Is(cancelErr, ErrNotQueued) || err != nil || d.empty || lease == nil {
					t.Fatalf("cancel=%v acquire=%v empty=%v lease=%v", cancelErr, err, d.empty, lease)
				}
				d.empty = true
				if err = lease.Release(); err != nil {
					t.Fatal(err)
				}
				released = true
			}
			temps, err := os.ReadDir(filepath.Join(l.dir, ".tmp"))
			if err != nil || len(temps) != 0 {
				t.Fatalf("queue marker leak: %v %v", temps, err)
			}
			after := l.CountFileIO()
			t.Logf("controller lifecycle file operations: before=%+v after=%+v delta=%d", before, after, after.Total()-before.Total())
		})
	}
}

func TestQueuedCancelOldControllerFailsClosed(t *testing.T) {
	root := t.TempDir()
	l := testLock(t, filepath.Join(root, "heavy"), Options{})
	d := newFake(l)
	lease, err := l.Acquire(testContext(t), d)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			_ = d.Fence(context.Background())
			_ = lease.Release()
		}
	})
	if err = CancelQueued(root, "heavy", d.identity.Domain); !errors.Is(err, ErrNotQueued) || d.empty {
		t.Fatalf("old-controller cancellation=%v fenced=%v", err, d.empty)
	}
	d.empty = true
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
	released = true
	temps, err := os.ReadDir(filepath.Join(l.dir, ".tmp"))
	if err != nil || len(temps) != 0 {
		t.Fatalf("queue gate leak on old controller: %v %v", temps, err)
	}
}

func TestQueuedCancelSingleWinnerStateRecheck(t *testing.T) {
	t.Run("claimed-blocks-cancel", func(t *testing.T) {
		root := t.TempDir()
		l := testLock(t, filepath.Join(root, "heavy"), Options{QueuedCancel: true})
		d := newFake(l)
		lease, err := l.Acquire(testContext(t), d)
		if err != nil {
			t.Fatal(err)
		}
		released := false
		t.Cleanup(func() {
			if !released {
				_ = d.Fence(context.Background())
				_ = lease.Release()
			}
		})
		if err := CancelQueued(root, "heavy", d.identity.Domain); !errors.Is(err, ErrNotQueued) || d.empty {
			t.Fatalf("cancel after claim = %v empty=%v", err, d.empty)
		}
		d.empty = true
		if err := lease.Release(); err != nil {
			t.Fatal(err)
		}
		released = true
		temps, err := os.ReadDir(filepath.Join(l.dir, ".tmp"))
		if err != nil || len(temps) != 0 {
			t.Fatalf("queue marker leak: %v %v", temps, err)
		}
	})

	t.Run("concurrent-cancel-retries-preserve-single-winner", func(t *testing.T) {
		root := t.TempDir()
		ctx, cancel := context.WithCancel(testContext(t))
		defer cancel()
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		l := testLock(t, filepath.Join(root, "heavy"), Options{QueuedCancel: true, Event: func(e Event) {
			switch e.Kind {
			case "held":
				start := make(chan struct{})
				for i := 0; i < 8; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						errs <- CancelQueued(root, "heavy", e.Attempt)
					}()
				}
				close(start)
				wg.Wait()
			case "QueueCancelled":
				cancel()
			}
		}})
		d := newFake(l)
		var lease *Lease
		var released bool
		t.Cleanup(func() {
			wg.Wait()
			if lease != nil && !released {
				_ = d.Fence(context.Background())
				_ = lease.Release()
			}
		})
		var err error
		lease, err = l.Acquire(ctx, d)
		if !errors.Is(err, context.Canceled) || !d.empty || lease != nil {
			t.Fatalf("acquire=%v empty=%v lease=%v", err, d.empty, lease)
		}
		released = true
		close(errs)
		for cerr := range errs {
			if cerr != nil {
				t.Fatalf("concurrent CancelQueued retry returned error: %v", cerr)
			}
		}
		temps, err := os.ReadDir(filepath.Join(l.dir, ".tmp"))
		if err != nil || len(temps) != 0 {
			t.Fatalf("queue marker leak: %v %v", temps, err)
		}
	})
}

func runQueuedCancelConcurrentAdmissionOnce(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	ctx, cancel := context.WithCancel(testContext(t))
	atGate, compete := make(chan struct{}), make(chan struct{})
	var competeOnce sync.Once
	releaseCompete := func() { competeOnce.Do(func() { close(compete) }) }

	l := testLock(t, filepath.Join(root, "heavy"), Options{QueuedCancel: true, Event: func(e Event) {
		if e.Kind == "held" {
			close(atGate)
			select {
			case <-compete:
			case <-ctx.Done():
			}
		}
	}})
	d := newFake(l)
	type acquired struct {
		lease *Lease
		err   error
	}
	result := make(chan acquired, 1)
	done := make(chan struct{})
	var lease *Lease
	var released bool

	go func() {
		defer close(done)
		gotLease, err := l.Acquire(ctx, d)
		result <- acquired{gotLease, err}
	}()
	defer func() {
		releaseCompete()
		cancel()
		wstestutil.WaitSignal(t, "admission contender joined", done)
		if lease == nil {
			select {
			case got := <-result:
				lease = got.lease
			default:
			}
		}
		if lease != nil && !released {
			_ = d.Fence(context.Background())
			_ = lease.Release()
		}
	}()

	wstestutil.WaitSignal(t, "contender at admission boundary", atGate)

	cancelResult := make(chan error, 1)
	cancelDone := make(chan struct{})
	go func() {
		defer close(cancelDone)
		<-compete
		err := CancelQueued(root, "heavy", d.identity.Domain)
		cancelResult <- err
		if err == nil {
			cancel()
		}
	}()
	defer func() {
		releaseCompete()
		wstestutil.WaitSignal(t, "cancel contender joined", cancelDone)
	}()
	releaseCompete()

	deadline := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
	defer deadline.Stop()
	var got acquired
	select {
	case got = <-result:
	case <-deadline.C:
		cancel()
		t.Fatal("admission race stalled")
	}
	lease = got.lease
	cancelErr := <-cancelResult
	cancel()
	if cancelErr == nil {
		if !errors.Is(got.err, context.Canceled) || got.lease != nil || !d.empty {
			t.Fatalf("cancel won: %+v %v", got, cancelErr)
		}
		released = true
	} else {
		if !errors.Is(cancelErr, ErrNotQueued) || got.err != nil || got.lease == nil || d.empty {
			t.Fatalf("acquire won: %+v %v", got, cancelErr)
		}
		d.empty = true
		if err := got.lease.Release(); err != nil {
			t.Fatal(err)
		}
		released = true
	}
	temps, err := os.ReadDir(filepath.Join(l.dir, ".tmp"))
	if err != nil || len(temps) != 0 {
		t.Fatalf("queue marker leak: %v %v", temps, err)
	}
}

func TestQueuedCancelConcurrentAdmission(t *testing.T) {
	for n := 0; n < 32; n++ {
		runQueuedCancelConcurrentAdmissionOnce(t)
	}
}
