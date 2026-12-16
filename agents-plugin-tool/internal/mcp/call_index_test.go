package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// leadOnlyUserCommands is a user command host whose every conversation is an
// open lead: it makes a fixture connection list the user command tools, as a
// hosted lead's connection does.
type leadOnlyUserCommands struct{}

func (leadOnlyUserCommands) Commands(string) ([]wsusercmd.Command, error) { return nil, nil }
func (leadOnlyUserCommands) Lead(string) error                            { return nil }
func (leadOnlyUserCommands) Register(string, wsusercmd.Input) (wsusercmd.Command, wsusercmd.Outcome, error) {
	return wsusercmd.Command{}, 0, nil
}
func (leadOnlyUserCommands) Unregister(string, string) error { return nil }

func bindUserCommandsLead(s *Server) {
	s.userCommands = func() UserCommandHost { return leadOnlyUserCommands{} }
}

func TestCallIndexMatchesConnectionDiscovery(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	ordinaryToolInventory(t, s)
	s.version = "dev"
	bindUserCommandsLead(s)
	reg := descriptorRegistrations()[wsagent.BackendAgy]
	render := HostedRender{Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands, ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools}
	t.Cleanup(func() { drainMCPBackground(t) })
	rendered, err := RenderLeadManual(os.Environ(), f.root, render, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	live := toolText(t, callToolOnce(t, s, 1, "workflow_manual", map[string]any{}))
	names := toolText(t, callToolOnce(t, s, 1, "call", map[string]any{}))
	for source, manual := range map[string]string{"daemon prompt": rendered, "connection manual": live} {
		_, index, ok := strings.Cut(manual, "## Callable ws tools\n\n")
		if !ok {
			t.Fatalf("%s has no fallback index", source)
		}
		lines, guidance, ok := strings.Cut(index, "\n\n")
		if !ok || !strings.Contains(guidance, "[direct] tools are listed directly; all others use `call(tool, arguments)`.") {
			t.Fatalf("%s lacks the fallback guidance: %s", source, index)
		}
		var indexed []string
		for _, line := range strings.Split(lines, "\n") {
			name, description, ok := strings.Cut(line, " - ")
			if !ok || description == "" {
				t.Fatalf("%s malformed index entry: %q", source, line)
			}
			direct := strings.HasSuffix(name, " [direct]")
			name = strings.TrimSuffix(name, " [direct]")
			if direct != (name == "doc" || name == "call" || name == "todo_list" || name == "workflow_manual") {
				t.Fatalf("%s: wrong direct marker on %s", source, name)
			}
			// Fallback callers see only the first sentence.
			switch name {
			case "todo_check":
				for _, status := range []string{"pending", "wip", "done", "defer"} {
					if !strings.Contains(description, status) {
						t.Fatalf("%s: todo_check missing %s in %q", source, status, description)
					}
				}
			case "route_resolve_implement":
				if !strings.Contains(description, "Only the ticket-worker playbook") || !strings.Contains(description, "replace the todo checklist") {
					t.Fatalf("%s: routing restriction or side effect missing in %q", source, description)
				}
			case "config_list":
				if !strings.Contains(description, "tuning-knob catalog") {
					t.Fatalf("%s: config catalog missing in %q", source, description)
				}
			}
			indexed = append(indexed, name)
		}
		if got := strings.Join(indexed, "\n"); got != names {
			t.Fatalf("%s index = %s\ncall list = %s", source, got, names)
		}
		if !strings.Contains(lines, "runtime_read - Return ws-mcp runtime metadata for compatibility checks.\n") ||
			!strings.Contains(lines, "call [direct] - Call a ws tool by name when it is missing from the client's tool list.\n") ||
			strings.Contains(lines, "No tool: list names.") {
			t.Fatalf("%s must use advertised names and first sentences: %s", source, lines)
		}
	}
}

func TestCallIndexOnlyWithDescriptorFlag(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	ordinaryToolInventory(t, NewServer("", "test"))
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, harness := range []string{"", "claude", "codex", "pi", "agy"} {
		t.Cleanup(func() { drainMCPBackground(t) })
		text, err := RenderLeadManual(os.Environ(), root, HostedRender{Harness: harness}, key)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "## Callable ws tools") || strings.Contains(text, "`call(tool, arguments)`") {
			t.Fatalf("harness %q without opt-in got a fallback index", harness)
		}
	}
	// The flag, not a harness-name branch, controls the index. The hosted
	// lead render uses lead authority rather than inherited worker restrictions.
	t.Setenv(envAllowedTools, "git.commit,runtime.read")
	t.Setenv(wsagent.EnvPermissionLevel, "read-only")
	env := os.Environ()
	t.Cleanup(func() { drainMCPBackground(t) })
	text, err := RenderLeadManual(env, root, HostedRender{CallFallback: true}, key)
	if err != nil {
		t.Fatal(err)
	}
	_, index, ok := strings.Cut(text, "## Callable ws tools\n\n")
	if !ok || !strings.Contains(index, "\nruntime.read - ") || !strings.Contains(index, "git.commit - ") {
		t.Fatalf("index must reflect the hosted lead descriptor and authority: %s", index)
	}
}

func TestCallIndexMarksCutoverExecToolsDirect(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, descriptorRegistrations())
	ordinaryToolInventory(t, s)
	s.version = "dev"
	bindUserCommandsLead(s)
	hosted := &execjob.Hosted{}
	s.execCutover = wsagent.BackendAgy
	s.exec = func() *execjob.Hosted { return hosted }

	reg := descriptorRegistrations()[wsagent.BackendAgy]
	render := HostedRender{
		Harness:          reg.ManualHarness,
		PlaybookCommands: reg.PlaybookCommands,
		ToolNameScheme:   reg.ToolNameScheme,
		CallFallback:     reg.CallFallback,
		DirectTools:      reg.DirectTools,
		ExecCutover:      wsagent.BackendAgy,
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	rendered, err := RenderLeadManual(os.Environ(), f.root, render, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	live := toolText(t, callToolOnce(t, s, 1, "workflow_manual", map[string]any{}))
	names := toolText(t, callToolOnce(t, s, 1, "call", map[string]any{}))

	aliases := s.connectionDescriptor().aliases
	wantDirect := map[string]bool{"doc": true, "call": true, "todo_list": true, "workflow_manual": true}
	for _, name := range cutoverExecTools {
		wantDirect[aliases.advertised(name)] = true
	}

	for source, manual := range map[string]string{"daemon prompt": rendered, "connection manual": live} {
		_, index, ok := strings.Cut(manual, "## Callable ws tools\n\n")
		if !ok {
			t.Fatalf("%s has no fallback index", source)
		}
		lines, _, ok := strings.Cut(index, "\n\n")
		if !ok {
			t.Fatalf("%s malformed index: %s", source, index)
		}
		var indexed []string
		seenExec := map[string]bool{}
		for _, line := range strings.Split(lines, "\n") {
			name, _, ok := strings.Cut(line, " - ")
			if !ok {
				t.Fatalf("%s malformed index entry: %q", source, line)
			}
			direct := strings.HasSuffix(name, " [direct]")
			name = strings.TrimSuffix(name, " [direct]")
			if direct != wantDirect[name] {
				t.Fatalf("%s: direct=%v on %s, want %v", source, direct, name, wantDirect[name])
			}
			if strings.HasPrefix(name, "exec_") {
				seenExec[name] = true
			}
			indexed = append(indexed, name)
		}
		for _, name := range cutoverExecTools {
			alias := aliases.advertised(name)
			if !seenExec[alias] {
				t.Fatalf("%s missing cutover tool %s", source, alias)
			}
		}
		if got := strings.Join(indexed, "\n"); got != names {
			t.Fatalf("%s index differs from call list:\nindex=%s\ncall=%s", source, got, names)
		}
	}

	// Non-cutover RenderLeadManual omits exec_* tools.
	render.ExecCutover = ""
	t.Cleanup(func() { drainMCPBackground(t) })
	nonCutover, err := RenderLeadManual(os.Environ(), f.root, render, f.hosted)
	if err != nil {
		t.Fatal(err)
	}
	_, ncIndex, ok := strings.Cut(nonCutover, "## Callable ws tools\n\n")
	if !ok {
		t.Fatal("non-cutover render has no fallback index")
	}
	if strings.Contains(ncIndex, "exec_") {
		t.Fatalf("non-cutover render must not include exec_* tools:\n%s", ncIndex)
	}
}

func TestCallIndexMarksCompactDirectOnAgyLead(t *testing.T) {
	regs := wsagent.BuiltinBackendRegistrations()
	reg := regs[wsagent.BackendAgy]
	render := HostedRender{
		Harness:          reg.ManualHarness,
		PlaybookCommands: reg.PlaybookCommands,
		ToolNameScheme:   reg.ToolNameScheme,
		CallFallback:     reg.CallFallback,
		DirectTools:      reg.DirectTools,
	}

	for _, tc := range []struct {
		name string
		mode string
	}{
		{name: "default ws", mode: wsconfig.CompactionModeWS},
		{name: "compaction.lead_mode=native", mode: wsconfig.CompactionModeNative},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := hostedBackendConnection(t, wsagent.BackendAgy, regs)
			ordinaryToolInventory(t, s)
			s.version = "dev"
			s.agentBackendSource = s.agents.(AgentBackendRegistry)
			s.agents = &compactSchemaRunner{
				AgentHost: s.agents,
				state:     wsagent.State{ID: s.conversation, Lead: true, Backend: wsagent.BackendAgy},
				mode:      tc.mode,
			}

			t.Cleanup(func() { drainMCPBackground(t) })
			rendered, err := RenderLeadManual(os.Environ(), f.root, render, f.hosted)
			if err != nil {
				t.Fatal(err)
			}
			live := toolText(t, callToolOnce(t, s, 1, "workflow_manual", map[string]any{}))
			for source, manual := range map[string]string{"daemon prompt": rendered, "connection manual": live} {
				_, index, ok := strings.Cut(manual, "## Callable ws tools\n\n")
				if !ok {
					t.Fatalf("%s has no fallback index", source)
				}
				lines, _, ok := strings.Cut(index, "\n\n")
				if !ok {
					t.Fatalf("%s malformed index: %s", source, index)
				}
				var sawCompactDirect bool
				for _, line := range strings.Split(lines, "\n") {
					if strings.HasPrefix(line, "compact [direct] - ") {
						sawCompactDirect = true
					} else if strings.HasPrefix(line, "compact - ") {
						t.Fatalf("%s listed compact without [direct] marker: %q", source, line)
					}
				}
				if !sawCompactDirect {
					t.Fatalf("%s callable index missing compact [direct]:\n%s", source, lines)
				}
			}
		})
	}
}

// TestHostedRenderLeadManualListsUserCommandTools: the daemon's render of a
// hosted lead's manual lists the user command tools in the callable index (a
// callFallback harness reaches them only through that index) without making
// them direct tools.
func TestHostedRenderLeadManualListsUserCommandTools(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	ordinaryToolInventory(t, NewServer("", "test"))
	root := t.TempDir()
	initGit(t, root)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	text, err := RenderLeadManual(os.Environ(), root, HostedRender{Harness: "agy", CallFallback: true, DirectTools: []string{"agenda.set"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	_, index, ok := strings.Cut(text, "## Callable ws tools\n\n")
	if !ok {
		t.Fatalf("no callable index:\n%.400s", text)
	}
	for _, name := range []string{listUserCommandsTool, registerUserCommandTool, unregisterUserCommandTool} {
		line := ""
		for _, l := range strings.Split(index, "\n") {
			if strings.HasPrefix(l, name+" - ") {
				line = l
			}
		}
		if line == "" {
			t.Fatalf("%s missing from the callable index:\n%s", name, index)
		}
	}
}
