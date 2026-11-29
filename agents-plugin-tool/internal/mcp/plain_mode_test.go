package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plainFolderServer logs a lead in at a fresh plain (non-Git) folder and
// returns the folder, the server, and the lead key.
func plainFolderServer(t *testing.T, loginID int) (string, *Server, string) {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	server := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, server, loginID, root, nil))
	if key == "" {
		t.Fatal("plain-folder login returned no session key")
	}
	return root, server, key
}

func TestPlainFolderTicketsMoveAndCloseRenameWithoutGit(t *testing.T) {
	root, server, key := plainFolderServer(t, 903100)
	stem := "261127-feat-plain-board"
	ticket := "---\ntitle: Plain board\n---\n\n# Plain board\n"
	ideaPath := filepath.Join(root, "ai-docs", "tickets", "idea", stem+".md")
	if err := os.MkdirAll(filepath.Dir(ideaPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ideaPath, []byte(ticket), 0o644); err != nil {
		t.Fatal(err)
	}

	moved := callToolWithKey(t, server, 1, key, "tickets.move", map[string]any{"stem": stem, "to": "todo"})
	if !strings.Contains(moved, "ai-docs/tickets/todo/"+stem+".md") {
		t.Fatalf("tickets.move in a plain folder = %s", moved)
	}
	if _, err := os.Stat(filepath.Join(root, "ai-docs", "tickets", "todo", stem+".md")); err != nil {
		t.Fatalf("moved ticket missing: %v", err)
	}

	closed := callToolWithKey(t, server, 2, key, "tickets.close", map[string]any{"stem": stem, "status": "done", "resolution": "Done without Git."})
	if !strings.Contains(closed, "ai-docs/tickets/.done/"+stem+".md") {
		t.Fatalf("tickets.close in a plain folder = %s", closed)
	}
	for _, gitOnly := range []string{"next_instruction:", "review-watermark:"} {
		if strings.Contains(closed, gitOnly) {
			t.Fatalf("plain tickets.close carries the Git-only %q nudge: %s", gitOnly, closed)
		}
	}
	body, err := os.ReadFile(filepath.Join(root, "ai-docs", "tickets", ".done", stem+".md"))
	if err != nil {
		t.Fatalf("closed ticket missing: %v", err)
	}
	if !strings.Contains(string(body), "## Resolution (") {
		t.Fatalf("closed ticket lacks its resolution:\n%s", body)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("plain ticket mutations created .git: %v", err)
	}
}

func TestPlainFolderTicketsAcquireAndReleaseExplainNoIndex(t *testing.T) {
	_, server, key := plainFolderServer(t, 903101)
	for i, tool := range []string{"tickets.acquire", "tickets.release"} {
		resp := callToolWithKey(t, server, i+1, key, tool, map[string]any{"ticket_stem": "261127-feat-plain-board"})
		if !strings.Contains(resp, "status: ok") || !strings.Contains(resp, "not a Git repository") || !strings.Contains(resp, "no ticket ownership index") {
			t.Fatalf("%s in a plain folder = %s", tool, resp)
		}
	}
}
