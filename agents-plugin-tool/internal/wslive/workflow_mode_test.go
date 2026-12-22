package wslive

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSnapshotWorkflowModeRoundTrip pins the launch-pin projection's
// snapshot mirror: State carries it into Snapshot, ForDisk keeps it as
// recovery state (unlike live-only members), the JSON keys are the
// snake_case contract names, and a JSON round-trip plus a seeded state
// keep the values an older writer's absence would drop.
func TestSnapshotWorkflowModeRoundTrip(t *testing.T) {
	t.Parallel()
	st := NewState("reply-1")
	if st.SetWorkflowMode("", "", false, false) {
		t.Fatal("zero projection reported a change")
	}
	if !st.SetWorkflowMode("wsflow", "wsflow", false, false) {
		t.Fatal("agreed projection not reported changed")
	}
	if !st.SetWorkflowMode("wsflow", "vanilla", true, false) {
		t.Fatal("stale projection not reported changed")
	}
	if st.SetWorkflowMode("wsflow", "vanilla", true, false) {
		t.Fatal("identical projection reported changed again")
	}
	snap := st.Snapshot(1_700_000_000_000)
	if snap.WorkflowModeApplied != "wsflow" || snap.WorkflowModeEffective != "vanilla" ||
		!snap.WorkflowModeStale || snap.WorkflowModeFallback {
		t.Fatalf("snapshot projection = %+v", snap)
	}

	disk := snap.ForDisk()
	if disk.WorkflowModeApplied != "wsflow" || disk.WorkflowModeEffective != "vanilla" ||
		!disk.WorkflowModeStale || disk.WorkflowModeFallback {
		t.Fatalf("disk projection dropped: %+v", disk)
	}

	raw, err := json.Marshal(disk)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"workflow_mode_applied":"wsflow"`,
		`"workflow_mode_effective":"vanilla"`,
		`"workflow_mode_stale":true`,
	} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("snapshot JSON missing %s: %s", key, raw)
		}
	}
	var decoded Snapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.WorkflowModeApplied != "wsflow" || decoded.WorkflowModeEffective != "vanilla" ||
		!decoded.WorkflowModeStale || decoded.WorkflowModeFallback {
		t.Fatalf("round-trip projection = %+v", decoded)
	}

	// A state seeded from the recovered snapshot carries the mirror
	// until the runner's next settlement refresh overwrites it.
	seeded := NewState("reply-1")
	seeded.SeedFinished(decoded)
	if got := seeded.Snapshot(1_700_000_000_001); got.WorkflowModeApplied != "wsflow" ||
		got.WorkflowModeEffective != "vanilla" || !got.WorkflowModeStale {
		t.Fatalf("seeded projection = %+v", got)
	}

	// The fallback flag alone round-trips without inventing a mismatch.
	plain := NewState("reply-2")
	plain.SetWorkflowMode("vanilla", "vanilla", false, true)
	got := plain.Snapshot(1_700_000_000_002)
	if got.WorkflowModeStale || !got.WorkflowModeFallback {
		t.Fatalf("fallback projection = %+v", got)
	}
}
