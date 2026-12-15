package mcp

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func newPrecheckServer(t *testing.T) (*Server, string) {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
	return server, key
}

// precheckSchemaFromText parses the inputSchema JSON the refusal ends with.
func precheckSchemaFromText(t *testing.T, text string) map[string]any {
	t.Helper()
	const marker = "Retry with arguments matching this inputSchema:\n"
	idx := strings.Index(text, marker)
	if idx < 0 {
		t.Fatalf("refusal carries no inputSchema dump:\n%s", text)
	}
	var schema map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(text[idx+len(marker):])), &schema); err != nil {
		t.Fatalf("dumped inputSchema is not parseable JSON: %v\n%s", err, text)
	}
	return schema
}

func TestPrecheckRefusesMissingRequiredBeforeHandler(t *testing.T) {
	server, key := newPrecheckServer(t)

	// todo.add requires key and title; send neither.
	line := callToolLineWithKey(t, server, 2, key, "todo.add", map[string]any{})
	if !toolIsError(t, line) {
		t.Fatalf("todo.add without required arguments was not refused: %s", line)
	}
	text := toolText(t, line)
	if !strings.Contains(text, "missing required: key, title\n") {
		t.Fatalf("refusal does not list every missing required property:\n%s", text)
	}
	if strings.Contains(text, "unknown arguments") {
		t.Fatalf("session_key was reported as unknown:\n%s", text)
	}
	schema := precheckSchemaFromText(t, text)
	props, _ := schema["properties"].(map[string]any)
	if _, ok := props["title"]; !ok {
		t.Fatalf("dumped schema is not todo.add's: %v", schema)
	}

	// The handler did not run: no todo was stored.
	if got := callToolWithKey(t, server, 3, key, "todo.list", map[string]any{"mode": "full"}); got != "(no todos)\n" {
		t.Fatalf("refused todo.add still ran its handler; todo.list = %q", got)
	}
}

func TestPrecheckRefusesUnknownArgumentAndDumpsOnlyCalledTool(t *testing.T) {
	server, key := newPrecheckServer(t)

	line := callToolLineWithKey(t, server, 2, key, "git.commit", map[string]any{
		"paths":           []string{"x"},
		"ai_context":      "c",
		"expected_branch": "main",
		"message":         "subject line",
	})
	if !toolIsError(t, line) {
		t.Fatalf("git.commit with an unknown argument was not refused: %s", line)
	}
	text := toolText(t, line)
	for _, want := range []string{
		"git.commit: invalid arguments; the tool did not run.\n",
		"missing required: title\n",
		"unknown arguments: message\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("refusal missing %q:\n%s", want, text)
		}
	}
	schema := precheckSchemaFromText(t, text)
	props, _ := schema["properties"].(map[string]any)
	if _, ok := props["expected_branch"]; !ok {
		t.Fatalf("dumped schema is not git.commit's: %v", schema)
	}
	if _, ok := schema["name"]; ok {
		t.Fatalf("dump is a tool definition, want only the inputSchema: %v", schema)
	}
	// Only the called tool's schema: no other tool name or schema appears.
	for _, other := range []string{"todo.add", "tickets.query", `"tools"`} {
		if strings.Contains(text, other) {
			t.Fatalf("refusal leaks %s beyond the called tool:\n%s", other, text)
		}
	}
}

func TestPrecheckLeavesValidCallsAndExemptionsAlone(t *testing.T) {
	server, key := newPrecheckServer(t)

	if got := callToolWithKey(t, server, 2, key, "todo.add", map[string]any{"key": "a", "title": "A"}); strings.Contains(got, "invalid arguments") {
		t.Fatalf("valid todo.add was refused: %s", got)
	}
	// session_key is accepted on a tool whose schema does not declare it.
	if line := callToolLineWithKey(t, server, 3, key, "runtime.read", nil); toolIsError(t, line) {
		t.Fatalf("runtime.read with session_key was refused: %s", line)
	}
	// A retired name still reaches the handler's migration hint.
	line := callToolLineWithKey(t, server, 4, key, "tickets.query", map[string]any{"spec_stem": "260504-demo"})
	if text := toolText(t, line); !strings.Contains(text, "tickets tools use ticket_stem, not spec_stem") {
		t.Fatalf("spec_stem did not reach the handler's hint: %s", text)
	}
}

func TestSchemaClosedRule(t *testing.T) {
	t.Parallel()

	cases := []struct {
		schema map[string]any
		want   bool
	}{
		{map[string]any{"properties": map[string]any{}}, true},
		{map[string]any{"additionalProperties": false}, true},
		{map[string]any{"additionalProperties": true}, false},
		{map[string]any{"additionalProperties": map[string]any{"type": "string"}}, false},
	}
	for _, c := range cases {
		if got := schemaClosed(c.schema); got != c.want {
			t.Fatalf("schemaClosed(%v) = %v, want %v", c.schema, got, c.want)
		}
	}
}

// TestHandlerOwnedArgumentsStayUndeclared keeps the exemption list honest: an
// exempt name that a schema later declares should leave the list.
func TestHandlerOwnedArgumentsStayUndeclared(t *testing.T) {
	t.Parallel()

	for tool, names := range handlerOwnedArguments {
		schema := toolInputSchema(tool)
		if schema == nil {
			t.Fatalf("handlerOwnedArguments names unknown tool %s", tool)
		}
		props, _ := schema["properties"].(map[string]any)
		for _, name := range names {
			if _, declared := props[name]; declared {
				t.Fatalf("%s declares %s; drop it from handlerOwnedArguments", tool, name)
			}
		}
	}
}

// TestPrecheckRefusalEmitsDebugEvent pins that every refusal leaves one
// generic tools.call.precheck_refused event, so a harness that drops a field
// stays diagnosable through runtime.debug_events although no handler ran.
func TestPrecheckRefusalEmitsDebugEvent(t *testing.T) {
	server, key := newPrecheckServer(t)

	line := callToolLineWithKey(t, server, 2, key, "git.commit", map[string]any{
		"paths":           []string{"x"},
		"title":           "precheck debug event",
		"expected_branch": "main",
		"message":         "m",
	})
	if !toolIsError(t, line) {
		t.Fatalf("git.commit without ai_context was not refused: %s", line)
	}

	events := callToolWithKey(t, server, 3, key, "runtime.debug_events", map[string]any{"limit": 256})
	var found map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(events), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(raw), &event); err != nil {
			t.Fatalf("parse debug event %q: %v", raw, err)
		}
		if event["event"] == "tools.call.precheck_refused" && event["tool"] == "git.commit" {
			found = event
		}
	}
	if found == nil {
		t.Fatalf("no tools.call.precheck_refused event for git.commit:\n%s", events)
	}
	missing, _ := found["missing"].([]any)
	unknown, _ := found["unknown"].([]any)
	if len(missing) != 1 || missing[0] != "ai_context" || len(unknown) != 1 || unknown[0] != "message" {
		t.Fatalf("precheck_refused event fields = %#v", found)
	}
}

// TestPrecheckDefersHandlerGuidedRequired pins that a missing
// handler-guided required property skips the precheck refusal.
func TestPrecheckDefersHandlerGuidedRequired(t *testing.T) {
	t.Parallel()

	server := NewServer(t.TempDir(), "test")
	if _, ok := server.precheckToolArguments("worktree.acquire", map[string]any{"session_key": "k", "base": "develop"}); !ok {
		t.Fatal("worktree.acquire without profile was refused by the precheck; the handler owns that answer")
	}
	if _, ok := server.precheckToolArguments("worktree.acquire", map[string]any{"session_key": "k", "profile": "full"}); ok {
		t.Fatal("worktree.acquire without base was not refused")
	}
}

// exec.shell keeps two argument families under one schema: the precheck
// picks the family a call names, requires that family's own input, and
// refuses a call mixing them before any handler runs.
func TestPrecheckExecShellArgumentFamilies(t *testing.T) {
	server, key := newPrecheckServer(t)

	mixed := callToolLineWithKey(t, server, 2, key, "exec.shell", map[string]any{"cmd": "true", "working_dir": "sub"})
	if !toolIsError(t, mixed) {
		t.Fatalf("mixed exec.shell forms were not refused: %s", mixed)
	}
	text := toolText(t, mixed)
	for _, want := range []string{"exec.shell: invalid arguments; the tool did not run.\n", "mixed argument forms", "cmd", "working_dir"} {
		if !strings.Contains(text, want) {
			t.Fatalf("mixed refusal missing %q:\n%s", want, text)
		}
		legacyMaxBytes := callToolLineWithKey(t, server, 6, key, "exec.shell", map[string]any{"command": "true", "max_bytes": 16384})
		if !strings.Contains(toolText(t, legacyMaxBytes), "mixed argument forms") {
			t.Fatalf("legacy exec.shell accepted new-form max_bytes: %s", legacyMaxBytes)
		}
	}
	schema := precheckSchemaFromText(t, text)
	props, _ := schema["properties"].(map[string]any)
	for _, name := range append(append([]string{}, execShellLegacyOnly...), execShellNewOnly...) {
		if _, ok := props[name]; !ok {
			t.Fatalf("exec.shell schema does not declare %s: %v", name, schema)
		}
	}
	if _, ok := schema["oneOf"]; ok {
		t.Fatalf("exec.shell schema carries a top-level oneOf: %v", schema)
	}

	// The legacy form requires command; a new-form property alone names cmd.
	legacy := toolText(t, callToolLineWithKey(t, server, 3, key, "exec.shell", map[string]any{"working_dir": "sub"}))
	if !strings.Contains(legacy, "missing required: command\n") {
		t.Fatalf("legacy form without command:\n%s", legacy)
	}
	current := toolText(t, callToolLineWithKey(t, server, 4, key, "exec.shell", map[string]any{"cwd": "sub", "async": true}))
	if !strings.Contains(current, "missing required: cmd\n") {
		t.Fatalf("new form without cmd:\n%s", current)
	}
	bare := toolText(t, callToolLineWithKey(t, server, 5, key, "exec.shell", map[string]any{}))
	if !strings.Contains(bare, "missing required: cmd\n") {
		t.Fatalf("bare exec.shell:\n%s", bare)
	}
	// Shared inputs (env, stdin) belong to both forms.
	for _, args := range []map[string]any{
		{"command": "true", "env": map[string]any{"A": "1"}, "stdin": "x", "shell": "/bin/sh"},
		{"cmd": "true", "env": map[string]any{"A": "1"}, "stdin": "x", "async": false},
	} {
		if refusal, ok := server.precheckToolArguments("exec.shell", args); !ok {
			t.Fatalf("precheck refused a one-form call %v:\n%s", args, refusal)
		}
	}
}

func TestExecShellFormsValidateBeforeLaunch(t *testing.T) {
	server, key := newPrecheckServer(t)
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"cmd", map[string]any{"cmd": "echo current"}, ""},
		{"command", map[string]any{"command": "echo legacy"}, ""},
		{"both", map[string]any{"cmd": "echo current", "command": "echo legacy"}, "mixed argument forms"},
		{"neither", map[string]any{}, "missing required: cmd"},
		{"blank cmd", map[string]any{"cmd": "  "}, "cmd must not be empty"},
		{"blank command", map[string]any{"command": "  "}, "command must not be empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.args["session_key"] = key
			refusal, ok := server.precheckToolArguments("exec.shell", tc.args)
			if tc.want == "" {
				if !ok {
					t.Fatalf("valid shell form refused: %s", refusal)
				}
			} else if ok || !strings.Contains(refusal, tc.want) {
				t.Fatalf("refusal = %q, want %q", refusal, tc.want)
			}
		})
	}
}
