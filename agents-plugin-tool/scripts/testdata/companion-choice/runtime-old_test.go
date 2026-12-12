package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func compatVersionAction(t *testing.T, opts wsconfig.Options, action string) {
	switch action {
	case "seed":
		compatSet(t, opts, compatTier, "codex.small")
		compatSet(t, opts, "workflow.lang", "en")
		compatSet(t, opts, "agent.tier_aliases", "legacy=codex.small")
		for _, slot := range []struct{ harness, model string }{{"claude", "synthetic-auto"}, {"codex", "synthetic-legacy"}} {
			for _, size := range []string{"small", "medium", "large"} {
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(opts, size, "", slot.model, slot.harness, "high"); err != nil {
					t.Fatal(err)
				}
			}
		}
		// Customize both direct harness profiles to catch accidental default fills.
		regs := wsagent.BuiltinBackendRegistrations()
		for _, harness := range []string{"werk", "codex"} {
			name := wsagent.LeadProfileFor(harness, regs)
			profile, err := wsagent.ResolveProfile(opts, "", name, regs)
			if err != nil {
				t.Fatal(err)
			}
			def := profile.Definition
			def.Model, def.Provider, def.Effort = "synthetic-profile", "", "high"
			if harness == "werk" {
				def.Provider = "local/profile"
			}
			raw, err := json.Marshal(def)
			if err != nil {
				t.Fatal(err)
			}
			resolver := wsconfig.NewResolver(opts, nil, nil, nil)
			if err := resolver.SetStructured(wsagent.ProfilePrefix+name, raw, wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			rt, _ := compatRuntime(t, opts)
			ordinary, err := rt.agents.CreateLead(harness, rt.root, wsagent.LeadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			rec, ok := rt.agents.CompanionRecord(ordinary.ID)
			if !ok || rec.Model != def.Model || rec.Provider != def.Provider || rec.Effort != def.Effort {
				t.Fatal("old profile fixture did not fill defaults")
			}
		}
		compatJSON(t, "old-populated.json", compatRaw(t, opts))
	case "fallback":
		rt, logs := compatRuntime(t, opts)
		marker := companionTierSetting(opts, compatTier)
		if !strings.HasPrefix(marker, "companion.d-") {
			t.Fatal("new writer did not provide a marker")
		}
		// Invoke the actual exported resolver as well as the runtime launch path.
		res := rt.agents.ResolveCompanionTier(opts, marker, companionTierWork)
		auto := rt.agents.ResolveCompanionTier(opts, "auto", companionTierWork)
		if !res.Available || res.FallbackReason == "" || !strings.Contains(res.FallbackReason, "using auto") ||
			res.Harness != auto.Harness || res.Model != auto.Model || res.Provider != auto.Provider || res.Effort != auto.Effort {
			t.Fatalf("marker unexpectedly resolved: %+v auto=%+v", res, auto)
		}
		spec, ok := rt.pickLaunchSpec(mcp.CompanionRoleWork)
		if !ok || spec.Backend != auto.Harness || spec.Model != auto.Model || spec.Provider != auto.Provider || spec.Effort != auto.Effort || !strings.Contains(logs.String(), res.FallbackReason) {
			t.Fatalf("fallback launch/warning disagrees: %+v %s", spec, logs.String())
		}
		var prior compatMeasured
		compatReadJSON(t, "new-observed.json", &prior)
		predecessor := compatPredecessor(t, rt, prior)
		got := compatEnsure(t, rt, predecessor, &prior)
		if got.Backend != auto.Harness || got.Model != auto.Model || got.Provider != auto.Provider || got.Effort != auto.Effort {
			t.Fatal("old Ensure launch differs from auto")
		}
		compatJSON(t, "old-observed.json", got)
		compatJSON(t, "old-fallback.json", map[string]any{"resolution": res, "auto": auto, "launch": spec, "warning": logs.String(), "history_preserved": true, "stable_reopen": true})
	case "unrelated":
		compatSet(t, opts, "workflow.lang", "ko")
	case "change":
		compatSet(t, opts, compatTier, "legacy")
	case "reset":
		compatSet(t, opts, compatTier, "")
	case "restore":
		var pair struct {
			Marker string `json:"marker"`
		}
		compatReadJSON(t, "pair.json", &pair)
		compatSet(t, opts, compatTier, pair.Marker)
	default:
		t.Fatalf("unknown historical action %q", action)
	}
}
