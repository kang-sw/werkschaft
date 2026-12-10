package wsagent

import (
	"context"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func rootRoutingHarness(t *testing.T, rootHarness string) *harness {
	t.Helper()
	h, _ := agentHarness(t, func(o *Options) {
		o.Backends[BackendCodex] = BackendRegistration{
			Backend: o.Backends[BackendClaude].Backend, WorkerCapable: true,
			WorkerProfile: AgentWorkerProfile(BackendCodex),
		}
		o.Backends[BackendAgy] = shippedAgyRegistration(o.Backends[BackendClaude].Backend)
		o.TierRoles = func() ([]wsconfig.TierRole, error) { return testPackagedRoles, nil }
		o.ParentHarness = func(id string) string {
			if id == leadParent.ReplyID {
				return rootHarness
			}
			return ""
		}
	})
	for _, harness := range []string{BackendCodex, BackendAgy} {
		for _, size := range []string{"small", "medium", "large"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.config.Config, size, "", harness+"-"+size, harness, "low"); err != nil {
				t.Fatal(err)
			}
		}
	}
	return h
}

func TestTierRoutingRootLeadHarnessExternalSpawn(t *testing.T) {
	t.Parallel()
	for _, rootHarness := range []string{BackendClaude, BackendAgy} {
		for _, indexed := range []bool{false, true} {
			name := rootHarness + "/caller"
			if indexed {
				name = rootHarness + "/index"
			}
			t.Run(name, func(t *testing.T) {
				h := rootRoutingHarness(t, rootHarness)
				callerHarness := rootHarness
				if indexed {
					// Connection detection can differ from the indexed root.
					callerHarness = BackendCodex
				} else {
					h.runner.opts.ParentHarness = nil
				}
				setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@lead.*"},"review":{"*":"@caller.small"}}}`)
				lead := LeadCaller(leadParent.ReplyID, h.root, callerHarness, h.config.Config)
				id, _ := h.agentRunning(lead, AgentSpawnRequest{Prompt: "delegate", Tier: "codex.large", Authority: "read-only"})
				if rec := h.record(id); rec.RootLeadHarness != rootHarness || rec.Backend != BackendCodex {
					t.Fatalf("first child = %+v", rec)
				}
				caller := h.holderOf(id)
				if caller.RootLeadHarness != rootHarness {
					t.Fatalf("holder root = %q", caller.RootLeadHarness)
				}
				// A hosted connection can build LeadCaller for a nested record.
				if got := h.runner.RootLeadHarness(LeadCaller(id, h.root, BackendCodex, h.config.Config)); got != rootHarness {
					t.Fatalf("nested connection root = %q", got)
				}
				child := h.agentSpawn(caller, AgentSpawnRequest{Prompt: "return to lead", Tier: "ticket-worker:small", Authority: "read-only"})
				if rec := h.record(child); rec.RootLeadHarness != rootHarness || rec.Backend != rootHarness || rec.SpawnerBackend != BackendCodex || rec.Model != rootHarness+"-small" {
					t.Fatalf("second child = %+v", rec)
				}
				if got := h.spawnBinding(caller, "ticket-reviewer-design:large"); got.Backend != BackendCodex || got.Tier != "small" {
					t.Fatalf("immediate caller route = %+v", got)
				}
				// Direct Runner.Spawn has no AgentCaller stamp and discovers it.
				parent := ParentRef{Kind: ParentConversation, ReplyID: id}
				direct, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendCodex), Root: h.root, Parent: &parent, Prompt: "direct", Tier: "small", PermissionLevel: PermissionReadOnly, delegatedAuthority: true})
				if err != nil {
					t.Fatal(err)
				}
				if rec := h.record(direct.ID); rec.RootLeadHarness != rootHarness {
					t.Fatalf("direct child root = %q", rec.RootLeadHarness)
				}
				list, err := h.runner.AgentTiers(caller)
				if err != nil || list.Routing == nil {
					t.Fatalf("tiers = %+v, %v", list, err)
				}
				for _, route := range list.Routing.Routes {
					if route.Tier == "ticket-worker:medium" && (route.Harness != rootHarness || route.Error != "") {
						t.Fatalf("listed route = %+v", route)
					}
				}
				if got := h.runner.CallerRootLeadHarness(id, ""); got != rootHarness {
					t.Fatalf("bound caller root = %q", got)
				}
				token := h.token(0)
				if got := h.runner.CallerRootLeadHarness("", token); got != rootHarness {
					t.Fatalf("capability root = %q", got)
				}
				if got := h.runner.CallerRootLeadHarness("missing", token); got != "" {
					t.Fatalf("invalid bound conversation used capability: %q", got)
				}
				h.runner.revokeToken(id)
				if got := h.runner.CallerRootLeadHarness("", token); got != "" {
					t.Fatalf("revoked capability root = %q", got)
				}
				if _, err := h.runner.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
				if got := h.runner.CallerRootLeadHarness(id, ""); got != "" {
					t.Fatalf("closed caller root = %q", got)
				}
			})
		}
	}
}

func TestRootLeadHarnessMemoryAncestry(t *testing.T) {
	r := NewRunner(Options{ParentHarness: func(id string) string {
		if id == "external" {
			return BackendAgy
		}
		return ""
	}})
	r.closed["hosted"] = Record{Lead: true, Backend: BackendClaude}
	r.closed["middle"] = Record{Backend: BackendCodex, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "hosted"}}
	r.closed["external-child"] = Record{Backend: BackendCodex, Parent: &ParentRef{Kind: ParentLead, ReplyID: "external"}}
	r.closed["cycle"] = Record{Parent: &ParentRef{Kind: ParentConversation, ReplyID: "cycle"}}
	for _, tc := range []struct {
		name string
		rec  Record
		want string
	}{
		{"hosted ancestors", Record{Backend: BackendCodex, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "middle"}}, BackendClaude},
		{"external ancestors", Record{Backend: BackendCodex, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "external-child"}}, BackendAgy},
		{"expired parent", Record{Backend: BackendCodex, RootLeadHarness: BackendAgy, Parent: &ParentRef{ReplyID: "expired"}}, BackendAgy},
		{"unknown parent", Record{Backend: BackendCodex, Parent: &ParentRef{ReplyID: "expired"}}, BackendCodex},
		{"cycle", Record{Backend: BackendCodex, Parent: &ParentRef{ReplyID: "cycle"}}, BackendCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := AgentCaller{holder: &tc.rec, Harness: tc.rec.Backend}
			before := wsstate.FileIOCounters()
			for range 100 {
				if got := r.RootLeadHarness(caller); got != tc.want {
					t.Fatalf("root = %q, want %q", got, tc.want)
				}
			}
			if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
				t.Fatalf("root lookup added file operations: before=%v after=%v", before, after)
			}
		})
	}
}

func TestTierRoutingRootLeadHarnessLegacyParkedRestart(t *testing.T) {
	for _, rootHarness := range []string{BackendClaude, BackendAgy} {
		t.Run(rootHarness, func(t *testing.T) {
			h := rootRoutingHarness(t, rootHarness)
			a, b := settledPair(t, h)
			h.runner.Close()
			for _, id := range []string{a, b} {
				dir := wsdashboard.SessionDir(h.dir, id)
				rec, err := readRecord(dir)
				if err != nil {
					t.Fatal(err)
				}
				rec.RootLeadHarness = ""
				rec.Backend = BackendCodex
				if err := writeRecord(dir, rec); err != nil {
					t.Fatal(err)
				}
			}
			h.config.ParkIdleChildren = true
			h.start()
			for _, id := range []string{a, b} {
				if !h.runner.isParked(id) || h.runner.residentConv(id) {
					t.Fatalf("%s was not restored as parked", id)
				}
				// Remove recovery files after startup; discovery must use memory.
				if err := os.RemoveAll(wsdashboard.SessionDir(h.dir, id)); err != nil {
					t.Fatal(err)
				}
			}
			rec, ok := h.runner.recordOf(b)
			if !ok {
				t.Fatal("parked child absent from memory")
			}
			before := wsstate.FileIOCounters()
			for range 100 {
				if got := h.runner.RootLeadHarness(LeadCaller(b, h.root, BackendCodex, h.config.Config)); got != rootHarness {
					t.Fatalf("parked root = %q, want %q", got, rootHarness)
				}
			}
			if after := wsstate.FileIOCounters(); !reflect.DeepEqual(before, after) {
				t.Fatalf("parked lookup added file operations: before=%v after=%v", before, after)
			}
			t.Log("100 root lookups after deleting session files: zero incremental counted file operations")
			setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"@lead.small"}}}`)
			harness, size, binding, err := h.runner.resolveTier(h.runner.holderCaller(rec), "ticket-worker:medium")
			if err != nil || harness != rootHarness || size != "small" || binding.Model != rootHarness+"-small" {
				t.Fatalf("parked route = %s.%s %+v, %v", harness, size, binding, err)
			}
		})
	}
}

func TestTierRoutingDynamicTokenRefusal(t *testing.T) {
	t.Parallel()
	h := rootRoutingHarness(t, BackendClaude)
	setTierAliases(t, h.config.Config, "bad=@lead.large good=codex.small")
	resolver := NewTierBindingResolver(h.config.Config, h.runner.opts.Backends)
	for _, token := range []string{"@lead.*", "@lead.haiku", "@lead", "@caller.*", "@caller.small", "@other.large", "bad"} {
		_, _, _, err := h.runner.resolveTier(h.leadCaller(), token)
		agentRefused(t, err, http.StatusBadRequest, "agent.tier_routing", "pointer targets")
		_, err = h.runner.companionExplicitTier(h.config.Config, token, BackendClaude, resolver)
		if err == nil || !strings.Contains(err.Error(), "agent.tier_routing") || !strings.Contains(err.Error(), "pointer targets") {
			t.Fatalf("companion %q = %v", token, err)
		}
	}
	if _, err := h.runner.companionExplicitTier(h.config.Config, "@lead.large", BackendClaude, resolver); err == nil {
		t.Fatal("companion accepted direct lead tier")
	}
	if harness, _, _, err := h.runner.resolveTier(h.leadCaller(), "good"); err != nil || harness != BackendCodex {
		t.Fatalf("unrelated alias = %s, %v", harness, err)
	}
}

func TestTierRoutingRootLeadHarnessBareTargets(t *testing.T) {
	t.Parallel()
	h := rootRoutingHarness(t, BackendAgy)
	cfg := h.config.Config
	cfg.RepoRoot = h.root
	for _, tc := range []struct{ target, harness, size string }{
		{"@lead.small", BackendAgy, "small"},
		{"@caller.large", BackendCodex, "large"},
	} {
		resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
		if err := resolver.SetStructured(wsconfig.ItemAgentTierRouting, []byte(`{"bare":{"medium":"`+tc.target+`"}}`), wsconfig.ScopeProject); err != nil {
			t.Fatal(err)
		}
		caller := AgentCaller{Config: cfg, Harness: BackendCodex, RootLeadHarness: BackendAgy}
		harness, size, binding, err := h.runner.resolveTier(caller, "medium")
		if err != nil || harness != tc.harness || size != tc.size || binding.Model != tc.harness+"-"+tc.size {
			t.Fatalf("%s = %s.%s %+v, %v", tc.target, harness, size, binding, err)
		}
	}
}

func TestTierRoutingPooledCompactionRootLeadHarness(t *testing.T) {
	t.Parallel()
	h := rootRoutingHarness(t, BackendAgy)
	installPooledSummary(t, h.runner, newControlledSummaryPool())
	setTierRouting(t, h.config.Config, `{"nodes":{"compaction-summary":{"*":"@lead.medium"}}}`)
	for _, tc := range []struct{ name, stamp, want string }{
		{"stamped", BackendAgy, BackendAgy},
		{"legacy missing ancestor", "", BackendCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{r: h.runner, rec: Record{Backend: BackendCodex, Root: h.root, RootLeadHarness: tc.stamp, Parent: &ParentRef{Kind: ParentConversation, ReplyID: "expired"}}}
			c.loadCompactionSummary(1)
			for _, callerHarness := range []string{BackendClaude, BackendCodex, BackendAgy} {
				spec, ok := c.summaryCache.targets[summaryTargetKey{callerHarness, "small"}]
				if !ok || spec.Harness != tc.want || spec.Model != tc.want+"-small" {
					t.Fatalf("cached %s route = %+v, found=%v", callerHarness, spec, ok)
				}
			}
		})
	}
}

func TestCompanionTierRoutingDynamicTargets(t *testing.T) {
	t.Parallel()
	h := rootRoutingHarness(t, BackendClaude)
	reg := h.runner.opts.Backends[BackendClaude]
	reg.LeadProfile = "fixture-lead"
	h.runner.opts.Backends[BackendClaude] = reg
	for _, target := range []string{"@caller.small", "@lead.small"} {
		setTierRouting(t, h.config.Config, `{"nodes":{"implement":{"*":"`+target+`"}}}`)
		got := h.runner.ResolveCompanionTier(h.config.Config, "ticket-worker:large", "medium")
		if !got.Available || got.FallbackReason != "" || got.Harness != BackendClaude || got.Tier != "small" || got.Model != "claude-small" {
			t.Fatalf("%s = %+v", target, got)
		}
	}
}

func TestSupervisorRootLeadHarnessRouting(t *testing.T) {
	for _, rootHarness := range []string{BackendClaude, BackendAgy} {
		t.Run(rootHarness, func(t *testing.T) {
			env := newSupervisorEnv(t, supEnabled, func(o *Options) {
				o.Backends[BackendCodex] = BackendRegistration{Backend: o.Backends[BackendClaude].Backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex)}
				o.Backends[BackendAgy] = shippedAgyRegistration(o.Backends[BackendClaude].Backend)
				for _, harness := range []string{BackendCodex, BackendAgy} {
					for _, size := range []string{"small", "medium"} {
						if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, size, "", harness+"-"+size, harness, "low"); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
			setTierRouting(t, env.h.config.Config, `{"nodes":{"worker-supervisor-triage":{"*":"@lead.small"},"worker-supervisor-alert":{"*":"@caller.medium"}}}`)
			r := env.h.runner
			r.mu.Lock()
			r.closed["nested-worker"] = Record{Backend: BackendCodex, RootLeadHarness: rootHarness}
			r.mu.Unlock()
			env.pool.script(rootHarness+"-small", supervisorPoolReply{text: supTriageWatch})
			env.pool.script("codex-medium", supervisorPoolReply{text: supAlertOK})
			for _, stage := range []SupervisorStage{{Role: "worker-supervisor-triage", Size: "small"}, {Role: "worker-supervisor-alert", Size: "medium"}} {
				if _, err := r.supervisorStage(context.Background(), env.pool, env.h.config.Config, stage, "test", "nested-worker", BackendCodex, "check", time.Second); err != nil {
					t.Fatal(err)
				}
			}
			calls := env.pool.requests()
			if len(calls) != 2 || calls[0].Acquire.Harness != rootHarness || calls[0].Acquire.Model != rootHarness+"-small" || calls[1].Acquire.Harness != BackendCodex || calls[1].Acquire.Model != "codex-medium" {
				t.Fatalf("root-lead and caller stages = %+v", calls)
			}
		})
	}
}
