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
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHUDTierRank(t *testing.T) {
	cfg := hudTierConfig{tiers: map[string]map[string]wsconfig.AgentTier{"codex": {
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
	if hudTierHarness(" Antigravity ") != "agy" {
		t.Fatal("alias")
	}
}

func TestHUDTierBuiltinDefaults(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	cfg := loadHUDTierConfig(opts)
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
	cfg := hudTierConfig{tiers: map[string]map[string]wsconfig.AgentTier{"codex": {"small": {Model: "mini"}}}}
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
	wstestutil.Wait(t, "refresh published", func() (bool, string) { return c.revision() == 2, "waiting for refresh" })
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
	cfg := loadHUDTierConfig(opts)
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
