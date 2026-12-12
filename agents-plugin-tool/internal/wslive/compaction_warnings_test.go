package wslive

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentRowCompactionWarningsRoundTrip(t *testing.T) {
	st := NewState(ownerKey)
	// No MaxCompactions-style warning cap: a warning-only scale stays visible.
	const warnings = MaxCompactions + 42
	ev := Event{Kind: KindAgent, AgentID: "worker", AgentKind: AgentKindPi, Status: StatusDone, CompactionWarnings: warnings}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Event
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	mustApply(t, st, decoded, 1000)
	rows := st.AgentRows()
	if len(rows) != 1 || rows[0].CompactionWarnings != warnings {
		t.Fatalf("rows = %+v", rows)
	}
	snap := st.Snapshot(1100)
	raw, err = json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back Snapshot
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	seeded := NewState(ownerKey)
	seeded.SeedFinished(back)
	if got := seeded.Snapshot(1200).Agents[0].CompactionWarnings; got != warnings {
		t.Fatalf("restored warnings = %d, want %d", got, warnings)
	}
	// The downgrade sidecar also retains a scale consisting only of warnings.
	scales := AgentScales(back.Agents)
	raw, err = json.Marshal(SnapshotExtra{Agents: scales})
	if err != nil {
		t.Fatal(err)
	}
	var extra SnapshotExtra
	if err := json.Unmarshal(raw, &extra); err != nil {
		t.Fatal(err)
	}
	back.Agents[0].CompactionWarnings = 0
	back.OverlayAgentScales(extra.Agents)
	if got := back.Agents[0].CompactionWarnings; got != warnings {
		t.Fatalf("sidecar warnings = %d, want %d", got, warnings)
	}
	for _, value := range []any{new(Event), new(Agent), new(AgentRow), new(AgentScale)} {
		if err := json.Unmarshal([]byte("{}"), value); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "compactionWarnings") {
			t.Fatalf("zero field was not omitted in %T: %s", value, raw)
		}
	}
	if _, err := st.Apply(Event{Kind: KindAgent, CompactionWarnings: 1}, 1300); err == nil {
		t.Fatal("accepted worker warning telemetry on a lead event")
	}
}
