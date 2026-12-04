package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// shippedAgyRegistrations are the descriptor registrations with the
// daemon's own agy registration over a transport-only backend: no agy
// install is looked up or run.
func shippedAgyRegistrations() map[string]wsagent.BackendRegistration {
	regs := descriptorRegistrations()
	shipped := wsagent.BuiltinBackendRegistrations()[wsagent.BackendAgy]
	shipped.Backend = &lifecycleBackend{}
	regs[wsagent.BackendAgy] = shipped
	return regs
}

func agentTiersJSON(t *testing.T, s *Server, key, tool string) wsagent.AgentTiers {
	t.Helper()
	var tiers wsagent.AgentTiers
	if err := json.Unmarshal([]byte(callToolWithKey(t, s, 2, key, tool, map[string]any{"format": "json"})), &tiers); err != nil {
		t.Fatal(err)
	}
	return tiers
}

// A hosted agy lead's connection is verified on its own agy record: its
// agent.tiers offers the agy bare tiers and lists no agy refusal.
func TestHostedAgyLeadAgentTiersOffersAgyTiers(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, shippedAgyRegistrations())
	if got := s.agentAdmissionBackend(); got != wsagent.BackendAgy {
		t.Fatalf("admission backend = %q, want agy", got)
	}
	tiers := agentTiersJSON(t, s, f.hosted, "agent_tiers")
	if tiers.Harness != wsagent.BackendAgy || len(tiers.Native) != 4 {
		t.Fatalf("harness %q, native %+v", tiers.Harness, tiers.Native)
	}
	if slices.ContainsFunc(tiers.Unavailable, func(e string) bool { return strings.HasPrefix(e, "agy: ") }) {
		t.Fatalf("unavailable = %v", tiers.Unavailable)
	}
}

// Declared harness names still select tiers; admission no longer requires a
// verified AgY backend for supported ACP wrapping.
func TestDeclaredAgyConnectionWithoutAnAgyRecordOffersAgyWorkers(t *testing.T) {
	for _, tc := range []struct {
		name     string
		connect  func(t *testing.T) (*Server, string)
		verified string
	}{
		{"hosted claude lead whose hello declares agy", func(t *testing.T) (*Server, string) {
			s, f := hostedBackendConnection(t, wsagent.BackendClaude, shippedAgyRegistrations())
			s.observeHarness("hello", wsagent.BackendAgy)
			return s, f.hosted
		}, wsagent.BackendClaude},
		{"unhosted connection whose initialize declares agy", func(t *testing.T) (*Server, string) {
			f := newHostedKeyFixture(t)
			s := NewServer(f.root, "test")
			runner := wsagent.NewRunner(wsagent.Options{Backends: shippedAgyRegistrations()})
			s.agents, s.callerBinding = runner, runner
			var out bytes.Buffer
			line := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"clientInfo":{"name":"agy","version":"0"}}}` + "\n"
			if err := s.ServeStdio(context.Background(), strings.NewReader(line), &out); err != nil {
				t.Fatal(err)
			}
			return s, f.hosted
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, key := tc.connect(t)
			if got := s.playbookHarness(); got != wsagent.BackendAgy {
				t.Fatalf("declared harness = %q, want agy", got)
			}
			if got := s.agentAdmissionBackend(); got != tc.verified {
				t.Fatalf("admission backend = %q, want %q", got, tc.verified)
			}
			tiers := agentTiersJSON(t, s, key, "agent.tiers")
			if tiers.Harness != wsagent.BackendAgy || len(tiers.Native) != 4 || slices.ContainsFunc(tiers.Unavailable, func(e string) bool { return strings.HasPrefix(e, "agy:") }) {
				t.Fatalf("harness %q, native %+v, unavailable %v", tiers.Harness, tiers.Native, tiers.Unavailable)
			}
			for _, tier := range []string{"agy.small", "small"} {
				text := callToolWithKey(t, s, 3, key, "agent.spawn", map[string]any{"prompt": "x", "tier": tier, "authority": "read-only"})
				// This descriptor-only fixture has no ws transport. Reaching its
				// ordinary attachment guard proves admission passed; wsagent tests
				// cover successful launches with a configured transport.
				if !strings.Contains(text, "cannot attach ws-mcp") {
					t.Fatalf("agent.spawn %s = %s", tier, text)
				}
			}
		})
	}
}

// Render recommendations and config.resolve_agent can resolve AgY bindings
// from a Claude connection, including the caller fallthrough route.
func TestRoutedBindingAdmitsCrossHarnessAgyWorkers(t *testing.T) {
	const tier = "playbook-explore:small"
	claude, _ := hostedBackendConnection(t, wsagent.BackendClaude, shippedAgyRegistrations())
	opts := claude.configOptions()
	resolver := wsagent.NewTierBindingResolver(opts, claude.agentBackends()...)
	res, _, err := claude.routedBinding(tier, wsagent.BackendAgy, opts, resolver)
	if !res.CallerFallthrough || res.Harness != wsagent.BackendAgy || err != nil {
		t.Fatalf("routed binding = %+v, %v; want the agy fallthrough admitted", res, err)
	}
	if model, _, ok := claude.renderTierBinding(wsagent.BackendAgy, wsagent.BackendAgy, tier, opts); !ok || model == "" {
		t.Fatalf("render binding for cross-harness ACP = %q %v", model, ok)
	}
	if got, err := claude.resolveAgentTier(tier, wsagent.BackendAgy, ""); err != nil {
		t.Fatalf("config.resolve_agent for cross-harness ACP = %+v, %v", got, err)
	}
	// The claude fallthrough is unaffected for the same connection.
	if _, _, ok := claude.renderTierBinding(wsagent.BackendClaude, wsagent.BackendClaude, tier, opts); !ok {
		t.Fatal("a claude fallthrough lost its binding")
	}

	agy, _ := hostedBackendConnection(t, wsagent.BackendAgy, shippedAgyRegistrations())
	if model, _, ok := agy.renderTierBinding(wsagent.BackendAgy, wsagent.BackendAgy, tier, agy.configOptions()); !ok || model == "" {
		t.Fatalf("an agy lead's render binding = %q %v", model, ok)
	}
	if got, err := agy.resolveAgentTier(tier, wsagent.BackendAgy, ""); err != nil || got.Backend != wsagent.BackendAgy {
		t.Fatalf("an agy lead's config.resolve_agent = %+v, %v", got, err)
	}
}

// A missing token binding leaves provenance unknown but permits AgY tiers.
func TestHostedAgyRecordWithoutATokenBindingOffersAgyWorkers(t *testing.T) {
	s, f := hostedBackendConnection(t, wsagent.BackendAgy, shippedAgyRegistrations())
	s.conversation = ""
	if s.hostedSessionKey() != f.hosted {
		t.Fatal("precondition: the variables name the hosted agy lead")
	}
	if got := s.agentAdmissionBackend(); got != "" {
		t.Fatalf("admission backend = %q, want none", got)
	}
	tiers := agentTiersJSON(t, s, f.hosted, "agent.tiers")
	if len(tiers.Native) != 4 || slices.ContainsFunc(tiers.Unavailable, func(e string) bool { return strings.HasPrefix(e, "agy:") }) {
		t.Fatalf("native %+v, unavailable %v", tiers.Native, tiers.Unavailable)
	}
}

// Forwarding workers preserve authenticated provenance and can resolve AgY
// bindings regardless of their own backend.
func TestForwardingServerRoutedBindingChecksItsAuthenticatedCaller(t *testing.T) {
	const tier = "playbook-explore:small"
	f := newHostedKeyFixture(t)
	runner := wsagent.NewRunner(wsagent.Options{Backends: shippedAgyRegistrations()})
	binding := boundCallers{Runner: runner, backends: map[string]string{"token:claude-capability": wsagent.BackendClaude, "agyworker": wsagent.BackendAgy}}
	t.Setenv(wsagent.EnvPiToken, "claude-capability")
	claude := NewServer(f.root, "test")
	claude.callerBinding = binding
	if claude.agents != nil || claude.agentAdmissionBackend() != wsagent.BackendClaude {
		t.Fatalf("precondition: a forwarding Claude worker (runner %v, caller %q)", claude.agents, claude.agentAdmissionBackend())
	}
	opts := claude.configOptions()
	if _, err := claude.resolveAgentTier("agy.small", wsagent.BackendClaude, ""); err != nil {
		t.Fatalf("a Claude worker's agy.small = %v", err)
	}
	if model, _, ok := claude.renderTierBinding(wsagent.BackendAgy, wsagent.BackendAgy, tier, opts); !ok || model == "" {
		t.Fatalf("a Claude worker's agy fallthrough render binding = %q %v", model, ok)
	}
	if got, err := claude.resolveAgentTier("claude.small", wsagent.BackendClaude, ""); err != nil || got.Backend != wsagent.BackendClaude {
		t.Fatalf("a Claude worker's claude.small = %+v, %v", got, err)
	}

	agy := NewServer(f.root, "test")
	agy.callerBinding, agy.conversation = binding, "agyworker"
	if got, err := agy.resolveAgentTier("agy.small", wsagent.BackendAgy, ""); err != nil || got.Backend != wsagent.BackendAgy {
		t.Fatalf("an agy worker's agy.small = %+v, %v", got, err)
	}
	if model, _, ok := agy.renderTierBinding(wsagent.BackendAgy, wsagent.BackendAgy, tier, agy.configOptions()); !ok || model == "" {
		t.Fatalf("an agy worker's render binding = %q %v", model, ok)
	}
}
