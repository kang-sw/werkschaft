package wsremote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTransferApprovalStrictEnvelopes(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	rows, _ := f.s.PendingRoomSync("device-a", 0)
	request := rows[0].PayloadJSON
	decision, _ := json.Marshal(transferDecision(held, "approve"))
	f.s.mu.Lock()
	statusRows, err := f.s.transferStatusRows(held, f.slots)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		raw   []byte
		parse func([]byte) error
	}{
		{"request", request, func(raw []byte) error { _, e := ParseTransferApprovalRequest(raw); return e }},
		{"decision", decision, func(raw []byte) error { _, e := ParseTransferApprovalDecision(raw); return e }},
		{"status", statusRows[0].PayloadJSON, func(raw []byte) error { _, e := ParseTransferApprovalStatus(raw); return e }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.parse(tc.raw); err != nil {
				t.Fatal(err)
			}
			var obj map[string]json.RawMessage
			_ = json.Unmarshal(tc.raw, &obj)
			for key := range obj {
				missing := map[string]json.RawMessage{}
				for k, v := range obj {
					missing[k] = v
				}
				delete(missing, key)
				raw, _ := json.Marshal(missing)
				if tc.parse(raw) == nil {
					t.Fatalf("missing %s accepted", key)
				}
				missing[key] = json.RawMessage("null")
				raw, _ = json.Marshal(missing)
				if tc.parse(raw) == nil {
					t.Fatalf("null %s accepted", key)
				}
			}
			for _, raw := range []string{
				strings.TrimSuffix(string(tc.raw), "}") + `,"unknown":1}`,
				strings.TrimSuffix(string(tc.raw), "}") + `,"v":1}`,
				string(tc.raw) + " {}",
				strings.Replace(string(tc.raw), `"v":1`, `"v":1.0`, 1),
				strings.Replace(string(tc.raw), `"ts":`, `"ts":"bad","ts":`, 1),
				strings.Replace(string(tc.raw), `"type":`, `"type":"\ud800","type":`, 1),
			} {
				if tc.parse([]byte(raw)) == nil {
					t.Fatalf("malformed accepted: %s", raw)
				}
			}
		})
	}
	var obj map[string]any
	_ = json.Unmarshal(decision, &obj)
	for _, key := range []string{"sha256", "recipients"} {
		copy := map[string]any{}
		for k, v := range obj {
			copy[k] = v
		}
		copy[key] = []any{}
		raw, _ := json.Marshal(copy)
		if _, err := ParseTransferApprovalDecision(raw); err == nil {
			t.Fatalf("empty %s accepted", key)
		}
	}
	obj["recipients"] = []any{map[string]any{"host_id": "host-peer", "session_reply_id": "remote", "unexpected": true}}
	raw, _ := json.Marshal(obj)
	if _, err := ParseTransferApprovalDecision(raw); err == nil {
		t.Fatal("unknown nested member accepted")
	}
}
