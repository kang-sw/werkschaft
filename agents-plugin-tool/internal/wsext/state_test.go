package wsext

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestStateStoreLifecyclePreservationAndNewerSchema(t *testing.T) {
	cfgHome := t.TempDir()
	path, err := StatePath(wsconfig.Options{ConfigHome: cfgHome})
	if err != nil {
		t.Fatalf("StatePath: %v", err)
	}
	if filepath.Base(path) != StateFileName || filepath.Dir(path) != cfgHome {
		t.Fatalf("StatePath = %q, want %q", path, filepath.Join(cfgHome, StateFileName))
	}

	// Seed unknown top-level and per-plugin fields before first write.
	seed := `{
  "schema_version": 1,
  "future_top": {"v": 99},
  "plugins": {
    "chat-a": {
      "instance_id": "550e8400-e29b-41d4-a716-446655440000",
      "enabled": true,
      "future_plugin_field": "keep-me"
    },
    "chat-b": {
      "instance_id": "660e8400-e29b-41d4-a716-446655440001",
      "enabled": false
    }
  }
}`
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStateStore(path)

	// Existing plugin keeps its instance_id without rewriting.
	psA, changed, err := store.EnsurePlugin("chat-a", false)
	if err != nil {
		t.Fatalf("EnsurePlugin(chat-a): %v", err)
	}
	if changed || psA.InstanceID != "550e8400-e29b-41d4-a716-446655440000" || !psA.Enabled {
		t.Fatalf("EnsurePlugin(chat-a) = (%+v, %v)", psA, changed)
	}

	// New plugin mints a stable UUID once.
	psNew, changed, err := store.EnsurePlugin("chat-new", true)
	if err != nil {
		t.Fatalf("EnsurePlugin(chat-new): %v", err)
	}
	if !changed || psNew.InstanceID == "" || !psNew.Enabled {
		t.Fatalf("EnsurePlugin(chat-new) = (%+v, %v)", psNew, changed)
	}
	mintedID := psNew.InstanceID

	// Reopening (simulated daemon restart) preserves instance_id.
	reopened := NewStateStore(path)
	psReopened, changed, err := reopened.EnsurePlugin("chat-new", false)
	if err != nil || changed || psReopened.InstanceID != mintedID {
		t.Fatalf("after restart EnsurePlugin = (%+v, %v, %v), want id %q", psReopened, changed, err, mintedID)
	}

	// Updating run_mode and non-secret config keeps instance_id and unknown fields.
	psA, changed, err = reopened.SetRunMode("chat-a", RunModeOnDemand)
	if err != nil || !changed || psA.RunMode != RunModeOnDemand {
		t.Fatalf("SetRunMode = (%+v, %v, %v)", psA, changed, err)
	}
	if psA.EffectiveRunMode(RunModeBackground) != RunModeOnDemand {
		t.Fatalf("EffectiveRunMode = %q, want on-demand", psA.EffectiveRunMode(RunModeBackground))
	}
	// Repeat identical SetRunMode is a no-op.
	if _, changed, err := reopened.SetRunMode("chat-a", RunModeOnDemand); err != nil || changed {
		t.Fatalf("repeat SetRunMode = (changed=%v, err=%v), want false/nil", changed, err)
	}

	psA, changed, err = reopened.SetConfig("chat-a", map[string]any{
		"server_url": "https://chat.example.invalid",
		"tls_verify": true,
	})
	if err != nil || !changed || psA.InstanceID != "550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("SetConfig = (%+v, %v, %v)", psA, changed, err)
	}

	// Delete (uninstall) drops only chat-new, preserving chat-a, chat-b, and unknown fields.
	deleted, err := reopened.Delete("chat-new")
	if err != nil || !deleted {
		t.Fatalf("Delete(chat-new) = (%v, %v), want (true, nil)", deleted, err)
	}
	if _, ok, err := reopened.Get("chat-new"); err != nil || ok {
		t.Fatalf("chat-new still present after delete: ok=%v err=%v", ok, err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if int(doc["schema_version"].(float64)) != 1 {
		t.Fatalf("schema_version = %v, want 1", doc["schema_version"])
	}
	if _, ok := doc["future_top"]; !ok {
		t.Fatal("future_top was dropped")
	}
	plugins := doc["plugins"].(map[string]any)
	if _, exists := plugins["chat-new"]; exists {
		t.Fatal("chat-new remained on disk after Delete")
	}
	chatA := plugins["chat-a"].(map[string]any)
	if chatA["future_plugin_field"] != "keep-me" {
		t.Fatalf("future_plugin_field was dropped: %#v", chatA)
	}
	if _, ok := plugins["chat-b"]; !ok {
		t.Fatal("chat-b was dropped")
	}

	// EffectiveRunMode resolution precedence: state override > manifest > background default.
	if (PluginState{}).EffectiveRunMode("") != RunModeBackground {
		t.Fatal("default EffectiveRunMode should be background")
	}
	if (PluginState{}).EffectiveRunMode(RunModeOnDemand) != RunModeOnDemand {
		t.Fatal("manifest on-demand should apply when state override is empty")
	}
}

func TestStateStoreRefusesWriteOnNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), StateFileName)
	newer := `{
  "schema_version": 2,
  "plugins": {
    "chat-a": {
      "instance_id": "550e8400-e29b-41d4-a716-446655440000",
      "enabled": true
    }
  }
}`
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStateStore(path)

	// Reads still work on newer schema.
	ps, ok, err := store.Get("chat-a")
	if err != nil || !ok || !ps.Enabled {
		t.Fatalf("Get on schema 2 = (%+v, %v, %v), want readable", ps, ok, err)
	}
	// Every write operation must fail with ErrNewerSchema without modifying disk.
	if _, _, err := store.SetEnabled("chat-a", false); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("SetEnabled err = %v, want ErrNewerSchema", err)
	}
	if _, _, err := store.SetRunMode("chat-a", RunModeOnDemand); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("SetRunMode err = %v, want ErrNewerSchema", err)
	}
	if _, _, err := store.SetConfig("chat-a", map[string]any{"a": "b"}); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("SetConfig err = %v, want ErrNewerSchema", err)
	}
	if _, err := store.Delete("chat-a"); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("Delete err = %v, want ErrNewerSchema", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(after)) != strings.TrimSpace(newer) {
		t.Fatalf("newer schema file was modified:\n%s", after)
	}
}
