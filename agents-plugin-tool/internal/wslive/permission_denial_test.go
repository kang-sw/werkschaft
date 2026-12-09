package wslive

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPermissionDenialJSON(t *testing.T) {
	d := &PermissionDenial{Tool: "Bash", Command: "publish", ToolUseID: "one", ReasonType: "classifier", Reason: "blocked", Message: "refused", ChildID: "child", ChildLabel: "worker"}
	for _, present := range []bool{false, true} {
		var payload *PermissionDenial
		if present {
			payload = d
		}
		entry := RingEntry{Kind: RingPermissionDenied, PermissionDenial: payload}
		raw, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "permission_denial") != present {
			t.Fatal(string(raw))
		}
		var back RingEntry
		if err = json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(entry, back) {
			t.Fatalf("%s: %v", raw, err)
		}
		ev := Event{Kind: KindPermissionDenied, PermissionDenial: payload}
		raw, err = json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "permission_denial") != present {
			t.Fatal(string(raw))
		}
		var got Event
		if err = json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(ev, got) {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	res, err := NewState("alpha-bravo-charlie").Apply(Event{Kind: KindPermissionDenied, PermissionDenial: d}, 1)
	if err != nil || len(res.Ring) != 1 || res.Ring[0].Kind != RingPermissionDenied || !reflect.DeepEqual(res.Ring[0].PermissionDenial, d) {
		t.Fatalf("%+v %v", res, err)
	}
}
