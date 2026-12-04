package execjob

import "testing"

func TestHostedRailCountsIncludeBothOrigins(t *testing.T) {
	h := &Hosted{jobs: map[string]*hostedJob{
		"agent":      {row: HostedJobRow{Owner: "lead", State: HostedRunning}, origin: OriginAgent},
		"user":       {row: HostedJobRow{Owner: "lead", State: HostedRunning}, origin: OriginUser},
		"child-user": {row: HostedJobRow{Owner: "child", State: HostedRunning}, origin: OriginUser},
		"ended":      {row: HostedJobRow{Owner: "lead", State: HostedExited}, origin: OriginAgent},
	}}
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
