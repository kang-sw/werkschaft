package wsauditstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func seedColdClosedSessions(t *testing.T, count int) (string, *fakeClock, []string) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
	root := tempRoot(t)
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     64 << 20,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
	})
	names := make([]string, count)
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("cold-%02d", i)
		names[i] = name
		clock.Advance(time.Second)
		ev1 := sourced(name, 1, wsaudit.KindToolResult)
		ev1.Out = strings.Repeat("d", 8*1024)
		mustAppend(t, s, ev1)
		flush(t, s)
		windowWriter(t, s, func() error {
			s.sessions[name].ring.forceRotate = true
			return nil
		})
		clock.Advance(time.Second)
		ev2 := sourced(name, 2, wsaudit.KindToolResult)
		ev2.Out = strings.Repeat("e", 8*1024)
		mustAppend(t, s, ev2)
		flush(t, s)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return root, clock, names
}

func TestRetentionTimesliceConvergenceAndConcurrentAppends(t *testing.T) {
	root, clock, coldNames := seedColdClosedSessions(t, 15)
	var liveAppends atomic.Int64
	var observedMidCycle atomic.Bool
	sliceObserved := make(chan struct{}, 1)

	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
		o.IsAlive = func(session string) bool { return session == "live" }
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     1,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
	})
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}

	windowWriter(t, s, func() error {
		s.limits.RawBytes = 1
		s.retentionSliceBudget = 3
		s.opts.retentionRecover = func() {
			if s.retentionSlices.Load() >= 1 && s.retentionPasses.Load() == 0 {
				observedMidCycle.Store(true)
				select {
				case sliceObserved <- struct{}{}:
				default:
				}
			}
		}
		s.retentionStarted = true
		s.retentionPending = true
		return nil
	})

	// Concurrently append to a live session while time-sliced retention runs across batches.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		for seq := uint64(1); seq <= 60; seq++ {
			ev := sourced("live", seq, wsaudit.KindToolResult)
			ev.Out = fmt.Sprintf("live-%d", seq)
			if err := s.Append(ctx, ev.Envelope); err != nil {
				return
			}
			liveAppends.Add(1)
			if seq%15 == 0 {
				_, _ = s.ReadPage(ctx, "live", EventReadQuery{MaxRecords: 2})
			}
		}
	}()

	wstestutil.Wait(t, "time-sliced retention pass completion", func() (bool, string) {
		p := s.Counters().RetentionPasses
		sl := s.retentionSlices.Load()
		return p >= 1, fmt.Sprintf("passes=%d slices=%d liveAppends=%d", p, sl, liveAppends.Load())
	})
	wg.Wait()
	flush(t, s)

	slices := s.retentionSlices.Load()
	passes := s.Counters().RetentionPasses
	if slices <= passes || slices < 5 {
		t.Fatalf("expected multi-slice convergence: slices=%d passes=%d", slices, passes)
	}
	if !observedMidCycle.Load() {
		t.Fatalf("expected intermediate slices with passes==0 before completion (slices=%d passes=%d)", slices, passes)
	}
	for _, name := range coldNames {
		if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
			t.Fatalf("session %s seg 1 not frozen after convergence: raw=%v archive=%v", name, raw, archive)
		}
	}
	windowWriter(t, s, func() error {
		if s.retentionPending {
			return fmt.Errorf("retentionPending stayed true after pass completion")
		}
		if len(s.retentionCycleRecovered) != 0 {
			return fmt.Errorf("retentionCycleRecovered not cleared: %v", s.retentionCycleRecovered)
		}
		return nil
	})
	retentionAccounting(t, s)
}

func TestRetentionTimesliceForwardProgressUnderKeyChurn(t *testing.T) {
	root, clock, coldNames := seedColdClosedSessions(t, 10)
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
		o.IsAlive = closedSession
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     1,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
	})
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}

	windowWriter(t, s, func() error {
		s.limits.RawBytes = 1
		s.retentionStarted = true
		s.retentionPending = true
		const budget = 2
		// Churn the first 3 sessions (> budget) before every slice; forward
		// progress must still recover at least 1 new session per slice and finish.
		churnDirs := coldNames[:3]
		slices := 0
		prevCovered := 0
		for {
			for _, dir := range churnDirs {
				if info := s.sessions[dir]; info != nil {
					info.retentionMetadata = nil
				}
			}
			beforePasses := s.retentionPasses.Load()
			completed := s.retentionPassBudget(budget)
			slices++
			if slices > len(coldNames)+2 {
				return fmt.Errorf("livelock under key churn: exceeded %d slices (recovered=%d)", slices, len(s.retentionCycleRecovered))
			}
			if !completed {
				if s.retentionPasses.Load() != beforePasses {
					return fmt.Errorf("retentionPasses incremented on incomplete slice %d", slices)
				}
				if !s.retentionPending {
					return fmt.Errorf("retentionPending cleared on incomplete slice %d", slices)
				}
				if len(s.retentionCycleRecovered) <= prevCovered {
					return fmt.Errorf("slice %d made no forward progress: recovered=%d prev=%d", slices, len(s.retentionCycleRecovered), prevCovered)
				}
				prevCovered = len(s.retentionCycleRecovered)
				continue
			}
			if s.retentionPasses.Load() != beforePasses+1 {
				return fmt.Errorf("retentionPasses did not increment on final slice %d", slices)
			}
			if s.retentionPending {
				return fmt.Errorf("retentionPending remained set on completion")
			}
			if len(s.retentionCycleRecovered) != 0 {
				return fmt.Errorf("retentionCycleRecovered leaked after completion")
			}
			break
		}
		if slices < 3 {
			return fmt.Errorf("expected multiple slices under budget=2 for 10 sessions, got %d", slices)
		}
		if s.retentionSlices.Load() != uint64(slices) {
			return fmt.Errorf("retentionSlices=%d want=%d", s.retentionSlices.Load(), slices)
		}
		return nil
	})
	for _, name := range coldNames {
		if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
			t.Fatalf("session %s seg 1 not frozen after churn convergence: raw=%v archive=%v", name, raw, archive)
		}
	}
	retentionAccounting(t, s)
}

func TestRetentionTimesliceSelfWakeWithNoFurtherWrites(t *testing.T) {
	root, clock, coldNames := seedColdClosedSessions(t, 12)
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
		o.IsAlive = closedSession
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     1,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
	})
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Arm retentionPending inside a barrier callback (after drainRetention ran while
	// retentionStarted was still false), then send NO further writes, flushes, or ticks.
	windowWriter(t, s, func() error {
		s.limits.RawBytes = 1
		s.retentionSliceBudget = 2
		s.retentionStarted = true
		s.retentionPending = true
		return nil
	})

	wstestutil.Wait(t, "self-waking time-sliced pass completion without writes or timers", func() (bool, string) {
		p := s.Counters().RetentionPasses
		sl := s.retentionSlices.Load()
		return p == 1, fmt.Sprintf("passes=%d slices=%d", p, sl)
	})

	slicesAtComplete := s.retentionSlices.Load()
	if slicesAtComplete < 4 {
		t.Fatalf("expected >=4 slices with budget=2 and 12 cold sessions, got %d", slicesAtComplete)
	}
	// Verify Store.run went idle cleanly after completion (no extra slices on barrier join).
	flush(t, s)
	if got := s.retentionSlices.Load(); got != slicesAtComplete {
		t.Fatalf("slices grew after completion without pressure: before=%d after=%d", slicesAtComplete, got)
	}
	for _, name := range coldNames {
		if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
			t.Fatalf("session %s seg 1 not frozen by self-wake: raw=%v archive=%v", name, raw, archive)
		}
	}
	retentionAccounting(t, s)
}

func TestRetentionTimesliceBarriersDrainUnbounded(t *testing.T) {
	t.Run("flush_barrier", func(t *testing.T) {
		root, clock, coldNames := seedColdClosedSessions(t, 10)
		s, _ := openTest(t, root, func(o *Options) {
			o.Now = clock.Now
			o.DeferFirstSweep = true
			o.SweepInterval = -1
			o.IdleCheckInterval = -1
			o.IsAlive = closedSession
			o.Limits = Limits{
				SessionBytes: 64 << 20,
				TotalBytes:   64 << 20,
				RawBytes:     1,
				Retention:    7 * 24 * time.Hour,
				BodyBytes:    4096,
			}
		})
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}
		windowWriter(t, s, func() error {
			s.limits.RawBytes = 1
			s.retentionSliceBudget = 1
			s.retentionStarted = true
			// Run one tiny slice (budget=1), then let Flush drain the rest unbounded.
			completed := s.retentionPassBudget(1)
			if completed || !s.retentionPending || s.retentionPasses.Load() != 0 {
				return fmt.Errorf("expected incomplete first slice: completed=%v pending=%v passes=%d", completed, s.retentionPending, s.retentionPasses.Load())
			}
			// Queue jobBarrier synchronously via Flush below by returning cleanly,
			// but note jobBarrier drains synchronously regardless of retentionSliceBudget=1.
			return nil
		})
		if err := s.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := s.Counters().RetentionPasses; got != 1 {
			t.Fatalf("Flush did not complete pending pass: passes=%d", got)
		}
		for _, name := range coldNames {
			if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
				t.Fatalf("session %s seg 1 not frozen after Flush drain: raw=%v archive=%v", name, raw, archive)
			}
		}
		retentionAccounting(t, s)
	})

	t.Run("close_drains_unbounded", func(t *testing.T) {
		root, clock, coldNames := seedColdClosedSessions(t, 10)
		s, _ := openTest(t, root, func(o *Options) {
			o.Now = clock.Now
			o.DeferFirstSweep = true
			o.SweepInterval = -1
			o.IdleCheckInterval = -1
			o.IsAlive = closedSession
			o.Limits = Limits{
				SessionBytes: 64 << 20,
				TotalBytes:   64 << 20,
				RawBytes:     1,
				Retention:    7 * 24 * time.Hour,
				BodyBytes:    4096,
			}
		})
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}
		// Pause mid-cycle inside a single writer callback with budget=1, then hold
		// the writer only until Close is queued so Close must drain the remainder.
		closeQueued := make(chan struct{})
		releaseWriter := make(chan struct{})
		doneBarrier := make(chan error, 1)
		go func() {
			_, err := s.call(context.Background(), job{kind: jobBarrier, fn: func() {
				s.limits.RawBytes = 1
				s.retentionSliceBudget = 1
				s.retentionStarted = true
				_ = s.retentionPassBudget(1)
				close(closeQueued)
				<-releaseWriter
			}})
			doneBarrier <- err
		}()
		wstestutil.WaitSignal(t, "mid-cycle slice paused", closeQueued)

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- s.Close()
		}()
		// Wait until Close sets s.closed so Store.run observes s.isClosed() immediately upon release.
		wstestutil.Wait(t, "Close flag set", func() (bool, string) {
			s.qmu.Lock()
			c := s.closed
			s.qmu.Unlock()
			return c, fmt.Sprintf("closed=%v", c)
		})
		close(releaseWriter)
		if err := <-doneBarrier; err != nil {
			t.Fatalf("barrier err: %v", err)
		}
		if err := <-closeDone; err != nil {
			t.Fatalf("Close err: %v", err)
		}
		if got := s.Counters().RetentionPasses; got != 1 {
			t.Fatalf("Close did not drain remaining pass: passes=%d slices=%d", got, s.retentionSlices.Load())
		}
		// Verify archives exist on disk for every session.
		for _, name := range coldNames {
			entries, err := os.ReadDir(filepath.Join(s.opts.ArchiveRoot, name))
			if err != nil || len(entries) == 0 {
				t.Fatalf("session %s missing frozen archive after Close drain: entries=%v err=%v", name, entries, err)
			}
		}
	})
}

func TestRetentionTimesliceHeaderCacheReleasedBetweenSlices(t *testing.T) {
	root, clock, coldNames := seedColdClosedSessions(t, 6)
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
		o.IsAlive = closedSession
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     1,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
	})
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}

	windowWriter(t, s, func() error {
		s.limits.RawBytes = 1
		s.retentionStarted = true
		s.retentionPending = true
		if completed := s.retentionPassBudget(2); completed {
			return fmt.Errorf("expected budget=2 slice to pause before all 6 sessions")
		}
		// Pass-scoped retentionHeaders MUST be cleared for every session at slice exit.
		for dir, info := range s.sessions {
			if info.retentionHeaders != nil {
				return fmt.Errorf("session %s leaked retentionHeaders across slice boundary", dir)
			}
		}
		// Pick an untouched cold session and corrupt its segment 1 header to a newer format
		// between slices; the resumed slice must detect it and fail closed.
		var victim string
		for _, name := range coldNames {
			if _, seen := s.retentionCycleRecovered[name]; !seen {
				victim = name
				break
			}
		}
		if victim == "" {
			return fmt.Errorf("no unrecovered session left to mutate")
		}
		p := filepath.Join(root, victim, segmentName(1))
		if err := os.WriteFile(p, []byte(fmt.Sprintf(`{"t":%q,"v":%d,"session":%q,"state":{}}`+"\n", lineHeader, RingSchemaVersion+1, victim)), 0o600); err != nil {
			return err
		}
		// Drain remaining slices.
		for !s.retentionPassBudget(2) {
			for dir, info := range s.sessions {
				if info.retentionHeaders != nil {
					return fmt.Errorf("session %s leaked retentionHeaders on resumed slice", dir)
				}
			}
		}
		info := s.sessions[victim]
		if !info.newer || !info.evictFailed {
			return fmt.Errorf("mid-cycle newer-format header not detected on %s: newer=%v evictFailed=%v", victim, info.newer, info.evictFailed)
		}
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("newer-format segment was deleted: %w", err)
		}
		return nil
	})
}

func TestRetentionTimesliceCountersAccounting(t *testing.T) {
	root, clock, _ := seedColdClosedSessions(t, 6)
	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
		o.IsAlive = closedSession
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     1,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
	})
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}

	windowWriter(t, s, func() error {
		s.limits.RawBytes = 1
		// Before retentionStarted, retentionPass increments neither passes nor slices.
		s.retentionPass()
		if s.retentionPasses.Load() != 0 || s.retentionSlices.Load() != 0 {
			return fmt.Errorf("unstarted retentionPass incremented counters: passes=%d slices=%d", s.retentionPasses.Load(), s.retentionSlices.Load())
		}
		s.retentionStarted = true
		s.retentionPending = true
		// 6 cold sessions with budget=2 -> 3 slices (2, 2, 2) -> 1 pass!
		if s.retentionPassBudget(2) {
			return fmt.Errorf("slice 1 unexpectedly completed")
		}
		if s.retentionSlices.Load() != 1 || s.retentionPasses.Load() != 0 || s.Counters().RetentionPasses != 0 {
			return fmt.Errorf("after slice 1: slices=%d passes=%d", s.retentionSlices.Load(), s.retentionPasses.Load())
		}
		if s.retentionPassBudget(2) {
			return fmt.Errorf("slice 2 unexpectedly completed")
		}
		if s.retentionSlices.Load() != 2 || s.retentionPasses.Load() != 0 || s.Counters().RetentionPasses != 0 {
			return fmt.Errorf("after slice 2: slices=%d passes=%d", s.retentionSlices.Load(), s.retentionPasses.Load())
		}
		if !s.retentionPassBudget(2) {
			return fmt.Errorf("slice 3 did not complete")
		}
		if s.retentionSlices.Load() != 3 || s.retentionPasses.Load() != 1 || s.Counters().RetentionPasses != 1 {
			return fmt.Errorf("after slice 3: slices=%d passes=%d counters=%d", s.retentionSlices.Load(), s.retentionPasses.Load(), s.Counters().RetentionPasses)
		}
		return nil
	})
	retentionAccounting(t, s)
}

func BenchmarkRetentionSliceBudgets(b *testing.B) {
	const sessions = 64
	for _, budget := range []int{4, 8, 16, 32, 64} {
		b.Run(fmt.Sprintf("budget=%d", budget), func(b *testing.B) {
			clock := &fakeClock{now: time.Now().Add(time.Hour)}
			root := wstestutil.CanonicalTempDir(b)
			s, err := Open(Options{
				Root:              root,
				Now:               clock.Now,
				IsAlive:           func(string) bool { return true },
				IsRunning:         func(string) bool { return false },
				DeferFirstSweep:   true,
				SweepInterval:     -1,
				IdleCheckInterval: -1,
				Limits: Limits{
					SessionBytes: 64 << 20,
					TotalBytes:   64 << 20,
					RawBytes:     64 << 20,
					Retention:    7 * 24 * time.Hour,
					BodyBytes:    4096,
				},
			})
			if err != nil {
				b.Fatal(err)
			}
			for i := 0; i < sessions; i++ {
				name := fmt.Sprintf("s-%03d", i)
				ev := wsaudit.Envelope{
					Session: name,
					Seq:     1,
					ID:      fmt.Sprintf("ev-%d", i),
					Kind:    wsaudit.KindToolResult,
					At:      clock.Now(),
					Out:     strings.Repeat("x", 16*1024),
				}
				id := wsaudit.SourceID{Source: "holder:1", Seq: 50}
				if err := s.AppendSourced(context.Background(), id, id, ev); err != nil {
					b.Fatal(err)
				}
				if err := s.Finalize(context.Background(), name, "holder:1", 1); err != nil {
					b.Fatal(err)
				}
			}
			if err := s.Flush(context.Background()); err != nil {
				b.Fatal(err)
			}
			if err := s.Close(); err != nil {
				b.Fatal(err)
			}

			s, err = Open(Options{
				Root:              root,
				Now:               clock.Now,
				IsAlive:           func(string) bool { return true },
				IsRunning:         func(string) bool { return false },
				DeferFirstSweep:   true,
				SweepInterval:     -1,
				IdleCheckInterval: -1,
				Limits: Limits{
					SessionBytes: 64 << 20,
					TotalBytes:   64 << 20,
					RawBytes:     1,
					Retention:    7 * 24 * time.Hour,
					BodyBytes:    4096,
				},
			})
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = s.Close() })
			if err := s.WaitInventory(context.Background()); err != nil {
				b.Fatal(err)
			}
			clock.Advance(dormancyGrace)

			b.ReportAllocs()
			b.ResetTimer()
			var totalSlices int64
			for n := 0; n < b.N; n++ {
				_, err := s.call(context.Background(), job{kind: jobBarrier, fn: func() {
					s.limits.RawBytes = 1
					s.runnersKnown = true
					s.retentionStarted = true
					s.retentionStall = nil
					s.retentionPending = false
					s.retentionCycleRecovered = nil
					s.retentionCycleProgress = false
					for _, info := range s.sessions {
						info.retentionMetadata = nil
						info.evictFailed = false
					}
					for {
						totalSlices++
						if s.retentionPassBudget(budget) {
							break
						}
					}
				}})
				if err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			if b.N > 0 {
				b.ReportMetric(float64(totalSlices)/float64(b.N), "slices/pass")
			}
		})
	}
}
