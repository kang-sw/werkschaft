package mcp

import (
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsreview"
)

func TestReviewWatermarkSettings(t *testing.T) {
	t.Parallel()

	defaults := builtinConfigDefaults()
	if reviewWatermarkModeKey.Default != "nudge" || reviewWatermarkModeKey.DefaultValue != "nudge" || defaults[wsconfig.ItemReviewWatermarkMode] != "nudge" {
		t.Fatal("watermark mode must default to nudge in declarations and resolver defaults")
	}
	for _, key := range reviewWatermarkKeys {
		entry, ok := resolveConfigEntryForKey(key.Key)
		if !ok || entry.Declared == nil {
			t.Fatalf("%s missing from config registry", key.Key)
		}
		if defaults[key.Key] != key.Default || wsconfig.DefaultScope(key.Key) != wsconfig.ScopeProject {
			t.Fatalf("%s default or scope mismatch", key.Key)
		}
		if _, err := normalizeTuneScalar(entry, key.Default, true); err != nil {
			t.Fatalf("%s default rejected: %v", key.Key, err)
		}
	}
	entry, _ := resolveConfigEntryForKey(wsconfig.ItemReviewWatermarkMode)
	for _, mode := range []string{"off", "nudge", "require"} {
		if got, err := normalizeTuneScalar(entry, mode, true); err != nil || got != mode {
			t.Fatalf("tune mode %s = %q, %v", mode, got, err)
		}
		if _, err := reviewWatermarkModeKey.normalize(mode); err != nil {
			t.Fatalf("mode %s: %v", mode, err)
		}
	}
	if _, err := normalizeTuneScalar(entry, "sweep", true); err == nil {
		t.Fatal("sweep must remain an action, not a config mode")
	}
	if _, err := reviewWatermarkModeKey.normalize("auto"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	for _, key := range []declaredConfigKey{reviewWatermarkMergesKey, reviewWatermarkLinesKey} {
		entry, _ := resolveConfigEntryForKey(key.Key)
		for _, invalid := range []string{"0", "-1", "1.5", "abc"} {
			if _, err := normalizeTuneScalar(entry, invalid, true); err == nil {
				t.Fatalf("%s accepted %q", key.Key, invalid)
			}
		}
		if _, err := normalizeTuneScalar(entry, "1", true); err != nil {
			t.Fatalf("%s rejected minimum: %v", key.Key, err)
		}
	}
	if reviewWatermarkMergesKey.DefaultValue != int64(wsreview.DefaultMergesThreshold) ||
		reviewWatermarkLinesKey.DefaultValue != int64(wsreview.DefaultLinesThreshold) {
		t.Fatal("threshold defaults diverged from checkpoint defaults")
	}
	if _, _, err := parseConfigManifestBytes("review.json", []byte(`{"schema_version":1,"namespace":"review.","keys":[]}`), nil, nil); err == nil {
		t.Fatal("adapter claimed the reserved review namespace")
	}
}

func TestReviewWatermarkConfigScopePrecedenceAndReset(t *testing.T) {
	root := t.TempDir()
	reviewNudgeTestRepo(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	server := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, server, 1, root, nil))
	resolver := server.sessionResolver(key, builtinConfigDefaults())
	check := func(value string, scope wsconfig.Scope) {
		t.Helper()
		got, err := resolver.Get(key, wsconfig.ItemReviewWatermarkMode)
		if err != nil || got.Value != value || got.Scope != scope {
			t.Fatalf("resolved mode = %+v, %v; want %s at %s", got, err, value, scope)
		}
		if got := wsreview.ResolveWatermarkMode(wsreview.ConfigPolicyLookup(&resolver, key)); got != value {
			t.Fatalf("effective policy = %s, want %s", got, value)
		}
	}
	check("nudge", wsconfig.ScopeBuiltin)
	layers := []struct {
		scope wsconfig.Scope
		value string
	}{
		{wsconfig.ScopeGlobal, "off"}, {wsconfig.ScopeRepo, "require"},
		{wsconfig.ScopeProject, "nudge"}, {wsconfig.ScopeSession, "off"},
	}
	for _, layer := range layers {
		if err := resolver.Set(wsconfig.ItemReviewWatermarkMode, layer.value, wsconfig.SetOptions{SessionKey: key, ExplicitScope: layer.scope}); err != nil {
			t.Fatal(err)
		}
		check(layer.value, layer.scope)
	}
	for i := len(layers) - 1; i >= 0; i-- {
		if err := resolver.Unset(wsconfig.ItemReviewWatermarkMode, wsconfig.SetOptions{SessionKey: key, ExplicitScope: layers[i].scope}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			check("nudge", wsconfig.ScopeBuiltin)
		} else {
			check(layers[i-1].value, layers[i-1].scope)
		}
	}
}
