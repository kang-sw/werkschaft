package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// TestWorkflowModeRouterExploreDiscoveryAndCall builds the silent
// explorer's MCP connection the way the daemon launch stamps it (worker
// key plus, for a vanilla lead, the workflow-mode env) and pins both
// surfaces: discovery drops tickets.query and git.status/diff/log under
// vanilla, direct and inner calls refuse with the mode message, and the
// legacy wsflow connection keeps the full router surface.
func TestWorkflowModeRouterExploreDiscoveryAndCall(t *testing.T) {
	hidden := []string{"tickets.query", "git.status", "git.diff", "git.log"}
	kept := []string{"fs.glob", "fs.grep", "fs.list", "fs.read", "transcript.read", "transcript.search"}

	build := func(t *testing.T, vanilla bool) (*Server, *hostedKeyFixture) {
		t.Helper()
		f := newHostedKeyFixture(t)
		b := &routerTestBinding{stubCallerBinding: stubCallerBinding{backend: wsagent.BackendClaude}, fakeTranscriptHost: newFakeTranscriptHost(), childKey: f.child, leadID: wsmailbox.ReplyID(f.hosted), root: f.root}
		env := map[string]string{
			wsagent.EnvAgentSessionKey: f.child, wsagent.EnvAllowedTools: routerReadTools,
			wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), wsagent.EnvNoDashboard: "1",
		}
		if vanilla {
			env[wsagent.EnvWorkflowMode] = string(wsflowmode.ModeVanilla)
		}
		h := wsdashboard.ProxyHello{Conversation: wsmailbox.ReplyID(f.child), Harness: wsagent.BackendClaude, ExecCutover: wsagent.BackendClaude, RouterExplore: true, Env: env}
		s := routerTestServer(t, f, b, h)
		if err := os.WriteFile(filepath.Join(f.root, "evidence.txt"), []byte("source evidence"), 0600); err != nil {
			t.Fatal(err)
		}
		return s, f
	}

	t.Run("vanilla launch stamp hides software-workflow tools", func(t *testing.T) {
		s, _ := build(t, true)
		if got := s.workflowMode().ID; got != wsflowmode.ModeVanilla {
			t.Fatalf("workflowMode = %q, want the vanilla launch stamp", got)
		}
		if s.routerTool("git.status") || s.routerTool("tickets.query") {
			t.Fatal("routerTool admitted a hidden tool under vanilla")
		}
		if !s.routerTool("fs.read") {
			t.Fatal("routerTool dropped a kept tool under vanilla")
		}
		if names := sortedCatalogNames(listToolNames(t, s)); !slices.Equal(names, kept) {
			t.Fatalf("vanilla discovery = %v, want %v", names, kept)
		}
		if text, failed := rigStudioCallTool(t, s, "fs.read", map[string]any{"path": "evidence.txt"}); failed || !strings.Contains(text, "source evidence") {
			t.Fatalf("kept fs.read under vanilla: %s (failed=%v)", text, failed)
		}
		for _, name := range hidden {
			if text, failed := rigStudioCallTool(t, s, name, map[string]any{}); !failed || !strings.Contains(text, "unavailable in vanilla mode") {
				t.Errorf("vanilla %s call = %q failed=%v, want mode refusal", name, text, failed)
			}
			raw, err := json.Marshal(map[string]any{"name": name, "arguments": map[string]any{}})
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []dispatchOptions{{preflight: true, doInner: true}, {doInner: true}, {callInner: true}} {
				resp := s.callToolInternal(context.Background(), request{ID: json.RawMessage("1"), Params: raw}, opts)
				if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "unavailable in vanilla mode") {
					t.Errorf("vanilla inner %s escaped the mode gate: %v", name, resp)
				}
			}
		}
	})

	t.Run("legacy wsflow keeps the router surface", func(t *testing.T) {
		s, _ := build(t, false)
		if got := s.workflowMode().ID; got != wsflowmode.ModeWSFlow {
			t.Fatalf("workflowMode = %q, want legacy wsflow baseline", got)
		}
		names := sortedCatalogNames(listToolNames(t, s))
		for _, name := range append(slices.Clone(hidden), kept...) {
			if !slices.Contains(names, name) {
				t.Fatalf("legacy discovery %v lost %s", names, name)
			}
		}
		if !s.routerTool("git.status") || !s.routerTool("tickets.query") {
			t.Fatal("routerTool dropped a legacy tool under wsflow")
		}
		if text, failed := rigStudioCallTool(t, s, "git.status", map[string]any{}); failed {
			t.Fatalf("legacy git.status: %s", text)
		}
	})
}
