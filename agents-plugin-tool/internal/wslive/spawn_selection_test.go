package wslive

import "testing"

func TestEvictSpawnRowsPreservesNativeAndFencesAliases(t *testing.T) {
	st := NewState("lead")
	apply := func(ev Event) {
		t.Helper()
		if _, err := st.Apply(ev, 100); err != nil {
			t.Fatal(err)
		}
	}
	apply(Event{Kind: KindAgent, AgentID: "pi:old", AgentKind: AgentKindPi, SessionKey: "old-key", Status: StatusDone})
	apply(Event{Kind: KindAgent, AgentID: "old-alias", SessionKey: "old-key", Status: StatusRunning})
	apply(Event{Kind: KindAgent, AgentID: "native", Status: StatusRunning})
	apply(Event{Kind: KindAgent, AgentID: "pi:keep", AgentKind: AgentKindPi, Status: StatusDone})
	if !st.EvictSpawnRows([]string{"pi:old", "native", "missing"}) {
		t.Fatal("selected row was not evicted")
	}
	if st.HasAgent("pi:old") || st.HasAgent("old-alias") || !st.HasAgent("native") || !st.HasAgent("pi:keep") {
		t.Fatal("eviction changed unrelated lifecycle or retained alias")
	}
	for _, ev := range []Event{
		{Kind: KindAgent, AgentID: "old-alias", Status: StatusRunning},
		{Kind: KindAgent, AgentID: "late-alias", SessionKey: "old-key", Status: StatusRunning},
		{Kind: KindAgent, AgentID: "pi:old", AgentKind: AgentKindPi, Status: StatusDone},
	} {
		apply(ev)
	}
	if st.HasAgent("old-alias") || st.HasAgent("late-alias") || st.HasAgent("pi:old") {
		t.Fatal("stale event revived omitted lifecycle")
	}
	apply(Event{Kind: KindAgent, AgentID: "pi:old", AgentKind: AgentKindPi, SessionKey: "old-key", Status: StatusRunning})
	if !st.HasAgent("pi:old") {
		t.Fatal("daemon wake did not readmit lifecycle")
	}
	if st.EvictSpawnRows([]string{"native", "missing"}) {
		t.Fatal("no-op eviction reported change")
	}
}
