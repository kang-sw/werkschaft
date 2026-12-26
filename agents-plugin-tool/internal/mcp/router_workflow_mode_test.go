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
// vanilla, direct and inner calls refuse with the mode message, the plain
// explorer's Lead hand-off survives vanilla for launch allowlist, discovery
// and call, and the legacy wsflow connection keeps the full router surface.
// The allowlist is the production launch list, which (unlike the code-mode
// routerReadTools fixture) names the hand-off.
func TestWorkflowModeRouterExploreDiscoveryAndCall(t *testing.T) {
	hidden := []string{"tickets.query", "git.status", "git.diff", "git.log"}
	kept := []string{"code.symbols", "fs.glob", "fs.grep", "fs.list", "fs.read", wsagent.RouterEscalateTool, "transcript.read", "transcript.search"}
	sent := wsagent.RouterEscalationResult{Escalated: true, Status: wsagent.RouterEscalationSent, DeliveryID: "20261225T120000.000000000Z-0123abcd"}

	build := func(t *testing.T, vanilla bool) (*Server, *routerEscalateSpy) {
		t.Helper()
		f := newHostedKeyFixture(t)
		b := newRouterEscalateSpy(f)
		b.result = sent
		env := map[string]string{
			wsagent.EnvAgentSessionKey: f.child, wsagent.EnvAllowedTools: routerReadTools + "," + wsagent.RouterEscalateTool,
			wsagent.EnvPermissionLevel: string(wsagent.PermissionReadOnly), wsagent.EnvNoDashboard: "1",
		}
		if vanilla {
			env[wsagent.EnvWorkflowMode] = string(wsflowmode.ModeVanilla)
		}
		h := wsdashboard.ProxyHello{Conversation: wsmailbox.ReplyID(f.child), Harness: wsagent.BackendClaude, ExecCutover: wsagent.BackendClaude, RouterExplore: true, Env: env}
		s := routerEscalateServer(t, f, b, b.routerTestBinding, h)
		if err := os.WriteFile(filepath.Join(f.root, "evidence.txt"), []byte("source evidence"), 0600); err != nil {
			t.Fatal(err)
		}
		return s, b
	}
	escalates := func(t *testing.T, s *Server, b *routerEscalateSpy) {
		t.Helper()
		if !s.routerTool(wsagent.RouterEscalateTool) {
			t.Fatal("routerTool dropped the hand-off")
		}
		if got := callRouterEscalate(t, s, map[string]any{"summary": "edit"}); got != sent {
			t.Fatalf("hand-off = %+v", got)
		}
		if len(b.calls) != 1 || b.calls[0] != (routerEscalateCall{wsmailbox.ReplyID(b.childKey), b.childKey, "", "edit"}) {
			t.Fatalf("binding calls = %+v", b.calls)
		}
	}

	t.Run("vanilla launch stamp hides software-workflow tools", func(t *testing.T) {
		s, b := build(t, true)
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
		escalates(t, s, b)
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
		s, b := build(t, false)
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
		escalates(t, s, b)
	})
}
