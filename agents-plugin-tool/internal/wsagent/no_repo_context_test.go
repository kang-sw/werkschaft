package wsagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposeInstructionsNoRepoContextSuppressesNotesAndManuals(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	manualsDir := filepath.Join(root, "ai-docs", "manuals")
	if err := os.MkdirAll(manualsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manualsDir, "sample.md"), []byte("---\nsummary: Sample manual summary\n---\n# Sample\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := Record{Root: root, WSKey: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}}
	profile := builtinProfile(t, AgentWorkerProfile(BackendClaude))
	notes := "# Worker Notes\n- [repo] secret-note: do not leak"

	t.Run("normal_playbook_keeps_notes_and_manuals", func(t *testing.T) {
		path, err := composeInstructions(t.TempDir(), rec, profile, PermissionReadOnly, "Normal worker.", notes, "")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		for _, want := range []string{"Normal worker.", "secret-note", "# Manuals", "ai-docs/manuals/sample.md", "Sample manual summary", "Your ws session key is `child`"} {
			if !strings.Contains(body, want) {
				t.Errorf("normal instructions missing %q:\n%s", want, body)
			}
		}
	})

	t.Run("no_repo_context_strips_notes_and_manuals", func(t *testing.T) {
		system := PlaybookNoRepoContextMarker + "\nFresh reader."
		path, err := composeInstructions(t.TempDir(), rec, profile, PermissionReadOnly, system, notes, "")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		body := string(raw)
		for _, want := range []string{PlaybookNoRepoContextMarker, "Fresh reader.", "Your ws session key is `child`"} {
			if !strings.Contains(body, want) {
				t.Errorf("no-repo-context instructions missing %q:\n%s", want, body)
			}
		}
		for _, unwanted := range []string{"secret-note", "Worker Notes", "# Manuals", "ai-docs/manuals/sample.md", "Sample manual summary"} {
			if strings.Contains(body, unwanted) {
				t.Errorf("no-repo-context instructions leaked %q:\n%s", unwanted, body)
			}
		}
	})
}
