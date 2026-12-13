package wsauditstore

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func dormantOptions(clock *fakeClock) func(*Options) {
	return func(o *Options) {
		o.Now = clock.Now
		o.IsAlive = func(string) bool { return true }
		o.IsRunning = func(string) bool { return false }
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
		o.Limits = Limits{SessionBytes: 8 * mib, TotalBytes: 64 * mib, RawBytes: 2 * mib, BodyBytes: 256 * kib, Retention: 180 * 24 * time.Hour}
	}
}

// Lower only the test writer's pressure target, after valid production options
// were clamped. This forces even the last small data segment to freeze.
func dormantPressure(t *testing.T, s *Store) {
	t.Helper()
	windowWriter(t, s, func() error { s.limits.RawBytes = 128 * kib; return nil })
}

func dormantFinalize(t *testing.T, s *Store, session string, seq uint64) {
	t.Helper()
	if err := s.Finalize(context.Background(), session, "holder:1", seq); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
}

func TestDormantHundredSingleTailsFreezeAndReviveSmall(t *testing.T) {
	testDormantHundredSingleTailsFreezeAndRevive(t, fastStress)
}

func testDormantHundredSingleTailsFreezeAndRevive(t *testing.T, sc stressScale) {
	sessions := sc.count(101, 13)
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	root := tempRoot(t)
	s, _ := sc.open(t, root, dormantOptions(clock))
	dormantPressure(t, s)
	for i := 0; i < sessions; i++ {
		session := fmt.Sprintf("sess-%03d", i)
		retentionPayload(t, s, session, 1, false) // over the 128 KiB RAW target alone
		dormantFinalize(t, s, session, 1)
		windowWriter(t, s, func() error {
			// Model an inherited nonzero baseline whose keyed event has already
			// left RAW. Keyed events still in RAW intentionally cannot pass.
			s.sessions[session].ring.seedBaselines(&compactionBaselines{
				Complete: true, Sources: map[string]compactionPosition{"prior": {Boundary: 42, Counter: 3}},
			})
			return nil
		})
	}
	clock.Advance(dormancyGrace)
	s.MarkRunnersKnown()
	retentionRun(t, s)
	if got := s.segments.rawSize(); got > s.limits.EffectiveRawBytes() {
		t.Fatalf("RAW bytes %d exceed cap %d", got, s.limits.EffectiveRawBytes())
	}
	for i := 0; i < sessions; i++ {
		session := fmt.Sprintf("sess-%03d", i)
		raw, zip := retentionHasSeq(s, session, 1)
		if raw || !zip {
			t.Fatalf("%s: RAW=%v archive=%v", session, raw, zip)
		}
		names := segSeqs(t, filepath.Join(root, session))
		if len(names) != 1 {
			t.Fatalf("%s: RAW files %v", session, names)
		}
		b, err := os.ReadFile(filepath.Join(root, session, names[0]))
		if err != nil || len(b) > int(HeaderBound) || bytes.Count(b, []byte{'\n'}) != 1 || !completeHeader(b) {
			t.Fatalf("%s: invalid stub, bytes=%d err=%v", session, len(b), err)
		}
	}
	retentionAccounting(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = sc.open(t, root, dormantOptions(clock))
	dormantPressure(t, s)
	for i := 0; i < sessions; i++ {
		session := fmt.Sprintf("sess-%03d", i)
		loaded(t, s, session)
		rec := s.Recover(session, "holder:1")
		if rec.Boundary != 1 || rec.MaxSeq != 1 {
			t.Fatalf("%s recovery %+v", session, rec)
		}
		p, err := s.ReadPage(context.Background(), session, EventReadQuery{IncludeArchived: true, MaxRecords: 10, MaxBytes: mib})
		if err != nil || len(p.Events) != 1 {
			t.Fatalf("%s full display: %+v %v", session, p, err)
		}
		b, n, err := s.RecoverCompactionBaseline(context.Background(), session, "prior")
		if err != nil || b != 42 || n != 3 {
			t.Fatalf("%s baseline %d/%d %v", session, b, n, err)
		}
		// The source-record recovery filter runs before emission; do not feed
		// a frozen identity back into AppendSourced (that would record loss).
		frozen := sourced(session, 1, wsaudit.KindToolResult)
		if !frozen.rec().Covered(rec.Boundary) {
			t.Fatal("frozen source record not filtered")
		}
		mustAppend(t, s, sourced(session, 2, wsaudit.KindToolResult))
		flush(t, s)
		if got := s.Recover(session, "holder:1"); got.MaxSeq != 2 || got.Boundary != 1 {
			t.Fatalf("revived recovery %+v", got)
		}
		windowWriter(t, s, func() error {
			if s.sessions[session].ring.led.loss != 0 {
				return fmt.Errorf("revival recorded loss")
			}
			return nil
		})
	}
}

func TestDormantBootReadinessAndActivity(t *testing.T) {
	for _, mode := range []string{"quiet", "running", "nil", "recent"} {
		t.Run(mode, func(t *testing.T) {
			clock := &fakeClock{now: time.Now().Add(time.Hour)}
			root := tempRoot(t)
			opts := dormantOptions(clock)
			s, _ := openTest(t, root, opts)
			dormantPressure(t, s)
			retentionPayload(t, s, "sess", 1, false)
			dormantFinalize(t, s, "sess", 1)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			clock.Advance(25 * time.Hour)
			s, _ = openTest(t, root, func(o *Options) {
				opts(o)
				switch mode {
				case "nil":
					o.IsRunning = nil
				case "running":
					o.IsRunning = func(string) bool { return true }
				}
			})
			dormantPressure(t, s)
			if mode == "recent" {
				mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
				dormantFinalize(t, s, "sess", 2)
			}
			for i := 0; i < 3; i++ {
				retentionRun(t, s)
			}
			if raw, zip := retentionHasSeq(s, "sess", 1); !raw || zip {
				t.Fatal("sealed before readiness")
			}
			windowWriter(t, s, func() error {
				if !s.sessions["sess"].runningObserved.IsZero() {
					return fmt.Errorf("provisional observation refreshed activity")
				}
				return nil
			})
			at := clock.Now()
			s.MarkRunnersKnown()
			s.MarkRunnersKnown()
			flush(t, s)
			if !clock.Now().Equal(at) {
				t.Fatal("readiness advanced clock")
			}
			raw, zip := retentionHasSeq(s, "sess", 1)
			if mode == "quiet" {
				if raw || !zip {
					t.Fatalf("first ready pass did not freeze: raw=%v zip=%v", raw, zip)
				}
			} else if !raw || zip {
				t.Fatalf("%s lost protection", mode)
			}
			if mode == "running" {
				windowWriter(t, s, func() error { s.opts.IsRunning = func(string) bool { return false }; return nil })
				clock.Advance(dormancyGrace - time.Nanosecond)
				retentionRun(t, s)
				if raw, _ := retentionHasSeq(s, "sess", 1); !raw {
					t.Fatal("running observation did not preserve grace")
				}
				clock.Advance(time.Nanosecond)
				retentionRun(t, s)
				if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
					t.Fatal("running observation deadline did not expire")
				}
			}
		})
	}
}

func TestTouchZeroRearmsLifecycleWithoutTimestamp(t *testing.T) {
	s, _, _ := stalledRetentionFixture(t)
	var ended atomic.Bool
	windowWriter(t, s, func() error { s.opts.IsAlive = func(string) bool { return !ended.Load() }; return nil })
	var seen, recorded time.Time
	windowWriter(t, s, func() error {
		info := s.sessions["parked"]
		seen, recorded = info.lastSeen, info.recorded
		return nil
	})
	start := retentionPassCount(t, s)
	ended.Store(true)
	s.Touch("parked", time.Time{})
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	windowWriter(t, s, func() error {
		info := s.sessions["parked"]
		if !info.lastSeen.Equal(seen) || !info.recorded.Equal(recorded) {
			return fmt.Errorf("zero touch recorded a time")
		}
		return nil
	})
}
