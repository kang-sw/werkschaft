package wsagent

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPlaybookMailboxProfileAndInstructions(t *testing.T) {
	t.Parallel()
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
				path, err := composeInstructions(t.TempDir(), rec, profile, PermissionWorkdirWrite, system, "", "Never use native subagents. "+hostedSpawnSteer)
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
				if disabled {
					if got := strings.Count(body, wantMailboxCodeModeHint); got != 0 {
						t.Errorf("disabled mailbox Code Mode hint count = %d, want 0:\n%s", got, body)
					}
					for _, absent := range []string{
						"Your direct parent's mailbox address",
						"Unless your playbook defines its own final-output contract",
						"Continue a hosted child",
					} {
						if strings.Contains(body, absent) {
							t.Errorf("disabled mailbox unexpectedly contains %q:\n%s", absent, body)
						}
					}
				} else {
					if got := strings.Count(body, wantMailboxCodeModeHint); got != 1 {
						t.Errorf("enabled mailbox Code Mode hint count = %d, want 1:\n%s", got, body)
					}
					if !strings.Contains(body, "while continuing work. "+wantMailboxCodeModeHint) {
						t.Errorf("enabled mailbox missing Code Mode hint adjacent to parent report:\n%s", body)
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
	t.Parallel()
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
			path, err := composeInstructions(t.TempDir(), rec, profile, PermissionReadOnly, system, "", "Never use the native tool. "+hostedSpawnSteer)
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
			if got := strings.Count(text, wantMailboxCodeModeHint); got != 1 {
				t.Errorf("no-delegates child Code Mode hint count = %d, want 1:\n%s", got, text)
			}
			if !strings.Contains(text, "while continuing work. "+wantMailboxCodeModeHint) {
				t.Errorf("no-delegates child missing Code Mode hint adjacent to parent report:\n%s", text)
			}
			for _, want := range []string{"Unless your playbook defines its own final-output contract", "with `mailbox.send` first", "one-line final output that starts with that status", hostedAsyncWaitGuidance} {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q: %s", want, text)
				}
			}
		})
	}
}

func TestHostedAsyncWaitGuidanceDeduplicatesWrappedProtocol(t *testing.T) {
	t.Parallel()
	system := strings.ReplaceAll(hostedAsyncWaitGuidance, " job or child", " job or\nchild")
	rec := Record{Parent: &ParentRef{ReplyID: "parent"}}
	path, err := composeInstructions(t.TempDir(), rec, Profile{}, PermissionReadOnly, system, "", "")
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

func TestComposeInstructionsSpawnSteerByPermissionLevel(t *testing.T) {
	t.Parallel()
	rec := Record{Root: t.TempDir(), WSKey: "child", Parent: &ParentRef{ReplyID: "parent", Kind: ParentLead}}
	baseSteer := "Never use the native `Agent` tool. " + hostedSpawnSteer

	cases := []struct {
		name              string
		tools             []string
		level             PermissionLevel
		wantCodeModeCount int
		wantAll           []string
		wantNoAny         []string
	}{
		{
			name:              "read-only with delegates keeps spawn_playbook and mailbox, omits agent.spawn",
			tools:             AgentWSTools,
			level:             PermissionReadOnly,
			wantCodeModeCount: 1,
			wantAll: []string{
				"while continuing work. " + wantMailboxCodeModeHint,
				"Never use the native `Agent` tool. " + wantChildReadOnlySpawnSteer,
			},
			wantNoAny: []string{
				"Use ws `agent.spawn`",
				"explicit render path",
			},
		},
		{
			name:              "read-only with delegates and no mailbox omits both agent.spawn and mailbox steer",
			tools:             []string{AgentSpawnPlaybookTool, "agent.spawn"},
			level:             PermissionReadOnly,
			wantCodeModeCount: 0,
			wantAll: []string{
				"Never use the native `Agent` tool. " + hostedSpawnPlaybookSteer,
			},
			wantNoAny: []string{
				"Use ws `agent.spawn`",
				"explicit render path",
				"Your direct parent's mailbox address",
				"Unless your playbook defines its own final-output contract",
				"Continue a hosted child",
				wantMailboxCodeModeHint,
			},
		},
		{
			name:              "read-only with agent.spawn only strips entire spawn steer",
			tools:             []string{"agent.spawn", "mailbox.send"},
			level:             PermissionReadOnly,
			wantCodeModeCount: 1,
			wantAll: []string{
				"while continuing work. " + wantMailboxCodeModeHint,
				"Never use the native `Agent` tool.",
			},
			wantNoAny: []string{
				"agent.spawn_playbook",
				"Use ws `agent.spawn`",
				"Continue a hosted child",
			},
		},
		{
			name:              "workdir-write with delegates keeps full spawn steer",
			tools:             AgentWSTools,
			level:             PermissionWorkdirWrite,
			wantCodeModeCount: 1,
			wantAll: []string{
				"while continuing work. " + wantMailboxCodeModeHint,
				"Never use the native `Agent` tool. " + wantChildSpawnSteer,
			},
		},
		{
			name:              "full with delegates keeps full spawn steer",
			tools:             AgentWSTools,
			level:             PermissionFull,
			wantCodeModeCount: 1,
			wantAll: []string{
				"while continuing work. " + wantMailboxCodeModeHint,
				"Never use the native `Agent` tool. " + wantChildSpawnSteer,
			},
		},
		{
			name:              "workdir-write with agent.spawn only keeps raw spawn steer and omits spawn_playbook",
			tools:             []string{"agent.spawn", "mailbox.send"},
			level:             PermissionWorkdirWrite,
			wantCodeModeCount: 1,
			wantAll: []string{
				"while continuing work. " + wantMailboxCodeModeHint,
				"Never use the native `Agent` tool. Use ws `agent.spawn` for raw prompts and the explicit render path. Continue a hosted child with ws `mailbox.send`.",
			},
			wantNoAny: []string{
				"agent.spawn_playbook",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, err := composeInstructions(t.TempDir(), rec, Profile{WSTools: tc.tools}, tc.level, "Worker prompt.", "", baseSteer)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			if got := strings.Count(text, wantMailboxCodeModeHint); got != tc.wantCodeModeCount {
				t.Errorf("Code Mode hint count = %d, want %d:\n%s", got, tc.wantCodeModeCount, text)
			}
			for _, want := range tc.wantAll {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in:\n%s", want, text)
				}
			}
			for _, absent := range tc.wantNoAny {
				if strings.Contains(text, absent) {
					t.Errorf("unexpected %q in:\n%s", absent, text)
				}
			}
		})
	}
}
