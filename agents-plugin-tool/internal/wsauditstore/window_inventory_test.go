package wsauditstore

import (
	"context"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Publish the retained inventory after the reader's first snapshot but before
// its readiness check. A conditional refresh loses this exact interleaving.
func TestWindowInventoryPublicationBeforeReadiness(t *testing.T) {
	for _, latest := range []bool{false, true} {
		name := "CurrentWindow"
		if latest {
			name = "LatestCompaction"
		}
		t.Run(name, func(t *testing.T) {
			root := tempRoot(t)
			seed, _ := openTest(t, root, nil)
			mustAppend(t, seed, sourced("sess", 1, wsaudit.KindCompaction))
			mustAppend(t, seed, sourced("sess", 2, wsaudit.KindToolResult))
			flush(t, seed)
			if err := seed.Close(); err != nil {
				t.Fatal(err)
			}

			gate, entered := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(gate) }) }
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
			defer cancel()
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
			wstestutil.WaitSignal(t, "cold scanner gated", entered)
			if entries, _ := s.segments.snapshot("sess"); len(entries) != 0 {
				t.Fatal("inventory published before reader")
			}
			original := viewColdGap
			defer func() { viewColdGap = original }()
			var published bool
			viewColdGap = func() {
				release()
				if err := s.WaitInventory(ctx); err != nil {
					t.Fatal(err)
				}
				if !s.sessions["sess"].scannedAtomic.Load() {
					t.Fatal("inventory readiness not published")
				}
				published = true
			}
			if latest {
				cut, ok, err := s.LatestCompaction(ctx, "sess")
				if err != nil || !ok || cut.ID != "ev-1" {
					t.Fatalf("latest cut=%+v ok=%v err=%v", cut, ok, err)
				}
			}
			window, err := s.CurrentWindow(ctx, "sess", WindowReadLimits{})
			if err != nil || !window.Available || window.Compaction == nil ||
				window.Compaction.ID != "ev-1" || len(window.Events) != 1 || window.Events[0].ID != "ev-2" {
				t.Fatalf("window=%+v err=%v", window, err)
			}
			if !published {
				t.Fatal("reader did not cross cold inventory boundary")
			}
		})
	}
}
