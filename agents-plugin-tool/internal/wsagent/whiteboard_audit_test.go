package wsagent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRunWhiteboardAuditSmallBindingAndRequest(t *testing.T) {
	env := newHopTestEnv(t, false, nil)
	pool := newFakeSupervisorPool()
	const answer = `{"summary":"ready"}`
	pool.script("claude-small", supervisorPoolReply{text: answer})
	schema := json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`)
	got, err := env.h.runner.RunWhiteboardAudit(context.Background(), pool, env.h.root,
		"audit-session", BackendClaude, "audit snapshot", "audit system", schema)
	if err != nil || got != answer {
		t.Fatalf("audit = %q, %v", got, err)
	}
	reqs := pool.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Acquire.Harness != BackendClaude || req.Acquire.Model != "claude-small" ||
		req.Acquire.Mode != PureOneShot || req.Acquire.SystemPrompt != "audit system" ||
		req.Prompt != "audit snapshot" || string(req.ResponseSchema) != string(schema) ||
		req.Timeout != 90*time.Second || req.Attribution.Role != "whiteboard-audit" ||
		req.Attribution.Tier != "small" || req.Attribution.Session != "audit-session" {
		t.Fatalf("audit request = %+v", req)
	}
}

func TestDeliverWhiteboardAuditHostedAndGone(t *testing.T) {
	env := newHopTestEnv(t, false, nil)
	parent, proc, token := env.spawnDirectWorker(t, extLead, BackendClaude, "audit-parent", "medium")
	env.spawnNestedChild(t, token, "claude.small", "audit-child", "work")
	// An active child keeps the hosted parent open after its current turn.
	env.endTurn(proc)
	const text = "Whiteboard audit: refresh the stale decision."
	if err := env.h.runner.DeliverWhiteboardAudit(parent.ID, text); err != nil {
		t.Fatal(err)
	}
	if got := proc.nextSent(t); !strings.Contains(got, text) {
		t.Fatalf("hosted delivery = %q", got)
	}
	if err := env.h.runner.DeliverWhiteboardAudit("gone-audit-session", text); err == nil {
		t.Fatal("gone hosted session accepted delivery")
	}
	if err := env.h.runner.DeliverWhiteboardAudit(extLead.ReplyID, text); err == nil {
		t.Fatal("external lead accepted hosted delivery")
	}
}
