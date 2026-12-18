package mcp

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExploreMailboxEnabledAcrossSpawnPaths(t *testing.T) {
	useResourceFixture(t, shippedRsrcRootForTest())
	for _, tc := range []struct{ mode, playbook string }{
		{"inline", "explore"},
		{"batch", "explore"},
		{"render", "explore"},
		// Ordinary children are controls for the default mailbox policy.
		{"read-only", ""},
		{"any_mail", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) { opts.Keys = NewAgentKeyStore() })
			var address string
			switch tc.mode {
			case "inline":
				address = spawnMailboxChild(t, f, spawnPlaybookTool, map[string]any{"playbook": tc.playbook})
			case "batch", "any_mail":
				item := map[string]any{"playbook": tc.playbook, "prompt": "Investigate"}
				args := map[string]any{"collect": true}
				if tc.mode == "any_mail" {
					item = batchObject("Interactive question")
					args["mode"] = "any_mail"
				}
				args["agents"] = []any{item}
				res := batchToolResult(t, f.server, f.key, args)
				if len(res.Results) != 1 || !res.Results[0].OK {
					t.Fatalf("batch: %+v", res)
				}
				address = res.Results[0].Address
			case "render", "read-only":
				args := map[string]any{"tier": "small", "authority": "read-only"}
				if tc.mode == "render" {
					rendered := callToolWithKey(t, f.server, 2, f.key, "playbook.render", map[string]any{"name": tc.playbook})
					path, _, _ := strings.Cut(rendered, "\n")
					args["system_prompt_path"] = path
				}
				address = spawnMailboxChild(t, f, "agent.spawn", args)
			}
			spec, _, body := mailboxChildStart(t, f, address, tc.playbook)
			if strings.Contains(body, wsagent.PlaybookNoMailboxMarker) {
				t.Error("unexpected mailbox opt-out")
			}
			if tc.playbook == "explore" && !strings.Contains(body, wsagent.PlaybookNoDelegatesMarker) {
				t.Error("explore lost its delegation restriction")
			}
			// The playbook itself mentions mailbox.send. Check runner guidance separately.
			for _, want := range []string{
				"Your direct parent's mailbox address is `id:" + f.server.conversation + "`.",
				"report to your parent with `mailbox.send` first, then end your turn with a one-line final output",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("runner instructions missing %q", want)
				}
			}
			worker := mailboxChildServer(t, f, spec)
			if !slices.Contains(strings.Split(spec.WSMCP.Env[wsagent.EnvAllowedTools], ","), "mailbox.send") {
				t.Error("WS_MCP_ALLOWED_TOOLS missing mailbox.send")
			}
			if !listedToolNames(t, worker)["mailbox.send"] {
				t.Error("tools/list missing mailbox.send")
			}
		})
	}
}

func TestIsolatedPlaybooksMailboxOptOut(t *testing.T) {
	useResourceFixture(t, shippedRsrcRootForTest())
	for _, name := range []string{
		"web-research", "fresh-reader-audit", "fresh-read-doc-auditor",
		"whiteboard-explore", "whiteboard-executor",
	} {
		t.Run(name, func(t *testing.T) {
			f := newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) { opts.Keys = NewAgentKeyStore() })
			var address string
			switch name {
			case whiteboardExplorePlaybook, whiteboardExecutorPlaybook:
				// Board handlers require inline rendering and then replace the tool list.
				// Launch the unwrapped body on a normal worker to isolate marker filtering.
				caller := wsagent.AgentCaller{PolicyKey: f.key, Root: f.root, Config: f.cfg}
				pb, err := f.server.renderInlinePlaybook(caller, wsagent.AgentPlaybookRef{Stem: name},
					func(string) (string, error) { return wsagent.BackendClaude, nil }, name)
				if err != nil {
					t.Fatal(err)
				}
				address = spawnMailboxChild(t, f, "agent.spawn", map[string]any{
					"tier": "small", "authority": "read-only", "system_prompt": pb.Bind(""),
				})
			default:
				address = spawnMailboxChild(t, f, spawnPlaybookTool, map[string]any{"playbook": name})
			}
			spec, rec, body := mailboxChildStart(t, f, address, name)
			if !slices.Contains(strings.Split(body, "\n"), wsagent.PlaybookNoMailboxMarker) {
				t.Error("spawned playbook missing mailbox=false marker")
			}
			for _, hint := range []string{
				"id:" + f.server.conversation, "mailbox address", "mailbox.send", "ws.mailbox_send",
				"Unless your playbook defines its own final-output contract", "Continue a hosted child",
			} {
				if strings.Contains(body, hint) {
					t.Errorf("isolated instructions contain %q", hint)
				}
			}
			if name == "web-research" {
				if !rec.WebResearchOnly || !spec.WebResearchOnly || !strings.Contains(body, wsagent.PlaybookWebResearchOnlyMarker) {
					t.Error("web research lost its sandbox")
				}
				if spec.WSMCP != nil || spec.MCPSession != nil || len(spec.Profile.WSTools) != 0 || len(spec.Profile.MCPServers) != 0 {
					t.Error("web research exposed MCP")
				}
				if strings.Contains(body, rec.WSKey) || strings.Contains(body, "Your ws session key") {
					t.Error("web research exposed a session key")
				}
				return
			}

			worker := mailboxChildServer(t, f, spec)
			for _, tool := range spec.Profile.WSTools {
				if strings.HasPrefix(tool, "mailbox.") {
					t.Errorf("profile contains %s", tool)
				}
			}
			for _, tool := range strings.Split(spec.WSMCP.Env[wsagent.EnvAllowedTools], ",") {
				if strings.HasPrefix(tool, "mailbox.") {
					t.Errorf("WS_MCP_ALLOWED_TOOLS contains %s", tool)
				}
			}
			for tool := range listedToolNames(t, worker) {
				if strings.HasPrefix(tool, "mailbox.") {
					t.Errorf("tools/list contains %s", tool)
				}
			}
			raw := callToolOnce(t, worker, 4, "mailbox.send", map[string]any{"session_key": rec.WSKey, "to": "id:" + f.server.conversation, "content": "forbidden"})
			var res response
			if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Error == nil || res.Error.Code != -32601 || !strings.Contains(res.Error.Message, "tool not available") {
				t.Fatalf("mailbox.send refusal: %s (%v)", raw, err)
			}
		})
	}
}

func spawnMailboxChild(t *testing.T, f *dynamicRouterSpawnFixture, tool string, args map[string]any) string {
	t.Helper()
	args["prompt"], args["format"] = "Investigate", "json"
	raw := callToolWithKey(t, f.server, 3, f.key, tool, args)
	var res wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Address == "" {
		t.Fatalf("%s: %s (%v)", tool, raw, err)
	}
	return res.Address
}

func mailboxChildStart(t *testing.T, f *dynamicRouterSpawnFixture, address, playbook string) (wsagent.StartSpec, wsagent.Record, string) {
	t.Helper()
	rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(address, "id:"))
	if !ok || rec.Parent == nil || rec.Parent.ReplyID != f.server.conversation {
		t.Fatalf("missing child %q or incorrect parent", address)
	}
	if rec.Playbook != playbook {
		t.Fatalf("child playbook = %q, want %q", rec.Playbook, playbook)
	}
	var spec wsagent.StartSpec
	wstestutil.Wait(t, "mailbox child start", func() (bool, string) {
		starts := routeBackendStarts(f.claudeWork)
		if len(starts) == 0 {
			return false, "no worker started"
		}
		spec = starts[0]
		return true, ""
	})
	if spec.PermissionLevel != wsagent.PermissionReadOnly {
		t.Errorf("child authority = %s, want read-only", spec.PermissionLevel)
	}
	body, err := os.ReadFile(spec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	return spec, rec, string(body)
}

func mailboxChildServer(t *testing.T, f *dynamicRouterSpawnFixture, spec wsagent.StartSpec) *Server {
	t.Helper()
	if spec.WSMCP == nil {
		t.Fatal("child missing ws MCP server")
	}
	worker := NewServerWithOptions(ServerOptions{Root: f.root, Env: append(os.Environ(), EnvFromMap(spec.WSMCP.Env)...)})
	t.Cleanup(worker.Close)
	return worker
}
