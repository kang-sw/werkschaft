package wsagent

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// The key store supplies the same parent-chain lookup as SessionReader in the
// daemon, while retaining the fixture's ChildKeyStore and playbook contracts.
type strictTierKeys struct {
	webResearchKeys
	values map[string]string
}

func (k *strictTierKeys) GetOverride(key, item string) (string, bool) {
	if item != wsconfig.ItemAgentRejectBareSpawnTier {
		return "", false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for key != "" {
		if value, ok := k.values[key]; ok {
			return value, true
		}
		key = k.policyParents[key]
	}
	return "", false
}

func setStrictSpawnTier(t *testing.T, cfg wsconfig.Options, scope wsconfig.Scope, value string) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgentRejectBareSpawnTier, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
		t.Fatal(err)
	}
}

func TestStrictSpawnTierScopesAndBareRouting(t *testing.T) {
	t.Parallel()
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		for _, routed := range []bool{false, true} {
			name := string(scope)
			if routed {
				name += "/bare-route"
			}
			t.Run(name, func(t *testing.T) {
				h := rootRoutingHarness(t, BackendClaude)
				caller := h.leadCaller()
				caller.Config.RepoRoot = h.root
				caller.PolicyKey = "lead"
				keys := &strictTierKeys{webResearchKeys: webResearchKeys{h.keys}, values: map[string]string{}}
				h.runner.opts.Keys = keys
				for _, size := range wsconfig.TierSizes {
					if _, err := wsconfig.SetGlobalAgentsTierForHarness(caller.Config, size, "", "claude-"+size, BackendClaude, "low"); err != nil {
						t.Fatal(err)
					}
				}
				if routed {
					resolver := wsconfig.NewResolver(caller.Config, nil, nil, nil)
					if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, []byte(`{"bare":{"*":"codex.small"}}`), wsconfig.ScopeProject); err != nil {
						t.Fatal(err)
					}
				}
				tokens := []string{"small", "medium", "large", "xlarge", "light", "haiku", "core", "sonnet", "deep", "opus", " SMALL "}
				for _, token := range tokens {
					res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: token, Authority: "read-only"})
					if err != nil {
						t.Fatalf("opt-out %q: %v", token, err)
					}
					rec := h.record(strings.TrimPrefix(res.Address, "id:"))
					want := BackendClaude
					if routed {
						want = BackendCodex
					}
					if rec.Backend != want {
						t.Fatalf("opt-out backend = %q, want %q", rec.Backend, want)
					}
				}
				if scope == wsconfig.ScopeSession {
					keys.mu.Lock()
					keys.values["lead"] = "true"
					keys.mu.Unlock()
				} else {
					setStrictSpawnTier(t, caller.Config, scope, "true")
				}
				for _, token := range tokens {
					_, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: token, Authority: "read-only"})
					agentRefused(t, err, http.StatusBadRequest, strings.TrimSpace(token), "agent.reject_bare_spawn_tier",
						"explore:*", "triage:*", "implement:*", "orchestrate:*", "review:*", "critique:*", "design:*", "ops:*",
						"agent.tiers", "codex.*", "claude.*", "agy.*", "werk.*", "@lead.*", "@lead."+wsconfig.NormalizedTier(token))
				}
				// Role routing still reaches project bare, and explicit lead bypasses it.
				for _, token := range []string{"explore:small", "claude.small", "@lead.small"} {
					if _, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: token, Authority: "read-only"}); err != nil {
						t.Fatalf("strict valid %q: %v", token, err)
					}
				}
			})
		}
	}
}

func TestStrictSpawnTierBooleanAndInheritance(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	keys := &strictTierKeys{webResearchKeys: webResearchKeys{h.keys}, values: map[string]string{}}
	h.runner.opts.Keys = keys
	caller := h.leadCaller()
	caller.PolicyKey = "lead"
	for _, tc := range []struct {
		value string
		want  bool
	}{{"", false}, {"false", false}, {"garbage", false}, {"0", false}, {" TRUE ", true}, {"On", true}, {"1", true}, {"YeS", true}} {
		keys.values["lead"] = tc.value
		if got := h.runner.rejectBareSpawnTier(caller); got != tc.want {
			t.Fatalf("%q = %v", tc.value, got)
		}
	}
	id, _ := h.agentRunning(caller, AgentSpawnRequest{Prompt: "worker", Tier: "@lead.large", Authority: "workdir-write"})
	child := h.holderOf(id)
	if h.keys.policyParents[child.PolicyKey] != caller.PolicyKey || !h.runner.rejectBareSpawnTier(child) {
		t.Fatal("child lost its inherited strict policy")
	}
	_, err := h.runner.AgentSpawn(child, AgentSpawnRequest{Prompt: "nested", Tier: "small", Authority: "read-only"})
	agentRefused(t, err, http.StatusBadRequest, "agent.reject_bare_spawn_tier")
	// Nearest child override wins, then parent session overrides project/global.
	keys.mu.Lock()
	keys.values[child.PolicyKey] = "false"
	keys.mu.Unlock()
	if h.runner.rejectBareSpawnTier(child) {
		t.Fatal("child override did not win")
	}
	setStrictSpawnTier(t, caller.Config, wsconfig.ScopeGlobal, "true")
	keys.mu.Lock()
	keys.values["lead"] = "false"
	keys.mu.Unlock()
	if h.runner.rejectBareSpawnTier(caller) {
		t.Fatal("session false did not override global true")
	}
}

func TestStrictSpawnTierPlaybookAndMixedBatch(t *testing.T) {
	t.Parallel()
	for _, strict := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[strict], func(t *testing.T) {
			h, _ := agentHarness(t, nil)
			h.runner.opts.Keys = webResearchKeys{h.keys}
			if strict {
				setStrictSpawnTier(t, h.config.Config, wsconfig.ScopeGlobal, "true")
			}
			render := func(_ AgentCaller, ref AgentPlaybookRef, resolve func(string) (string, error)) (AgentPlaybook, error) {
				// This roleless/tier-less playbook gets its internal bare default.
				_, err := resolve("small")
				return AgentPlaybook{Role: "leaf", Bind: func(string) string { return "Work." }}, err
			}
			req := AgentPlaybookSpawnRequest{Playbook: "roleless", Prompt: "playbook", Authority: "read-only"}
			if _, err := h.runner.AgentSpawnPlaybook(h.leadCaller(), req, render); err != nil {
				t.Fatalf("tier-less playbook: %v", err)
			}
			out, err := h.runner.AgentSpawnBatch(h.leadCaller(), AgentBatchRequest{Agents: []AgentBatchItem{
				{Spawn: &AgentSpawnRequest{Prompt: "plain", Tier: "small", Authority: "read-only"}},
				{Playbook: &req},
				{Spawn: &AgentSpawnRequest{Prompt: "explicit", Tier: "@lead.small", Authority: "read-only"}},
			}}, render)
			if err != nil || len(out.Results) != 3 {
				t.Fatalf("batch: %+v, %v", out, err)
			}
			if out.Results[0].OK == strict || !out.Results[1].OK || !out.Results[2].OK {
				t.Fatalf("batch strict=%v: %+v", strict, out)
			}
			if strict && !strings.Contains(out.Results[0].Error, "agent.reject_bare_spawn_tier") {
				t.Fatalf("batch refusal: %+v", out.Results[0])
			}
			resolver := NewTierBindingResolver(h.config.Config, h.runner.opts.Backends)
			hint := h.runner.tierRefusal(h.leadCaller(), resolver, "invalid").Error()
			_, valid, ok := strings.Cut(hint, "valid tiers: ")
			if !ok {
				t.Fatalf("missing hint: %s", hint)
			}
			bare := false
			for _, token := range strings.Split(valid, ", ") {
				bare = bare || wsconfig.NormalizedTier(token) != ""
			}
			if bare == strict {
				t.Fatalf("strict=%v hint: %s", strict, hint)
			}
			tiers, err := h.runner.AgentTiers(h.leadCaller())
			if err != nil || len(tiers.Native) == 0 {
				t.Fatalf("agent.tiers lost native entries: %+v %v", tiers, err)
			}
		})
	}
}

func TestDirectLeadTierSpawnAndAncestry(t *testing.T) {
	t.Parallel()
	h := rootRoutingHarness(t, BackendClaude)
	caller := h.leadCaller()
	for _, size := range wsconfig.TierSizes {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(caller.Config, size, "", "claude-"+size, BackendClaude, "low"); err != nil {
			t.Fatal(err)
		}
		res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "lead", Tier: " @LEAD." + strings.ToUpper(size) + " ", Authority: "read-only"})
		if err != nil || h.record(strings.TrimPrefix(res.Address, "id:")).Model != "claude-"+size {
			t.Fatalf("direct lead %s: %+v %v", size, res, err)
		}
	}
	id, _ := h.agentRunning(caller, AgentSpawnRequest{Prompt: "cross harness", Tier: "codex.large", Authority: "workdir-write"})
	worker := h.holderOf(id)
	res, err := h.runner.AgentSpawn(worker, AgentSpawnRequest{Prompt: "nested", Tier: "@lead.small", Authority: "read-only"})
	if err != nil || h.record(strings.TrimPrefix(res.Address, "id:")).Backend != BackendClaude {
		t.Fatalf("nested lead spawn: %+v %v", res, err)
	}
	missing := caller
	missing.Parent, missing.Harness, missing.RootLeadHarness = ParentRef{}, "", ""
	_, _, _, err = h.runner.resolveTier(missing, "@lead.small")
	agentRefused(t, err, http.StatusBadRequest, "@lead.small", "missing", "harness context")
	unavailable := caller
	unavailable.RootLeadHarness = "unknown"
	_, _, _, err = h.runner.resolveTier(unavailable, "@lead.small")
	agentRefused(t, err, http.StatusBadRequest, "@lead.small", "not registered")
}

func TestDirectLeadTierRootContextTouchesNoFiles(t *testing.T) {
	r := NewRunner(Options{})
	r.closed["root"] = Record{Lead: true, Backend: BackendClaude}
	r.closed["worker"] = Record{Backend: BackendCodex, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "root"}}
	caller := AgentCaller{Harness: BackendCodex, Parent: ParentRef{Kind: ParentConversation, ReplyID: "worker"}}
	before := wsstate.FileIOCounters()
	for range 100 {
		if got := r.RootLeadHarness(caller); got != BackendClaude {
			t.Fatalf("root harness = %q", got)
		}
	}
	if after := wsstate.FileIOCounters(); !reflect.DeepEqual(after, before) {
		t.Fatalf("root ancestry touched files: before=%+v after=%+v", before, after)
	}
}
