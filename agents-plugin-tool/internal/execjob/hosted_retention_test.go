package execjob

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// Drive admission and completion directly: no process, clock, or notice
// scheduling is involved in the retention policy.
func admitRetentionJob(t *testing.T, h *Hosted, owner, id string, ended, started int64, finish bool) {
	t.Helper()
	j := &hostedJob{row: HostedJobRow{ID: id, Owner: owner, State: HostedRunning, StartedAt: started}, out: h.rings.NewJob(), done: make(chan struct{})}
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	if finish {
		h.mu.Lock()
		j.row.State, j.row.EndedAt = HostedExited, ended
		close(j.done)
		h.mu.Unlock()
	}
	h.mu.Lock()
	n := len(h.jobs)
	h.mu.Unlock()
	if n > HostedMaxJobs {
		t.Fatalf("retained %d jobs, cap %d", n, HostedMaxJobs)
	}
}

func TestHostedRetentionOwnerBurst(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	admitRetentionJob(t, fx.h, "quiet", "quiet", 1, 1, true)
	for i := 0; i < HostedMaxJobs+30; i++ {
		admitRetentionJob(t, fx.h, "busy", fmt.Sprintf("busy-%03d", i), int64(i+2), int64(i+2), true)
	}
	if _, _, err := fx.h.Tail("quiet", "quiet", 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= 30; i++ {
		id := fmt.Sprintf("busy-%03d", i)
		if _, _, err := fx.h.Tail("busy", id, 0); !errors.Is(err, ErrExecEvicted) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, _, err := fx.h.Tail("busy", "busy-031", 0); err != nil {
		t.Fatal(err)
	}
}

func TestHostedRetentionMultipleOwners(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	admitRetentionJob(t, fx.h, "quiet", "quiet", 1, 1, true)
	for _, owner := range []string{"a", "b", "c"} {
		for i := 0; i < HostedMaxJobs; i++ {
			admitRetentionJob(t, fx.h, owner, fmt.Sprintf("%s-%03d", owner, i), int64(i+2), int64(i+2), true)
		}
	}
	fx.h.mu.Lock()
	counts := map[string]int{}
	for _, j := range fx.h.jobs {
		counts[j.row.Owner]++
	}
	fx.h.mu.Unlock()
	if counts["quiet"] != 1 {
		t.Fatalf("quiet owner lost: %v", counts)
	}
	for _, owner := range []string{"a", "b", "c"} {
		if counts[owner] < 66 || counts[owner] > 67 {
			t.Fatalf("unfair shares: %v", counts)
		}
	}
}

func TestHostedRetentionAgeTies(t *testing.T) {
	for _, tc := range []struct {
		name       string
		end, start int64
		victim     string
	}{
		{"completion", 1, 9, "z"},
		{"start", 5, 1, "z"},
		{"id", 5, 5, "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			admitRetentionJob(t, fx.h, "lead", "z", tc.end, tc.start, true)
			admitRetentionJob(t, fx.h, "lead", "a", 5, 5, true)
			for i := 2; i < HostedMaxJobs; i++ {
				admitRetentionJob(t, fx.h, "lead", fmt.Sprint(i), 10, 10, true)
			}
			admitRetentionJob(t, fx.h, "lead", "new", 20, 20, true)
			if _, _, err := fx.h.Tail("lead", tc.victim, 0); !errors.Is(err, ErrExecEvicted) {
				t.Fatalf("victim %s: %v", tc.victim, err)
			}
		})
	}
}

func TestHostedRetentionRunningProtected(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	admitRetentionJob(t, fx.h, "quiet", "running", 0, 1, false)
	for i := 0; i < HostedMaxJobs+10; i++ {
		admitRetentionJob(t, fx.h, "busy", fmt.Sprint(i), int64(i+2), int64(i+2), true)
	}
	if v, _, err := fx.h.Tail("quiet", "running", 0); err != nil || v.State != HostedRunning {
		t.Fatalf("running job: %+v, %v", v, err)
	}
}
