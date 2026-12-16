package mcp

import (
	"encoding/json"
	"os"
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestCodexMultiplexerRegistration(t *testing.T) {
	key := wsconfig.ItemCodexAppServerMultiplexer
	entry, ok := resolveConfigEntryForKey(key)
	if !ok || entry.Key != key || !entry.ResolverBacked || entry.HarnessBucketed() {
		t.Fatalf("entry = %+v, found %v", entry, ok)
	}
	if codexAppServerMultiplexerKey.DefaultScope != wsconfig.ScopeGlobal ||
		codexAppServerMultiplexerKey.Type != declaredTypeBoolean ||
		codexAppServerMultiplexerKey.DefaultValue != false ||
		builtinConfigDefaults()[key] != "false" {
		t.Fatalf("declaration = %+v, defaults = %q", codexAppServerMultiplexerKey, builtinConfigDefaults()[key])
	}
	if noRepo, noSession := dashboardAdapterReadLimits(key); noRepo || !noSession {
		t.Fatalf("read limits = %v, %v", noRepo, noSession)
	}
}

func TestCodexMultiplexerTuneAndList(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	cacheHome, configHome := t.TempDir(), t.TempDir()
	wsCacheHome, wsConfigHome := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("WS_CACHE_HOME", wsCacheHome)
	t.Setenv("WS_CONFIG_HOME", wsConfigHome)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: []string{
		"PATH=" + os.Getenv("PATH"),
		"SystemRoot=" + os.Getenv("SystemRoot"),
		"XDG_CACHE_HOME=" + cacheHome,
		"XDG_CONFIG_HOME=" + configHome,
		"WS_CACHE_HOME=" + wsCacheHome,
		"WS_CONFIG_HOME=" + wsConfigHome,
	}})
	t.Cleanup(s.Close)
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}

	list := func(want, scope string) {
		t.Helper()
		raw, failed, _ := invokeToolRaw(t, s, "config.list", map[string]any{"session_key": key, "format": "json"})
		if failed {
			t.Fatal(raw)
		}
		var view configListView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			t.Fatal(err)
		}
		for _, knob := range view.Knobs {
			if knob.ID != wsconfig.ItemCodexAppServerMultiplexer {
				continue
			}
			cur, ok := knob.Current.(map[string]any)
			if !ok || cur["value"] != want || cur["scope"] != scope || knob.Kind != "hosted" {
				t.Fatalf("knob = %+v", knob)
			}
			return
		}
		t.Fatal("multiplexer absent from config.list")
	}
	list("false", string(wsconfig.ScopeBuiltin))
	for _, value := range []string{"true", "false", "invalid"} {
		raw, failed, _ := invokeToolRaw(t, s, "config.tune", map[string]any{"session_key": key, "key": wsconfig.ItemCodexAppServerMultiplexer, "value": value})
		if failed != (value == "invalid") {
			t.Fatalf("value %q: failed %v: %s", value, failed, raw)
		}
		if !failed {
			list(value, string(wsconfig.ScopeGlobal))
		}
	}
}
