package wsauditstore

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestDormantLatchParkDeadlineAndReadiness(t *testing.T) {
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	s, _ := openTest(t, tempRoot(t), dormantOptions(clock))
	dormantPressure(t, s)
	retentionPayload(t, s, "sess", 1, false)
	dormantFinalize(t, s, "sess", 1)
	retentionRun(t, s)
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || !s.retentionStall.recheck.IsZero() {
			return fmt.Errorf("pre-readiness deadline armed")
		}
		s.opts.IsRunning = func(string) bool { return true }
		return nil
	})
	start := retentionPassCount(t, s)
	clock.Advance(48 * time.Hour)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	s.MarkRunnersKnown()
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	due := clock.Now().Add(dormancyGrace)
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || !s.retentionStall.recheck.Equal(due) {
			return fmt.Errorf("running observation missing deadline")
		}
		s.opts.IsRunning = func(string) bool { return false } // missed push
		return nil
	})
	start = retentionPassCount(t, s)
	clock.Advance(dormancyGrace - time.Nanosecond)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 0)
	clock.Advance(time.Nanosecond)
	flush(t, s)
	assertRetentionPassDelta(t, s, start, 1)
	if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
		t.Fatalf("deadline did not seal/freeze: raw=%v zip=%v", raw, zip)
	}
}

func TestDormantLatchStubAndDeferredHaveNoDeadline(t *testing.T) {
	for _, mode := range []string{"stub", "deferred"} {
		t.Run(mode, func(t *testing.T) {
			clock := &fakeClock{now: time.Now().Add(time.Hour)}
			s, _ := openTest(t, tempRoot(t), dormantOptions(clock))
			dormantPressure(t, s)
			it := sourced("old", 1, wsaudit.KindToolResult)
			it.Out = strings.Repeat("x", 250*1024)
			if mode == "deferred" {
				it.from = it.id // finalize record 1, leaving retained identity 50 uncovered
				it.id.Seq = 50
			}
			mustAppend(t, s, it)
			flush(t, s) // persist activity before advancing the fake clock
			if mode == "stub" {
				dormantFinalize(t, s, "old", 1)
			}
			clock.Advance(dormancyGrace)
			s.MarkRunnersKnown()
			flush(t, s)
			retentionRun(t, s)
			// Keep pressure even when the only dormant RAW is a header-only stub.
			// The running session's activity is the sole future wake source.
			windowWriter(t, s, func() error {
				s.opts.IsRunning = func(id string) bool { return id == "running" }
				return nil
			})
			retentionPayload(t, s, "running", 1, false)
			flush(t, s)
			retentionRun(t, s)
			windowWriter(t, s, func() error {
				if s.retentionStall == nil || s.segments.freezableCandidates() != 0 || !s.retentionStall.recheck.Equal(clock.Now().Add(dormancyGrace)) {
					return fmt.Errorf("invalid protected latch: %+v", s.retentionStall)
				}
				m := s.sessions["old"].retentionMetadata
				if m == nil || !m.key.dormant || m.state.dormant != (mode == "stub") || s.sessions["old"].evictFailed {
					return fmt.Errorf("wrong dormant gate state: metadata=%+v now=%v activity=%v", m, clock.Now(), s.lastRetentionActivity(s.sessions["old"]))
				}
				return nil
			})
			start := retentionPassCount(t, s)
			probes, restore := countStallProbes(t, s)
			// Cross many former retry periods without crossing real eligibility.
			for seq := uint64(2); seq <= 8; seq++ {
				clock.Advance(time.Hour)
				mustAppend(t, s, sourced("running", seq, wsaudit.KindToolResult))
				flush(t, s)
			}
			assertRetentionPassDelta(t, s, start, 0)
			if probes.head.Load() != 0 || probes.dir.Load() != 0 || probes.file.Load() != 0 {
				t.Fatal("latched appends probed history")
			}
			restore()
			if mode == "stub" {
				if raw, zip := retentionHasSeq(s, "old", 1); raw || !zip {
					t.Fatal("fixture did not freeze dormant data")
				}
			}
		})
	}
}

func TestDormantLatchOnlyStubsNeverExpire(t *testing.T) {
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	root := tempRoot(t)
	s, _ := openTest(t, root, dormantOptions(clock))
	dormantPressure(t, s)
	retentionPayload(t, s, "sess", 1, false)
	dormantFinalize(t, s, "sess", 1)
	clock.Advance(dormancyGrace)
	s.MarkRunnersKnown()
	retentionRun(t, s)
	if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
		t.Fatal("fixture did not freeze")
	}
	// Also exercise cold recovered stubs, whose write mtime is not activity.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = openTest(t, root, dormantOptions(clock))
	s.MarkRunnersKnown()
	windowWriter(t, s, func() error { s.limits.RawBytes = 1; return nil })
	retentionRun(t, s)
	windowWriter(t, s, func() error {
		if s.retentionStall == nil || !s.retentionStall.recheck.IsZero() || s.segments.freezableCandidates() != 0 {
			return fmt.Errorf("stub-only latch has a deadline")
		}
		return nil
	})
	start := retentionPassCount(t, s)
	probes, restore := countStallProbes(t, s)
	for i := 0; i < 4; i++ {
		clock.Advance(48 * time.Hour)
		flush(t, s)
	}
	assertRetentionPassDelta(t, s, start, 0)
	if probes.head.Load() != 0 || probes.dir.Load() != 0 || probes.file.Load() != 0 {
		t.Fatal("stub-only triggers probed disk")
	}
	restore()
}
