package mcp

import (
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestConfigLockProfilesValidation(t *testing.T) {
	t.Parallel()

	entry, ok := resolveConfigEntryForKey(wslockremote.ProfilesConfigKey)
	if !ok || !entry.GlobalOnly() || !entry.RequiresLeadAuthority || entry.Structured {
		t.Fatalf("%+v", entry)
	}
	invalid := []string{`[]`, `{"build":{"host":"-oProxyCommand=evil","remote_root":"/srv"}}`, `{`,
		`{"build":{"host":"host","remote_root":"/srv","default_timeout_sec":604801}}`,
		`{"build":{"host":"host","remote_root":"/srv","future":true}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":null}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":"inspect*"}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":1}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":{}}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":[null]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":[1]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["inspect["]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["inspect*["]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["inspect[.exe"]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":[".exe"]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["*"]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["*.exe"]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["?*"]}}`,
		`{"build":{"host":"host","remote_root":"/srv","guard_process_globs":["*?"]}}`,
	}
	many := make([]string, 128)
	for i := range many {
		many[i] = "lit.exe"
	}
	combined, err := json.Marshal(map[string]any{"build": map[string]any{"host": "host", "remote_root": "/srv", "guard_processes": many, "guard_process_globs": []string{"app*"}}})
	if err != nil {
		t.Fatal(err)
	}
	invalid = append(invalid, string(combined))
	for _, raw := range invalid {
		if _, err := normalizeTuneScalar(entry, raw, true); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	valid := []string{
		`{"build":{"host":"build-host","remote_root":"/srv/build","guard_processes":["*","[","inspect*"]}}`,
		`{"build":{"host":"build-host","remote_root":"/srv/build","guard_processes":["*","["],"guard_process_globs":["inspect*","tgv-*.exe","app-?","[*]","*??"]}}`,
	}
	for _, raw := range valid {
		got, err := normalizeTuneScalar(entry, raw, true)
		if err != nil || got != raw {
			t.Fatalf("normalizeTuneScalar(%q) = %q, %v", raw, got, err)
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
	validOp := wsconfigservice.Operation{Action: "set", Key: wslockremote.ProfilesConfigKey, Value: valid[1]}
	if _, err := catalog.Validate(wsconfig.ScopeGlobal, validOp); err != nil {
		t.Fatalf("dashboard rejected valid globs: %v", err)
	}
	invalidOp := wsconfigservice.Operation{Action: "set", Key: wslockremote.ProfilesConfigKey, Value: `{"build":{"host":"build-host","remote_root":"/srv/build","guard_process_globs":["*"]},"other":{"host":"other-host","remote_root":"/srv/other-edited"}}`}
	if _, err := catalog.Validate(wsconfig.ScopeGlobal, invalidOp); err == nil {
		t.Fatal("dashboard accepted invalid glob in whole-map resave")
	}
}
