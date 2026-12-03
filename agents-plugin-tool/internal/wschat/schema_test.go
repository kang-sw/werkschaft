package wschat

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRecordValidation(t *testing.T) {
	p := NewProjector(nil, nil, nil)
	key := map[string]string{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "m", "ext_user_id": "u", "org_node_ext_id": "o"}
	cases := []struct {
		name, kind string
		data       map[string]any
		valid      bool
	}{
		{"workspace", "chat.workspace", map[string]any{"display_name": "Workspace"}, true},
		{"conversation", "chat.conversation", map[string]any{"display_name": "Sent", "kind": "mail_folder", "folder_role": "sent"}, true},
		{"message", "chat.message", map[string]any{"ts_ms": json.Number("9223372036854775807"), "seq": -5, "mail_meta": map[string]any{"subject": "", "to": []string{}}}, true},
		{"decimal integer", "chat.message", map[string]any{"ts_ms": json.Number("1.0")}, true},
		{"blob attachment", "chat.message", map[string]any{"ts_ms": 0, "attachments": []Attachment{{ExtRef: "blob:b", BlobID: "b", Filename: "doc", Mime: "text/plain", SizeBytes: 3}}}, true},
		{"user", "chat.user", map[string]any{"display_name": "User", "department": "Team"}, true},
		{"org", "chat.org_node", map[string]any{"display_name": "Team", "parent_org_node_ext_id": nil, "sort_order": -3}, true},
		{"missing name", "chat.workspace", map[string]any{}, false},
		{"empty name", "chat.user", map[string]any{"display_name": ""}, false},
		{"negative timestamp", "chat.message", map[string]any{"ts_ms": -1}, false},
		{"missing timestamp", "chat.message", map[string]any{"text_md": "hi"}, false},
		{"fractional timestamp", "chat.message", map[string]any{"ts_ms": 1.5}, false},
		{"overflow timestamp", "chat.message", map[string]any{"ts_ms": json.Number("9223372036854775808")}, false},
		{"overflow near rounding", "chat.message", map[string]any{"ts_ms": json.Number("9223372036854775807.1")}, false},
		{"timestamp string", "chat.message", map[string]any{"ts_ms": "1"}, false},
		{"kind", "chat.conversation", map[string]any{"display_name": "Bad", "kind": "channel"}, false},
		{"folder role", "chat.conversation", map[string]any{"display_name": "Bad", "kind": "mail_folder", "folder_role": "outbox"}, false},
		{"message kind", "chat.message", map[string]any{"ts_ms": 0, "msg_kind": "unknown"}, false},
		{"sort bytes", "chat.message", map[string]any{"ts_ms": 0, "sort_key": strings.Repeat("\uac00", 43)}, false},
		{"raw length", "chat.message", map[string]any{"ts_ms": 0, "raw_meta_json": strings.Repeat(" ", 16385)}, false},
		{"raw array", "chat.message", map[string]any{"ts_ms": 0, "raw_meta_json": "[]"}, false},
		{"raw null", "chat.message", map[string]any{"ts_ms": 0, "raw_meta_json": "null"}, false},
		{"raw object", "chat.message", map[string]any{"ts_ms": 0, "raw_meta_json": "{}"}, true},
		{"mail subject missing", "chat.message", map[string]any{"ts_ms": 0, "mail_meta": map[string]any{"to": []string{}}}, false},
		{"mail subject type", "chat.message", map[string]any{"ts_ms": 0, "mail_meta": map[string]any{"subject": 5}}, false},
		{"mail null", "chat.message", map[string]any{"ts_ms": 0, "mail_meta": nil}, false},
		{"negative reaction", "chat.message", map[string]any{"ts_ms": 0, "reactions": []any{map[string]any{"emoji": "+1", "count": -1}}}, false},
		{"negative attachment", "chat.message", map[string]any{"ts_ms": 0, "attachments": []any{map[string]any{"ext_ref": "x", "filename": "x", "mime": "text/plain", "size_bytes": -1}}}, false},
		{"host field forbidden", "chat.conversation", map[string]any{"kind": "dm", "display_name": "DM", "agent_read_opt_in": true}, false},
		{"boolean type", "chat.user", map[string]any{"display_name": "User", "is_self": "true"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := p.Validate(tc.kind, key, tc.data)
			if (err == nil) != tc.valid {
				t.Fatalf("Validate=%v, valid=%v", err, tc.valid)
			}
		})
	}
	if err := p.Validate("other.record", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate("chat.workspace", map[string]string{}, map[string]any{"display_name": "x"}); err == nil {
		t.Fatal("empty ID accepted")
	}
}
func TestSynthesizeSortKey(t *testing.T) {
	if got := SynthesizeSortKey(3, -2); got != "00000000000000000003:00000000000000000000" {
		t.Fatal(got)
	}
	if SynthesizeSortKey(99, 99) >= SynthesizeSortKey(100, 0) {
		t.Fatal("timestamp order lost")
	}
}
