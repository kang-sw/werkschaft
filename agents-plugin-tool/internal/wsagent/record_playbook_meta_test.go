package wsagent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordPlaybookMetaT0(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ stem, role string }{{}, {"explore", ""}, {"ticket-worker", "worker"}} {
		rec := Record{ReplyID: "metachild", Root: "workspace", WSKey: "child-key", Playbook: tc.stem, Role: tc.role}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil {
			t.Fatal(err)
		}
		for field, value := range map[string]string{"playbook": tc.stem, "role": tc.role} {
			if _, present := members[field]; present != (value != "") {
				t.Errorf("%s presence: %s", field, raw)
			}
		}
		if _, present := members["authority"]; present {
			t.Fatalf("display metadata persisted authority: %s", raw)
		}
		var restored Record
		if err := json.Unmarshal(raw, &restored); err != nil || restored.Playbook != tc.stem || restored.Role != tc.role {
			t.Fatalf("round trip = %q, %q, %v", restored.Playbook, restored.Role, err)
		}
	}
	var older Record
	if err := json.Unmarshal([]byte(`{"reply_id":"oldchild","root":"workspace","ws_session_key":"old-key"}`), &older); err != nil || older.Playbook != "" || older.Role != "" {
		t.Fatalf("older-shaped record = %q, %q, %v", older.Playbook, older.Role, err)
	}
}

func TestRecordPlaybookMetaPinnedLegacyWriter(t *testing.T) {
	if testing.Short() {
		t.Skip("pinned legacy Record writer subprocess")
	}
	// Compile the historical Record and its real unknown-member codec, rather
	// than simulating an older writer with the current struct.
	cmd := legacyHarnessCommand(t, "playbookmeta", "TestPlaybookMetaOldWriter")
	path := filepath.Join(t.TempDir(), "agent.json")
	seed := []byte(`{"reply_id":"metachild","root":"workspace","ws_session_key":"child-key","playbook":"ticket-worker","role":"worker","future_value":{"n":9007199254740993,"items":[true,null]}}`)
	if err := os.WriteFile(path, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOWORK=off", "PLAYBOOK_META_RECORD="+path)
	output, err := cmd.CombinedOutput()
	t.Logf("pinned legacy writer output:\n%s", output)
	if err != nil || bytes.Contains(output, []byte("no tests to run")) || !bytes.Contains(output, []byte("--- PASS: TestPlaybookMetaOldWriter")) {
		t.Fatalf("pinned legacy writer failed or selector empty: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var restored Record
	if err := json.Unmarshal(raw, &restored); err != nil || restored.Playbook != "ticket-worker" || restored.Role != "worker" || restored.Label != "legacy edit" {
		t.Fatalf("new reopen lost metadata or old edit: %s (%v)", raw, err)
	}
	// A subsequent new-writer pass also retains an unrelated future member.
	rewritten, err := json.Marshal(restored)
	if err != nil {
		t.Fatal(err)
	}
	var before, after map[string]json.RawMessage
	if err := json.Unmarshal(seed, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rewritten, &after); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"playbook", "role", "future_value"} {
		if !bytes.Equal(before[field], after[field]) {
			t.Errorf("%s changed across old/new rewrite: %s => %s", field, before[field], after[field])
		}
	}
}

func playbookMetaLegacySource() (string, error) {
	var b legacySourceBuilder
	source := `package permissionlegacy
import (
 "encoding/json"
 "os"
 "reflect"
 "strings"
 "testing"
 current "github.com/kang-sw/devenv/internal/wsagent"
 "github.com/kang-sw/devenv/internal/wsinbox"
)
type Profile = current.Profile
type TurnResult = current.TurnResult
`
	source += b.permissionLegacyDeclarations("wsagent/record.go", "Record", "UnmarshalJSON", "MarshalJSON", "PendingReport", "ParentRef", "QueuedInput")
	source += b.permissionLegacyDeclarations("wsagent/children.go", "steeredReport")
	source += `
func TestPlaybookMetaOldWriter(t *testing.T) {
 path := os.Getenv("PLAYBOOK_META_RECORD")
 raw, err := os.ReadFile(path); if err != nil { t.Fatal(err) }
 var rec Record
 if err := json.Unmarshal(raw, &rec); err != nil { t.Fatal(err) }
 for _, name := range []string{"playbook", "role", "future_value"} {
  if _, ok := rec.unknown[name]; !ok { t.Fatalf("%s was not preserved as unknown", name) }
 }
 rec.Label = "legacy edit"
 raw, err = json.Marshal(rec); if err != nil { t.Fatal(err) }
 if err := os.WriteFile(path, raw, 0600); err != nil { t.Fatal(err) }
}
`
	return source, b.err
}
