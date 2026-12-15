package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// The canonical package carries the two internal stage roles: the body is the
// system prompt, the fenced block the reply schema, and only Stage 2 may
// answer INTERVENE.
func TestSupervisorStagesLoadFromShippedResources(t *testing.T) {
	t.Parallel()

	verdicts := func(t *testing.T, schema json.RawMessage) []string {
		t.Helper()
		var s struct {
			Properties struct {
				Verdict struct {
					Enum []string `json:"enum"`
				} `json:"verdict"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(schema, &s); err != nil {
			t.Fatal(err)
		}
		return s.Properties.Verdict.Enum
	}
	dir := "agents-plugin-wsflow"
	root := os.DirFS(filepath.Join("..", "..", "..", dir, "rsrc"))
	stages, err := supervisorStagesFrom(root)
	if err != nil {
		t.Fatalf("%s: %v", dir, err)
	}
	if stages.Triage.Role != wsagent.SupervisorTriageRole || stages.Triage.Size != "small" ||
		stages.Alert.Role != wsagent.SupervisorAlertRole || stages.Alert.Size != "medium" {
		t.Fatalf("%s: stages = %+v", dir, stages)
	}
	for _, st := range []wsagent.SupervisorStage{stages.Triage, stages.Alert} {
		if st.SystemPrompt == "" || strings.HasPrefix(st.SystemPrompt, "---") || strings.Contains(st.SystemPrompt, "tier-role:") {
			t.Fatalf("%s: %s system prompt = %q", dir, st.Role, st.SystemPrompt)
		}
	}
	if got := verdicts(t, stages.Triage.Schema); !reflect.DeepEqual(got, []string{"OK", "WATCH"}) {
		t.Fatalf("%s: triage verdicts = %v", dir, got)
	}
	if got := verdicts(t, stages.Alert.Schema); !reflect.DeepEqual(got, []string{"OK", "INTERVENE"}) {
		t.Fatalf("%s: alert verdicts = %v", dir, got)
	}

	for _, tc := range []struct {
		schema json.RawMessage
		field  string
	}{{stages.Triage.Schema, "reason"}, {stages.Alert.Schema, "evidence"}} {
		var schema map[string]any
		if err := json.Unmarshal(tc.schema, &schema); err != nil {
			t.Fatal(err)
		}
		props := schema["properties"].(map[string]any)
		field := props[tc.field].(map[string]any)
		if _, ok := field["maxLength"]; ok {
			t.Fatalf("%s retains maxLength", tc.field)
		}
		if schema["type"] != "object" || schema["additionalProperties"] != false || field["type"] != "string" || props["verdict"].(map[string]any)["type"] != "string" || !reflect.DeepEqual(schema["required"], []any{"verdict", tc.field}) {
			t.Fatalf("schema contract changed: %s", tc.schema)
		}
	}
	shipped := os.DirFS(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	if _, err := supervisorStageFrom(shipped, "code-review-lite"); err == nil || !strings.Contains(err.Error(), "is not kind") {
		t.Fatalf("a rendered playbook loaded as a stage: %v", err)
	}
	for _, body := range []string{"no fence", "```json\n{\"a\":", "```json\n{not json}\n```"} {
		if _, err := fencedJSON(body); err == nil {
			t.Fatalf("fencedJSON(%q) accepted", body)
		}
	}
}

// The internal stage roles are no playbooks: neither read nor render serves
// them.
func TestSupervisorStageResourcesAreNoPlaybooks(t *testing.T) {
	useLeadProfile(t)
	t.Setenv(envNamespace, "ws")
	t.Setenv("WS_RSRC_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	s := newTestServerWithHarness(t, "codex")
	id := 1
	for _, name := range []string{wsagent.SupervisorTriageRole, wsagent.SupervisorAlertRole} {
		for _, tool := range []string{"playbook.read", "playbook.render"} {
			resp := callToolOnce(t, s, id, tool, map[string]any{"name": name})
			id++
			if !strings.Contains(resp, `"isError":true`) || strings.Contains(resp, "additionalProperties") {
				t.Fatalf("%s %s served an internal resource: %s", tool, name, resp)
			}
		}
	}
}

// An external lead's alert lands in its reply-id queue as a system message;
// a conversation parent is not this route's.
func TestSupervisorAlertPosterQueuesSystemMail(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	post := SupervisorAlertPoster(nil)
	post(wsagent.ParentRef{Kind: wsagent.ParentConversation, ReplyID: "hosted"}, "ignored")
	post(wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "lead-reply"}, "Supervisor alert: x")
	store := (wsmailbox.Paths{}).Store()
	if q, err := store.ReplyQueue("hosted"); err != nil || len(q) != 0 {
		t.Fatalf("conversation parent queue = %+v, %v", q, err)
	}
	q, err := store.ReplyQueue("lead-reply")
	if err != nil || len(q) != 1 || q[0].Label != wsmailbox.SystemLabel || q[0].Content != "Supervisor alert: x" {
		t.Fatalf("lead queue = %+v, %v", q, err)
	}
}
