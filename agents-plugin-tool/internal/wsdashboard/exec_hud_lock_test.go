package wsdashboard

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
)

// Freeze the pre-lock HTTP decoder independently of execJobView.
type preLockExecJobView struct {
	ID            string   `json:"id"`
	Tool          string   `json:"tool"`
	Command       string   `json:"command"`
	Cwd           string   `json:"cwd,omitempty"`
	State         string   `json:"state"`
	Error         string   `json:"error,omitempty"`
	Origin        string   `json:"origin"`
	Async         bool     `json:"async,omitempty"`
	ExitCode      *int     `json:"exit_code,omitempty"`
	Signal        *int     `json:"signal,omitempty"`
	StartedAt     int64    `json:"started_at,omitempty"`
	LastOutputAt  int64    `json:"last_output_at,omitempty"`
	EndedAt       int64    `json:"ended_at,omitempty"`
	Written       int64    `json:"written"`
	StoppedByUser bool     `json:"stopped_by_user,omitempty"`
	StopNotice    string   `json:"stop_notice,omitempty"`
	OwnerID       string   `json:"owner_id,omitempty"`
	OwnerLabel    string   `json:"owner_label,omitempty"`
	OwnerDepth    *int     `json:"owner_depth,omitempty"`
	OwnerPath     []string `json:"owner_path,omitempty"`
}

func TestExecHUDLockAdditionsT0OldDecoder(t *testing.T) {
	f, svc := startHUDFixture(t)
	before := hudGet(f, "/s/livesession/exec/jobs")
	var baseline struct {
		Rev  uint64
		Jobs []preLockExecJobView
	}
	if err := json.Unmarshal(before.Body.Bytes(), &baseline); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	s := &svc.jobs["livesession"][0]
	s.LockOutcome = "fenced"
	s.LockState, s.QueuePosition, s.LockLane, s.LockProfile, s.LockETA, s.LockNotice = "queued", 3, "heavy", "build", "15m", "exclusive"
	s.LockExclusive, s.LockPriority, s.LockJobBreakaway, s.LockEnqueuedAt = true, "user", true, 1234
	svc.mu.Unlock()
	result := hudGet(f, "/s/livesession/exec/jobs")
	var old struct {
		Rev  uint64
		Jobs []preLockExecJobView
	}
	if result.Code != 200 {
		t.Fatal(result.Code, result.Body.String())
	}
	if err := json.Unmarshal(result.Body.Bytes(), &old); err != nil || !reflect.DeepEqual(old, baseline) {
		t.Fatal(old, baseline, err)
	}
	var current struct{ Jobs []map[string]any }
	if err := json.Unmarshal(result.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"lock_state", "queue_position", "lock_lane", "lock_profile", "lock_eta", "lock_notice", "lock_outcome", "lock_exclusive", "lock_priority", "lock_job_breakaway", "enqueued_at"} {
		if _, ok := current.Jobs[0][key]; !ok {
			t.Fatal("missing additive key", key, result.Body.String())
		}
		if _, ok := current.Jobs[1][key]; ok {
			t.Fatal("unlocked field leaked", key)
		}
	}
	// The common converter also backs recursive /exec/bg output and list views.
	v := execJobViewOf(execjob.HostedSummary{LockOutcome: "fenced", LockState: "queued", QueuePosition: 3, LockLane: "heavy", LockProfile: "build", LockETA: "15m", LockNotice: "exclusive", LockExclusive: true, LockPriority: "user", LockJobBreakaway: true, LockEnqueuedAt: 1234})
	if v.EnqueuedAt != 1234 {
		t.Fatal("enqueued_at", v)
	}
	if v := execJobViewOf(execjob.HostedSummary{StartedAt: 9}); v.EnqueuedAt != 0 {
		t.Fatal("unlocked row gained enqueued_at", v)
	}
	if v.LockOutcome != "fenced" || v.LockState != "queued" || v.QueuePosition != 3 || v.LockLane != "heavy" || v.LockProfile != "build" || v.LockETA != "15m" || v.LockNotice != "exclusive" || !v.LockExclusive || v.LockPriority != "user" || !v.LockJobBreakaway {
		t.Fatal(v)
	}
}
