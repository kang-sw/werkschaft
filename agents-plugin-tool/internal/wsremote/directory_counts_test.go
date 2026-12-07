package wsremote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDirectoryCountChanges(t *testing.T) {
	base := SessionDirectoryEntry{SessionReplyID: "lead"}
	for _, next := range []SessionDirectoryEntry{
		{SessionReplyID: "lead", SubagentCount: 2},
		{SessionReplyID: "lead", BackgroundTaskCount: 3},
	} {
		up, rm := DiffSessionDirectories([]SessionDirectoryEntry{base}, []SessionDirectoryEntry{next})
		if len(up) != 1 || len(rm) != 0 || up[0] != next {
			t.Fatalf("count update lost: %v %v", up, rm)
		}
		up, _ = DiffSessionDirectories([]SessionDirectoryEntry{next}, []SessionDirectoryEntry{base})
		if len(up) != 1 {
			t.Fatal("zero transition lost")
		}
		up, _ = DiffSessionDirectories([]SessionDirectoryEntry{next}, []SessionDirectoryEntry{next})
		if len(up) != 0 {
			t.Fatal("unchanged count emitted delta")
		}
	}
	raw, _ := json.Marshal(base)
	if strings.Contains(string(raw), "_count") {
		t.Fatalf("zero fields not optional: %s", raw)
	}
	var old SessionDirectoryEntry
	if err := json.Unmarshal([]byte(`{"session_reply_id":"lead"}`), &old); err != nil || old.SubagentCount != 0 || old.BackgroundTaskCount != 0 {
		t.Fatalf("legacy entry: %+v %v", old, err)
	}
}

func TestTurnStatusExplicitZeroCounts(t *testing.T) {
	zero := 0
	raw, err := json.Marshal(TurnStatusEnvelope{Type: "turn_status", SubagentCount: &zero, BackgroundTaskCount: &zero})
	if err != nil {
		t.Fatal(err)
	}
	var frame map[string]any
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}
	if frame["subagent_count"] != float64(0) || frame["background_task_count"] != float64(0) {
		t.Fatalf("explicit zeros lost: %s", raw)
	}
	raw, _ = json.Marshal(TurnStatusEnvelope{Type: "turn_status"})
	if strings.Contains(string(raw), "_count") {
		t.Fatalf("absent counts emitted: %s", raw)
	}
}
