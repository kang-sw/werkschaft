package wsauditstore

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func stalledRetentionFixture(t *testing.T) (*Store, *fakeClock, *syncBuffer) {
	t.Helper()
	return stalledRetentionFixtureScaled(t, fullStress)
}

// stalledRetentionFixtureScaled is stalledRetentionFixture with its caps and
// payloads scaled by sc.
func stalledRetentionFixtureScaled(t *testing.T, sc stressScale) (*Store, *fakeClock, *syncBuffer) {
	t.Helper()
	s, clock, log := retentionFixtureScaled(t, sc)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayloadSized(t, s, sc.n(250*1024), "parked", seq, false)
	}
	flush(t, s)
	retentionRun(t, s)
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.overTotal() {
			return fmt.Errorf("expected only stalled RAW pressure")
		}
		return nil
	})
	return s, clock, log
}

func retentionPassCount(t *testing.T, s *Store) uint64 {
	t.Helper()
	var n uint64
	windowWriter(t, s, func() error { n = s.retentionPasses.Load(); return nil })
	return n
}

func assertRetentionPassDelta(t *testing.T, s *Store, start, want uint64) {
	t.Helper()
	if n := retentionPassCount(t, s) - start; n != want {
		t.Fatalf("retention passes=%d want=%d", n, want)
	}
}

func TestRetentionStallAppendBatchesHaveOnlyAppendIO(t *testing.T) {
	s, _, log := stalledRetentionFixture(t)
	start := retentionPassCount(t, s)
	before := wsstate.FileIOCounters()
	for seq := uint64(15); seq < 35; seq++ {
		mustAppend(t, s, sourced("parked", seq, wsaudit.KindToolResult))
		flush(t, s) // separate writer batches; no tail rotation
	}
	after := wsstate.FileIOCounters()
	assertRetentionPassDelta(t, s, start, 0)
	if ops, writes := after["file_io_total"]-before["file_io_total"], after["file_io_write"]-before["file_io_write"]; ops != 20 || writes != 20 {
		t.Fatalf("20 stalled appends: operations=%d writes=%d", ops, writes)
	}
	if n := strings.Count(log.String(), "RAW cap:"); n != 1 {
		t.Fatalf("one stall emitted %d RAW excess reports", n)
	}
}

func TestRetentionStallCutRearmsAndFreezes(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	start := retentionPassCount(t, s)
	mustAppend(t, s, sourced("parked", 15, wsaudit.KindCompaction))
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	if raw, zip := retentionHasSeq(s, "parked", 1); raw || !zip {
		t.Fatalf("cut did not free prior window: RAW=%v archive=%v", raw, zip)
	}
	if !s.historyState("parked").ArchivedPrefix {
		t.Fatal("freeze lost history provenance")
	}
	retentionAccounting(t, s)
}

func TestRetentionStallSweepAndObservedCloseRearmSmall(t *testing.T) {
	testRetentionStallSweepAndObservedCloseRearm(t, fastStress)
}

func testRetentionStallSweepAndObservedCloseRearm(t *testing.T, sc stressScale) {
	for _, trigger := range []string{"explicit", "scheduled", "touch"} {
		t.Run(trigger, func(t *testing.T) {
			s, _, _ := stalledRetentionFixtureScaled(t, sc)
			var closed atomic.Bool
			windowWriter(t, s, func() error {
				s.opts.IsAlive = func(string) bool { return !closed.Load() }
				return nil
			})
			start := retentionPassCount(t, s)
			closed.Store(true)
			switch trigger {
			case "explicit":
				if err := s.Sweep(context.Background()); err != nil {
					t.Fatal(err)
				}
			case "scheduled":
				// Same writer entry point as the periodic ticker, without a
				// real-time wait or racing an uncontrolled ticker against counts.
				windowWriter(t, s, func() error { s.sweep(); return nil })
			case "touch":
				s.Touch("parked", time.Time{})
				flush(t, s)
			}
			assertRetentionPassDelta(t, s, start, 1)
			if raw, zip := retentionHasSeq(s, "parked", 1); raw || !zip {
				t.Fatalf("close did not release data: RAW=%v archive=%v", raw, zip)
			}
			windowWriter(t, s, func() error {
				if r := s.sessions["parked"].ring; r != nil && r.file != nil {
					return fmt.Errorf("closed session retains append handle")
				}
				return nil
			})
			retentionAccounting(t, s)
		})
	}
}

func TestRetentionStallExplicitSweepRechecksWithoutProgress(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	start := retentionPassCount(t, s)
	if err := s.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertRetentionPassDelta(t, s, start, 1)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
}

func TestRetentionStallTotalCrossingEvictsProtected(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	mustAppend(t, s, sourced("other", 1, wsaudit.KindToolResult))
	flush(t, s)
	// Cross the unchanged total cap through another live session's existing
	// tail. Growing parked instead would hit min(SessionBytes, TotalBytes)
	// and trim it before store-wide pressure could observe the crossing.
	windowWriter(t, s, func() error {
		s.limits.TotalBytes = s.total + 64*kib
		s.retentionPass()
		return nil
	})
	start := retentionPassCount(t, s)
	retentionPayload(t, s, "other", 2, false)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	if !s.historyState("parked").Cut || storeTotal(s) > s.limits.TotalBytes {
		t.Fatal("total pressure did not evict protected old segments")
	}
	retentionAccounting(t, s)
}

func TestRetentionStallConfigAndDeleteRearmSmall(t *testing.T) {
	testRetentionStallConfigAndDeleteRearm(t, fastStress)
}

func testRetentionStallConfigAndDeleteRearm(t *testing.T, sc stressScale) {
	for _, trigger := range []string{"limits", "delete"} {
		t.Run(trigger, func(t *testing.T) {
			s, _, _ := stalledRetentionFixtureScaled(t, sc)
			start := retentionPassCount(t, s)
			if trigger == "limits" {
				windowWriter(t, s, func() error { s.limits.Retention += time.Hour; return nil })
				flush(t, s)
			} else {
				// An unsealed-only new session and its deletion both have zero
				// freeze candidates, so each can re-latch without a full pass.
				mustAppend(t, s, sourced("other", 1, wsaudit.KindToolResult))
				flush(t, s)
				start = retentionPassCount(t, s)
				if err := s.DeleteSession(context.Background(), "other"); err != nil {
					t.Fatal(err)
				}
				flush(t, s)
			}
			want := uint64(1)
			if trigger == "delete" {
				want = 0
			}
			assertRetentionPassDelta(t, s, start, want)
		})
	}
}

func TestRetentionStallAgeDeadlineFromFakeClock(t *testing.T) {
	s, clock, _ := retentionFixture(t)
	retentionPayload(t, s, "past", 1, false)
	retentionPayload(t, s, "past", 2, true)
	for seq := uint64(1); seq <= 14; seq++ {
		retentionPayload(t, s, "parked", seq, false)
	}
	flush(t, s)
	retentionRun(t, s) // freeze past/1 while pressure remains protected
	flush(t, s)
	mustAppend(t, s, sourced("parked", 15, wsaudit.KindToolResult))
	flush(t, s) // first no-progress pass latches the archive's age deadline
	start := retentionPassCount(t, s)
	var due time.Time
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || s.retentionStall.ageDue.IsZero() {
			return fmt.Errorf("missing eligible archive age deadline")
		}
		due = s.retentionStall.ageDue
		return nil
	})
	clock.Advance(due.Sub(clock.Now()) - time.Nanosecond)
	flush(t, s) // exact age equality is still protected
	assertRetentionPassDelta(t, s, start, 0)
	if raw, zip := retentionHasSeq(s, "past", 1); raw || !zip {
		t.Fatal("deadline evicted the archive at exact age equality")
	}
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || !s.retentionStall.ageDue.Equal(due) {
			return fmt.Errorf("latch lost the same age deadline")
		}
		return nil
	})
	start = retentionPassCount(t, s)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0) // exact age equality is retained
	clock.Advance(time.Nanosecond)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	if raw, zip := retentionHasSeq(s, "past", 1); raw || zip {
		t.Fatal("deadline did not expire the old archive")
	}
	retentionAccounting(t, s)
}

func TestRetentionStallLateClosedAppendRearms(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	windowWriter(t, s, func() error {
		s.opts.IsAlive = func(id string) bool { return id != "closed" }
		return nil
	})
	mustAppend(t, s, sourced("closed", 1, wsaudit.KindToolResult))
	flush(t, s)
	retentionRun(t, s) // discover closed lifecycle; an unsealed-only addition can fast re-latch
	mustAppend(t, s, sourced("parked", 15, wsaudit.KindToolResult))
	flush(t, s) // latch the remaining protected excess
	start := retentionPassCount(t, s)
	mustAppend(t, s, sourced("closed", 2, wsaudit.KindToolResult))
	flush(t, s) // same-segment byte growth must re-seal the late data
	assertRetentionPassDelta(t, s, start, 1)
	windowWriter(t, s, func() error {
		r := s.sessions["closed"].ring
		if r == nil || len(r.segs) != 1 || r.segs[0].content || r.file != nil {
			return fmt.Errorf("late closed data was not sealed/frozen")
		}
		return nil
	})
	retentionAccounting(t, s)
}

func TestRetentionStallAppendsDoNotProbeColdSessions(t *testing.T) {
	s, _, log := stalledRetentionFixture(t)
	windowWriter(t, s, func() error {
		s.opts.IsAlive = func(id string) bool { return id == "parked" }
		return nil
	})
	for n := 0; n < 3; n++ {
		mustAppend(t, s, sourced(fmt.Sprintf("closed-%d", n), 1, wsaudit.KindToolResult))
		flush(t, s)
		retentionRun(t, s) // discover each closed session before testing cached cold metadata
	}
	mustAppend(t, s, sourced("parked", 15, wsaudit.KindToolResult))
	flush(t, s) // cache the final inventory after the last freeze, then stall
	windowWriter(t, s, func() error {
		for n := 0; n < 3; n++ {
			s.unloadRing(s.sessions[fmt.Sprintf("closed-%d", n)], false, s.opts.Now(), nil)
		}
		if s.retentionStall == nil {
			return fmt.Errorf("closed-session fixture did not stall")
		}
		return nil
	})
	start := retentionPassCount(t, s)
	reports := strings.Count(log.String(), "RAW cap:")
	before := wsstate.FileIOCounters()
	for seq := uint64(16); seq <= 25; seq++ {
		mustAppend(t, s, sourced("parked", seq, wsaudit.KindToolResult))
		flush(t, s)
	}
	after := wsstate.FileIOCounters()
	assertRetentionPassDelta(t, s, start, 0)
	if ops, writes := after["file_io_total"]-before["file_io_total"], after["file_io_write"]-before["file_io_write"]; ops != 10 || writes != 10 {
		t.Fatalf("stalled appends with cold sessions: file_ops=%d writes=%d", ops, writes)
	}
	if n := strings.Count(log.String(), "RAW cap:"); n != reports {
		t.Fatalf("unchanged stall repeated RAW cap report: %d -> %d", reports, n)
	}
}
