package wsconfig

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestCodeModeDefaultScopesAndPreservation(t *testing.T) {
	opts := Options{ConfigHome: filepath.Join(t.TempDir(), "config"), CacheHome: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	for _, bucket := range []string{"", "claude", "codex", "pi", "pi-rpc", "agy", "werk", "all"} {
		key := ItemMCPCodeMode
		if bucket != "" {
			key += "." + bucket
		}
		if DefaultScope(key) != ScopeGlobal {
			t.Errorf("%s default scope", key)
		}
		if err := r.Set(key, "on", SetOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// Rewriting another setting must retain keys unknown to an older registry:
	// storage uses the open Overrides map, independent of item registration.
	if err := r.Set("future.unknown", "preserved", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := r.Set("workflow.lang", "en", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{ItemMCPCodeMode, ItemMCPCodeMode + ".werk", "future.unknown"} {
		got, err := r.Get("", key)
		want := "on"
		if key == "future.unknown" {
			want = "preserved"
		}
		if err != nil || got.Value != want {
			t.Fatalf("round trip %s: %+v %v", key, got, err)
		}
	}
}

// An older reader understands scalar overrides without knowing this key.
func TestCodeModeLegacyRoundTrip(t *testing.T) {
	type legacyConfig struct {
		Overrides map[string]string `json:"overrides,omitempty"`
	}
	var old legacyConfig
	if err := json.Unmarshal([]byte(`{"overrides":{"mcp.code_mode":"on","mcp.code_mode.pi-rpc":"off","unrelated":"kept"}}`), &old); err != nil {
		t.Fatal(err)
	}
	old.Overrides["unrelated"] = "changed"
	saved, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	var current Config
	if err := json.Unmarshal(saved, &current); err != nil {
		t.Fatal(err)
	}
	if current.Overrides[ItemMCPCodeMode] != "on" || current.Overrides[ItemMCPCodeMode+".pi-rpc"] != "off" {
		t.Fatal("legacy rewrite lost code mode")
	}
}
