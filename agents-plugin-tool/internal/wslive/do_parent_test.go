package wslive

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDoSubCallParentID(t *testing.T) {
	st := NewState("test")
	st.RecordDoSubCall("do-1-1", strings.Repeat("p", CallIDMaxBytes+1), "doc", "", 1, 2, false)
	calls := st.Snapshot(2).Lead.ToolGap.Batches[0].CallArgs
	if len(calls) != 1 || calls[0].ParentID != strings.Repeat("p", CallIDMaxBytes-1)+"…" {
		t.Fatalf("calls: %+v", calls)
	}
}

func TestToolCallArgsParentIDJSON(t *testing.T) {
	for _, parent := range []string{"", "provider-parent"} {
		original := ToolCallArgs{Name: "doc", ParentID: parent}
		data, err := json.Marshal(original)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"parentId"`) != (parent != "") {
			t.Fatalf("JSON: %s", data)
		}
		var restored ToolCallArgs
		if err := json.Unmarshal(data, &restored); err != nil {
			t.Fatal(err)
		}
		if restored != original {
			t.Fatalf("round trip: %+v", restored)
		}
	}
}
