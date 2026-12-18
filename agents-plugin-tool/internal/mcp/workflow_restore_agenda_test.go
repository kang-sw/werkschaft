package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func oversizedRestoreAgenda() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"implement": json.RawMessage(`{"target": "preserve entire target"}`),
		"a":         json.RawMessage(`{"value":"` + strings.Repeat("a", 7000) + `"}`),
		"b":         json.RawMessage(`{"value":"` + strings.Repeat("b", 9000) + `"}`),
		"z":         json.RawMessage("{\n  \"small\": true\n}"),
	}
}

func TestHostedRestoreBundleRendersOversizedAgendaInFull(t *testing.T) {
	t.Parallel()

	agenda := oversizedRestoreAgenda()
	if agendaTotalBytes(agenda) <= agendaSizeNudgeThreshold {
		t.Fatalf("fixture agenda totals %d bytes, want > %d", agendaTotalBytes(agenda), agendaSizeNudgeThreshold)
	}
	got := renderHostedRestoreBundle("full-key", "compaction", sessionRecord{Agenda: agenda}, nil, false)
	for _, want := range []string{
		"Your ws session key is `full-key`",
		"### agenda: implement\n```json\n" + `{"target":"preserve entire target"}`,
		"### agenda: a\n```json\n" + string(agenda["a"]),
		"### agenda: b\n```json\n" + string(agenda["b"]),
		"### agenda: z\n```json\n" + `{"small":true}`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("restore lacks %.80q", want)
		}
	}
	for _, banned := range []string{"agenda section capped", "omitted keys", "workflow_state"} {
		if strings.Contains(got, banned) {
			t.Fatalf("restore still names %q", banned)
		}
	}
	a, i, b, z := strings.Index(got, "### agenda: a\n"), strings.Index(got, "### agenda: implement\n"), strings.Index(got, "### agenda: b\n"), strings.Index(got, "### agenda: z\n")
	if !(a < b && b < i && i < z) {
		t.Fatalf("agenda order changed: a=%d b=%d implement=%d z=%d", a, b, i, z)
	}
	if note := agendaSizeNote(agenda); !strings.Contains(got, note) {
		t.Fatalf("lead restore lost the size note %q", note)
	}
}

func TestWorkflowStateAgendaRenderStaysUncapped(t *testing.T) {
	t.Parallel()

	agenda := oversizedRestoreAgenda()
	got := renderSessionState(sessionRecord{Agenda: agenda})
	for key, blob := range agenda {
		var value any
		if err := json.Unmarshal(blob, &value); err != nil {
			t.Fatal(err)
		}
		pretty, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, "### agenda: "+key+"\n```json\n"+string(pretty)+"\n```") {
			t.Fatalf("missing pretty agenda %s", key)
		}
	}
	if strings.Contains(got, "agenda section capped") {
		t.Fatal("non-restore capped")
	}
}

func TestHostedRestoreBundleSmallAgendaHasNoMarker(t *testing.T) {
	t.Parallel()

	got := renderHostedRestoreBundle("small-key", "compaction", sessionRecord{Agenda: map[string]json.RawMessage{"scratch": json.RawMessage("{\n \"ok\": true\n}")}}, nil, false)
	if !strings.Contains(got, "```json\n{\"ok\":true}\n```") || strings.Contains(got, "note: agenda") {
		t.Fatalf("unexpected small agenda: %s", got)
	}
}

const (
	restoreTodoInstruction = "Restore this todo instruction through the session-state recovery path with its complete tail intact."
	restoreTodoTail        = "complete tail intact."
)

func TestHostedRestoreBundleTodosShowFullInstructions(t *testing.T) {
	t.Parallel()

	instruction := restoreTodoInstruction
	rec := sessionRecord{Todos: []todoItem{{Key: "restore", Title: "Restore instruction", Status: todoPending, Instruction: &instruction}}}
	got := renderHostedRestoreBundle("todo-key", "compaction", rec, nil, false)
	if !strings.Contains(got, "- [ ] {restore} Restore instruction\n      "+restoreTodoInstruction) {
		t.Fatalf("restore todo instruction cut:\n%s", got)
	}
}

// TestTodoPreviewSurfacesKeepInstructionPreview pins the split: the recovery
// read (workflow_state) shows full instructions while todo.list summary and
// the git.commit reminder keep the preview.
func TestTodoPreviewSurfacesKeepInstructionPreview(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	server := NewServer(root, "test")
	t.Cleanup(server.Close)
	key, _ := parseLoginResponse(t, callLogin(t, server, 7100, root, nil))
	restoreTodoPreview := string([]rune(restoreTodoInstruction)[:todoInstructionPreviewRunes])
	if strings.Contains(restoreTodoPreview, restoreTodoTail) {
		t.Fatal("fixture tail falls inside the preview")
	}

	if got := callToolWithKey(t, server, 7101, key, "todo.add", map[string]any{"key": "restore", "title": "Restore instruction", "instruction": restoreTodoInstruction}); !strings.Contains(got, "todo added: restore") {
		t.Fatalf("todo.add: %s", got)
	}

	state := callToolWithKey(t, server, 7102, key, "workflow_state", nil)
	if !strings.Contains(state, "      "+restoreTodoInstruction) {
		t.Fatalf("workflow_state cut the instruction:\n%s", state)
	}

	list := callToolWithKey(t, server, 7103, key, "todo.list", nil)
	if !strings.Contains(list, "      "+restoreTodoPreview) || strings.Contains(list, restoreTodoTail) {
		t.Fatalf("todo.list summary lost the preview:\n%s", list)
	}

	if err := os.WriteFile(filepath.Join(root, "todo.txt"), []byte("todo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commit := callToolWithKey(t, server, 7104, key, "git.commit", map[string]any{
		"paths":           []any{"todo.txt"},
		"title":           "test: todo reminder preview",
		"ai_context":      []any{"todo reminder preview test"},
		"expected_branch": headBranch(t, root),
	})
	idx := strings.Index(commit, "## TODO(")
	if idx < 0 {
		t.Fatalf("git.commit lacks the todo reminder:\n%s", commit)
	}
	reminder := commit[idx:]
	if !strings.Contains(reminder, "      "+restoreTodoPreview) || strings.Contains(reminder, restoreTodoTail) {
		t.Fatalf("git.commit reminder lost the preview:\n%s", commit)
	}
}
