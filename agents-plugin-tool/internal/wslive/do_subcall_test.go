package wslive

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRecordDoSubCallPreservesAdapterBatches(t *testing.T) {
	key := "do-subcall-session-key"
	state := NewState(key)
	_, err := state.Apply(Event{Kind: KindAgent, Batches: []json.RawMessage{json.RawMessage(`{"seq":1,"epoch":"adapter","toolNames":["do"],"callCount":1,"startedAt":100,"running":{"pending":1}}`)}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	before := state.Snapshot(100).Lead.Batches
	state.RecordDoSubCall("do-1-1", "", "doc", "session_key="+key, 110, 120, false)
	state.RecordDoSubCall("do-1-2", "", "git.status", "token=[REDACTED]", 121, 130, true)
	snap := state.Snapshot(130)
	if state.BatchesEnded() != 2 || snap.Lead.Done != 1 || snap.Lead.Failed != 1 || snap.Lead.ToolGap == nil || snap.Lead.ToolGap.Calls != 1 || snap.Lead.ToolGap.Failed != 0 {
		t.Fatalf("snapshot=%+v gap=%+v", snap.Lead, snap.Lead.ToolGap)
	}
	if len(before) != 1 || len(snap.Lead.Batches) != 1 || snap.Lead.Batches[0].Epoch != "adapter" || snap.Lead.Batches[0].Running == nil {
		t.Fatalf("adapter batches replaced: %+v", snap.Lead.Batches)
	}
	entries := state.FlushTools()
	if len(entries) != 2 || entries[0].Tools.Calls != 1 || entries[0].Tools.Failed != 0 || entries[1].Tools.Calls != 1 || entries[1].Tools.Failed != 1 || state.FlushTools() != nil {
		t.Fatalf("subcalls = %+v", entries)
	}
	encoded, err := json.Marshal(entries)
	if err != nil || strings.Contains(string(encoded), key) || !strings.Contains(string(encoded), "do-1-1") {
		t.Fatalf("unscrubbed or missing call: %s %v", encoded, err)
	}
	// Snapshot copies cannot mutate the adapter's in-flight projection.
	snap.Lead.ToolGap.Batches[0].CallArgs[0].ArgsPreview = "changed"
	if state.Snapshot(140).Lead.ToolGap.Batches[0].CallArgs[0].ArgsPreview == "changed" {
		t.Fatal("snapshot shares subcall state")
	}
}
