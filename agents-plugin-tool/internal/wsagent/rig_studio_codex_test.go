package wsagent

import (
	"encoding/json"
	"testing"
)

func TestRigStudioCodexApprovalCorrelation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rec := Record{Root: root, CompanionRole: companionRoleRigStudio}
	m := &codexMapper{rigStudio: true}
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
	if got := m.studioFileApproval("turn", "file", broad); string(got) != string(broad) {
		t.Fatalf("broad grant lost native params: %s", got)
	}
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

func TestRigStudioCodexApprovalRewriteIsRoleScoped(t *testing.T) {
	t.Parallel()
	for _, studio := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "studio"}[studio], func(t *testing.T) {
			r := newCodexRun("s")
			r.m.rigStudio = studio
			r.feed(`{"method":"turn/started","params":{"threadId":"s","turn":{"id":"t"}}}`)
			r.feed(`{"method":"item/started","params":{"threadId":"s","turnId":"t","item":{"type":"fileChange","id":"file","changes":[{"path":"pack.json","kind":{"type":"update"}}]}}}`)
			for i, raw := range []string{
				`{"threadId":"s", "turnId":"t", "itemId":"file", "reason":"native details"}`,
				`{"threadId":"s", "turnId":"t", "itemId":"file", "grantRoot":"."}`,
				`{"threadId":"s", "turnId":"t", "itemId":"file", "changes":[{"path":"pack.json","kind":{"type":"update"}}]}`,
			} {
				events := r.m.request(codexWire{ID: json.RawMessage(string(rune('1' + i))), Method: "item/fileChange/requestApproval", Params: json.RawMessage(raw)}, r, 1)
				if len(events) != 1 || events[0].Approval == nil {
					t.Fatalf("missing native approval: %+v", events)
				}
				got := events[0].Approval.Input
				if !studio || i == 1 {
					if string(got) != raw {
						t.Fatalf("native params changed: %s -> %s", raw, got)
					}
				} else if string(got) != `{"paths":["pack.json"]}` {
					t.Fatalf("Studio paths not correlated: %s", got)
				}
			}
			if !studio && len(r.m.studioFiles) != 0 {
				t.Fatal("ordinary Codex retained Studio file metadata")
			}
		})
	}
}
