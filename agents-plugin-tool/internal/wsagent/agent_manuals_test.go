package wsagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentChildManualsUseCheckout(t *testing.T) {
	t.Parallel()
	for _, present := range []bool{false, true} {
		name := "absent"
		if present {
			name = "present"
		}
		t.Run(name, func(t *testing.T) {
			manual := &leadManualRender{text: "# Lead workflow manual sentinel"}
			h, _ := agentHarness(t, func(o *Options) { o.LeadManual = manual.render })
			destination := t.TempDir()
			cmd := exec.Command("git", "init", destination)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			writeManual := func(root, name, body string) {
				t.Helper()
				dir := filepath.Join(root, "ai-docs", "manuals")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			writeManual(h.root, "parent.md", "---\nsummary: Parent only\n---\nPARENT BODY")
			if present {
				writeManual(destination, "build.md", "---\nsummary: Build the checkout\n---\nMANUAL BODY SENTINEL")
				writeManual(destination, "empty.md", "MANUAL BODY SENTINEL")
				writeManual(destination, "env.local.md", "---\nsummary: LOCAL SECRET\n---\nMANUAL BODY SENTINEL")
			}
			h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "go", Tier: "small", Authority: "read-only", Worktree: destination})
			text := instructionsOf(t, h.backend.start(0))
			if present {
				want := "# Manuals\n- ai-docs/manuals/build.md — Build the checkout\n- ai-docs/manuals/empty.md\n- ai-docs/manuals/env.local.md"
				if !strings.Contains(text, want) {
					t.Fatalf("missing checkout index: %q", text)
				}
			} else if strings.Contains(text, "# Manuals") {
				t.Fatalf("absent manuals section: %q", text)
			}
			for _, forbidden := range []string{"Parent only", "MANUAL BODY SENTINEL", "LOCAL SECRET", manual.text} {
				if strings.Contains(text, forbidden) {
					t.Fatalf("child received %q: %q", forbidden, text)
				}
			}
			if calls := manual.list(); len(calls) != 0 {
				t.Fatalf("child rendered lead manual: %v", calls)
			}
		})
	}
}
