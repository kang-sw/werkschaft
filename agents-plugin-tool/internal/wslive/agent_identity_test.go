package wslive

import (
	"encoding/json"
	"testing"
)

func TestAgentIdentityJSONCompatibility(t *testing.T) {
	for _, raw := range []string{`{"id":"child","status":"running"}`, `{"id":"child","status":"running","future":{"value":1}}`} {
		var a Agent
		if err := json.Unmarshal([]byte(raw), &a); err != nil || a.ID != "child" || a.Playbook != "" || a.Role != "" || a.Authority != "" {
			t.Fatalf("older-shaped JSON: %+v, err=%v", a, err)
		}
		out, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(out, &members); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"playbook", "role", "authority"} {
			if _, ok := members[key]; ok {
				t.Errorf("empty %s emitted: %s", key, out)
			}
		}
	}
	want := Agent{ID: "child", Playbook: "explore", Role: "reviewer", Authority: "read-only"}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Agent
	if err := json.Unmarshal(raw, &got); err != nil || got.Playbook != want.Playbook || got.Role != want.Role || got.Authority != want.Authority {
		t.Fatalf("identity round-trip: %+v, err=%v", got, err)
	}
	// An older struct ignores new members without strict unknown-field decoding.
	var old struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || old.ID != want.ID {
		t.Fatalf("older reader: %+v, err=%v", old, err)
	}
}
