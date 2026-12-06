package wsconfigservice_test

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestCompactionHostedClaudeProvenance(t *testing.T) {
	const key = "compaction.lead_advisory"
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{{Key: key, Default: wsconfig.CompactionDefaults[key], Compaction: true, Harnesses: []string{"claude"}, LegacyKey: func(h string) string { return wsagent.BuiltinCompaction(h).LegacyKey(key) }}})
	if err != nil {
		t.Fatal(err)
	}
	for _, legacyScope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		t.Run(string(legacyScope), func(t *testing.T) {
			layers := wsconfigservice.Layers{Files: map[wsconfig.Scope]wsconfig.Config{legacyScope: {Overrides: map[string]string{"claude.compaction_advisory_percent": "10%", "claude.compaction_advisory_enabled": "false"}}}, SessionAvailable: true, Session: wsconfigservice.SessionLayer{Effective: map[string]string{}, Own: map[string]string{}}}
			check := func(want string, scope wsconfig.Scope, bucket string) {
				t.Helper()
				e := catalog.Entry(key, map[string]string{"harness": "claude"}, wsconfig.ScopeProject, layers)
				if e.Value != want || e.SourceScope != scope || e.SourceBucket != bucket {
					t.Fatalf("%+v", e)
				}
			}
			check("70%|200k", wsconfig.ScopeBuiltin, "")
			for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject, wsconfig.ScopeSession} {
				values := map[string]string{key: "60%"}
				if scope == legacyScope {
					values["claude.compaction_advisory_percent"] = "10%"
				}
				if scope == wsconfig.ScopeSession {
					layers.Session = wsconfigservice.SessionLayer{Effective: values, Own: values}
				} else {
					layers.Files[scope] = wsconfig.Config{Overrides: values}
				}
				check("60%", scope, "")
				values[key+".claude"] = "65%"
				check("65%", scope, "claude")
			}
		})
	}
}
