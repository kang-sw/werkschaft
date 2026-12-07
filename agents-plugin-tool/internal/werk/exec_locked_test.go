package werk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Locked payloads retain the same authority boundary as the other launch tools.
func TestLockedExecAuthorityAndAliases(t *testing.T) {
	for _, name := range []string{"exec.locked", "exec_locked"} {
		if got := canonicalExecLaunch(name); got != "exec.locked" {
			t.Fatalf("canonicalExecLaunch(%q) = %q", name, got)
		}
	}
	if !launchesProcess("exec_locked") {
		t.Fatal("locked launch missing from process authority registry")
	}
	for _, lead := range []bool{false, true} {
		t.Run(map[bool]string{false: "worker", true: "lead"}[lead], func(t *testing.T) {
			ws := &fakeWS{tools: []MCPTool{{Name: "exec.locked"}, {Name: "exec.list"}}}
			model := &scripted{steps: []func(context.Context, Request, StreamHandler) (*Response, error){
				reply(callOf("locked", "exec_locked", `{"exe":"git","args":["status"]}`)),
				reply(msgItem("done")),
			}}
			r := newRig(t, Config{Endpoint: model, WS: ws, Authority: AuthorityReadOnly, Lead: lead})
			r.user("go")
			r.waitTurnEnd(1)
			reqs := model.requests()
			offered := false
			for _, tool := range reqs[0].Tools {
				offered = offered || tool.Name == "exec_locked"
			}
			if offered == lead {
				t.Fatalf("locked offered=%v, lead=%v", offered, lead)
			}
			calls := ws.callNames()
			if !lead {
				if len(calls) != 1 || calls[0] != "exec.locked" {
					t.Fatalf("worker calls=%v", calls)
				}
				return
			}
			if len(calls) != 0 {
				t.Fatalf("lead call reached daemon: %v", calls)
			}
			for _, item := range reqs[1].Input {
				var out map[string]any
				if json.Unmarshal(item, &out) == nil && out["call_id"] == "locked" {
					if text, _ := out["output"].(string); strings.Contains(text, "read-only") {
						return
					}
				}
			}
			t.Fatal("forced lead call lacks read-only refusal")
		})
	}
}
