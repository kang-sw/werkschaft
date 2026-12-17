package mcp

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// hostedWorkerRenderFixture has the daemon's backend registry and caller
// record, but no lead runner handle: agent tools use the worker token path.
func hostedWorkerRenderFixture(t *testing.T, backend string) (*piRecordFixture, string) {
	t.Helper()
	f := newPiRecordFixture(t)
	key, err := NewAgentKeyStore().Mint(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.record(t, key, wsagent.Record{
		Backend: backend, Profile: wsagent.AgentWorkerProfile(backend),
		Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: f.s.mailboxReplyID(f.leadKey)},
	})
	t.Setenv(envHostedSession, "")
	t.Setenv(envHostedSessionKey, "")
	t.Setenv(wsagent.EnvAgentSessionKey, key)
	// Setup's login resolved a descriptor before the worker identity existed.
	// Its connection starts after the runner has installed that identity.
	f.s = NewServer(f.root, "test")
	t.Cleanup(f.s.Close)
	f.s.recordReader = f.records
	f.s.agentBackendSource = wsagent.NewRunner(wsagent.Options{Backends: wsagent.BuiltinBackendRegistrations()})
	return f, key
}

func recommendedMetadata(lines []string) string {
	var fields []string
	for _, line := range lines {
		if strings.HasPrefix(line, "recommended-") {
			fields = append(fields, line)
		}
	}
	return strings.Join(fields, "\n")
}

func setRenderTier(t *testing.T, s *Server, harness, size, model, effort string) {
	t.Helper()
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(s.configOptions(), size, "", model, harness, effort); err != nil {
		t.Fatal(err)
	}
}

func TestPlaybookRenderHostedWorkerTierRouting(t *testing.T) {
	for _, backend := range []string{wsagent.BackendAgy, wsagent.BackendCodex, wsagent.BackendClaude, wsagent.BackendWerk, wsagent.BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			f, key := hostedWorkerRenderFixture(t, backend)
			setRouting(t, f.s, `{"nodes":{"implement":{"*":"codex.*"}}}`)
			for _, size := range []string{"large", "medium"} {
				setRenderTier(t, f.s, "codex", size, "codex-"+size, "xhigh")
				lines := renderResponse(t, f.s, key, "delegate-implementer", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":%q}}}`, backend), map[string]any{"tier_override": size})
				want := "recommended-tier: codex." + size + "\nrecommended-model: codex-" + size + "\nrecommended-reasoning-effort: xhigh"
				if got := recommendedMetadata(lines); got != want {
					t.Fatalf("%s worker metadata = %q, want %q", size, got, want)
				}
				assertNoPlans(t, f.root)
			}
			if daemon, err := f.s.callerDaemonAgents(key); err != nil || !daemon {
				t.Fatalf("hosted worker delegates = %v, %v", daemon, err)
			}
			// The worker's own dispatch instructions use the same delegation
			// surface as its routed tier, including exploration and continuation.
			assertDaemonAgentBody(t, renderedBody(t, f.s, key, "ticket-worker-elevated"))
		})
	}
}

func TestPlaybookRenderAgyWorkerAndLeadRecommendSameRoute(t *testing.T) {
	workerMetadata := map[string]string{}
	t.Run("worker", func(t *testing.T) {
		f, key := hostedWorkerRenderFixture(t, wsagent.BackendAgy)
		setRouting(t, f.s, `{"nodes":{"implement":{"*":"codex.*"}}}`)
		for _, size := range []string{"large", "medium"} {
			setRenderTier(t, f.s, "codex", size, "codex-"+size, "high")
			lines := renderLines(t, callToolOnce(t, f.s, 1, "playbook.render", map[string]any{"name": "delegate-implementer", "session_key": key, "tier_override": size}))
			workerMetadata[size] = recommendedMetadata(lines)
		}
	})
	t.Run("lead", func(t *testing.T) {
		lead, lf := hostedBackendConnection(t, wsagent.BackendAgy, wsagent.BuiltinBackendRegistrations())
		// As on the worker connection, resolve registry metadata without
		// probing installed harness executables on the test machine.
		lead.agentBackendSource = lead.agents.(AgentBackendRegistry)
		lead.agents = nil
		t.Setenv(wsagent.EnvPiToken, "test-token")
		t.Setenv(wsagent.EnvPiEndpoint, "http://127.0.0.1:1")
		setRouting(t, lead, `{"nodes":{"implement":{"*":"codex.*"}}}`)
		for _, size := range []string{"large", "medium"} {
			setRenderTier(t, lead, "codex", size, "codex-"+size, "high")
			lines := renderLines(t, callToolOnce(t, lead, 1, "playbook.render", map[string]any{"name": "delegate-implementer", "session_key": lf.hosted, "tier_override": size}))
			if got, want := workerMetadata[size], recommendedMetadata(lines); got != want || !strings.Contains(got, "recommended-tier: codex."+size) {
				t.Fatalf("%s worker metadata = %q, lead = %q", size, got, want)
			}
		}
	})
}

func TestPlaybookRenderHostedWorkerHarnessContext(t *testing.T) {
	for _, tc := range []struct{ name, routing, tier, model string }{
		{"fallthrough", `{}`, "medium", "agy-medium"},
		{"caller", `{"nodes":{"implement":{"*":"@caller.*"}}}`, "agy.medium", "agy-medium"},
		{"lead", `{"nodes":{"implement":{"*":"@lead.*"}}}`, "claude.medium", "claude-medium"},
		{"bundle", `{"nodes":{"implement":{"*":"implement-model"}},"bundles":{"implement-model":{"harness":"codex","model":"codex-bundle","effort":"high"}}}`, "delegate-implementer:medium", "codex-bundle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, key := hostedWorkerRenderFixture(t, wsagent.BackendAgy)
			setRenderTier(t, f.s, "agy", "medium", "agy-medium", "high")
			setRenderTier(t, f.s, "claude", "medium", "claude-medium", "high")
			setRouting(t, f.s, tc.routing)
			f.s.callerBinding = tierRootBinding{replyID: f.s.mailboxReplyID(key)}
			// Before initialize, the hosted descriptor supplies the worker's
			// harness. Binding metadata must use that same fallback.
			if f.s.currentHarness() != "" || f.s.playbookHarness() != "agy" {
				t.Fatal("fixture must select agy from its hosted descriptor")
			}
			lines := renderLines(t, callToolOnce(t, f.s, 1, "playbook.render", map[string]any{"name": "delegate-implementer", "session_key": key, "tier_override": "medium"}))
			want := "recommended-tier: " + tc.tier + "\nrecommended-model: " + tc.model + "\nrecommended-reasoning-effort: high"
			if got := recommendedMetadata(lines); got != want {
				t.Fatalf("worker metadata = %q, want %q", got, want)
			}
		})
	}
}

func TestPlaybookRenderHostedWorkerHarnessFallthrough(t *testing.T) {
	for _, tc := range []struct{ backend, tier string }{
		{wsagent.BackendAgy, "medium"},
		{wsagent.BackendCodex, "medium"},
		{wsagent.BackendClaude, "medium"},
		{wsagent.BackendWerk, "werk.medium"},
		{wsagent.BackendPiRPC, "pi-rpc.medium"},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			f, key := hostedWorkerRenderFixture(t, tc.backend)
			setRenderTier(t, f.s, tc.backend, "medium", tc.backend+"-medium", "high")
			setRouting(t, f.s, `{}`)
			if got := f.s.playbookHarness(); got != tc.backend {
				t.Fatalf("worker harness = %q, want %q", got, tc.backend)
			}
			lines := renderLines(t, callToolOnce(t, f.s, 1, "playbook.render", map[string]any{"name": "delegate-implementer", "session_key": key, "tier_override": "medium"}))
			want := "recommended-tier: " + tc.tier + "\nrecommended-model: " + tc.backend + "-medium\nrecommended-reasoning-effort: high"
			if got := recommendedMetadata(lines); got != want {
				t.Fatalf("worker metadata = %q, want %q", got, want)
			}
		})
	}
}

func TestPlaybookRenderNonDaemonCallerKeepsNativeBinding(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded-%v", recorded), func(t *testing.T) {
			f, key := hostedWorkerRenderFixture(t, wsagent.BackendCodex)
			if recorded {
				// Even a worker record cannot enable delegation when the
				// connection has no daemon agent tools.
				t.Setenv(wsagent.EnvPiToken, "")
				t.Setenv(wsagent.EnvPiEndpoint, "")
			} else {
				key = f.leadKey // A terminal caller has no daemon launch record.
				t.Setenv(wsagent.EnvAgentSessionKey, "")
			}
			setRenderTier(t, f.s, "codex", "medium", "native-codex", "high")
			setRouting(t, f.s, `{"nodes":{"implement":{"*":"claude.*"}}}`)
			lines := renderResponse(t, f.s, key, "delegate-implementer", codexInitNative, map[string]any{"tier_override": "medium"})
			if got, want := recommendedMetadata(lines), "recommended-tier: medium\nrecommended-model: native-codex\nrecommended-reasoning-effort: high"; got != want {
				t.Fatalf("native metadata = %q, want %q", got, want)
			}
			body := renderedBody(t, f.s, key, "ticket-worker-elevated")
			if !strings.Contains(body, terminologyForHarness("codex", "ws")["SpawnIdiom"]) || strings.Contains(body, piMCPOnlySpawn) {
				t.Fatal("non-daemon caller lost its native wording")
			}
		})
	}
}

func TestPlaybookRenderHostedWorkerRequiresDelegationToolSurface(t *testing.T) {
	f, key := hostedWorkerRenderFixture(t, wsagent.BackendAgy)
	t.Setenv("WS_MCP_ALLOWED_TOOLS", "playbook.render,agent.spawn")
	lines := renderLines(t, callToolOnce(t, f.s, 1, "playbook.render", map[string]any{"name": "ticket-worker-elevated", "session_key": key}))
	body, err := os.ReadFile(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), piMCPOnlySpawn) || !strings.Contains(string(body), piMCPOnlyExplore) {
		t.Fatal("a connection with agent.spawn lost daemon delegation wording when mailbox.send was unavailable")
	}
}
