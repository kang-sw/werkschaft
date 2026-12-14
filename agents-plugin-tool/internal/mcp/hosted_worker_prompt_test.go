package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Exercise the actual inline renderer and runner composition together: a second
// credential header or backend-local delegation sentence must not reach a child.
func TestHostedWorkerPlaybookPromptHasOneCredentialAndSpawnSteer(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendWerk} {
		for _, scenario := range []struct {
			name               string
			delegates, mailbox bool
		}{
			{"interactive", true, true}, {"no-mailbox", true, false}, {"explore", false, false}, {"ops-runner", false, true},
		} {
			mailbox := scenario.mailbox
			name := backend + "/" + scenario.name
			mailboxMeta := ""
			if !mailbox {
				name = backend + "/" + scenario.name
				mailboxMeta = "mailbox: false\n"
			}
			t.Run(name, func(t *testing.T) {
				work := &routeBackend{}
				var f *dynamicRouterSpawnFixture
				f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
					reg := wsagent.BuiltinBackendRegistrations()[backend]
					reg.Backend, reg.WorkerHTTPMCP, reg.ExecCutover = work, false, nil
					// The fake backend captures StartSpec through an external process;
					// prompt composition still uses the real backend profile/catalog.
					reg.ProcessKind = wsagent.ProcessExternal
					opts.Backends[backend] = reg
					opts.Keys = NewAgentKeyStore()
					opts.TierRoles = func() ([]wsconfig.TierRole, error) {
						return []wsconfig.TierRole{{Name: "prompt-probe", Parent: "implement:*", Size: "small"}}, nil
					}
					opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
						return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
					}
				})
				useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
					"prompt-probe/prompt-probe.md": "---\nkind: render\nrole: worker\ndelegates: " + fmt.Sprint(scenario.delegates) + "\ntier: small\ntier-role: prompt-probe\n" + mailboxMeta + "---\nWorker task.\n",
				}))
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.cfg, "small", "", "prompt-probe-model", backend, ""); err != nil {
					t.Fatal(err)
				}
				resolver := f.server.sessionResolver(f.key, builtinConfigDefaults())
				route, err := json.Marshal(map[string]any{"nodes": map[string]any{"implement": map[string]string{"*": backend + ".*"}}})
				if err != nil {
					t.Fatal(err)
				}
				if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, route, wsconfig.ScopeProject); err != nil {
					t.Fatal(err)
				}
				raw := callToolWithKey(t, f.server, 2, f.key, spawnPlaybookTool, map[string]any{
					"playbook": "prompt-probe", "prompt": "work", "format": "json",
				})
				var result wsagent.AgentSpawnResult
				if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Address == "" {
					t.Fatalf("spawn response: %s (%v)", raw, err)
				}
				spec, _ := work.waitStart(t, 0)
				rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(result.Address, "id:"))
				if !ok || rec.Backend != backend {
					t.Fatalf("worker backend = %q, found=%v, want %s", rec.Backend, ok, backend)
				}
				body, err := os.ReadFile(spec.Instructions)
				if err != nil {
					t.Fatal(err)
				}
				text := string(body)
				for _, once := range []string{
					rec.WSKey,
					"you are already authenticated, so do not mint, log in, or escalate credentials",
				} {
					if count := strings.Count(text, once); count != 1 {
						t.Errorf("%q count = %d, want 1:\n%s", once, count, text)
					}
				}
				wantSpawn := 0
				if scenario.delegates {
					wantSpawn = 1
				}
				if got := strings.Count(text, "Use ws `agent.spawn_playbook` for bundled playbooks"); got != wantSpawn {
					t.Errorf("spawn steer count=%d, want %d: %s", got, wantSpawn, text)
				}
				for _, tool := range []string{"agent.spawn", "agent.spawn_playbook", "agent.spawn_batch"} {
					if slices.Contains(spec.Profile.WSTools, tool) != scenario.delegates {
						t.Errorf("%s presence mismatches delegates=%v", tool, scenario.delegates)
					}
				}
				if strings.Contains(text, "mailbox.send to the returned agent address") && !mailbox {
					t.Error("delegation tip leaked mailbox")
				}
				wantCodeMode := 0
				if mailbox {
					wantCodeMode = 1
				}
				if count := strings.Count(text, "In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool."); count != wantCodeMode {
					t.Errorf("Code Mode mailbox guidance count = %d, want %d:\n%s", count, wantCodeMode, text)
				}
				wantMailbox := 0
				if mailbox && scenario.delegates {
					wantMailbox = 1
				}
				if count := strings.Count(text, "Continue a hosted child with ws `mailbox.send`."); count != wantMailbox {
					t.Errorf("child mailbox guidance count = %d, want %d:\n%s", count, wantMailbox, text)
				}
				for _, removed := range []string{"**Your ws session_key:", "For child work", "and communicate through mailbox.send"} {
					if strings.Contains(text, removed) {
						t.Errorf("worker retained %q:\n%s", removed, text)
					}
				}
			})
		}
	}
}

func TestHostedWorkerPlaybookRenderedDelegateHasOnlySpawnKey(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) { opts.Keys = NewAgentKeyStore() })
	rendered := callToolWithKey(t, f.server, 2, f.key, "playbook.render", map[string]any{"name": "delegate-implementer:small"})
	path, _, _ := strings.Cut(rendered, "\n")
	prompt, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("render: %s (%v)", rendered, err)
	}
	if strings.Contains(string(prompt), "**Your ws session_key:") {
		t.Fatalf("render minted conflicting key:\n%s", prompt)
	}
	raw := callToolWithKey(t, f.server, 3, f.key, "agent.spawn", map[string]any{
		"system_prompt_path": path, "tier": "small", "authority": "read-only", "prompt": "inspect", "format": "json",
	})
	var result wsagent.AgentSpawnResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Address == "" {
		t.Fatalf("spawn: %s (%v)", raw, err)
	}
	spec, _ := f.claudeWork.waitStart(t, 0)
	body, err := os.ReadFile(spec.Instructions)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := f.runner.RecordByReplyID(strings.TrimPrefix(result.Address, "id:"))
	if !ok || strings.Count(string(body), rec.WSKey) != 1 || strings.Count(string(body), "Your ws session key is") != 1 || strings.Contains(string(body), "**Your ws session_key:") {
		t.Fatalf("expected exactly one authoritative spawn key:\n%s", body)
	}
}

func TestHostedWorkerPlaybookNonTopLevelImplementerDoesNotReservePlan(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	s := newTestServerWithHarness(t, wsagent.BackendClaude)
	t.Cleanup(s.Close)
	parent, err := s.sessions.mint(s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.sessions.mint(s.root, roleLead, parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, stem := range []string{"delegate-implementer", "prose-writer"} {
		pb, err := s.renderAgentPlaybook(wsagent.AgentCaller{PolicyKey: worker, Root: s.root, Config: isolatedPlaybookConfigOptions(t)},
			wsagent.AgentPlaybookRef{Stem: stem, Size: "small"}, func(string) (string, error) { return wsagent.BackendClaude, nil })
		if err != nil {
			t.Fatalf("non-top-level %s render: %v", stem, err)
		}
		if text := pb.Bind("spawn-key"); strings.Contains(text, "\nplan-path:") || strings.Contains(text, "**Your ws session_key:") {
			t.Fatalf("unexpected reservation/credential: %s", text)
		}
	}
}

func TestHostedWorkerPlaybookShippedLeafMarkers(t *testing.T) {
	f := newDynamicRouterSpawnFixture(t)
	rsrc, err := f.server.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		stem    string
		mailbox bool
	}{{"explore", false}, {"ops-runner", true}} {
		text, _, err := renderPlaybookBodyForCaller(f.server, f.key, "", rsrc, tc.stem, nil, f.cfg, "", "", "", nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, wsagent.PlaybookNoDelegatesMarker) || strings.Contains(text, wsagent.PlaybookNoMailboxMarker) == tc.mailbox {
			t.Fatalf("%s markers mismatch: %s", tc.stem, text)
		}
	}
}
