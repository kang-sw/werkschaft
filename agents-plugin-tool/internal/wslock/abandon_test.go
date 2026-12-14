package wslock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLeaseAbandonClosesLocalResourcesAndKeepsRecord(t *testing.T) {
	l, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var a *Lease
	closed := false
	t.Cleanup(func() {
		if !closed {
			if a != nil {
				_ = a.Abandon()
			}
			_ = l.Close()
		}
	})

	ctx := testContext(t)
	d := newFake(l)
	a, err = l.Acquire(ctx, d)
	if err != nil {
		t.Fatal(err)
	}

	before := l.CountFileIO()
	if err := a.Abandon(); err != nil {
		t.Fatalf("Abandon: %v", err)
	}

	select {
	case <-a.stopped:
	default:
		t.Fatal("heartbeat goroutine still running after Abandon")
	}

	a.fileMu.Lock()
	file := a.file
	a.fileMu.Unlock()
	if file != nil {
		t.Fatal("lease file handle not cleared after Abandon")
	}

	after := l.CountFileIO()
	if after.Closes-before.Closes != 1 {
		t.Fatalf("Closes delta=%d want=1 (before=%+v after=%+v)", after.Closes-before.Closes, before, after)
	}

	if !strings.HasSuffix(a.entry.name, "_held") {
		t.Fatalf("unexpected entry name %q after Abandon", a.entry.name)
	}
	if _, err := os.Stat(filepath.Join(l.dir, a.entry.name)); err != nil {
		t.Fatalf("held record missing after Abandon: %v", err)
	}

	if err := a.Abandon(); err != nil {
		t.Fatalf("second Abandon: %v", err)
	}

	closed = true
	if err := l.Close(); err != nil {
		t.Fatalf("Lock.Close after Abandon: %v", err)
	}
	if err := l.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("second Lock.Close: err=%v want os.ErrClosed", err)
	}
}

func TestLeaseReleaseAfterAbandonReturnsAbandoned(t *testing.T) {
	l, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var a *Lease
	closed := false
	t.Cleanup(func() {
		if !closed {
			if a != nil {
				_ = a.Abandon()
			}
			_ = l.Close()
		}
	})

	ctx := testContext(t)
	d := newFake(l)
	a, err = l.Acquire(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Abandon(); err != nil {
		t.Fatalf("Abandon: %v", err)
	}

	d.empty = true
	if err := a.ReleaseContext(ctx); !errors.Is(err, ErrLeaseAbandoned) {
		t.Fatalf("ReleaseContext after Abandon: err=%v want ErrLeaseAbandoned", err)
	}
	if _, err := os.Stat(filepath.Join(l.dir, a.entry.name)); err != nil {
		t.Fatalf("held record missing after ReleaseContext on abandoned lease: %v", err)
	}

	closed = true
	if err := l.Close(); err != nil {
		t.Fatalf("Lock.Close: %v", err)
	}
}

func TestLeaseAbandonAfterReleaseIsNoop(t *testing.T) {
	l, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	var a *Lease
	closed := false
	t.Cleanup(func() {
		if !closed {
			if a != nil {
				_ = a.Abandon()
			}
			_ = l.Close()
		}
	})

	ctx := testContext(t)
	d := newFake(l)
	a, err = l.Acquire(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	heldPath := filepath.Join(l.dir, a.entry.name)
	d.empty = true
	if err := a.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}

	before := l.CountFileIO()
	if err := a.Abandon(); err != nil {
		t.Fatalf("Abandon after Release: %v", err)
	}
	if after := l.CountFileIO(); after != before {
		t.Fatalf("FileIO changed on noop Abandon: before=%+v after=%+v", before, after)
	}
	if _, err := os.Stat(heldPath); !os.IsNotExist(err) {
		t.Fatalf("held record still present or unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(l.dir, a.entry.name)); !os.IsNotExist(err) {
		t.Fatalf("final record still present or unexpected error: %v", err)
	}

	closed = true
	if err := l.Close(); err != nil {
		t.Fatalf("Lock.Close: %v", err)
	}
}
