package holderhub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHolderGenerationParallelScan(t *testing.T) {
	h := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()})})
	defer h.Close()
	entered := make(chan struct{}, 16)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var active, peak, calls atomic.Int32
	h.attachGeneration = func(context.Context, core.Record) (*core.Client, error) {
		calls.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		return nil, errors.New("fixture attach failure")
	}
	var records []core.Discovered
	for i := 0; i < 16; i++ {
		records = append(records, core.Discovered{Record: core.Record{ID: fmt.Sprint(i), Kind: "core"}, Authenticated: true})
	}
	records = append(records, records[0])
	done := make(chan struct{})
	go func() { defer close(done); h.scanRecords(context.Background(), records, "core", nil) }()
	for range 8 {
		wstestutil.WaitSignal(t, "parallel attach entered", entered)
	}
	if peak.Load() != 8 {
		t.Fatalf("peak = %d", peak.Load())
	}
	unblock()
	wstestutil.WaitSignal(t, "scan joined", done)
	if calls.Load() != 16 || peak.Load() > 8 || !h.Snapshot().Incomplete {
		t.Fatalf("calls=%d peak=%d incomplete=%v", calls.Load(), peak.Load(), h.Snapshot().Incomplete)
	}
}

func TestHolderStartupReusesOnlyCompleteScan(t *testing.T) {
	h := New(Options{Legacy: wsholder.New(wsholder.Options{Dir: t.TempDir()})})
	defer h.Close()
	h.Scan()
	// A new dead generation is retired only by another discovery sweep.
	h.mu.Lock()
	h.generations["probe"] = &generation{record: core.Record{ID: "probe", Kind: "core"}}
	h.mu.Unlock()
	h.ScanForStartup()
	h.mu.Lock()
	retained := h.generations["probe"] != nil
	h.incomplete = true
	h.mu.Unlock()
	if !retained {
		t.Fatal("complete startup scan was repeated")
	}
	// With no managers, retry still clears incomplete and records completion.
	h.ScanForStartup()
	h.mu.Lock()
	incomplete := h.incomplete
	h.mu.Unlock()
	if incomplete {
		t.Fatal("incomplete scan was reused")
	}
}

func staleLegacyScript(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(bin, "holder-old.py")
	if err := os.WriteFile(stale, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	return stale
}
