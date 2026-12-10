package werk

import (
	"context"
	"strings"
	"testing"
)

func newDispatchTestAgent(t *testing.T) *Agent {
	t.Helper()
	a, err := New(Config{Dir: t.TempDir(), Lead: true, Authority: AuthorityWorkdirWrite, Endpoint: &scripted{}})
	must(t, err)
	t.Cleanup(func() { a.Close() })
	return a
}

func TestUnknownDottedWSToolIsSteeredToDo(t *testing.T) {
	a := newDispatchTestAgent(t)
	out, failed := a.invoke(context.Background(), map[string]toolEntry{"do": {ws: "do"}},
		functionCall{CallID: "c1", Name: "ws.tickets_query", Arguments: `{}`})
	if !failed {
		t.Errorf("failed = false, want true")
	}
	if !strings.Contains(out.Text, "Error: unknown tool ws.tickets_query") {
		t.Errorf("text = %q, want the unknown-tool prefix preserved", out.Text)
	}
	if !strings.Contains(out.Text, "inside the do tool's code parameter instead") {
		t.Errorf("text = %q, want the steering hint naming the do tool", out.Text)
	}
}

func TestUnknownDottedWSToolWithoutDoGetsNoHint(t *testing.T) {
	a := newDispatchTestAgent(t)
	out, failed := a.invoke(context.Background(), map[string]toolEntry{"exec_shell": {ws: "exec.shell"}},
		functionCall{CallID: "c1", Name: "ws.tickets_query", Arguments: `{}`})
	if !failed {
		t.Errorf("failed = false, want true")
	}
	if out.Text != "Error: unknown tool ws.tickets_query" {
		t.Errorf("text = %q, want the exact bare error without a hint", out.Text)
	}
}

func TestUnknownNonDottedToolGetsNoHint(t *testing.T) {
	a := newDispatchTestAgent(t)
	out, failed := a.invoke(context.Background(), map[string]toolEntry{"do": {ws: "do"}},
		functionCall{CallID: "c1", Name: "bogus_tool", Arguments: `{}`})
	if !failed {
		t.Errorf("failed = false, want true")
	}
	if out.Text != "Error: unknown tool bogus_tool" {
		t.Errorf("text = %q, want the exact bare error without a hint", out.Text)
	}
}
