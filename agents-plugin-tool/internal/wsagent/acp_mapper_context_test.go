package wsagent

import (
	"testing"
)

func TestACPRateOnlyDoesNotRefreshCompactionContext(t *testing.T) {
	m := newAgyMapper("sid-1")
	clock := int64(1000)
	m.now = func() int64 { return clock }
	replies := nopReplies{}
	usage := m.mapLine(agyUsageUpdateLine(90000, 100000), replies)
	if len(usage) == 0 || usage[0].Live == nil || usage[0].Live.Context == nil {
		t.Fatal("missing genuine usage sample")
	}
	c := &conv{}
	c.observeCompaction(*usage[0].Live)
	// Model compaction invalidating the previous high-water sample.
	c.compactUsageFresh = false
	c.compactTokens = 0
	m.promptSent("ws-p-e-1")
	m.mapLine(agyChunkLine("hello "), replies)
	clock += 500
	m.mapLine(agyChunkLine("world"), replies)
	rates := agyRateEvents(m.mapLine(agyPromptResultLine("ws-p-e-1", "end_turn", map[string]any{"outputTokens": 8, "thoughtTokens": 0}), replies))
	if len(rates) != 1 {
		t.Fatalf("rate events = %d", len(rates))
	}
	if rates[0].Context != nil {
		t.Fatalf("cached context = %+v", rates[0].Context)
	}
	c.observeCompaction(*rates[0])
	if c.compactUsageFresh || c.compactTokens != 0 {
		t.Fatal("rate-only event refreshed stale compaction usage")
	}
	fresh := m.mapLine(agyUsageUpdateLine(10000, 100000), replies)
	c.observeCompaction(*fresh[0].Live)
	if !c.compactUsageFresh || c.compactTokens != 10000 {
		t.Fatal("genuine usage did not refresh context")
	}
}
