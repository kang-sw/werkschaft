package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

// A global file written before the own-slot backend rule stores harness-own
// buckets that name another harness's backend. The tier matrix must show the
// backend the slot runs on, so saving the displayed row works, and werk's
// missing provider must stay visible in its selected leaf.
func TestSettingsTierMatrixHealsLegacyOwnBucketBackendsAndResaves(t *testing.T) {
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: "agents.tier", Harnesses: []string{"claude", "werk", "default"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	backend := &ConfigBackend{Catalog: catalog, Options: wsconfig.Options{
		CacheHome: filepath.Join(t.TempDir(), "cache"), ConfigHome: filepath.Join(t.TempDir(), "global"),
	}}
	path, err := wsconfig.GlobalPath(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const legacy = `{"schema_version":1,"agents":{"model_aliases":{"large":{
  "claude":{"backend":"agy","model":"opus","effort":"high"},
  "werk":{"backend":"claude","model":"glm-4.7"},
  "default":{"backend":"claude","model":"free-form"}}}}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	d := authFixture(t)
	d.config = backend
	own := "http://127.0.0.1:43210"

	snap := settingsRequest(t, d, http.MethodGet, "/api/config/snapshot", "", "")
	if snap.Code != http.StatusOK {
		t.Fatalf("snapshot = %d %s", snap.Code, snap.Body)
	}
	var view configSnapshot
	if err := json.Unmarshal(snap.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	selectedOf := func(harness string) map[string]any {
		t.Helper()
		for _, e := range view.Entries {
			if e.Key != "agents.tier" || e.Selectors["tier"] != "large" || e.Selectors["harness"] != harness {
				continue
			}
			for _, layer := range e.Layers {
				if layer.Scope != wsconfig.ScopeGlobal {
					continue
				}
				selected, _ := layer.Selected.(map[string]any)
				return selected
			}
		}
		t.Fatalf("no global selected leaf for %s", harness)
		return nil
	}
	claude := selectedOf("claude")
	if claude["backend"] != "claude" || claude["model"] != "opus" {
		t.Fatalf("claude row shown as %v, want the healed own backend", claude)
	}
	werk := selectedOf("werk")
	if werk["backend"] != nil && werk["backend"] != "" {
		t.Fatalf("werk row backend = %v, want omitted", werk["backend"])
	}
	if werk["provider"] != nil && werk["provider"] != "" {
		t.Fatalf("werk selected leaf hides the missing provider: %v", werk)
	}
	if def := selectedOf("default"); def["backend"] != "claude" {
		t.Fatalf("default bucket row = %v, want its free-form backend kept", def)
	}

	// Saving the row exactly as displayed succeeds and stores the healed value.
	body, _ := json.Marshal(map[string]any{"scope": "global", "key": "agents.tier",
		"selectors": map[string]string{"tier": "large", "harness": "claude"}, "value": claude})
	if got := settingsRequest(t, d, http.MethodPost, "/api/config/set", string(body), own); got.Code != http.StatusOK {
		t.Fatalf("re-saving the displayed claude row = %d %s", got.Code, got.Body)
	}
	files, err := wsconfig.FileLayers(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	if got := files[wsconfig.ScopeGlobal].Agents.ModelAliases["large"]["claude"]; got.Backend != "claude" || got.Model != "opus" {
		t.Fatalf("stored claude row = %+v", got)
	}
}
