package execjob

import (
	"testing"
	"time"
)

func TestHostedRailCountsIncludeBothOrigins(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	h := fx.h
	for _, row := range []struct {
		id, owner, origin string
		terminal          bool
	}{
		{"agent", "lead", OriginAgent, false},
		{"user", "lead", OriginUser, false},
		{"child-user", "child", OriginUser, false},
		{"ended", "lead", OriginAgent, true},
	} {
		j := &hostedJob{row: HostedJobRow{ID: row.id, Owner: row.owner, State: HostedRunning}, origin: row.origin, out: h.rings.NewJob(""), done: make(chan struct{})}
		if err := h.admit(j); err != nil {
			t.Fatal(err)
		}
		if row.terminal {
			h.mu.Lock()
			j.row.State = HostedExited
			h.endLocked(j)
			h.mu.Unlock()
		}
	}
	got := h.RunningOwners()
	if got["lead"] != 2 || got["child"] != 1 {
		t.Fatalf("all-origin owners: %v", got)
	}
	// The returned map is a snapshot; callers cannot mutate hosted state.
	got["lead"] = 99
	if h.RunningOwners()["lead"] != 2 {
		t.Fatal("mutable shared count map")
	}
}

func TestHostedRailCountsAgentOrigins(t *testing.T) {
	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	fx.asyncJob(HostedLaunch{})
	fx.asyncJob(HostedLaunch{Origin: OriginUser})
	got := fx.h.RunningAgentOwners()
	if got["lead"] != 1 {
		t.Fatal(got)
	}
	got["lead"] = 99
	if fx.h.RunningAgentOwners()["lead"] != 1 {
		t.Fatal("mutable shared agent count map")
	}
}
