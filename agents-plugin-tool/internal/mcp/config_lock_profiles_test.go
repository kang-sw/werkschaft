package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"testing"
)

func TestConfigLockProfilesValidation(t *testing.T) {
	t.Parallel()

	entry, ok := resolveConfigEntryForKey(wslockremote.ProfilesConfigKey)
	if !ok || !entry.GlobalOnly() || !entry.RequiresLeadAuthority || entry.Structured {
		t.Fatalf("%+v", entry)
	}
	for _, raw := range []string{`[]`, `{"build":{"host":"-oProxyCommand=evil","remote_root":"/srv"}}`, `{`,
		`{"build":{"host":"host","remote_root":"/srv","default_timeout_sec":604801}}`,
		`{"build":{"host":"host","remote_root":"/srv","future":true}}`} {
		if _, err := normalizeTuneScalar(entry, raw, true); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	op := wsconfigservice.Operation{Action: "set", Key: wslockremote.ProfilesConfigKey, Value: `{"build":{"host":"build-host","remote_root":"/srv/build"}}`}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeRepo, wsconfig.ScopeProject, wsconfig.ScopeSession} {
		if _, err := catalog.Validate(scope, op); err == nil {
			t.Fatalf("dashboard accepted %s", scope)
		}
	}
	if _, err := catalog.Validate(wsconfig.ScopeGlobal, op); err != nil {
		t.Fatal(err)
	}
}
