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
	// The do tool may be registered under several model-facing spellings; the
	// hint must preserve the T0 unknown-tool prefix at byte 0 and name whichever
	// spelling is actually registered.
	for _, tc := range []struct {
		name   string
		wsName string // daemon-side name (toolEntry.ws)
		key    string // model-facing map key
	}{
		{name: "plain", wsName: "do", key: "do"},
		{name: "sanitized", wsName: "ws.do", key: "ws_do"},
		{name: "mcp_namespaced", wsName: "mcp__ws__do", key: "mcp__ws__do"},
		// Raw daemon-side spellings; the registered key is deliberately not a
		// do spelling itself, so the match must come from the daemon-side name.
		{name: "slash_raw", wsName: "ws/do", key: "slash_tool"},
		{name: "underscore_raw", wsName: "ws_do", key: "underscore_tool"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newDispatchTestAgent(t)
			out, failed := a.invoke(context.Background(), map[string]toolEntry{tc.key: {ws: tc.wsName}},
				functionCall{CallID: "c1", Name: "ws.tickets_query", Arguments: `{}`})
			if !failed {
				t.Errorf("failed = false, want true")
			}
			if !strings.HasPrefix(out.Text, "Error: unknown tool ws.tickets_query") {
				t.Errorf("text = %q, want the T0 unknown-tool prefix preserved at byte 0", out.Text)
			}
			if want := "inside the " + tc.key + " tool's code parameter instead"; !strings.Contains(out.Text, want) {
				t.Errorf("text = %q, want the steering hint naming %q", out.Text, tc.key)
			}
		})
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

func TestUnknownCatalogToolSpellings(t *testing.T) {
	catalog := `<tool-catalog hash="test">
declare namespace ws {
 namespace todo {
 function add(args: {}): string;
 }
}
ws.tickets.query — query
</tool-catalog>`
	for _, name := range []string{"todo_add", "todo.add", "tickets_query", "tickets.query", "bogus_tool", "todo_remove"} {
		t.Run(name, func(t *testing.T) {
			a := newDispatchTestAgent(t)
			a.cfg.Instructions = catalog
			out, failed := a.invoke(context.Background(), map[string]toolEntry{"ws_do": {ws: "do"}}, functionCall{Name: name})
			base := "Error: unknown tool " + name
			if !failed || !strings.HasPrefix(out.Text, base) {
				t.Fatal(out.Text)
			}
			if name == "bogus_tool" || name == "todo_remove" {
				if out.Text != base {
					t.Fatal(out.Text)
				}
			} else if !strings.Contains(out.Text, "inside the ws_do tool's code parameter") {
				t.Fatal(out.Text)
			}
			if got := unknownToolError(map[string]toolEntry{"do": {ws: "do"}}, functionCall{Name: name}, ""); got != base {
				t.Fatal(got)
			}
			if got := unknownToolError(nil, functionCall{Name: name}, catalog); got != base {
				t.Fatal(got)
			}
		})
	}
}
