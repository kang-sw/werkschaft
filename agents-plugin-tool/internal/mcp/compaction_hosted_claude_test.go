package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

type claudeAdvisorySession map[string]string

func (s claudeAdvisorySession) GetOverride(_, key string) (string, bool) {
	v, ok := s[key]
	return v, ok
}

func TestCompactionHostedClaudeResolutionAndSettings(t *testing.T) {
	t.Parallel()

	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	const key = "compaction.lead_advisory"
	for _, legacyScope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		t.Run(string(legacyScope), func(t *testing.T) {
			opts := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
			session := claudeAdvisorySession{}
			resolver := wsconfig.NewResolver(opts, nil, session, nil)
			layers := wsconfigservice.Layers{Files: map[wsconfig.Scope]wsconfig.Config{}, SessionAvailable: true, Session: wsconfigservice.SessionLayer{Effective: session, Own: session}}
			set := func(scope wsconfig.Scope, k, v string) {
				t.Helper()
				if scope == wsconfig.ScopeSession {
					session[k] = v
					return
				}
				if err := resolver.Set(k, v, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
					t.Fatal(err)
				}
				cfg := layers.Files[scope]
				if cfg.Overrides == nil {
					cfg.Overrides = map[string]string{}
				}
				cfg.Overrides[k] = v
				layers.Files[scope] = cfg
			}
			set(legacyScope, "claude.compaction_advisory_percent", "10%")
			set(legacyScope, "claude.compaction_advisory_enabled", "false")
			check := func(want string, scope wsconfig.Scope, bucket string) {
				t.Helper()
				rv, answered, err := resolveCompactionValue(&resolver, "session", key, "claude")
				wantKey := key
				if bucket != "" {
					wantKey += "." + bucket
				}
				if err != nil || rv.Value != want || rv.Scope != scope || answered != wantKey {
					t.Fatalf("MCP: %+v %s %v", rv, answered, err)
				}
				entry := catalog.Entry(key, map[string]string{"harness": "claude"}, wsconfig.ScopeProject, layers)
				if entry.Value != want || entry.SourceScope != scope || entry.SourceBucket != bucket {
					t.Fatalf("Settings: %+v", entry)
				}
			}
			check("70%|200k", wsconfig.ScopeBuiltin, "")
			for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeRepo, wsconfig.ScopeProject, wsconfig.ScopeSession} {
				set(scope, key, "60%")
				check("60%", scope, "")
				set(scope, key+".claude", "65%")
				check("65%", scope, "claude")
			}
		})
	}
}
