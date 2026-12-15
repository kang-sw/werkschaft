package mcp

import (
	"github.com/kang-sw/devenv/internal/wsagent"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowManualOmitsReplySplitGuidance(t *testing.T) {
	t.Parallel()
	s, _, key := tierManualFixture(t)
	manual := callToolWithKey(t, s, 2, key, "workflow_manual", nil)
	if !strings.Contains(manual, "## Session Key") {
		t.Fatalf("workflow_manual did not return the CLI manual: %s", manual)
	}
	if strings.Contains(manual, "<ws:split/>") {
		t.Fatal("hosted Lead reply split guidance leaked into workflow_manual")
	}
	if strings.Contains(manual, "In hosted chat replies, <ws:view>") {
		t.Fatal("hosted Lead article guidance leaked into workflow_manual")
	}
}

func TestWorkflowManualDefaultViewGuidance(t *testing.T) {
	t.Parallel()
	s, _, key := tierManualFixture(t)
	manual := callToolWithKey(t, s, 3, key, "playbook.read", map[string]any{"name": "lead-workflow-manual"})
	for _, want := range []string{
		"<ws:view>",
		"by default",
		"# Interactive views",
		"short confirmations plain",
		"Unpack concepts, effects, and policy trade-offs in plain language rather than assuming recalled paths or symbols; cite code only as grounding.",
	} {
		if !strings.Contains(manual, want) {
			t.Fatalf("manual missing %q", want)
		}
	}
}

// Compare only the changed manual goldens; the full harness suite also pins
// independent playbook outputs that this prompt change does not alter.
func TestWorkflowManualViewGoldens(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendPi} {
		t.Run(backend, func(t *testing.T) {
			got := harnessWordingOutputs(t, backend)["workflow-manual"]
			path := filepath.Join(harnessWordingGoldenDir, backend+"-workflow-manual.golden")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("manual differs from %s", path)
			}
		})
	}
}
