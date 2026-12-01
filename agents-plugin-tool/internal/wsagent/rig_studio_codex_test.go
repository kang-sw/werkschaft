package wsagent

import (
	"encoding/json"
	"testing"
)

func TestRigStudioCodexApprovalCorrelation(t *testing.T) {
	root := t.TempDir()
	rec := Record{Root: root, CompanionRole: companionRoleRigStudio}
	m := &codexMapper{}
	m.rememberStudioFile("turn", codexItem{ID: "file", Type: "fileChange", Changes: json.RawMessage(`[{"path":"clips-v2/one.clip2.json","kind":{"type":"update"}}]`)}, false)
	raw := json.RawMessage(`{"itemId":"file","threadId":"thread","turnId":"turn"}`)
	allow := func(turn string, input json.RawMessage) bool {
		return companionApprovalAllows(rec, ApprovalRequest{Tool: "item/fileChange/requestApproval", Input: m.studioFileApproval(turn, "file", input)})
	}
	if !allow("turn", json.RawMessage(`{"itemId":"file","grantRoot":null}`)) {
		t.Fatal("null grant root lost scoped correlation")
	}
	if !allow("turn", raw) {
		t.Fatal("resolved write denied")
	}
	if allow("different-turn", raw) {
		t.Fatal("cross-turn correlation allowed")
	}
	if allow("", raw) {
		t.Fatal("unscoped correlation allowed")
	}
	broad := json.RawMessage(`{"itemId":"file","grantRoot":"."}`)
	if allow("turn", broad) {
		t.Fatal("broad grant allowed")
	}
	m.rememberStudioFile("turn", codexItem{ID: "file", Type: "fileChange", Changes: json.RawMessage(`[{"path":"clips-v2/one.clip2.json","kind":{"type":"update","move_path":"../outside"}}]`)}, false)
	if allow("turn", raw) {
		t.Fatal("rename escape allowed")
	}
	m.rememberStudioFile("turn", codexItem{ID: "file", Type: "fileChange"}, true)
	if allow("turn", raw) {
		t.Fatal("completed item reused")
	}
	if paths := rigStudioCodexPaths(json.RawMessage(`{"clips-v2/a":{"move_path":"../escape"}}`)); len(paths) != 2 {
		t.Fatalf("source or destination omitted: %v", paths)
	}
}
