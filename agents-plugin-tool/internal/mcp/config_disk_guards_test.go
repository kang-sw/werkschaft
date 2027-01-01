package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestDiskGuardConfigRegistryValidation(t *testing.T) {
	key := wslockremote.DiskGuardsConfigKey
	entry, ok := resolveConfigEntryForKey(key)
	if !ok || !entry.GlobalOnly() || !entry.RequiresLeadAuthority || !entry.ResolverBacked || entry.Structured || !entry.NoAgentVisible {
		t.Fatalf("disk guard registry contract: %+v, found=%v", entry, ok)
	}
	if entry.WriterTool != "config.tune" || entry.ResetTool != "config.tune" {
		t.Fatalf("scalar write/reset routes: %+v", entry)
	}
	if !wsdashboard.IsDaemonGlobalConfigKey(key) {
		t.Fatal("disk guard changes do not invalidate daemon global config")
	}
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"{}", `{"build":{}}`,
		`{"build":{"min_free_bytes":1,"require_guard":true,"backing_mounts":[{"path":"D:/cache","min_free_bytes":2}]}}`,
	} {
		t.Run("valid/"+raw, func(t *testing.T) {
			got, err := normalizeTuneScalar(entry, raw, true)
			if err != nil || got != raw {
				t.Fatalf("normalize=%q err=%v, want unchanged %q", got, err, raw)
			}
			op := wsconfigservice.Operation{Action: "set", Key: key, Value: raw}
			if _, err := catalog.Validate(wsconfig.ScopeGlobal, op); err != nil {
				t.Fatal(err)
			}
			for _, scope := range []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeRepo, wsconfig.ScopeProject} {
				if _, err := catalog.Validate(scope, op); err == nil {
					t.Fatalf("dashboard accepted %s write", scope)
				}
			}
		})
	}
	for _, raw := range []string{
		"{", "[]", "null", `{"build":null}`,
		`{"build":{"future":true}}`,
		`{"build":{"min_free_bytes":null}}`,
		`{"build":{"min_free_bytes":0}}`,
		`{"build":{"min_free_bytes":-1}}`,
		`{"build":{"min_free_bytes":9223372036854775808}}`,
		`{"build":{"require_guard":"true"}}`,
		`{"build":{"backing_mounts":[{"path":"relative","min_free_bytes":1}]}}`,
		`{"build":{"min_free_bytes":1,"backing_mounts":[{"path":"/volume"}]}}`,
		`{"build":{"backing_mounts":[{"path":"/volume","min_free_bytes":1,"future":true}]}}`,
	} {
		t.Run("invalid/"+raw, func(t *testing.T) {
			if _, err := normalizeTuneScalar(entry, raw, true); err == nil {
				t.Fatal("config.tune accepted invalid policy")
			}
			op := wsconfigservice.Operation{Action: "set", Key: key, Value: raw}
			if _, err := catalog.Validate(wsconfig.ScopeGlobal, op); err == nil {
				t.Fatal("dashboard accepted invalid policy")
			}
		})
	}
}
