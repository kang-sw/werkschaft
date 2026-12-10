package wsauditstore

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// TestCountersRetentionPassesDelta checks Counters().RetentionPasses grows by
// exactly one per completed retentionPass and stays put when no pass runs.
func TestCountersRetentionPassesDelta(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	start := s.Counters().RetentionPasses
	// A quiesced store has no pending pressure: a barrier runs no pass.
	windowWriter(t, s, func() error { return nil })
	if delta := s.Counters().RetentionPasses - start; delta != 0 {
		t.Fatalf("quiesced barrier ran %d retention passes, want 0", delta)
	}
	retentionRun(t, s)
	if delta := s.Counters().RetentionPasses - start; delta != 1 {
		t.Fatalf("one retention pass grew RetentionPasses by %d, want 1", delta)
	}
}

// TestCountersRingReloads checks RingReloads counts each successful recovery
// through Store.info - a new session's first append and a reload after unload
// or a store reopen - and never a cold-view replay.
func TestCountersRingReloads(t *testing.T) {
	s := windowStore(t)
	// The first append to a new session recovers its newly created ring once.
	mustAppend(t, s, sourced("fresh", 1, wsaudit.KindToolCall))
	flush(t, s)
	if n := s.Counters().RingReloads; n != 1 {
		t.Fatalf("first append to a new session: RingReloads = %d, want 1", n)
	}
	// Appends to the loaded ring do not reload it.
	mustAppend(t, s, sourced("fresh", 2, wsaudit.KindToolCall))
	flush(t, s)
	if n := s.Counters().RingReloads; n != 1 {
		t.Fatalf("append to a loaded ring: RingReloads = %d, want 1", n)
	}
	// Unload, then a cold-view replay reads the segments without recovering.
	// The view's events prove the replay ran; the counter proves no recovery.
	windowWriter(t, s, func() error {
		if !s.unloadRing(s.sessions["fresh"], false, s.opts.Now(), nil) {
			return fmt.Errorf("ring did not unload")
		}
		return nil
	})
	v, err := s.View(context.Background(), "fresh")
	if err != nil || len(v.Events) != 2 {
		t.Fatalf("cold view: events=%d err=%v", len(v.Events), err)
	}
	if n := s.Counters().RingReloads; n != 1 {
		t.Fatalf("cold-view replay counted a ring reload: RingReloads = %d, want 1", n)
	}
	// Loading the ring through Store.info counts exactly one more recovery.
	windowWriter(t, s, func() error {
		if _, err := s.info("fresh", false); err != nil {
			return err
		}
		return nil
	})
	if n := s.Counters().RingReloads; n != 2 {
		t.Fatalf("ring reload through Store.info: RingReloads = %d, want 2", n)
	}

	// A reopened store starts from zero and recovers lazily: a cold read of
	// the persisted ring still does not count; loading it through Store.info
	// does.
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	if n := reopened.Counters().RingReloads; n != 0 {
		t.Fatalf("reopen recovered rings eagerly: RingReloads = %d, want 0", n)
	}
	rv, err := reopened.View(context.Background(), "fresh")
	if err != nil || len(rv.Events) != 2 {
		t.Fatalf("cold view on reopen: events=%d err=%v", len(rv.Events), err)
	}
	if n := reopened.Counters().RingReloads; n != 0 {
		t.Fatalf("cold read on reopen counted a ring reload: RingReloads = %d, want 0", n)
	}
	windowWriter(t, reopened, func() error {
		if _, err := reopened.info("fresh", false); err != nil {
			return err
		}
		return nil
	})
	if n := reopened.Counters().RingReloads; n != 1 {
		t.Fatalf("lazy load after reopen: RingReloads = %d, want 1", n)
	}
}

// TestCountersConcurrentReaders hammers Counters() from reader goroutines
// while the writer appends and runs retention passes; the snapshot must stay
// race-free and monotonic. Run under -race for the atomicity guarantee.
func TestCountersConcurrentReaders(t *testing.T) {
	s := windowStore(t)
	before := s.Counters()
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for i := 0; i < 4; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = s.Counters()
			}
		}()
	}
	for seq := uint64(1); seq <= 200; seq++ {
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolResult))
		if seq%25 == 0 {
			flush(t, s)
			retentionRun(t, s)
		}
	}
	flush(t, s)
	close(stop)
	readers.Wait()
	after := s.Counters()
	if after.RetentionPasses < before.RetentionPasses || after.ScanErrors < before.ScanErrors ||
		after.Dropped < before.Dropped || after.RingReloads < before.RingReloads {
		t.Fatalf("counters went backwards: %+v -> %+v", before, after)
	}
	if after.Dropped != s.Dropped() || after.ScanErrors != s.ScanErrors() {
		t.Fatalf("Counters disagree with accessors: %+v dropped=%d scanErrors=%d", after, s.Dropped(), s.ScanErrors())
	}
	if after.RingReloads < 1 {
		t.Fatalf("appends never recovered a ring: %+v", after)
	}
}
