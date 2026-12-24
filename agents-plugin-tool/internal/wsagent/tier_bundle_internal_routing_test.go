// tier_bundle_internal_routing_test.go holds bundle-first tests for the
// daemon-internal dynamic-target resolutions: supervisor stages, pooled
// compaction summaries, import summaries, and the mini manual override.
package wsagent

import (
	"context"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// internalBundleRouting has a multi-slot bundle whose medium slot is on
// claude and a single-slot bundle on codex.
const internalBundleRouting = `"bundles":{` +
	`"budget":{"slots":{"medium":{"harness":"claude","model":"budget-medium","effort":"low"}}},` +
	`"solo":{"harness":"codex","model":"solo-m","effort":"high"}}`

// Supervisor stages resolve @caller/@lead bundle-first in the supervised
// session's context, as config.resolve_agent previews them: the session's
// own launch bundle for @caller when it pairs with the caller harness, and
// the root lead's live bundle for @lead. A caller harness other than the
// record's backend stays harness-only.
func TestTierBundleSupervisorStagesBundleFirst(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, func(o *Options) {
		o.Backends[BackendCodex] = BackendRegistration{Backend: o.Backends[BackendClaude].Backend, WorkerCapable: true, WorkerProfile: AgentWorkerProfile(BackendCodex)}
		for _, size := range []string{"small", "medium"} {
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(o.Config, size, "", "codex-"+size, BackendCodex, "low"); err != nil {
				t.Fatal(err)
			}
		}
	})
	setTierRouting(t, env.h.config.Config, `{"nodes":{"worker-supervisor-triage":{"*":"@lead.*"},"worker-supervisor-alert":{"*":"@caller.*"}},`+internalBundleRouting+`}`)
	r := env.h.runner
	r.mu.Lock()
	r.closed["bundle-root"] = Record{ReplyID: "bundle-root", Lead: true, Backend: BackendClaude, TierBundle: "solo"}
	r.closed["bundle-worker"] = Record{ReplyID: "bundle-worker", Backend: BackendCodex, TierBundle: "budget", TierBundleTier: "medium",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: "bundle-root"}}
	r.mu.Unlock()
	triage := SupervisorStage{Role: "worker-supervisor-triage", Size: "small"}
	alert := SupervisorStage{Role: "worker-supervisor-alert", Size: "medium"}

	env.pool.script("budget-medium", supervisorPoolReply{text: supAlertOK})
	if _, err := r.supervisorStage(context.Background(), env.pool, env.h.config.Config, alert, "test", "bundle-worker", BackendCodex, "check", time.Second); err != nil {
		t.Fatal(err)
	}
	if calls := env.pool.requests(); len(calls) != 1 || calls[0].Acquire.Harness != BackendClaude || calls[0].Acquire.Model != "budget-medium" || calls[0].Attribution.Tier != "budget" {
		t.Fatalf("@caller.medium stage = %+v", calls)
	}
	spec, tier, err := r.supervisorTarget(env.h.config.Config, env.pool, triage, r.supervisorTierContext("bundle-worker", BackendCodex))
	if err != nil || spec.Harness != BackendCodex || spec.Model != "solo-m" || tier != "solo" {
		t.Fatalf("@lead.small via root bundle = %+v %q, %v", spec, tier, err)
	}
	// A child watched on another harness never borrows the record's bundle.
	spec, tier, err = r.supervisorTarget(env.h.config.Config, env.pool, alert, r.supervisorTierContext("bundle-worker", BackendClaude))
	if err != nil || spec.Harness != BackendClaude || spec.Model == "budget-medium" || tier != "medium" {
		t.Fatalf("unpaired caller harness = %+v %q, %v", spec, tier, err)
	}
}

// The pooled compaction summary resolves @caller bundle-first only for the
// record's own backend; every other simulated candidate harness resolves
// harness-only. The import summary uses the imported lead's launch bundle.
func TestTierBundlePooledCompactionAndImportSummary(t *testing.T) {
	h := rootRoutingHarness(t, BackendClaude)
	installPooledSummary(t, h.runner, newControlledSummaryPool())
	setTierRouting(t, h.config.Config, `{"nodes":{"compaction-summary":{"*":"@caller.*"}},`+internalBundleRouting+`}`)
	c := &conv{r: h.runner, rec: Record{ReplyID: "bundle-lead", Lead: true, Backend: BackendCodex, Root: h.root, TierBundle: "budget", TierBundleTier: "medium"}}
	c.loadCompactionSummary(1)
	for _, tc := range []struct{ candidate, harness, model string }{
		{BackendCodex, BackendClaude, "budget-medium"},
		{BackendClaude, BackendClaude, "claude-medium"},
		{BackendAgy, BackendAgy, "agy-medium"},
	} {
		spec, ok := c.summaryCache.targets[summaryTargetKey{tc.candidate, ""}]
		if !ok || spec.Harness != tc.harness || spec.Model != tc.model {
			t.Fatalf("candidate %s summary = %+v (found=%v), want %s/%s", tc.candidate, spec, ok, tc.harness, tc.model)
		}
	}
	if tier := c.summaryCache.tiers[summaryTargetKey{BackendCodex, ""}]; tier != "medium" {
		t.Fatalf("bundle summary tier = %q", tier)
	}

	launch := ImportLaunch{Root: h.root, Harness: BackendCodex, Model: "launch-model", options: LeadOptions{TierBundle: "budget", TierBundleTier: "medium"}}
	if got := h.runner.ImportSummaryTarget(launch); got.Harness != BackendClaude || got.Model != "budget-medium" {
		t.Fatalf("bundle import summary = %+v", got)
	}
	launch.options = LeadOptions{}
	if got := h.runner.ImportSummaryTarget(launch); got.Harness != BackendCodex || got.Model != "codex-medium" {
		t.Fatalf("bundle-less import summary = %+v", got)
	}
}

// A mini assistant's manual model/effort override on the same backend
// clears its tier bundle binding, so its @caller routing no longer reads
// the bundle.
func TestTierBundleSwitchMiniBackendSameBackendClearsBinding(t *testing.T) {
	env, _, _ := newDurableSwitchEnv(t)
	owner := env.createLead(BackendClaude, LeadOptions{})
	mini := env.createLead(BackendClaude, LeadOptions{CompanionRole: CompanionRoleMiniAssistant, MiniOwnerReplyID: owner.ID,
		CompanionSystemPrompt: miniSystemPrompt(owner.ID), TierBundle: "budget", TierBundleTier: "large"})
	before := env.runner.conv(mini.ID).record()
	if before.TierBundle != "budget" || before.TierBundleTier != "large" || env.runner.LaunchTierBundle(env.runner.holderCaller(before)) != "budget" {
		t.Fatalf("bundle-launched mini = %+v", before)
	}
	if _, err := env.runner.SwitchMiniBackend(context.Background(), mini.ID, HarnessSwitchSpec{Backend: BackendClaude, Model: "manual-model", Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	after := env.runner.conv(mini.ID).record()
	if after.Backend != BackendClaude || after.Model != "manual-model" || after.Effort != "low" || after.ReplyID != before.ReplyID {
		t.Fatalf("same-backend override = %+v", after)
	}
	if after.TierBundle != "" || after.TierBundleTier != "" {
		t.Fatalf("override kept bundle %q/%q", after.TierBundle, after.TierBundleTier)
	}
	caller := env.runner.holderCaller(after)
	if got := env.runner.LaunchTierBundle(caller); got != "" {
		t.Fatalf("launch bundle after override = %q", got)
	}
	if ctx := env.runner.TierContext(caller); ctx.CallerBundle != "" || ctx.LeadBundle != "" {
		t.Fatalf("tier context after override = %+v", ctx)
	}
}
