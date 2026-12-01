package wstestutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestingManualRegistrationAndSummary(t *testing.T) {
	moduleRoot, err := testwaitModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(moduleRoot)
	manual, err := os.ReadFile(filepath.Join(root, "ai-docs/manuals/testing.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(manual), "\n")
	if len(lines) < 4 || lines[0] != "---" || !strings.HasPrefix(lines[1], "summary: ") || strings.TrimSpace(strings.TrimPrefix(lines[1], "summary:")) == "" || lines[2] != "---" {
		t.Fatal("testing manual must expose one single-line frontmatter summary")
	}
	agents, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	row := "| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |"
	if strings.Count(string(agents), row) != 1 {
		t.Fatal("testing manual requires exactly one package-wide Implementation Conventions row")
	}
}
