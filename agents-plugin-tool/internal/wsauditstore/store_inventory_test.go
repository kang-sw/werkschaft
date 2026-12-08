package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func inventorySeed(t *testing.T, root string, count int) {
	t.Helper()
	s, _ := openTest(t, root, nil)
	for i := 0; i < count; i++ {
		mustAppend(t, s, sourced(fmt.Sprintf("sess%03d", i), 1, wsaudit.KindToolCall))
	}
	flush(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryOpenConstantIOAndWriterReconciliation(t *testing.T) {
	root := tempRoot(t)
	inventorySeed(t, root, 80)
	gate, entered := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	before := wsstate.FileIOCounters()
	s, err := Open(Options{Root: root, SweepInterval: -1, ScanPace: func(time.Duration) <-chan time.Time { c := make(chan time.Time, 1); c <- time.Time{}; return c },
		scanBefore: func(ctx context.Context, dir string) error {
			if dir == "sess000" {
				close(entered)
				select {
				case <-gate:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	<-entered
	after := wsstate.FileIOCounters()
	// openIndex lists the root once, and Open lists it once. No per-ring list.
	if n := after["file_io_read_dir"] - before["file_io_read_dir"]; n > 2 {
		t.Fatalf("Open read_dir=%d want <=2", n)
	}
	t.Logf("Open: read_dir=%d for 80 rings; scanner gated", after["file_io_read_dir"]-before["file_io_read_dir"])
	s.Touch("sess000", time.Now().Add(time.Hour))
	mustAppend(t, s, sourced("sess000", 2, wsaudit.KindToolCall))
	_ = s.Recover("sess001", "holder:1")
	if _, err := s.View(context.Background(), "sess002"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(context.Background(), "sess003"); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	// An obsolete result must not overwrite a writer-loaded ring.
	var info *sessionInfo
	_, err = s.call(context.Background(), job{kind: jobBarrier, fn: func() {
		info = s.sessions["sess000"]
		old := info.bytes
		s.makeRoom(info, s.limits.TotalBytes, nil)
		if info.bytes != old {
			t.Error("partial inventory allowed premature global eviction")
		}
		s.applyScanResult(scanResult{scanTarget: scanTarget{"sess000", info, 0}, bytes: 999999})
		if info.bytes != old {
			t.Error("stale scan overwrote writer bytes")
		}
		if s.inventoryReady {
			t.Error("inventory became ready before scanner release")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err = s.call(context.Background(), job{kind: jobBarrier, fn: func() {
		var total int64
		for _, v := range s.sessions {
			total += v.bytes
		}
		if actual := diskBytes(t, root); actual != s.total {
			t.Errorf("accounted=%d disk=%d", s.total, actual)
		}
		if total != s.total {
			t.Errorf("total=%d sum=%d", s.total, total)
		}
		if !info.scanned || !info.scannedAtomic.Load() {
			t.Error("writer ring not marked scanned")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(events(t, s, "sess000")); got != 2 {
		t.Fatalf("events=%d", got)
	}
}

func TestInventoryErrorsAndDeferredSweep(t *testing.T) {
	root := tempRoot(t)
	inventorySeed(t, root, 3)
	var log syncBuffer
	s, err := Open(Options{Root: root, Log: &log, SweepInterval: -1, scanBefore: func(_ context.Context, dir string) error {
		switch dir {
		case "sess000":
			return fs.ErrPermission
		case "sess001":
			if err := os.RemoveAll(filepath.Join(root, dir)); err != nil {
				return err
			}
			return fs.ErrNotExist
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.ScanErrors() != 1 || !strings.Contains(log.String(), "left unscanned") {
		t.Fatalf("errors=%d log=%s", s.ScanErrors(), log.String())
	}
	_, err = s.call(context.Background(), job{kind: jobBarrier, fn: func() {
		if !s.inventoryReady || s.sweepDeferred {
			t.Error("completion acknowledged before deferred sweep")
		}
		if s.sessions["sess000"].scanned {
			t.Error("failed scan marked complete")
		}
		if !s.sessions["sess002"].scanned {
			t.Error("healthy scan did not continue")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInventoryCloseReleasesScannerAndWaiters(t *testing.T) {
	root := tempRoot(t)
	inventorySeed(t, root, 1)
	entered := make(chan struct{})
	s, err := Open(Options{Root: root, SweepInterval: -1, scanBefore: func(ctx context.Context, _ string) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	wait, sweep := make(chan error, 1), make(chan error, 1)
	go func() { wait <- s.WaitInventory(context.Background()) }()
	go func() { sweep <- s.Sweep(context.Background()) }()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []chan error{wait, sweep} {
		if err := <-ch; !errors.Is(err, ErrClosed) {
			t.Fatalf("shutdown waiter=%v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.WaitInventory(ctx); err == nil {
		t.Fatal("cancelled waiter succeeded")
	}
}

func TestInventoryReconcilesFailedRecoveryGeneration(t *testing.T) {
	root := tempRoot(t)
	inventorySeed(t, root, 1)
	want := diskBytes(t, root)
	originalRead := readFile
	readFile = func(path string) ([]byte, error) {
		if filepath.Dir(path) == filepath.Join(root, "sess000") {
			return nil, fs.ErrPermission
		}
		return originalRead(path)
	}
	defer func() { readFile = originalRead }()
	entered, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	s, err := Open(Options{Root: root, SweepInterval: -1, DeferFirstSweep: true,
		scanBefore: func(ctx context.Context, _ string) error {
			close(entered)
			select {
			case <-gate:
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
	defer release()
	wstestutil.WaitSignal(t, "inventory scan entered", entered)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	// Repeated persistent recovery failures advance gen without loading a ring.
	for i := 0; i < 2; i++ {
		if _, err := s.call(ctx, job{kind: jobLoad, session: "sess000"}); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("recovery error=%v", err)
		}
	}
	if _, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
		info := s.sessions["sess000"]
		if info.gen.Load() != 4 || info.scanned || info.ring != nil || info.bytes != 0 || s.inventoryReady {
			t.Errorf("failed recovery state: gen=%d scanned=%v ring=%v bytes=%d ready=%v", info.gen.Load(), info.scanned, info.ring, info.bytes, s.inventoryReady)
		}
	}}); err != nil {
		t.Fatal(err)
	}
	release()
	if err := s.WaitInventory(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.call(ctx, job{kind: jobBarrier, fn: func() {
		info := s.sessions["sess000"]
		if !s.inventoryReady || !info.scanned || !info.scannedAtomic.Load() || info.bytes != want || s.total != want {
			t.Errorf("completed inventory: ready=%v scanned=%v bytes=%d total=%d want=%d", s.inventoryReady, info.scanned, info.bytes, s.total, want)
		}
		if info.ring != nil {
			t.Error("size inventory loaded the ring")
		}
	}}); err != nil {
		t.Fatal(err)
	}
	if s.ScanErrors() != 0 {
		t.Fatalf("scan errors=%d", s.ScanErrors())
	}
}
