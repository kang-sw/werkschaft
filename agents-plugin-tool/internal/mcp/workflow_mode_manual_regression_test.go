package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestWorkflowModeMarkerLiteralRemainsInNonManualPlaybook pins that
// ws:mode-shaped caller input in a non-manual playbook is literal text:
// the mode-block pass runs only per verified part in the alternate
// vanilla manual load, never globally after substitution. An unbalanced
// injected block therefore neither errors nor is stripped, in either
// product mode.
func TestWorkflowModeMarkerLiteralRemainsInNonManualPlaybook(t *testing.T) {
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	literal := "marker-start\n<!-- ws:mode=vanilla -->\nINJECTED_MODE_LITERAL\n<!-- /ws:mode -->\n<!-- ws:mode=wsflow -->\nINJECTED_UNBALANCED\n"
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		t.Run(string(mode), func(t *testing.T) {
			s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: mode})
			t.Cleanup(s.Close)
			s.observeHarness("test", "claude")
			if got := s.workflowMode().ID; got != mode {
				t.Fatalf("pinned workflow mode = %q, want %q", got, mode)
			}
			ctx := shippedImplementerContext()
			ctx["PlanPath"] = literal
			body, _, err := printPlaybook(s, os.DirFS(rsrcRoot), "implementer", ctx, isolatedPlaybookConfigOptions(t), "", nil)
			if err != nil {
				t.Fatalf("render implementer with marker-shaped PlanPath: %v", err)
			}
			if !strings.Contains(body, literal) {
				t.Fatalf("marker-shaped caller input was re-parsed in %s mode; want literal preserved:\n%s", mode, body)
			}
		})
	}
}

// TestWorkflowModeVanillaManualResolvesVerifiedPartMarkersOnly pins that
// ws:mode blocks in verified vanilla manual parts resolve before
// substitution, while marker-shaped caller input (here the workflow.lang
// value, substituted after the per-part transform) stays literal and
// the legacy wsflow manual keeps its bytes untouched by any mode pass.
func TestWorkflowModeVanillaManualResolvesVerifiedPartMarkersOnly(t *testing.T) {
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	injected := "x\n<!-- ws:mode=vanilla -->\nINJECTED_MODE_LITERAL\n<!-- /ws:mode -->"
	lang := injected

	vanilla := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeVanilla})
	t.Cleanup(vanilla.Close)
	vanilla.observeHarness("test", "claude")
	body, _, err := printPlaybook(vanilla, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), lang, nil)
	if err != nil {
		t.Fatalf("render vanilla manual: %v", err)
	}
	if !strings.Contains(body, "## On: invoke\n\nContinue the request directly.") {
		t.Fatalf("vanilla manual did not resolve its verified ws:mode part:\n%s", body)
	}
	if strings.Contains(body, "<!-- ws:mode=vanilla -->\n## On: invoke") {
		t.Fatalf("vanilla manual retained verified-part mode marker:\n%s", body)
	}
	if !strings.Contains(body, injected) {
		t.Fatalf("vanilla manual re-parsed caller-injected mode markers:\n%s", body)
	}
	if n := strings.Count(body, "<!-- ws:mode="); n != 1 {
		t.Fatalf("vanilla manual ws:mode marker count = %d, want only the injected literal:\n%s", n, body)
	}

	wsflow := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(wsflow.Close)
	wsflow.observeHarness("test", "claude")
	legacy, _, err := printPlaybook(wsflow, os.DirFS(rsrcRoot), "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), lang, nil)
	if err != nil {
		t.Fatalf("render wsflow manual: %v", err)
	}
	if !strings.Contains(legacy, injected) {
		t.Fatalf("legacy wsflow manual re-parsed caller-injected mode markers:\n%s", legacy)
	}
	if !strings.Contains(legacy, "Continue the invoking flow without acknowledgement.") {
		t.Fatalf("legacy wsflow manual lost its invoke part:\n%s", legacy)
	}
}
