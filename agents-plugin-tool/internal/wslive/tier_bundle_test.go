package wslive

import (
	"encoding/json"
	"testing"
)

func TestTierBundleLiveProjection(t *testing.T) {
	st := NewState("tier-bundle-test")
	apply := func(ev Event) {
		t.Helper()
		if _, err := st.Apply(ev, 100); err != nil {
			t.Fatal(err)
		}
	}
	apply(Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Harness: "claude", TierBundle: "budget", Status: StatusDone})
	row := st.Snapshot(100).Agents[0]
	if row.TierBundle != "budget" {
		t.Fatalf("event projection: %+v", row)
	}
	raw, err := json.Marshal(st.Snapshot(100))
	if err != nil {
		t.Fatal(err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	restored := NewState("tier-bundle-test")
	restored.SeedFinished(snapshot)
	if got := restored.Snapshot(101).Agents[0].TierBundle; got != "budget" {
		t.Fatalf("snapshot seed = %q", got)
	}
	// Native telemetry must not erase authoritative daemon provenance.
	apply(Event{Kind: KindAgent, AgentID: "pi:child", Model: "telemetry"})
	if got := st.Snapshot(102).Agents[0].TierBundle; got != "budget" {
		t.Fatalf("native telemetry erased = %q", got)
	}
	// An authoritative daemon row carries an empty value after an override.
	apply(Event{Kind: KindAgent, AgentID: "pi:child", AgentKind: AgentKindPi, Harness: "codex"})
	if got := st.Snapshot(103).Agents[0].TierBundle; got != "" {
		t.Fatalf("override retained = %q", got)
	}
}

func TestTierBundleLegacyLiveSnapshot(t *testing.T) {
	var snapshot Snapshot
	if err := json.Unmarshal([]byte(`{"replyId":"legacy","agents":[{"id":"pi:child","agentKind":"pi","harness":"claude","status":"done"}]}`), &snapshot); err != nil {
		t.Fatal(err)
	}
	// Use the live state's identity; only the optional provenance is absent.
	st := NewState("legacy")
	snapshot.ReplyID = st.ReplyID()
	st.SeedFinished(snapshot)
	rows := st.Snapshot(100).Agents
	if len(rows) != 1 || rows[0].TierBundle != "" {
		t.Fatalf("old snapshot: %+v", rows)
	}
}
