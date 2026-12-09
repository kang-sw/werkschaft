package mcp

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Exercise the actual inline renderer and runner composition together: a second
// credential header or backend-local delegation sentence must not reach a child.
func TestHostedWorkerPlaybookPromptHasOneCredentialAndSpawnSteer(t *testing.T) {
	for _, backend := range []string{wsagent.BackendClaude, wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendWerk} {
		for _, mailbox := range []bool{true, false} {
			name := backend + "/mailbox"
			mailboxMeta := ""
			if !mailbox {
				name = backend + "/no-mailbox"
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
					"prompt-probe/prompt-probe.md": "---\nkind: render\nrole: worker\ndelegates: true\ntier: small\ntier-role: prompt-probe\n" + mailboxMeta + "---\nWorker task.\n",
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
					"Use ws `agent.spawn_playbook` for bundled playbooks when current tool discovery advertises it.",
					"you are already authenticated, so do not mint, log in, or escalate credentials",
				} {
					if count := strings.Count(text, once); count != 1 {
						t.Errorf("%q count = %d, want 1:\n%s", once, count, text)
					}
				}
				wantMailbox := 0
				if mailbox {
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
