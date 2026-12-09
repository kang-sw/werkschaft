package wsagent

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPlaybookMailboxProfileAndInstructions(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk} {
		for _, disabled := range []bool{false, true} {
			name := backend + "/interactive"
			system := "Worker instructions."
			if disabled {
				name = backend + "/one-turn"
				system = PlaybookNoMailboxMarker + "\n" + system
			}
			t.Run(name, func(t *testing.T) {
				original := builtinProfile(t, AgentWorkerProfile(backend))
				before := slices.Clone(original.WSTools)
				profile := playbookProfile(original, system)
				if !slices.Equal(original.WSTools, before) {
					t.Fatal("filter mutated the shared worker profile")
				}
				for _, tool := range before {
					want := !disabled || !strings.HasPrefix(tool, "mailbox.")
					if slices.Contains(profile.WSTools, tool) != want {
						t.Errorf("profile tool %s: want present=%v", tool, want)
					}
				}
				rec := Record{Root: t.TempDir(), WSKey: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}}
				path, err := composeInstructions(t.TempDir(), rec, profile, system, "", "Never use native subagents. "+hostedSpawnSteer)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				body := string(raw)
				for _, hint := range []string{"mailbox.send", "mailbox address"} {
					if strings.Contains(body, hint) == disabled {
						t.Errorf("instructions hint %q: disabled=%v, body=%s", hint, disabled, body)
					}
				}
				if !strings.Contains(body, "Your ws session key is `child`") || !strings.Contains(body, "Never use native subagents.") {
					t.Fatalf("unrelated instructions lost: %s", body)
				}
				spec := StartSpec{Root: rec.Root, Profile: profile, PermissionLevel: PermissionReadOnly,
					WSMCP: &MCPCommand{Command: "/bin/ws-mcp"}, MCPSession: &MCPSession{URL: "http://127.0.0.1:9999/mcp/session"}}
				if backend == BackendCodex {
					ws := codexThreadConfig(spec)["mcp_servers"].(map[string]any)["ws"].(map[string]any)
					tools := ws["tools"].(map[string]any)
					for _, tool := range ChildSafeWSTools {
						if _, ok := tools[tool]; ok != (!disabled || !strings.HasPrefix(tool, "mailbox.")) {
							t.Errorf("Codex tool approval %s: present=%v", tool, ok)
						}
					}
				} else if backend == BackendClaude {
					args, err := claudeArgs(spec)
					if err != nil {
						t.Fatal(err)
					}
					allowed := args[slices.Index(args, "--allowedTools")+1:]
					for _, tool := range ChildSafeWSTools {
						if slices.Contains(allowed, claudeMCPToolName(ReservedMCPServer, tool)) != (!disabled || !strings.HasPrefix(tool, "mailbox.")) {
							t.Errorf("Claude tool approval %s mismatches opt-out", tool)
						}
					}
				}
			})
		}
	}
}

func TestPlaybookNoDelegatesProfileAndPrompt(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy, BackendWerk} {
		t.Run(backend, func(t *testing.T) {
			original := builtinProfile(t, AgentWorkerProfile(backend))
			before := slices.Clone(original.WSTools)
			profile := playbookProfile(original, PlaybookNoDelegatesMarker+"\nleaf")
			if !slices.Equal(original.WSTools, before) {
				t.Fatal("shared profile mutated")
			}
			for _, tool := range before {
				spawn := tool == "agent.spawn" || tool == AgentSpawnPlaybookTool || tool == "agent.spawn_batch"
				if slices.Contains(profile.WSTools, tool) == spawn {
					t.Errorf("%s presence wrong", tool)
				}
			}
			rec := Record{Root: t.TempDir(), WSKey: "child", Parent: &ParentRef{ReplyID: "parent", Kind: ParentLead}}
			system := PlaybookNoDelegatesMarker + "\nleaf"
			path, err := composeInstructions(t.TempDir(), rec, profile, system, "", "Never use the native tool. "+hostedSpawnSteer)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			if strings.Contains(text, "Use ws") || strings.Contains(text, "Continue a hosted child") || !strings.Contains(text, "Never use the native tool.") {
				t.Fatal(text)
			}
			for _, want := range []string{"automatically", "only for mid-turn updates", "never to duplicate or replace your final report", hostedAsyncWaitGuidance} {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q: %s", want, text)
				}
			}
		})
	}
}

func TestHostedAsyncWaitGuidanceDeduplicatesWrappedProtocol(t *testing.T) {
	system := strings.ReplaceAll(hostedAsyncWaitGuidance, " job or child", " job or\nchild")
	rec := Record{Parent: &ParentRef{ReplyID: "parent"}}
	path, err := composeInstructions(t.TempDir(), rec, Profile{}, system, "", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(strings.Join(strings.Fields(string(raw)), " "), hostedAsyncWaitGuidance) != 1 {
		t.Fatalf("duplicated async guidance: %s", raw)
	}
}
