package execjob

import (
	"context"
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

func TestHostedRailCountsUserAndAgentSeparation(t *testing.T) {
	var nilHosted *Hosted
	if got := nilHosted.RunningUserOwners(); got == nil || len(got) != 0 {
		t.Fatalf("nil RunningUserOwners = %#v, want empty non-nil map", got)
	}

	fx := newHostedFixture(t, time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	fx.sessions.mu.Lock()
	fx.sessions.owners["lead"] = HostedOwner{ID: "lead", Gen: 1, Lead: true}
	fx.sessions.owners["child"] = HostedOwner{ID: "child", Gen: 1}
	fx.sessions.mu.Unlock()

	leadAgent, err := fx.launch(context.Background(), nil, HostedLaunch{
		Owner: "lead", Origin: OriginAgent, Async: true, Tool: "exec.shell", Command: "lead-agent", Display: "lead-agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	leadUser1, err := fx.launch(context.Background(), nil, HostedLaunch{
		Owner: "lead", Origin: OriginUser, Async: true, Tool: "exec.shell", Command: "lead-user-1", Display: "lead-user-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	leadUser2, err := fx.launch(context.Background(), nil, HostedLaunch{
		Owner: "lead", Origin: OriginUser, Async: true, Tool: "exec.shell", Command: "lead-user-2", Display: "lead-user-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	childAgent, err := fx.launch(context.Background(), nil, HostedLaunch{
		Owner: "child", Origin: OriginAgent, Async: true, Tool: "exec.shell", Command: "child-agent", Display: "child-agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	childUser, err := fx.launch(context.Background(), nil, HostedLaunch{
		Owner: "child", Origin: OriginUser, Async: true, Tool: "exec.shell", Command: "child-user", Display: "child-user",
	})
	if err != nil {
		t.Fatal(err)
	}

	all := fx.h.RunningOwners()
	agents := fx.h.RunningAgentOwners()
	users := fx.h.RunningUserOwners()
	if agents["lead"] != 1 || agents["child"] != 1 {
		t.Fatalf("RunningAgentOwners = %v, want lead=1 child=1", agents)
	}
	if users["lead"] != 2 || users["child"] != 1 {
		t.Fatalf("RunningUserOwners = %v, want lead=2 child=1", users)
	}
	for _, owner := range []string{"lead", "child"} {
		if agents[owner]+users[owner] != all[owner] {
			t.Fatalf("double counting on %s: agent=%d user=%d all=%d", owner, agents[owner], users[owner], all[owner])
		}
	}

	// Returned map is a snapshot; mutating it does not alter hosted state.
	users["lead"] = 99
	if fx.h.RunningUserOwners()["lead"] != 2 {
		t.Fatal("mutable shared user count map")
	}

	// User count drops when a user job finishes while agent job stays running.
	fx.holders.exit(leadUser1.HolderID, 0)
	eventuallyExec(t, "leadUser1 finished", func() bool {
		return fx.h.RunningUserOwners()["lead"] == 1
	})
	if got := fx.h.RunningAgentOwners()["lead"]; got != 1 {
		t.Fatalf("lead agent count changed after user finish: %d", got)
	}
	if got := fx.h.RunningOwners()["lead"]; got != 2 {
		t.Fatalf("lead combined count = %d, want 2", got)
	}

	fx.holders.exit(leadUser2.HolderID, 0)
	eventuallyExec(t, "leadUser2 finished", func() bool {
		_, ok := fx.h.RunningUserOwners()["lead"]
		return !ok
	})
	if got := fx.h.RunningAgentOwners()["lead"]; got != 1 {
		t.Fatalf("lead agent count = %d, want 1", got)
	}
	if got := fx.h.RunningOwners()["lead"]; got != 1 {
		t.Fatalf("lead combined count = %d, want 1", got)
	}

	fx.holders.exit(leadAgent.HolderID, 0)
	fx.holders.exit(childAgent.HolderID, 0)
	fx.holders.exit(childUser.HolderID, 0)
}
