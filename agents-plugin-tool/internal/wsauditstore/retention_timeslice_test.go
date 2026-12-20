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
			}
		}
		s.retentionStarted = true
		s.retentionPending = true
		return nil
	})

	// Concurrently append to a live session while time-sliced retention runs across batches.
	errCh := make(chan error, 2)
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
				errCh <- fmt.Errorf("append seq %d: %w", seq, err)
				return
			}
			liveAppends.Add(1)
			if seq%15 == 0 {
				if _, err := s.ReadPage(ctx, "live", EventReadQuery{MaxRecords: 2}); err != nil {
					errCh <- fmt.Errorf("read page at seq %d: %w", seq, err)
					return
				}
			}
		}
	}()

	wstestutil.Wait(t, "time-sliced retention pass completion", func() (bool, string) {
		p := s.Counters().RetentionPasses
		sl := s.retentionSlices.Load()
		return p >= 1, fmt.Sprintf("passes=%d slices=%d liveAppends=%d", p, sl, liveAppends.Load())
	})
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent live session error: %v", err)
	}
	if got := liveAppends.Load(); got != 60 {
		t.Fatalf("liveAppends=%d want=60", got)
	}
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
		if s.retentionCycle != nil {
			return fmt.Errorf("retentionCycle not cleared after pass completion")
		}
		return nil
	})
	page, err := s.ReadPage(context.Background(), "live", EventReadQuery{MaxRecords: 60})
	if err != nil {
		t.Fatalf("final ReadPage(live): %v", err)
	}
	if len(page.Events) != 60 {
		t.Fatalf("live session retained events=%d want=60", len(page.Events))
	}
	if page.Events[0].Seq != 1 || page.Events[59].Seq != 60 {
		t.Fatalf("live session seq range=[%d..%d] want=[1..60]", page.Events[0].Seq, page.Events[59].Seq)
	}
	if page.Cut || page.ArchivedOmitted != 0 {
		t.Fatalf("live session unexpectedly cut or archived: cut=%v archivedOmitted=%d", page.Cut, page.ArchivedOmitted)
	}
	if raw, archive := retentionHasSeq(s, "live", 1); !raw || archive {
		t.Fatalf("live session seg 1 evicted or frozen: raw=%v archive=%v", raw, archive)
	}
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
				nRec := 0
				if s.retentionCycle != nil {
					nRec = len(s.retentionCycle.recovered)
				}
				return fmt.Errorf("livelock under key churn: exceeded %d slices (recovered=%d)", slices, nRec)
			}
			if !completed {
				if s.retentionPasses.Load() != beforePasses {
					return fmt.Errorf("retentionPasses incremented on incomplete slice %d", slices)
				}
				if !s.retentionPending {
					return fmt.Errorf("retentionPending cleared on incomplete slice %d", slices)
				}
				if s.retentionCycle == nil {
					return fmt.Errorf("retentionCycle missing on incomplete slice %d", slices)
				}
				if len(s.retentionCycle.recovered) <= prevCovered {
					return fmt.Errorf("slice %d made no forward progress: recovered=%d prev=%d", slices, len(s.retentionCycle.recovered), prevCovered)
				}
				prevCovered = len(s.retentionCycle.recovered)
				continue
			}
			if s.retentionPasses.Load() != beforePasses+1 {
				return fmt.Errorf("retentionPasses did not increment on final slice %d", slices)
			}
			if s.retentionPending {
				return fmt.Errorf("retentionPending remained set on completion")
			}
			if s.retentionCycle != nil {
				return fmt.Errorf("retentionCycle leaked after completion")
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
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseWriter) }) }
		t.Cleanup(release)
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
		release()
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
			if s.retentionCycle == nil {
				return fmt.Errorf("expected active retentionCycle after paused slice")
			}
			if _, seen := s.retentionCycle.recovered[name]; !seen {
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

func TestRefreshRetentionMetadataKeyGuardsDormancyTransition(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
	root := tempRoot(t)
	alive := true
	running := false

	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IsAlive = func(string) bool { return alive }
		o.IsRunning = func(string) bool { return running }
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
	// Seg 1: pre-window segment.
	ev1 := sourced("dormant-flip", 1, wsaudit.KindToolResult)
	ev1.Out = strings.Repeat("a", 8*1024)
	mustAppend(t, s, ev1)
	if err := s.Finalize(context.Background(), "dormant-flip", "holder:1", 1); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		s.sessions["dormant-flip"].ring.forceRotate = true
		return nil
	})
	// Seg 2: compaction + post-window segment, fully covered so dormant sealing can succeed.
	clock.Advance(time.Second)
	comp := sourced("dormant-flip", 2, wsaudit.KindCompaction)
	mustAppend(t, s, comp)
	ev3 := sourced("dormant-flip", 3, wsaudit.KindToolResult)
	ev3.Out = strings.Repeat("b", 8*1024)
	mustAppend(t, s, ev3)
	if err := s.Finalize(context.Background(), "dormant-flip", "holder:1", 3); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, _ = openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IsAlive = func(string) bool { return alive }
		o.IsRunning = func(string) bool { return running }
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
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Anchor fake clock 1s before dormancyGrace relative to the segment's live mtime
	// so getState caches a non-dormant state before we cross dormancyGrace.
	windowWriter(t, s, func() error {
		s.runnersKnown = true
		s.retentionStarted = true
		info := s.sessions["dormant-flip"]
		if info == nil {
			return fmt.Errorf("missing sessionInfo for dormant-flip")
		}
		activity := s.lastRetentionActivity(info)
		if activity.IsZero() {
			return fmt.Errorf("expected non-zero lastRetentionActivity")
		}
		clock.mu.Lock()
		clock.now = activity.Add(dormancyGrace - time.Second)
		clock.mu.Unlock()
		state, err := s.retentionState(info)
		if err != nil {
			return err
		}
		if info.retentionMetadata == nil || info.retentionMetadata.key.dormant || state.dormant {
			return fmt.Errorf("expected non-dormant cached state before grace, got meta=%+v state=%+v", info.retentionMetadata, state)
		}
		// Cross dormancyGrace before refreshing the cache key after freezing pre-window seg 1.
		clock.Advance(2 * time.Second)
		if !s.dormant(info, true) {
			return fmt.Errorf("expected session to be dormant after advancing past dormancyGrace")
		}
		rawSegs, _ := s.segments.rawSnapshot(info.dir)
		if len(rawSegs) < 2 {
			return fmt.Errorf("expected >=2 RAW segments, got %d", len(rawSegs))
		}
		if err := s.freezeSegment(rawSegs[0].id); err != nil {
			return fmt.Errorf("freeze pre-window seg 1: %w", err)
		}
		if refreshed := s.refreshRetentionMetadataKey(state); refreshed {
			return fmt.Errorf("refreshRetentionMetadataKey unexpectedly preserved cache across !dormant -> dormant transition")
		}
		if info.retentionMetadata != nil {
			return fmt.Errorf("expected retentionMetadata cleared on dormancy transition, got %+v", info.retentionMetadata)
		}
		// Subsequent pass must observe dormancy, seal seg 2, and freeze it under RAW pressure.
		s.limits.RawBytes = 1
		s.retentionPass()
		if info.retentionMetadata == nil || !info.retentionMetadata.key.dormant || !info.retentionMetadata.state.dormant {
			return fmt.Errorf("subsequent pass did not validate dormant state: meta=%+v", info.retentionMetadata)
		}
		// Verify the reverse transition (dormant -> running) invalidates cache.
		running = true
		if refreshed := s.refreshRetentionMetadataKey(info.retentionMetadata.state); refreshed {
			return fmt.Errorf("refreshRetentionMetadataKey unexpectedly preserved cache across dormant -> running transition")
		}
		if info.retentionMetadata != nil {
			return fmt.Errorf("expected retentionMetadata cleared on dormant -> running transition")
		}
		// Verify alive true -> false transition invalidates cache.
		running = false
		alive = true
		state, err = s.retentionState(info)
		if err != nil {
			return err
		}
		if info.retentionMetadata == nil || !info.retentionMetadata.key.alive {
			return fmt.Errorf("expected alive cached metadata, got %+v", info.retentionMetadata)
		}
		alive = false
		if refreshed := s.refreshRetentionMetadataKey(state); refreshed {
			return fmt.Errorf("refreshRetentionMetadataKey unexpectedly preserved cache across alive true -> false transition")
		}
		if info.retentionMetadata != nil {
			return fmt.Errorf("expected retentionMetadata cleared on alive true -> false transition")
		}
		// Verify alive false -> true transition invalidates cache.
		state, err = s.retentionState(info)
		if err != nil {
			return err
		}
		if info.retentionMetadata == nil || info.retentionMetadata.key.alive {
			return fmt.Errorf("expected non-alive cached metadata, got %+v", info.retentionMetadata)
		}
		alive = true
		if refreshed := s.refreshRetentionMetadataKey(state); refreshed {
			return fmt.Errorf("refreshRetentionMetadataKey unexpectedly preserved cache across alive false -> true transition")
		}
		if info.retentionMetadata != nil {
			return fmt.Errorf("expected retentionMetadata cleared on alive false -> true transition")
		}
		// Verify !ok (no RAW segments left when keepRAW != 0) invalidates even if state.dormant is true.
		noRawInfo := &sessionInfo{dir: "no-raw-dir", session: "no-raw"}
		noRawState := retentionSession{info: noRawInfo, alive: true, dormant: true, keepRAW: 99}
		noRawInfo.retentionMetadata = &retentionMetadata{key: s.retentionKey(noRawInfo, true), state: noRawState}
		if refreshed := s.refreshRetentionMetadataKey(noRawState); refreshed {
			return fmt.Errorf("refreshRetentionMetadataKey unexpectedly preserved cache when no RAW segments remain")
		}
		if noRawInfo.retentionMetadata != nil {
			return fmt.Errorf("expected retentionMetadata cleared when no RAW segments remain")
		}
		return nil
	})
	if raw, archive := retentionHasSeq(s, "dormant-flip", 2); raw || !archive {
		t.Fatalf("post-window seg 2 was not sealed/frozen after dormancy transition: raw=%v archive=%v", raw, archive)
	}
	retentionAccounting(t, s)
}

func TestRetentionPassRecomputesAfterCacheInvalidationMidSlice(t *testing.T) {
	// Anchor to wall clock: rotated fake-clock seals must stay in the same
	// clock domain as real unrotated tail ModTimes, otherwise activity (tail
	// mtime) jumps Now past Retention vs the fixed fake seals and Age evicts
	// freshly frozen segments on future dates.
	clock := &fakeClock{now: time.Now().UTC().Truncate(time.Second)}
	root := tempRoot(t)

	s, _ := openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IsAlive = func(string) bool { return true }
		o.IsRunning = func(string) bool { return false }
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
	// Seg 1 & Seg 2: pre-window segments. Seg 3: compaction + post-window, covered.
	ev1 := sourced("multi-flip", 1, wsaudit.KindToolResult)
	ev1.Out = strings.Repeat("a", 8*1024)
	mustAppend(t, s, ev1)
	if err := s.Finalize(context.Background(), "multi-flip", "holder:1", 1); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		s.sessions["multi-flip"].ring.forceRotate = true
		return nil
	})
	clock.Advance(time.Second)
	ev2 := sourced("multi-flip", 2, wsaudit.KindToolResult)
	ev2.Out = strings.Repeat("b", 8*1024)
	mustAppend(t, s, ev2)
	if err := s.Finalize(context.Background(), "multi-flip", "holder:1", 2); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	windowWriter(t, s, func() error {
		s.sessions["multi-flip"].ring.forceRotate = true
		return nil
	})
	clock.Advance(time.Second)
	comp := sourced("multi-flip", 3, wsaudit.KindCompaction)
	mustAppend(t, s, comp)
	ev3 := sourced("multi-flip", 4, wsaudit.KindToolResult)
	ev3.Out = strings.Repeat("c", 8*1024)
	mustAppend(t, s, ev3)
	if err := s.Finalize(context.Background(), "multi-flip", "holder:1", 4); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, _ = openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IsAlive = func(string) bool { return true }
		o.IsRunning = func(string) bool { return false }
		o.DeferFirstSweep = true
		o.SweepInterval = -1
		o.IdleCheckInterval = -1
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
		s.runnersKnown = true
		s.retentionStarted = true
		s.limits.RawBytes = 1
		info := s.sessions["multi-flip"]
		if info == nil {
			return fmt.Errorf("missing sessionInfo for multi-flip")
		}
		activity := s.lastRetentionActivity(info)
		clock.mu.Lock()
		clock.now = activity.Add(dormancyGrace - time.Second)
		clock.mu.Unlock()

		// Advance clock past dormancyGrace right as seg 1 finishes unlinking inside
		// freezeSegment so refreshRetentionMetadataKey returns false mid-pass.
		origRemove := removeFile
		defer func() { removeFile = origRemove }()
		var flipped bool
		removeFile = func(path string) error {
			err := origRemove(path)
			if err == nil && !flipped && strings.HasSuffix(path, segmentName(1)) {
				flipped = true
				clock.Advance(2 * time.Second)
			}
			return err
		}

		// One single pass must freeze seg 1 (triggering cache invalidation), then
		// recompute fresh dormant state instead of hitting stale sliceAttempted,
		// freeze seg 2, seal seg 3, and freeze seg 3 in raw2.
		if !s.retentionPassBudget(0) {
			return fmt.Errorf("unbounded retentionPassBudget(0) did not complete")
		}
		if !flipped {
			return fmt.Errorf("expected removeFile hook to fire on seg 1 freeze")
		}
		if s.retentionPasses.Load() != 1 {
			return fmt.Errorf("expected 1 completed pass, got %d", s.retentionPasses.Load())
		}
		return nil
	})
	for _, seq := range []uint64{1, 2, 3} {
		if raw, archive := retentionHasSeq(s, "multi-flip", seq); raw || !archive {
			t.Fatalf("seg %d was skipped after mid-slice invalidation: raw=%v archive=%v", seq, raw, archive)
		}
	}
	retentionAccounting(t, s)
}

func TestRetentionTimesliceLinearScalingAcrossSlices(t *testing.T) {
	const count = 48
	const budget = 6 // 8 slices for 48 cold sessions
	root, clock, coldNames := seedColdClosedSessions(t, count)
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
		beforeSnaps := s.retentionSnapshots.Load()
		slices := 0
		for {
			slices++
			if s.retentionPassBudget(budget) {
				break
			}
			if slices > count {
				return fmt.Errorf("too many slices: %d", slices)
			}
		}
		snaps := s.retentionSnapshots.Load() - beforeSnaps
		if slices < 8 {
			return fmt.Errorf("expected >=8 slices for %d sessions with budget=%d, got %d", count, budget, slices)
		}
		// Stateful cycle cursor must take O(1) store-wide inventory snapshots per
		// cycle (initial + at most raw2/age refreshes), never one per slice.
		if snaps > 3 {
			return fmt.Errorf("expected O(1) store-wide inventory snapshots (<=3) across %d slices, got %d", slices, snaps)
		}
		// Verify per-dir secondary index matches full snapshot and maxRawSeq.
		for _, name := range coldNames[:4] {
			dirEntries, _ := s.segments.snapshot(name)
			if len(dirEntries) == 0 {
				return fmt.Errorf("per-dir snapshot(%q) returned empty", name)
			}
			maxSeq, ok := s.segments.maxRawSeq(name)
			if !ok || maxSeq == 0 {
				return fmt.Errorf("maxRawSeq(%q) = (%d, %v), want active tail", name, maxSeq, ok)
			}
			rawSegs, _ := s.segments.rawSnapshot(name)
			if len(rawSegs) == 0 || rawSegs[len(rawSegs)-1].id.seq != maxSeq {
				return fmt.Errorf("rawSnapshot(%q) tail mismatch vs maxRawSeq=%d: %+v", name, maxSeq, rawSegs)
			}
		}
		return nil
	})
	for _, name := range coldNames {
		if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
			t.Fatalf("session %s seg 1 not frozen: raw=%v archive=%v", name, raw, archive)
		}
	}
	retentionAccounting(t, s)
}

func TestRetentionTimesliceCycleInvalidationMidPass(t *testing.T) {
	t.Run("deleteSession_drops_paused_cycle_entry", func(t *testing.T) {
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
				BodyBytes:    16 * 1024,
			}
		})
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}

		visitedVictim := coldNames[0]
		unvisitedVictim := coldNames[3]
		windowWriter(t, s, func() error {
			s.limits.RawBytes = 1
			s.retentionStarted = true
			s.retentionPending = true
			if s.retentionPassBudget(2) {
				return fmt.Errorf("expected budget=2 slice to pause mid-cycle")
			}
			if s.retentionCycle == nil {
				return fmt.Errorf("expected paused retentionCycle")
			}
			if _, ok := s.retentionCycle.states[visitedVictim]; !ok {
				return fmt.Errorf("expected %s in cycle.states before delete", visitedVictim)
			}
			if _, ok := s.retentionCycle.byDir[unvisitedVictim]; !ok {
				return fmt.Errorf("expected %s in cycle.byDir before delete", unvisitedVictim)
			}
			if _, ok := s.retentionCycle.dirSegCount[unvisitedVictim]; !ok {
				return fmt.Errorf("expected %s in cycle.dirSegCount before delete", unvisitedVictim)
			}
			if err := s.deleteSession(visitedVictim); err != nil {
				return fmt.Errorf("deleteSession(%s): %w", visitedVictim, err)
			}
			if err := s.deleteSession(unvisitedVictim); err != nil {
				return fmt.Errorf("deleteSession(%s): %w", unvisitedVictim, err)
			}
			for _, victim := range []string{visitedVictim, unvisitedVictim} {
				if _, ok := s.retentionCycle.byDir[victim]; ok {
					return fmt.Errorf("deleted session %s remained in cycle.byDir", victim)
				}
				if _, ok := s.retentionCycle.states[victim]; ok {
					return fmt.Errorf("deleted session %s remained in cycle.states", victim)
				}
				if _, ok := s.retentionCycle.dirSegCount[victim]; ok {
					return fmt.Errorf("deleted session %s remained in cycle.dirSegCount", victim)
				}
			}
			if !s.retentionCycle.rearmAfter {
				return fmt.Errorf("expected deleteSession to mark cycle.rearmAfter")
			}
			for !s.retentionPassBudget(2) {
			}
			if s.retentionCycle != nil {
				return fmt.Errorf("retentionCycle leaked after completion")
			}
			return nil
		})
		flush(t, s)

		for _, victim := range []string{visitedVictim, unvisitedVictim} {
			if _, err := os.Stat(filepath.Join(root, victim)); !os.IsNotExist(err) {
				t.Fatalf("deleted session RAW dir %s still exists (err=%v)", victim, err)
			}
			if _, err := os.Stat(filepath.Join(s.opts.ArchiveRoot, victim)); !os.IsNotExist(err) {
				t.Fatalf("deleted session archive dir %s still exists (err=%v)", victim, err)
			}
			if entries, _ := s.segments.snapshot(victim); len(entries) != 0 {
				t.Fatalf("deleted session %s retained inventory entries: %+v", victim, entries)
			}
			windowWriter(t, s, func() error {
				if s.sessions[victim] != nil {
					return fmt.Errorf("deleted session %s remained in s.sessions", victim)
				}
				return nil
			})
		}
		for _, name := range coldNames {
			if name == visitedVictim || name == unvisitedVictim {
				continue
			}
			if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
				t.Fatalf("surviving session %s seg 1 not frozen: raw=%v archive=%v", name, raw, archive)
			}
		}
		retentionAccounting(t, s)
	})

	t.Run("enforceCaps_resets_paused_cycle", func(t *testing.T) {
		clock := &fakeClock{now: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
		root := tempRoot(t)
		seed, _ := openTest(t, root, func(o *Options) {
			o.Now = clock.Now
			o.DeferFirstSweep = true
			o.SweepInterval = -1
			o.IdleCheckInterval = -1
			o.IsAlive = closedSession
			o.Limits = Limits{
				SessionBytes: 64 << 20,
				TotalBytes:   64 << 20,
				RawBytes:     64 << 20,
				Retention:    7 * 24 * time.Hour,
				BodyBytes:    16 * 1024,
			}
		})
		names := make([]string, 6)
		for i := 0; i < len(names); i++ {
			name := fmt.Sprintf("cap-%02d", i)
			names[i] = name
			payloadBytes := 8 * 1024
			if i < 2 {
				payloadBytes = 2 * 1024
			}
			clock.Advance(time.Second)
			ev1 := sourced(name, 1, wsaudit.KindToolResult)
			ev1.Out = strings.Repeat("d", payloadBytes)
			mustAppend(t, seed, ev1)
			flush(t, seed)
			windowWriter(t, seed, func() error {
				seed.sessions[name].ring.forceRotate = true
				return nil
			})
			clock.Advance(time.Second)
			ev2 := sourced(name, 2, wsaudit.KindToolResult)
			ev2.Out = strings.Repeat("e", payloadBytes)
			mustAppend(t, seed, ev2)
			flush(t, seed)
		}
		// Pre-seal every session's data tail into a tiny recovery stub (seg 3) so
		// seg 1 and seg 2 are both sealed before the test store opens.
		windowWriter(t, seed, func() error {
			seed.retentionStarted = true
			for _, name := range names {
				if err := seed.sealClosedTail(seed.sessions[name]); err != nil {
					return err
				}
			}
			return nil
		})
		if err := seed.Close(); err != nil {
			t.Fatal(err)
		}
		// Order segment mtimes strictly by sequence (all seg 1 < all seg 2 < all seg 3)
		// so slice 1 pauses at cap-02 seg 1 with cycle.sealedUnsealed == false and a
		// stale resume skips cap-00/cap-01 seg 1 without triggering retPhaseRaw2.
		baseTime := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
		for i, name := range names {
			for seq := uint64(1); seq <= 3; seq++ {
				mt := baseTime.Add(time.Duration(seq*10)*time.Second + time.Duration(i)*time.Second)
				p := filepath.Join(root, name, segmentName(seq))
				if err := os.Chtimes(p, mt, mt); err != nil {
					t.Fatal(err)
				}
			}
		}

		var aliveMu sync.Mutex
		aliveMap := map[string]bool{
			names[0]: true,
			names[1]: true,
		}
		const rawCap = 20 * 1024
		s, _ := openTest(t, root, func(o *Options) {
			o.Now = clock.Now
			o.DeferFirstSweep = true
			o.SweepInterval = -1
			o.IdleCheckInterval = -1
			o.IsAlive = func(session string) bool {
				aliveMu.Lock()
				defer aliveMu.Unlock()
				return aliveMap[session]
			}
			o.Limits = Limits{
				SessionBytes: 64 << 20,
				TotalBytes:   64 << 20,
				RawBytes:     rawCap,
				Retention:    7 * 24 * time.Hour,
				BodyBytes:    16 * 1024,
			}
		})
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}

		const capBytes = 12 * 1024
		windowWriter(t, s, func() error {
			// Set limits before creating the cycle so enforceCaps runs with
			// cycle.limits == s.limits; only store_evict.go's cycle reset can
			// rewind idx back to 0.
			s.limits.SessionBytes = capBytes
			s.limits.RawBytes = rawCap
			s.retentionStarted = true
			s.retentionPending = true
			if s.retentionPassBudget(2) {
				return fmt.Errorf("expected budget=2 slice to pause mid-cycle")
			}
			if s.retentionCycle == nil || s.retentionCycle.idx == 0 {
				return fmt.Errorf("expected paused retentionCycle with idx>0, got %+v", s.retentionCycle)
			}
			if s.retentionCycle.sealedUnsealed {
				return fmt.Errorf("expected cycle.sealedUnsealed=false at pause so stale resume cannot rewind via retPhaseRaw2")
			}
			for _, early := range names[:2] {
				if _, ok := s.retentionCycle.recovered[early]; !ok {
					return fmt.Errorf("expected %s already recovered before pause", early)
				}
				if raw, archive := retentionHasSeq(s, early, 1); !raw || archive {
					return fmt.Errorf("expected alive %s seg 1 unfrozen before enforceCaps: raw=%v archive=%v", early, raw, archive)
				}
			}
			for _, capped := range names[2:] {
				info := s.sessions[capped]
				if info == nil || info.bytes <= capBytes {
					return fmt.Errorf("expected over-cap session %s > %d before enforceCaps, got %+v", capped, capBytes, info)
				}
			}
			beforeSnaps := s.retentionSnapshots.Load()
			aliveMu.Lock()
			aliveMap[names[0]] = false
			aliveMap[names[1]] = false
			aliveMu.Unlock()

			s.enforceCaps()

			if s.retentionCycle != nil {
				return fmt.Errorf("retentionCycle remained non-nil after enforceCaps")
			}
			if s.retentionPasses.Load() != 1 {
				return fmt.Errorf("expected enforceCaps to complete 1 pass, got %d", s.retentionPasses.Load())
			}
			if s.retentionSnapshots.Load() < beforeSnaps+2 {
				return fmt.Errorf("expected enforceCaps cycle reset + freeze snapshot (>=%d), got before=%d after=%d", beforeSnaps+2, beforeSnaps, s.retentionSnapshots.Load())
			}
			for _, capped := range names[2:] {
				info := s.sessions[capped]
				if info == nil || info.bytes > capBytes {
					return fmt.Errorf("session %s exceeded capBytes=%d after enforceCaps: info=%+v", capped, capBytes, info)
				}
			}
			return nil
		})
		flush(t, s)

		for _, early := range names[:2] {
			if raw, archive := retentionHasSeq(s, early, 1); raw || !archive {
				t.Fatalf("session %s seg 1 missed after enforceCaps cycle reset: raw=%v archive=%v", early, raw, archive)
			}
		}
		for _, capped := range names[2:] {
			if raw, archive := retentionHasSeq(s, capped, 1); raw || archive {
				t.Fatalf("over-cap session %s seg 1 survived trim: raw=%v archive=%v", capped, raw, archive)
			}
			if got := diskBytes(t, filepath.Join(root, capped)); got > capBytes {
				t.Fatalf("session %s disk bytes=%d exceeded cap=%d", capped, got, capBytes)
			}
		}
		if got := s.segments.rawSize(); got > rawCap {
			t.Fatalf("rawSize=%d exceeded rawCap=%d after enforceCaps", got, rawCap)
		}
		retentionAccounting(t, s)
	})

	t.Run("limits_loosen_discards_and_rebuilds_cycle", func(t *testing.T) {
		root, clock, coldNames := seedColdClosedSessions(t, 6)
		s, _ := openTest(t, root, func(o *Options) {
			o.Now = clock.Now
			o.DeferFirstSweep = true
			o.SweepInterval = -1
			o.IdleCheckInterval = -1
			o.IsAlive = func(session string) bool {
				return session == coldNames[0] || session == coldNames[1]
			}
			o.Limits = Limits{
				SessionBytes: 64 << 20,
				TotalBytes:   64 << 20,
				RawBytes:     1,
				Retention:    7 * 24 * time.Hour,
				BodyBytes:    16 * 1024,
			}
		})
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}

		windowWriter(t, s, func() error {
			s.limits.RawBytes = 1
			s.retentionStarted = true
			s.retentionPending = true
			if s.retentionPassBudget(2) {
				return fmt.Errorf("expected budget=2 slice to pause mid-cycle")
			}
			if s.retentionCycle == nil || s.retentionCycle.froze {
				return fmt.Errorf("expected paused cycle with froze=false, got %+v", s.retentionCycle)
			}
			beforeSnaps := s.retentionSnapshots.Load()
			// Loosen RawBytes so the rebuilt cycle stops freezing remaining cold sessions.
			s.limits.RawBytes = 64 << 20
			for !s.retentionPassBudget(2) {
			}
			if s.retentionSnapshots.Load() <= beforeSnaps {
				return fmt.Errorf("limits change did not rebuild cycle snapshot: before=%d after=%d", beforeSnaps, s.retentionSnapshots.Load())
			}
			if s.retentionCycle != nil {
				return fmt.Errorf("retentionCycle leaked after completion")
			}
			if s.retentionPasses.Load() != 1 {
				return fmt.Errorf("expected 1 completed pass, got %d", s.retentionPasses.Load())
			}
			return nil
		})
		flush(t, s)

		for _, name := range coldNames {
			if raw, archive := retentionHasSeq(s, name, 1); !raw || archive {
				t.Fatalf("new RawBytes=64MiB limit did not take effect for %s: raw=%v archive=%v", name, raw, archive)
			}
		}
		retentionAccounting(t, s)
	})

	t.Run("limits_change_restarts_paused_cycle_state", func(t *testing.T) {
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
				BodyBytes:    16 * 1024,
			}
		})
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}

		windowWriter(t, s, func() error {
			s.limits.RawBytes = 1
			s.retentionStarted = true
			s.retentionPending = true
			if s.retentionPassBudget(2) {
				return fmt.Errorf("expected budget=2 slice to pause mid-cycle")
			}
			prevCycle := s.retentionCycle
			if prevCycle == nil || len(prevCycle.recovered) != 2 {
				return fmt.Errorf("expected paused cycle with 2 recovered sessions, got %+v", prevCycle)
			}
			beforeSnaps := s.retentionSnapshots.Load()

			s.limits.RawBytes = 2
			if s.retentionPassBudget(1) {
				return fmt.Errorf("expected budget=1 slice after rebuild to pause")
			}
			if s.retentionCycle == nil || s.retentionCycle == prevCycle {
				return fmt.Errorf("expected limits change to replace paused retentionCycle")
			}
			if s.retentionCycle.limits != s.limits {
				return fmt.Errorf("rebuilt cycle limits=%+v want=%+v", s.retentionCycle.limits, s.limits)
			}
			if len(s.retentionCycle.recovered) != 1 {
				return fmt.Errorf("expected rebuilt cycle recovered count=1, got %d", len(s.retentionCycle.recovered))
			}
			if s.retentionSnapshots.Load() != beforeSnaps+1 {
				return fmt.Errorf("expected retentionSnapshots=%d want=%d", s.retentionSnapshots.Load(), beforeSnaps+1)
			}
			for !s.retentionPassBudget(2) {
			}
			if s.retentionCycle != nil || s.retentionPasses.Load() != 1 {
				return fmt.Errorf("expected completed pass after limits rebuild: cycle=%v passes=%d", s.retentionCycle, s.retentionPasses.Load())
			}
			return nil
		})
		flush(t, s)

		for _, name := range coldNames {
			if raw, archive := retentionHasSeq(s, name, 1); raw || !archive {
				t.Fatalf("session %s seg 1 not frozen after limits rebuild: raw=%v archive=%v", name, raw, archive)
			}
		}
		retentionAccounting(t, s)
	})
}

func BenchmarkRetentionSliceBudgets(b *testing.B) {
	for _, sessions := range []int{64, 256} {
		for _, budget := range []int{4, 8, 16, 32, 64, 256} {
			if budget > sessions {
				continue
			}
			b.Run(fmt.Sprintf("sessions=%d/budget=%d", sessions, budget), func(b *testing.B) {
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
				seedStore := s
				seedClosed := false
				b.Cleanup(func() {
					if !seedClosed {
						_ = seedStore.Close()
					}
				})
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
				seedClosed = true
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
						s.retentionCycle = nil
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
}
