package wsledger

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/gofrs/flock"
)

func TestStoreLockWaitBoundsAcquisition(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	for _, kind := range []string{"instance", "file"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "instance" {
				l.mu.Lock()
				defer l.mu.Unlock()
			} else {
				held := flock.New(filepath.Join(l.opts.Dir, "lock"))
				if ok, err := held.TryLock(); err != nil || !ok {
					t.Fatalf("hold lock: %v %v", ok, err)
				}
				defer held.Unlock()
			}
			ran := false
			ctx := WithStoreLockWait(context.Background(), 0)
			if err := l.withLock(ctx, func() error { ran = true; return nil }); !errors.Is(err, ErrBusy) || ran {
				t.Fatalf("contended call = %v, ran=%v", err, ran)
			}
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			if err := l.withLock(canceled, func() error { return nil }); !errors.Is(err, context.Canceled) {
				t.Fatalf("parent cancellation = %v", err)
			}
		})
	}
}

// The acquisition deadline must never become the local work's deadline.
func TestStoreLockWaitPreservesWorkContext(t *testing.T) {
	w := newWorld(t)
	l := w.create("ada", "c1")
	defer l.Close()
	ctx := WithStoreLockWait(context.Background(), 20*time.Millisecond)
	if err := l.withLock(ctx, func() error {
		after, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		<-after.Done()
		return ctx.Err()
	}); err != nil {
		t.Fatalf("acquired work lost its full context: %v", err)
	}
}
