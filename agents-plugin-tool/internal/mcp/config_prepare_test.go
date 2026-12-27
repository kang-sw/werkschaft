package mcp

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

var prepareStorageScopes = []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeGlobal}

// prepareConfigCases holds each prepare key's contract as config.get reports it.
var prepareConfigCases = []struct {
	key            string
	defaultScope   wsconfig.Scope
	allowed        []wsconfig.Scope
	value, builtin string
	invalid        []string
	repoValue      string
}{
	{
		key: wsconfig.ItemPrepareMode, defaultScope: wsconfig.ScopeProject,
		allowed: []wsconfig.Scope{wsconfig.ScopeSession, wsconfig.ScopeProject, wsconfig.ScopeGlobal},
		value:   "shadow", builtin: "off",
		invalid: []string{"on", "true", "0"}, repoValue: "enforce",
	},
	{
		key: wsconfig.ItemPrepareTimeoutSec, defaultScope: wsconfig.ScopeGlobal,
		allowed: []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeGlobal},
		value:   "240", builtin: "180",
		invalid: []string{"29", "601", "180.5", "-60", "abc", "3m"}, repoValue: "300",
	},
}

// config.tune sets and resets each prepare key at every allowed scope and
// refuses every other scope without storing anything.
func TestPrepareConfigTuneAllowedScopesMatrix(t *testing.T) {
	t.Parallel()
	s, _, lead := newParallelManifestServer(t)
	id := 951000
	tune := func(args map[string]any) (string, bool) {
		t.Helper()
		id++
		resp := keyedCall(t, s, id, lead, "config.tune", args)
		return toolText(t, resp), toolIsError(t, resp)
	}
	expect := func(stage, key, value string, scope wsconfig.Scope) {
		t.Helper()
		id++
		got := configGetJSON(t, s, id, map[string]any{"session_key": lead, "key": key})
		if got.Value != value || got.Scope != string(scope) {
			t.Fatalf("%s: %s = %+v, want %v at %s", stage, key, got, value, scope)
		}
	}
	for _, tc := range prepareConfigCases {
		expect("builtin", tc.key, tc.builtin, wsconfig.ScopeBuiltin)
		for _, scope := range prepareStorageScopes {
			stage := tc.key + " at " + string(scope)
			set, setFailed := tune(map[string]any{"key": tc.key, "scope": string(scope), "value": tc.value})
			if slices.Contains(tc.allowed, scope) {
				if setFailed {
					t.Fatalf("set %s: %s", stage, set)
				}
				expect("set "+stage, tc.key, tc.value, scope)
				if out, failed := tune(map[string]any{"key": tc.key, "scope": string(scope), "reset": true}); failed {
					t.Fatalf("reset %s: %s", stage, out)
				}
			} else {
				reset, resetFailed := tune(map[string]any{"key": tc.key, "scope": string(scope), "reset": true})
				if !setFailed || !resetFailed {
					t.Fatalf("%s: set refused %t, reset refused %t", stage, setFailed, resetFailed)
				}
				for _, out := range []string{set, reset} {
					if !strings.Contains(out, tc.key) || !strings.Contains(out, string(scope)+" scope") {
						t.Fatalf("%s refusal does not name the key and scope: %s", stage, out)
					}
				}
			}
			expect("after "+stage, tc.key, tc.builtin, wsconfig.ScopeBuiltin)
		}

		// Without a scope the write and the reset use the key's default scope.
		if out, failed := tune(map[string]any{"key": tc.key, "value": tc.value}); failed {
			t.Fatalf("scope-less set %s: %s", tc.key, out)
		}
		expect("scope-less set", tc.key, tc.value, tc.defaultScope)
		for _, bad := range tc.invalid {
			if out, failed := tune(map[string]any{"key": tc.key, "value": bad}); !failed {
				t.Errorf("%s accepted %q: %s", tc.key, bad, out)
			}
		}
		expect("after invalid values", tc.key, tc.value, tc.defaultScope)
		if out, failed := tune(map[string]any{"key": tc.key, "reset": true}); failed {
			t.Fatalf("scope-less reset %s: %s", tc.key, out)
		}
		expect("scope-less reset", tc.key, tc.builtin, wsconfig.ScopeBuiltin)
	}
	for _, bound := range []string{"30", "600"} {
		if out, failed := tune(map[string]any{"key": wsconfig.ItemPrepareTimeoutSec, "value": bound}); failed {
			t.Errorf("timeout bound %s refused: %s", bound, out)
		}
	}
}

// A prepare value committed to the repo file never applies, and the resolver
// can name where it was found.
func TestPrepareRepoFileValuesIgnored(t *testing.T) {
	t.Parallel()
	s, root, lead := newParallelManifestServer(t)
	overrides := map[string]string{}
	for _, tc := range prepareConfigCases {
		overrides[tc.key] = tc.repoValue
	}
	raw, err := json.Marshal(map[string]any{"schema_version": 1, "overrides": overrides})
	if err != nil {
		t.Fatal(err)
	}
	path, ok := wsconfig.RepoPath(s.sessionConfigOptions(lead))
	if !ok {
		t.Fatal("the session has no repo config path")
	}
	mustWrite(t, root, ".ws-workflow/config.json", string(raw))
	wsconfig.InvalidatePath(path)
	resolver := s.sessionResolver(lead, builtinConfigDefaults())
	for i, tc := range prepareConfigCases {
		if got := configGetJSON(t, s, 952000+i, map[string]any{"session_key": lead, "key": tc.key}); got.Value != tc.builtin || got.Scope != string(wsconfig.ScopeBuiltin) {
			t.Errorf("%s with a repo value = %+v, want the builtin", tc.key, got)
		}
		if got, err := resolver.ForbiddenOverrideScopes(lead, tc.key); err != nil || !slices.Equal(got, []wsconfig.Scope{wsconfig.ScopeRepo}) {
			t.Errorf("%s forbidden scopes = %v, %v; want repo", tc.key, got, err)
		}
	}
}

// The registry, the settings page catalog, and wsconfig agree on the scopes
// each prepare key accepts.
func TestPrepareDashboardAllowedScopes(t *testing.T) {
	t.Parallel()
	for _, pkg := range []string{"ws", "wsflow"} {
		catalog, err := DashboardConfigCatalog(pkg)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range prepareConfigCases {
			if got := registryEntryByKey(tc.key).AllowedScopes(); !slices.Equal(got, tc.allowed) {
				t.Errorf("%s registry scopes = %v, want %v", tc.key, got, tc.allowed)
			}
			for _, scope := range prepareStorageScopes {
				allowed, wantReason := slices.Contains(tc.allowed, scope), "scope_unsupported"
				if allowed {
					wantReason = ""
				}
				layers := wsconfigservice.Layers{SessionAvailable: true, Files: map[wsconfig.Scope]wsconfig.Config{scope: {}}}
				if entry := catalog.Entry(tc.key, nil, scope, layers); entry.Editable != allowed || entry.DisabledReason != wantReason {
					t.Errorf("%s %s at %s: editable %t, reason %q", pkg, tc.key, scope, entry.Editable, entry.DisabledReason)
				}
				_, err := catalog.Validate(scope, wsconfigservice.Operation{Key: tc.key, Action: "reset"})
				if allowed != (err == nil) || (!allowed && !errors.Is(err, wsconfigservice.ErrScope)) {
					t.Errorf("%s %s reset at %s = %v", pkg, tc.key, scope, err)
				}
			}
		}
	}
}

// config.resolve_agent accepts the prepare role at each fallback size, with
// nothing stored and with one size overridden.
func TestPrepareResolveAgent(t *testing.T) {
	t.Parallel()
	s, _, lead := newParallelManifestServer(t)
	id := 953000
	resolve := func(tier string) resolveAgentTierResult {
		t.Helper()
		id++
		resp := keyedCall(t, s, id, lead, "config.resolve_agent", map[string]any{"tier": tier, "harness": "codex", "format": "json"})
		if toolIsError(t, resp) {
			t.Fatalf("%s: %s", tier, toolText(t, resp))
		}
		var got resolveAgentTierResult
		if err := json.Unmarshal([]byte(toolText(t, resp)), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, size := range []string{"small", "medium"} {
		got, plain := resolve("prepare:"+size), resolve(size)
		if got.Model == "" || got.Backend != plain.Backend || got.Model != plain.Model || got.Effort != plain.Effort {
			t.Errorf("prepare:%s = %+v, want the plain %s binding %+v", size, got, size, plain)
		}
	}
	setRouting(t, s, `{"nodes":{"prepare":{"medium":"claude.large"}}}`)
	if got := resolve("prepare:medium"); got.Backend != "claude" {
		t.Errorf("overridden prepare:medium = %+v, want claude", got)
	}
	if got := resolve("prepare:small"); got.Backend != "codex" {
		t.Errorf("prepare:small followed the medium override: %+v", got)
	}
}
