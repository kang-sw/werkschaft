package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHUDTierRank(t *testing.T) {
	cfg := hudTierConfig{harnesses: hudTestHarnesses(), tiers: map[string]map[string]wsconfig.AgentTier{"codex": {
		"small": {Model: "mini", Effort: "low"}, "medium": {Model: "shared", Effort: "medium"}, "large": {Model: "shared", Effort: "high"}, "xlarge": {Model: "max", Effort: "none"},
	}}, routing: wsconfig.TierRouting{Bundles: map[string]wsconfig.TierBundle{
		"z": {Model: "other"}, "a": {Slots: map[string]wsconfig.TierSlot{"large": {Model: "other"}, "small": {Model: "mini", Effort: "low"}}},
		"legacy": {Harness: "pi-rpc", Model: "local"},
	}}}
	for _, tc := range []struct{ h, m, e, r, s string }{
		{" CODEX ", " MINI ", " LOW ", "small", "codex.small"},
		{"codex", "shared", "medium", "medium", "codex.medium"},
		{"codex", "shared", "high", "large", "codex.large"},
		{"codex", "shared", "low", "unknown", ""},
		{"codex", "shared", "", "unknown", ""},
		{"codex", "mini", "", "small", "codex.small"},
		{"codex", "max", "NONE", "xlarge", "codex.xlarge"},
		{"codex", "other", "", "large", "bundle:a/large"},
		{"pi", "local", "", "small", "bundle:legacy"},
		{"codex", "missing", "", "unknown", ""},
		{"codex", " ", "", "unknown", ""},
	} {
		t.Run(tc.h+tc.m+tc.e, func(t *testing.T) {
			r, s := resolveHUDTierRank(tc.h, tc.m, tc.e, cfg)
			if r != tc.r || s != tc.s {
				t.Fatalf("got %q %q want %q %q", r, s, tc.r, tc.s)
			}
		})
	}
	cfg.routing.Bundles["0first"] = wsconfig.TierBundle{Model: "other"}
	if r, s := resolveHUDTierRank("codex", "other", "", cfg); r != "small" || s != "bundle:0first" {
		t.Fatalf("legacy ordering: %s %s", r, s)
	}
	if hudTierHarness(" Antigravity ", hudTestHarnesses()) != "agy" {
		t.Fatal("alias")
	}
}

func TestHUDTierBuiltinDefaults(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	cfg := loadHUDTierConfig(opts, hudTestHarnesses())
	for _, h := range []string{"codex", "claude", "agy"} {
		for _, size := range hudTierSizes {
			_, m, e, _, err := wsconfig.ResolveAgentTierForHarness(opts, size, h)
			if err != nil {
				t.Fatal(err)
			}
			rank, source := resolveHUDTierRank(h, m, e, cfg)
			if rank == "unknown" || !strings.HasPrefix(source, h+".") {
				t.Fatalf("%s.%s: %s %s", h, size, rank, source)
			}
		}
	}
}

func TestHUDTierCacheProjection(t *testing.T) {
	var calls atomic.Int32
	entered, release := make(chan struct{}, 2), make(chan struct{})
	cfg := hudTierConfig{harnesses: hudTestHarnesses(), tiers: map[string]map[string]wsconfig.AgentTier{"codex": {"small": {Model: "mini"}}}}
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	c := hudTierCache{load: func(o wsconfig.Options) hudTierConfig { calls.Add(1); entered <- struct{}{}; <-release; return cfg }}
	now := time.Unix(100, 0)
	nodes := []HUDNode{{Model: "mini", Harness: "codex", Children: []HUDNode{{Model: "mini", Harness: "codex"}}}}
	project := func() { c.project(nodes, "/project", wsconfig.Options{}, now, nil) }
	project()
	wstestutil.WaitSignal(t, "loader entered", entered)
	for i := 0; i < 100; i++ {
		project()
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate loads during cold projection")
	}
	unblock()
	wstestutil.Wait(t, "cache publication", func() (bool, string) { return c.revision() == 1, "waiting for publication" })
	for i := 0; i < 100; i++ {
		project()
	}
	if calls.Load() != 1 {
		t.Fatal("warm projections reread config")
	}
	if nodes[0].TierRank != "small" || nodes[0].Children[0].TierSource != "codex.small" {
		t.Fatalf("projection: %+v", nodes)
	}
	b, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"tierRank":"small"`) || !strings.Contains(string(b), `"tierSource":"codex.small"`) {
		t.Fatal(string(b))
	}
	now = now.Add(31 * time.Second)
	project()
	wstestutil.WaitSignal(t, "refresh entered", entered)
	c.loads.Wait()
	if c.revision() != 1 {
		t.Fatal("unchanged refresh advanced revision")
	}
	if calls.Load() != 2 {
		t.Fatal("bounded refresh missing")
	}
}

func TestHUDTierConfiguredOverride(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	data := []byte(`{"schema_version":1,"agents":{"model_aliases":{"small":{"codex":{"model":"custom-mini","effort":"low"}}}}}`)
	if err := os.WriteFile(filepath.Join(opts.ConfigHome, "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := loadHUDTierConfig(opts, hudTestHarnesses())
	if r, s := resolveHUDTierRank("codex", "custom-mini", "low", cfg); r != "small" || s != "codex.small" {
		t.Fatalf("override: %s %s", r, s)
	}
}

func TestHUDTierRegisteredRoot(t *testing.T) {
	now := time.Unix(100, 0)
	cfg := func(rank string) hudTierConfig {
		return hudTierConfig{tiers: map[string]map[string]wsconfig.AgentTier{"codex": {rank: {Model: "mini"}}}}
	}
	c := hudTierCache{entries: map[string]*hudTierEntry{
		"/parent": {cfg: cfg("small"), next: now.Add(time.Minute)},
		"/child":  {cfg: cfg("large"), next: now.Add(time.Minute)},
	}}
	nodes := []HUDNode{{Model: "mini", Harness: "codex", Children: []HUDNode{{ReplyID: "child", Model: "mini", Harness: "codex", Dir: "../relative-display-only"}}}}
	c.project(nodes, "/parent", wsconfig.Options{}, now, func(id string) string {
		if id == "child" {
			return "/child"
		}
		return ""
	})
	if nodes[0].TierRank != "small" || nodes[0].Children[0].TierRank != "large" {
		t.Fatalf("root isolation: %+v", nodes)
	}
}

func TestHUDTierObservedClaudeProjection(t *testing.T) {
	cfg := loadHUDTierConfig(wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}, hudTestHarnesses())
	for _, tc := range []struct{ model, effort, rank string }{
		{"claude-sonnet-4-6", "high", "large"},
		{"claude-sonnet-4-6", "medium", "medium"},
		{"claude-haiku-4-5", "high", "small"},
		{"claude-opus-4-6", "high", "xlarge"},
		{"claude-haiku-4-5", "", "small"},
		{"claude-sonnet-4-6", "", "unknown"},
		{"claude-haiku-4-5", "low", "unknown"},
		{"claude-opus-4-6", "max", "unknown"},
	} {
		t.Run(tc.model+tc.effort, func(t *testing.T) {
			snap := liveSnap(testNow, wslive.Lead{}, wslive.Agent{ID: "observed", Harness: "claude", Model: "stale-request", Effort: tc.effort, Status: wslive.StatusRunning, Observed: &wslive.ObservedModel{Current: wslive.ModelObservation{Model: tc.model}}})
			v := buildSessionView(pageInputs{Session: liveSession("self", "/p", testNow), Snapshot: snap, Now: testNow, Lookup: lookupOf(nil, nil)})
			c := hudTierCache{entries: map[string]*hudTierEntry{"/p": {cfg: cfg, next: testNow.Add(time.Minute)}}}
			c.project(v.Tree.HUD.Roots, "/p", wsconfig.Options{}, testNow, nil)
			if len(v.Tree.HUD.Roots) != 1 {
				t.Fatalf("roots: %+v", v.Tree.HUD.Roots)
			}
			n := v.Tree.HUD.Roots[0]
			if n.Model != tc.model || n.TierRank != tc.rank {
				t.Fatalf("projected: %+v", n)
			}
		})
	}
	// Overrides retain effort distinctions and take precedence over a bundle alias.
	cfg.tiers["claude"]["small"] = wsconfig.AgentTier{Model: "claude-opus-4-6", Effort: "max"}
	cfg.routing = wsconfig.TierRouting{Bundles: map[string]wsconfig.TierBundle{"work": {Harness: "claude", Model: "opus", Effort: "max"}}}
	if r, s := resolveHUDTierRank("claude", "claude-opus-4-6", "max", cfg); r != "small" || s != "claude.small" {
		t.Fatalf("override priority: %s %s", r, s)
	}
	delete(cfg.tiers["claude"], "small")
	if r, s := resolveHUDTierRank("claude", "claude-opus-4-6", "max", cfg); r != "small" || s != "bundle:work" {
		t.Fatalf("bundle alias: %s %s", r, s)
	}
	if hudTierModelsMatch("claude", "claude-sonnet-4-5", "claude-sonnet-4-6") || hudTierModelsMatch("codex", "sonnet", "claude-sonnet-4-6") {
		t.Fatal("concrete or harness identity collapsed")
	}
}

func TestHUDTierBundlePrecedence(t *testing.T) {
	cfg := hudTierConfig{
		harnesses: hudTestHarnesses(),
		tiers: map[string]map[string]wsconfig.AgentTier{
			"agy": {
				"small":  {Model: "gemini-4-flash", Effort: "low"},
				"large":  {Model: "gemini-4-neon", Effort: "high"},
				"xlarge": {Model: "gemini-4-neon", Effort: "xhigh"},
			},
		},
		routing: wsconfig.TierRouting{
			Bundles: map[string]wsconfig.TierBundle{
				"00-alpha": {Slots: map[string]wsconfig.TierSlot{
					"small": {Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh"},
					"large": {Harness: "agy", Model: "only-alpha", Effort: "low"},
				}},
				"impl": {Slots: map[string]wsconfig.TierSlot{
					"small": {Harness: "agy", Model: "impl-fast", Effort: "low"},
					"large": {Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh"},
				}},
				"single": {Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh"},
			},
		},
	}

	for _, tc := range []struct {
		name     string
		node     HUDNode
		wantRank string
		wantSrc  string
	}{
		{
			name:     "direct_bundle_overrides_harness_table",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "impl", TierBundleTier: "large"},
			wantRank: "large",
			wantSrc:  "bundle:impl/large",
		},
		{
			name:     "direct_bundle_normalizes_tier_size",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "impl", TierBundleTier: " LARGE "},
			wantRank: "large",
			wantSrc:  "bundle:impl/large",
		},
		{
			name:     "direct_bundle_without_model_telemetry",
			node:     HUDNode{Harness: "agy", TierBundle: "impl", TierBundleTier: "large"},
			wantRank: "large",
			wantSrc:  "bundle:impl/large",
		},
		{
			name:     "direct_bundle_deleted_from_config",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "deleted-bundle", TierBundleTier: "medium"},
			wantRank: "medium",
			wantSrc:  "bundle:deleted-bundle/medium",
		},
		{
			name:     "direct_bundle_deleted_slot_from_multitier",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "impl", TierBundleTier: "medium"},
			wantRank: "medium",
			wantSrc:  "bundle:impl/medium",
		},
		{
			name:     "single_slot_suppresses_synthetic_xlarge",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "single", TierBundleTier: "xlarge"},
			wantRank: "small",
			wantSrc:  "bundle:single",
		},
		{
			name:     "single_slot_legacy_empty_tier",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "single"},
			wantRank: "small",
			wantSrc:  "bundle:single",
		},
		{
			name:     "legacy_bundle_scoped_beats_harness_and_alpha_bundle",
			node:     HUDNode{Harness: "antigravity", Model: " GEMINI-4-NEON ", Effort: "XHIGH", TierBundle: "impl"},
			wantRank: "large",
			wantSrc:  "bundle:impl/large",
		},
		{
			name:     "malformed_bundle_tier_falls_through_to_step2",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundle: "impl", TierBundleTier: "bogus"},
			wantRank: "large",
			wantSrc:  "bundle:impl/large",
		},
		{
			name:     "malformed_bundle_tier_falls_through_to_step3_harness",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "high", TierBundle: "impl", TierBundleTier: "bogus"},
			wantRank: "large",
			wantSrc:  "agy.large",
		},
		{
			name:     "malformed_bundle_tier_falls_through_to_step3_all_bundles",
			node:     HUDNode{Harness: "agy", Model: "only-alpha", Effort: "low", TierBundle: "deleted", TierBundleTier: "bogus"},
			wantRank: "large",
			wantSrc:  "bundle:00-alpha/large",
		},
		{
			name:     "non_bundle_preserves_harness_first_even_with_stray_bundle_tier",
			node:     HUDNode{Harness: "agy", Model: "gemini-4-neon", Effort: "xhigh", TierBundleTier: "small"},
			wantRank: "xlarge",
			wantSrc:  "agy.xlarge",
		},
		{
			name:     "non_bundle_falls_back_to_all_bundles",
			node:     HUDNode{Harness: "agy", Model: "only-alpha", Effort: "low"},
			wantRank: "large",
			wantSrc:  "bundle:00-alpha/large",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rank, src := resolveHUDNodeTierRank(tc.node, cfg)
			if rank != tc.wantRank || src != tc.wantSrc {
				t.Fatalf("got (%q, %q), want (%q, %q)", rank, src, tc.wantRank, tc.wantSrc)
			}
		})
	}

	now := time.Unix(100, 0)
	cache := hudTierCache{entries: map[string]*hudTierEntry{
		"/p": {cfg: cfg, next: now.Add(time.Minute)},
	}}
	nodes := []HUDNode{{
		Harness:        "agy",
		Model:          "gemini-4-neon",
		Effort:         "xhigh",
		TierBundle:     "impl",
		TierBundleTier: "large",
		Children: []HUDNode{{
			Harness:        "agy",
			Model:          "gemini-4-neon",
			Effort:         "xhigh",
			TierBundle:     "single",
			TierBundleTier: "xlarge",
		}},
	}}
	cache.project(nodes, "/p", wsconfig.Options{}, now, nil)
	if nodes[0].TierRank != "large" || nodes[0].TierSource != "bundle:impl/large" {
		t.Fatalf("projected root = (%q, %q), want (large, bundle:impl/large)", nodes[0].TierRank, nodes[0].TierSource)
	}
	if nodes[0].Children[0].TierRank != "small" || nodes[0].Children[0].TierSource != "bundle:single" {
		t.Fatalf("projected child = (%q, %q), want (small, bundle:single)", nodes[0].Children[0].TierRank, nodes[0].Children[0].TierSource)
	}
}

// Fixtures exercise injected policy; provider-specific matching is pinned in wsagent.
func hudTestHarnesses() HarnessTraitSet {
	return HarnessTraitSet{
		"codex": {}, "werk": {},
		"agy":    {Tier: &HUDTierPolicy{Name: "agy", Aliases: []string{"antigravity"}}},
		"pi-rpc": {Tier: &HUDTierPolicy{Name: "pi", Lookup: "pi-rpc", Aliases: []string{"pi"}}},
		"claude": {Tier: &HUDTierPolicy{ModelsMatch: func(a, b string) bool {
			for _, family := range []string{"haiku", "sonnet", "opus"} {
				if (a == family && strings.HasPrefix(b, "claude-"+family+"-4-")) || (b == family && strings.HasPrefix(a, "claude-"+family+"-4-")) {
					return true
				}
			}
			return false
		}}},
	}
}
