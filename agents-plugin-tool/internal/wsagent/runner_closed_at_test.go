package wsagent

import (
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestAgentClosedAtParity(t *testing.T) {
	clk := newTestClock()
	r := NewRunner(Options{Dir: t.TempDir(), Now: clk.Now, closedColdCap: 1})
	t.Cleanup(r.Close)
	for _, id := range []string{"cold", "closed"} {
		rec := retentionRecord(r, id, nil, clk.Now().Add(-3*day))
		storeRetentionRecord(t, r, rec)
	}
	r.mu.Lock()
	_, resident := r.closed["cold"]
	// A resident conversation takes precedence over any retired copy.
	r.convs["live"] = &conv{rec: Record{ReplyID: "live", ClosedAt: ""}, r: r}
	r.closed["live"] = Record{ReplyID: "live", ClosedAt: "stale"}
	r.mu.Unlock()
	// Remove the synthetic conversation before Runner.Close's process cleanup.
	t.Cleanup(func() { r.mu.Lock(); delete(r.convs, "live"); r.mu.Unlock() })
	if resident {
		t.Fatal("cold fixture was not evicted")
	}
	before := wsstate.FileIOCounters()
	for _, id := range []string{"live", "closed", "cold", "unknown", ""} {
		snap, wantOK := r.AgentRecord(id)
		got, ok := r.AgentClosedAt(id)
		if ok != wantOK || got != snap.ClosedAt {
			t.Fatalf("%q: got %q/%v want %q/%v", id, got, ok, snap.ClosedAt, wantOK)
		}
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, before) {
		t.Fatalf("metadata lookup touched disk: before=%+v after=%+v", before, after)
	}
	if allocs := testing.AllocsPerRun(100, func() { r.AgentClosedAt("cold") }); allocs != 0 {
		t.Fatalf("cold closure allocs=%g", allocs)
	}
	r.mu.Lock()
	r.convs["live"].mu.Lock()
	r.convs["live"].rec.ClosedAt = clk.Now().UTC().Format(time.RFC3339Nano)
	r.convs["live"].mu.Unlock()
	r.mu.Unlock()
	snap, _ := r.AgentRecord("live")
	if got, ok := r.AgentClosedAt("live"); !ok || got != snap.ClosedAt {
		t.Fatalf("live closure=%q/%v", got, ok)
	}
}
