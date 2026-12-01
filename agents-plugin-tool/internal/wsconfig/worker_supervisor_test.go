package wsconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func newSupervisorResolver(t *testing.T) (Resolver, Options) {
	t.Helper()
	opts := Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	return NewResolver(opts, nil, nil, nil), opts
}

func setSupervisorKey(t *testing.T, r *Resolver, key, value string, scope Scope) {
	t.Helper()
	if err := r.Set(key, value, SetOptions{ExplicitScope: scope}); err != nil {
		t.Fatalf("set %s=%s at %s: %v", key, value, scope, err)
	}
}

// The toggle is off by default, a scope-less write lands in the project,
// and the guardrails default to global with builtins 15 minutes and 3.
func TestSupervisorConfigDefaultsOff(t *testing.T) {
	r, _ := newSupervisorResolver(t)
	if got := ResolveWorkerSupervisor(&r, "", "codex"); got != DefaultWorkerSupervisorConfig() ||
		got.Enabled || got.CooldownMinutes != 15 || got.AlertCap != 3 {
		t.Fatalf("default = %+v", got)
	}
	if got := ResolveWorkerSupervisor(nil, "", "codex"); got != DefaultWorkerSupervisorConfig() {
		t.Fatalf("nil resolver = %+v", got)
	}
	for _, key := range []string{ItemAgentWorkerSupervisor, ItemAgentWorkerSupervisor + ".codex", ItemAgentWorkerSupervisor + ".all"} {
		if got := DefaultScope(key); got != ScopeProject {
			t.Errorf("DefaultScope(%q) = %q, want project", key, got)
		}
		if GlobalOnly(key) {
			t.Errorf("%q is global-only", key)
		}
	}
	for _, key := range []string{ItemAgentWorkerSupervisorCooldownMinutes, ItemAgentWorkerSupervisorAlertCap} {
		if got := DefaultScope(key); got != ScopeGlobal {
			t.Errorf("DefaultScope(%q) = %q, want global", key, got)
		}
	}
}

// A harness bucket opts in only its own harness at each supported scope;
// the .all bucket covers every harness, a harness bucket beats it, and a
// higher scope beats a lower one.
func TestSupervisorConfigPerHarnessAtEachScope(t *testing.T) {
	for _, scope := range []Scope{ScopeProject, ScopeRepo, ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			r, _ := newSupervisorResolver(t)
			setSupervisorKey(t, &r, ItemAgentWorkerSupervisor+".codex", "on", scope)
			if got := ResolveWorkerSupervisor(&r, "", "codex"); !got.Enabled {
				t.Fatalf("codex at %s = %+v", scope, got)
			}
			if got := ResolveWorkerSupervisor(&r, "", "claude"); got.Enabled {
				t.Fatalf("claude enabled by the codex bucket at %s", scope)
			}
		})
	}

	r, _ := newSupervisorResolver(t)
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisor+".all", "on", ScopeGlobal)
	if !ResolveWorkerSupervisor(&r, "", "claude").Enabled || !ResolveWorkerSupervisor(&r, "", "pi").Enabled {
		t.Fatal(".all did not enable every harness")
	}
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisor+".claude", "off", ScopeGlobal)
	if ResolveWorkerSupervisor(&r, "", "claude").Enabled || !ResolveWorkerSupervisor(&r, "", "codex").Enabled {
		t.Fatal("a harness bucket did not beat .all")
	}
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisor+".claude", "on", ScopeProject)
	if !ResolveWorkerSupervisor(&r, "", "claude").Enabled {
		t.Fatal("project scope did not beat global")
	}

	// A legacy bare value is the last fallback; an unparsable first value
	// leaves the supervisor off.
	bare, _ := newSupervisorResolver(t)
	setSupervisorKey(t, &bare, ItemAgentWorkerSupervisor, "on", ScopeGlobal)
	if !ResolveWorkerSupervisor(&bare, "", "agy").Enabled {
		t.Fatal("bare key fallback ignored")
	}
	setSupervisorKey(t, &bare, ItemAgentWorkerSupervisor+".agy", "maybe", ScopeGlobal)
	if ResolveWorkerSupervisor(&bare, "", "agy").Enabled {
		t.Fatal("an unparsable bucket value enabled the supervisor")
	}
}

// The guardrail keys resolve across scopes; values below 1 or unparsable
// fall back to the builtins.
func TestSupervisorConfigGuardrails(t *testing.T) {
	r, _ := newSupervisorResolver(t)
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisorCooldownMinutes, "30", ScopeGlobal)
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisorAlertCap, "5", ScopeRepo)
	if got := ResolveWorkerSupervisor(&r, "", "claude"); got.CooldownMinutes != 30 || got.AlertCap != 5 {
		t.Fatalf("guardrails = %+v", got)
	}
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisorCooldownMinutes, "0", ScopeProject)
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisorAlertCap, "lots", ScopeProject)
	if got := ResolveWorkerSupervisor(&r, "", "claude"); got.CooldownMinutes != DefaultWorkerSupervisorCooldownMinutes || got.AlertCap != DefaultWorkerSupervisorAlertCap {
		t.Fatalf("invalid guardrails = %+v", got)
	}
}

// T0: a config write through this binary keeps a future binary's unknown
// override and structured member verbatim, and an older binary's write
// path (the same preserve) keeps the supervisor keys it does not know.
func TestSupervisorConfigUnknownKeyRoundTrip(t *testing.T) {
	r, opts := newSupervisorResolver(t)
	path := filepath.Join(opts.ConfigHome, "config.json")
	seed := map[string]any{
		"overrides": map[string]any{
			"future.unknown_knob":                    "kept",
			ItemAgentWorkerSupervisorAlertCap:        "2",
			ItemAgentWorkerSupervisor + ".codex":     "on",
			ItemAgentWorkerSupervisorCooldownMinutes: "20",
		},
		"structured_overrides": map[string]any{
			"agent.tier_routing": map[string]any{"nodes": map[string]any{"worker-supervisor-triage": map[string]any{"*": "codex.small"}}},
			"future.structured":  map[string]any{"a": 1.0},
		},
	}
	raw, err := json.Marshal(seed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveWorkerSupervisor(&r, "", "codex"); !got.Enabled || got.CooldownMinutes != 20 || got.AlertCap != 2 {
		t.Fatalf("seeded = %+v", got)
	}
	setSupervisorKey(t, &r, ItemAgentWorkerSupervisor+".claude", "on", ScopeGlobal)
	setSupervisorKey(t, &r, ItemWerkWebSearchMaxUses, "4", ScopeGlobal)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Overrides           map[string]string         `json:"overrides"`
		StructuredOverrides map[string]map[string]any `json:"structured_overrides"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"future.unknown_knob":                    "kept",
		ItemAgentWorkerSupervisor + ".codex":     "on",
		ItemAgentWorkerSupervisor + ".claude":    "on",
		ItemAgentWorkerSupervisorCooldownMinutes: "20",
		ItemAgentWorkerSupervisorAlertCap:        "2",
		ItemWerkWebSearchMaxUses:                 "4",
	} {
		if got.Overrides[key] != want {
			t.Errorf("override %s = %q, want %q (file %s)", key, got.Overrides[key], want, data)
		}
	}
	if got.StructuredOverrides["future.structured"] == nil || got.StructuredOverrides["agent.tier_routing"] == nil {
		t.Errorf("structured members lost: %s", data)
	}
}
