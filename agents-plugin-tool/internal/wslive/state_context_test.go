package wslive

import "testing"

func TestRateOnlyStatusPreservesDisplayUntilCompaction(t *testing.T) {
	for _, phase := range []string{CompactStart, CompactEnd} {
		t.Run(phase, func(t *testing.T) {
			st := NewState(ownerKey)
			tokens := int64(90000)
			mustApply(t, st, Event{Kind: KindStatus, Context: &UsageContext{Tokens: &tokens, Window: 100000}, Cost: &UsageCost{USD: 1}}, 10)
			rate := 42.0
			ev := Event{Kind: KindStatus, OutputTps: &rate}
			mustApply(t, st, ev, 20)
			if st.usage == nil || st.usage.Context == nil || *st.usage.Context.Tokens != tokens {
				t.Fatal("rate-only event cleared displayed context")
			}
			if ev.Context != nil {
				t.Fatal("rate-only event acquired cached context")
			}
			mustApply(t, st, Event{Kind: KindCompact, Phase: phase}, 30)
			if st.usage == nil || st.usage.Context != nil || st.usage.Cost == nil || st.usage.Cost.USD != 1 {
				t.Fatalf("compaction did not clear only context: %+v", st.usage)
			}
			mustApply(t, st, ev, 40)
			if st.usage.Context != nil {
				t.Fatal("rate restored stale context")
			}
			tokens = 10000
			mustApply(t, st, Event{Kind: KindStatus, Context: &UsageContext{Tokens: &tokens, Window: 100000}}, 50)
			if st.usage.Context == nil || *st.usage.Context.Tokens != 10000 {
				t.Fatal("missing fresh usage")
			}
		})
	}
}

func TestCompactionContextInvalidationRetainsCallUsage(t *testing.T) {
	st := NewState(ownerKey)
	a := identifiedCall("Read", "A", 10, 20, false, 0, 0)
	b := identifiedCall("Read", "B", 10, 0, false, 0, 0)
	live := withCalls(running(1, 2, 1, "Read", ""), a, b)
	live["usage"] = TokenUsage{Input: 10, Output: 4}
	singleSummary(t, applyBatches(t, st, live), "A")
	mustApply(t, st, Event{Kind: KindCompact, Phase: CompactStart}, 25)
	mustApply(t, st, Event{Kind: KindCompact, Phase: CompactEnd}, 26)
	b["endedAt"] = int64(30)
	end := withCalls(finishedAt(1, 10, 30, 2, 0, "Read"), a, b)
	end["usage"] = TokenUsage{Input: 12, Output: 5}
	got := singleSummary(t, applyBatches(t, st, end), "B")
	if got.Usage == nil || *got.Usage != (TokenUsage{Input: 2, Output: 1}) {
		t.Fatalf("lost retained billing baseline: %+v", got.Usage)
	}
	if len(applyBatches(t, st, end)) != 0 {
		t.Fatal("lost call dedup baseline")
	}
}
