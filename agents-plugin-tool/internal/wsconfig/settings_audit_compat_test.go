package wsconfig

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSettingsAuditRawUnknownKeySurvivesGlobalWrite(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	const key = "dashboard.audit_raw_cap_mib"
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"overrides":{"dashboard.audit_raw_cap_mib":"512"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	// This package has no MCP declaration for the new key. The legacy Config
	// struct knows the overrides map and preserves its unknown members.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var legacy Config
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy.Overrides["workflow.lang"] = "English"
	raw, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(opts, nil, nil, nil)
	if err := r.Set("workflow.lang", "Korean", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	files, err := FileLayers(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := files[ScopeGlobal].Overrides[key]; got != "512" {
		t.Fatalf("RAW override lost: %q", got)
	}
}
