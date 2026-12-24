package wsagent

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestSupervisorCallerHarnessFallback(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}, closed: map[string]Record{
		"hosted": {Backend: BackendAgy}, "empty": {},
	}}
	for _, tc := range []struct {
		name          string
		parent        *ParentRef
		indexed, want string
	}{
		{"parentless", nil, BackendClaude, BackendCodex},
		{"missing", &ParentRef{ReplyID: "missing"}, "", BackendCodex},
		{"empty", &ParentRef{ReplyID: "empty"}, "", BackendCodex},
		{"hosted", &ParentRef{Kind: ParentConversation, ReplyID: "hosted"}, BackendClaude, BackendAgy},
		{"external", &ParentRef{Kind: ParentLead, ReplyID: "external"}, BackendClaude, BackendClaude},
		{"blank", &ParentRef{ReplyID: "missing"}, "  ", BackendCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := Record{Backend: BackendCodex, Parent: tc.parent}
			w := SupervisorWiring{ParentHarness: func(string) string { return tc.indexed }}
			if got := r.supervisorCallerHarness(rec, w); got != tc.want {
				t.Fatalf("caller = %q, want %q", got, tc.want)
			}
		})
	}
}

// Exercise both executed stages with a Codex worker and a different lead,
// including independent explicit overrides of either stage.
func TestSupervisorParentHarnessRoutesBothStages(t *testing.T) {
	for _, tc := range []struct{ name, parent, routing, triage, alert string }{
		{"agy", BackendAgy, "", BackendAgy, BackendAgy},
		{"claude", BackendClaude, "", BackendClaude, BackendClaude},
		{"triage override", BackendAgy, `{"nodes":{"worker-supervisor-triage":{"*":"claude.*"}}}`, BackendClaude, BackendAgy},
		{"alert override", BackendClaude, `{"nodes":{"worker-supervisor-alert":{"*":"agy.*"}}}`, BackendClaude, BackendAgy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newSupervisorEnv(t, supEnabled, func(o *Options) {
				codex := o.Backends[BackendClaude]
				codex.Permission = builtinPermission(BackendCodex)
				codex.Lifecycle = builtinLifecycle(BackendCodex)
				codex.WorkerProfile = AgentWorkerProfile(BackendCodex)
				o.Backends[BackendCodex] = codex
				o.Backends[BackendAgy] = BackendRegistration{
					Backend: o.Backends[BackendClaude].Backend, Lifecycle: builtinLifecycle(BackendAgy),
					WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendAgy),
				}
				for _, size := range []string{"small", "medium"} {
					if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, size, "", "agy-"+size, BackendAgy, "low"); err != nil {
						t.Fatal(err)
					}
				}
			})
			if tc.routing != "" {
				setTierRouting(t, env.h.config.Config, tc.routing)
			}
			env.pool.script(tc.triage+"-small", supervisorPoolReply{text: supTriageWatch})
			env.pool.script(tc.alert+"-medium", supervisorPoolReply{text: supAlertOK})
			// The external lead is resolved from the supplied in-memory index.
			wiring := env.h.runner.supervisorWiring()
			wiring.ParentHarness = func(id string) string {
				if id != extLead.ReplyID {
					t.Errorf("parent lookup = %q", id)
				}
				return tc.parent
			}
			env.h.runner.SetSupervisor(wiring)
			st, _, _ := env.spawnDirectWorker(t, extLead, BackendCodex, "cross-harness", "medium")
			c := env.h.runner.conv(st.ID)
			var started int64
			eventually(t, "Codex worker running", func() bool {
				c.mu.Lock()
				defer c.mu.Unlock()
				started = c.rec.TurnStartedAt
				return c.turn && started != 0
			})
			env.tick(t, time.UnixMilli(started).Add(11*time.Minute))
			calls := env.pool.requests()
			if len(calls) != 2 {
				t.Fatalf("calls = %d, want 2", len(calls))
			}
			for i, want := range []string{tc.triage, tc.alert} {
				size := []string{"small", "medium"}[i]
				if calls[i].Acquire.Harness != want || calls[i].Acquire.Model != want+"-"+size {
					t.Errorf("stage %d = %+v, want %s.%s", i+1, calls[i].Acquire, want, size)
				}
			}
		})
	}
}

func TestSupervisorParentlessRoutingUsesWorkerHarness(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, func(o *Options) {
		codex := o.Backends[BackendClaude]
		codex.Permission = builtinPermission(BackendCodex)
		codex.Lifecycle = builtinLifecycle(BackendCodex)
		codex.WorkerProfile = AgentWorkerProfile(BackendCodex)
		o.Backends[BackendCodex] = codex
		for _, size := range []string{"small", "medium"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, size, "", "codex-"+size, BackendCodex, "low"); err != nil {
				t.Fatal(err)
			}
		}
	})
	rec := Record{Backend: BackendCodex}
	caller := env.h.runner.supervisorCallerHarness(rec, env.h.runner.supervisorWiring())
	stages, _ := testSupervisorStages()
	for _, stage := range []SupervisorStage{stages.Triage, stages.Alert} {
		got, tier, err := env.h.runner.supervisorTarget(env.h.config.Config, env.pool, stage, wsconfig.TierContext{CallerHarness: caller})
		if err != nil {
			t.Fatal(err)
		}
		if got.Harness != BackendCodex || got.Model != "codex-"+stage.Size || tier != stage.Size {
			t.Fatalf("%s = (%+v, tier=%q), want codex.%s", stage.Role, got, tier, stage.Size)
		}
	}
}
