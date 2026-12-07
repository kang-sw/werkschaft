package wslock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
			before := l.CountFileIO()
			lease, err := l.Acquire(ctx, d)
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
	if err = CancelQueued(root, "heavy", d.identity.Domain); !errors.Is(err, ErrNotQueued) || d.empty {
		t.Fatalf("old-controller cancellation=%v fenced=%v", err, d.empty)
	}
	d.empty = true
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestQueuedCancelConcurrentAdmission(t *testing.T) {
	for n := 0; n < 32; n++ {
		root := t.TempDir()
		ctx, cancel := context.WithCancel(testContext(t))
		atGate, compete := make(chan struct{}), make(chan struct{})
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
		go func() { lease, err := l.Acquire(ctx, d); result <- acquired{lease, err}; close(done) }()
		t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "admission contender joined", done) })
		wstestutil.WaitSignal(t, "contender at admission boundary", atGate)
		cancelResult := make(chan error, 1)
		go func() {
			<-compete
			err := CancelQueued(root, "heavy", d.identity.Domain)
			cancelResult <- err
			if err == nil {
				cancel()
			}
		}()
		close(compete)
		deadline := time.NewTimer(time.Until(wstestutil.Deadline(t, 30*time.Second)))
		var got acquired
		select {
		case got = <-result:
		case <-deadline.C:
			cancel()
			t.Fatal("admission race stalled")
		}
		deadline.Stop()
		cancelErr := <-cancelResult
		cancel()
		if cancelErr == nil {
			if !errors.Is(got.err, context.Canceled) || got.lease != nil || !d.empty {
				t.Fatalf("cancel won: %+v %v", got, cancelErr)
			}
		} else {
			if !errors.Is(cancelErr, ErrNotQueued) || got.err != nil || got.lease == nil || d.empty {
				t.Fatalf("acquire won: %+v %v", got, cancelErr)
			}
			d.empty = true
			if err := got.lease.Release(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
