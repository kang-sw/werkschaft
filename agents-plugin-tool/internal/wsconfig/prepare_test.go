package wsconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// prepareItems lists each prepare key with its scope contract and two valid
// values.
var prepareItems = []struct {
	key           string
	defaultScope  Scope
	allowed       []Scope
	builtin       string
	value, second string
}{
	{ItemPrepareMode, ScopeProject, []Scope{ScopeSession, ScopeProject, ScopeGlobal}, "off", "shadow", "enforce"},
	{ItemPrepareTimeoutSec, ScopeGlobal, []Scope{ScopeProject, ScopeGlobal}, "180", "240", "300"},
}

func prepareResolver(opts Options, store *fakeSessionStore) Resolver {
	return NewResolver(opts, map[string]string{ItemPrepareMode: "off", ItemPrepareTimeoutSec: "180"}, store, store)
}

func prepareOptions(t *testing.T) Options {
	t.Helper()
	return Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
}

// seedOverride hand-writes one override at a scope, past the resolver's scope
// check.
func seedOverride(t *testing.T, opts Options, store *fakeSessionStore, scope Scope, key, value string) {
	t.Helper()
	if scope == ScopeSession {
		if err := store.SetOverride("s1", key, value); err != nil {
			t.Fatal(err)
		}
		return
	}
	path, ok := RepoPath(opts)
	if scope != ScopeRepo {
		stored, err := storedScopePath(opts, scope)
		path, ok = stored, err == nil
	}
	if !ok {
		t.Fatalf("no config path at %s", scope)
	}
	raw, err := json.Marshal(map[string]any{"schema_version": 1, "overrides": map[string]string{key: value}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidatePath(path)
}

// Every (key, scope) pair: an allowed scope sets, resolves, and unsets; any
// other scope refuses both writes, and a value found there anyway is ignored
// by every reader and reported by ForbiddenOverrideScopes.
func TestPrepareAllowedScopesMatrix(t *testing.T) {
	for _, item := range prepareItems {
		if got := AllowedScopes(item.key); !slices.Equal(got, item.allowed) {
			t.Fatalf("AllowedScopes(%s) = %v, want %v", item.key, got, item.allowed)
		}
		if got := DefaultScope(item.key); got != item.defaultScope {
			t.Fatalf("DefaultScope(%s) = %s, want %s", item.key, got, item.defaultScope)
		}
		if RepoScoped(item.key, true) {
			t.Fatalf("%s is repo scoped", item.key)
		}
		for _, scope := range storageScopes {
			t.Run(item.key+"/"+string(scope), func(t *testing.T) {
				opts, store := prepareOptions(t), newFakeSessionStore()
				r := prepareResolver(opts, store)
				at := SetOptions{ExplicitScope: scope, SessionKey: "s1"}
				check := func(want string, wantScope Scope, wantForbidden []Scope) {
					t.Helper()
					got, err := r.Get("s1", item.key)
					if err != nil || got.Value != want || got.Scope != wantScope {
						t.Fatalf("Get = %+v, %v; want %s at %s", got, err, want, wantScope)
					}
					listed, err := r.ListScalars("s1", item.key)
					if err != nil || len(listed) != 1 || listed[0].Value != want || listed[0].Scope != wantScope {
						t.Fatalf("ListScalars = %+v, %v; want %s at %s", listed, err, want, wantScope)
					}
					forbidden, err := r.ForbiddenOverrideScopes("s1", item.key)
					if err != nil || !slices.Equal(forbidden, wantForbidden) {
						t.Fatalf("ForbiddenOverrideScopes = %v, %v; want %v", forbidden, err, wantForbidden)
					}
				}

				allowed := slices.Contains(item.allowed, scope)
				if ScopeAllowed(item.key, scope) != allowed {
					t.Fatalf("ScopeAllowed = %t, want %t", !allowed, allowed)
				}
				if allowed {
					if err := r.Set(item.key, item.value, at); err != nil {
						t.Fatal(err)
					}
					check(item.value, scope, nil)
					if err := r.Unset(item.key, at); err != nil {
						t.Fatal(err)
					}
					check(item.builtin, ScopeBuiltin, nil)
					return
				}

				seedOverride(t, opts, store, scope, item.key, item.value)
				check(item.builtin, ScopeBuiltin, []Scope{scope})
				for action, err := range map[string]error{"set": r.Set(item.key, item.second, at), "unset": r.Unset(item.key, at)} {
					if err == nil {
						t.Fatalf("%s at %s succeeded", action, scope)
					}
					want := []string{item.key, string(scope) + " scope"}
					for _, name := range item.allowed {
						want = append(want, string(name))
					}
					for _, part := range want {
						if !strings.Contains(err.Error(), part) {
							t.Errorf("%s error %q does not name %q", action, err, part)
						}
					}
				}
				// The refused writes left the stored value alone, and an
				// allowed layer below it still supplies the answer.
				if err := r.Set(item.key, item.second, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				check(item.second, ScopeGlobal, []Scope{scope})
			})
		}
	}
}

func TestPrepareScopelessWriteUsesDefaultScope(t *testing.T) {
	for _, item := range prepareItems {
		r := prepareResolver(prepareOptions(t), newFakeSessionStore())
		if err := r.Set(item.key, item.value, SetOptions{}); err != nil {
			t.Fatal(err)
		}
		if got, err := r.Get("", item.key); err != nil || got.Scope != item.defaultScope || got.Value != item.value {
			t.Errorf("%s scope-less write = %+v, %v; want %s", item.key, got, err, item.defaultScope)
		}
	}
}

// ForbiddenOverrideScopes reports in precedence order, and not at all for a
// key that accepts the scope.
func TestForbiddenOverrideScopesOrder(t *testing.T) {
	opts, store := prepareOptions(t), newFakeSessionStore()
	for _, scope := range []Scope{ScopeRepo, ScopeSession} {
		seedOverride(t, opts, store, scope, ItemPrepareTimeoutSec, "240")
	}
	r := prepareResolver(opts, store)
	if got, err := r.ForbiddenOverrideScopes("s1", ItemPrepareTimeoutSec); err != nil || !slices.Equal(got, []Scope{ScopeSession, ScopeRepo}) {
		t.Fatalf("forbidden scopes = %v, %v", got, err)
	}
	if got, err := r.ForbiddenOverrideScopes("", ItemPrepareTimeoutSec); err != nil || !slices.Equal(got, []Scope{ScopeRepo}) {
		t.Fatalf("forbidden scopes without a session = %v, %v", got, err)
	}
	seedOverride(t, opts, store, ScopeRepo, ItemWorkflowMode, "vanilla")
	if got, err := r.ForbiddenOverrideScopes("s1", ItemWorkflowMode); err != nil || len(got) != 0 {
		t.Fatalf("unrestricted key reported %v, %v", got, err)
	}
}

// Keys without a registered allowlist keep the scopes they had.
func TestAllowedScopesUnrestrictedKeysUnchanged(t *testing.T) {
	for key := range scopeRegistry {
		if _, restricted := allowedScopesRegistry[key]; restricted {
			continue
		}
		want := []Scope{ScopeSession, ScopeProject, ScopeRepo, ScopeGlobal}
		if GlobalOnly(key) {
			want = []Scope{ScopeGlobal}
		}
		if got := AllowedScopes(key); !slices.Equal(got, want) {
			t.Errorf("AllowedScopes(%s) = %v, want %v", key, got, want)
		}
		if got := RepoScoped(key, true); got == GlobalOnly(key) {
			t.Errorf("RepoScoped(%s) = %t", key, got)
		}
		if RepoScoped(key, false) {
			t.Errorf("RepoScoped(%s) is true outside the resolver", key)
		}
	}
	// The caller owns the slice.
	AllowedScopes(ItemPrepareMode)[0] = "changed"
	if got := AllowedScopes(ItemPrepareMode)[0]; got != ScopeSession {
		t.Fatalf("registry was changed through a returned slice: %s", got)
	}
	AllowedScopes(ItemWorkflowMode)[0] = "changed"
	if got := AllowedScopes(ItemWorkflowMode)[0]; got != ScopeSession {
		t.Fatalf("default scope list was changed through a returned slice: %s", got)
	}
}

func TestRegisterAllowedScopesRequiresAllowedDefault(t *testing.T) {
	const key = "test.bad_default"
	defer func() {
		if recover() == nil {
			t.Fatal("a default scope outside the allowlist was accepted")
		}
		if _, ok := scopeRegistry[key]; ok {
			t.Fatal("the refused registration changed the scope registry")
		}
	}()
	RegisterAllowedScopes(key, ScopeRepo, ScopeGlobal)
}

// Neither an unrelated current write nor a rewrite by a release that does not
// know the prepare keys drops them.
func TestPrepareOverridesOldWriterPreservation(t *testing.T) {
	for _, scope := range []Scope{ScopeGlobal, ScopeProject} {
		t.Run(string(scope), func(t *testing.T) {
			opts := prepareOptions(t)
			r := prepareResolver(opts, newFakeSessionStore())
			for _, item := range prepareItems {
				if err := r.Set(item.key, item.value, SetOptions{ExplicitScope: scope}); err != nil {
					t.Fatal(err)
				}
			}
			path, err := storedScopePath(opts, scope)
			if err != nil {
				t.Fatal(err)
			}
			check := func(stage string) {
				t.Helper()
				reopened := prepareResolver(opts, newFakeSessionStore())
				for _, item := range prepareItems {
					if got, err := reopened.Get("", item.key); err != nil || got.Value != item.value || got.Scope != scope {
						t.Fatalf("%s: %s = %+v, %v", stage, item.key, got, err)
					}
				}
			}

			if _, err := updateConfigFile(path, func(cfg *Config) error {
				cfg.Overrides["workflow.lang"] = "ko"
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			check("unrelated current write")

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var old preSummaryConfig
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			old.Overrides["workflow.lang"] = "ja"
			rewritten, err := json.Marshal(old)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, rewritten, 0o600); err != nil {
				t.Fatal(err)
			}
			InvalidatePath(path)
			check("old writer")
		})
	}
}

var prepareTestRoles = []TierRole{{Name: PrepareTierRole, Size: "small"}}

// A stored prepare node reads as a plain user node on a release without the
// role, survives that release's rewrite, and overrides the role on this one,
// each size on its own.
func TestPrepareRoleDowngradeAndLegacyBundleCompat(t *testing.T) {
	t.Run("stored_node", func(t *testing.T) {
		opts := prepareOptions(t)
		r := NewResolver(opts, nil, nil, nil)
		stored := json.RawMessage(`{"nodes":{"prepare":{"*":"codex.*","small":"claude.small","medium":"pi.large"}}}`)
		if err := r.SetStructured(ItemAgentTierRouting, stored, ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		path, err := r.StructuredScopePath(ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var old preSummaryConfig
		if err := json.Unmarshal(raw, &old); err != nil {
			t.Fatal(err)
		}
		resolveAll := func(inventory []TierRole, routing TierRouting, kind TierNodeKind) {
			t.Helper()
			graph := NewTierGraph(inventory, routing, nil, testHarnesses)
			if err := graph.Err(); err != nil {
				t.Fatal(err)
			}
			if i := slices.IndexFunc(graph.Nodes(), func(n TierNodeInfo) bool { return n.Name == PrepareTierRole && n.Kind == kind }); i < 0 {
				t.Fatalf("no prepare node of kind %s in %+v", kind, graph.Nodes())
			}
			for token, want := range map[string][2]string{
				"prepare:small": {"claude", "small"}, "prepare:medium": {"pi", "large"}, "prepare:large": {"codex", "large"},
			} {
				if got := mustResolve(t, graph, token, "agy"); got.Harness != want[0] || got.Size != want[1] {
					t.Fatalf("%s as %s = %+v, want %v", token, kind, got, want)
				}
			}
		}
		resolveAll(nil, mustRouting(t, string(old.StructuredOverrides[ItemAgentTierRouting])), TierNodeUser)

		old.Overrides = map[string]string{"workflow.lang": "ko"}
		rewritten, err := json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, rewritten, 0o600); err != nil {
			t.Fatal(err)
		}
		InvalidatePath(path)
		routing, err := LoadTierRouting(opts)
		if err != nil {
			t.Fatal(err)
		}
		resolveAll(prepareTestRoles, routing, TierNodeRole)
		// Multi-slot: a new per-size selector is a normal edit.
		if err := ValidateSingleSlotPointers(routing, TierRouting{}); err != nil {
			t.Fatalf("per-size prepare selectors refused: %v", err)
		}
	})

	t.Run("nothing_stored", func(t *testing.T) {
		graph := NewTierGraph(prepareTestRoles, TierRouting{}, nil, testHarnesses)
		for _, size := range []string{"small", "medium"} {
			if got := mustResolve(t, graph, "prepare:"+size, "codex"); got.Harness != "codex" || got.Size != size {
				t.Fatalf("prepare:%s = %+v, want codex %s", size, got, size)
			}
		}
	})

	for shape, bundle := range legacyBundleShapes {
		t.Run("bundle_"+shape, func(t *testing.T) {
			raw := `{"bundles":{"prepare":` + bundle + `},"nodes":{"mine":{"*":"prepare:*"}}}`
			for label, inventory := range map[string][]TierRole{"new": prepareTestRoles, "old": nil} {
				graph := NewTierGraph(inventory, mustRouting(t, raw), nil, testHarnesses)
				if err := graph.Err(); err != nil {
					t.Fatalf("%s inventory: %v", label, err)
				}
				for _, token := range []string{"mine:small", "prepare:small", "mine:medium", "prepare:medium"} {
					want := "legacy-m"
					if shape == "sized" {
						want = map[string]string{"small": "legacy-s", "medium": "legacy-md"}[strings.SplitN(token, ":", 2)[1]]
					}
					if got := mustResolve(t, graph, token, "codex"); got.Bundle != PrepareTierRole || got.Model != want {
						t.Fatalf("%s inventory %s = %+v, want bundle model %s", label, token, got, want)
					}
				}
			}
			if MissingGuardedTierTarget(PrepareTierRole, mustRouting(t, raw)) {
				t.Fatal("a stored bundle must satisfy the target guard")
			}
		})
	}

	t.Run("missing_target", func(t *testing.T) {
		inbound := `"mine":{"*":"prepare:*"}`
		dangling := mustRouting(t, `{"nodes":{`+inbound+`}}`)
		if !MissingGuardedTierTarget(PrepareTierRole, dangling) {
			t.Fatal("an unstored prepare target is not guarded")
		}
		if err := NewTierGraph(prepareTestRoles, dangling, nil, testHarnesses).Err(); err == nil || !strings.Contains(err.Error(), "store a prepare node") {
			t.Fatalf("dangling reference = %v, want the store-a-node refusal", err)
		}
		storedNode := mustRouting(t, `{"nodes":{`+inbound+`,"prepare":{"*":"codex.*"}}}`)
		if MissingGuardedTierTarget(PrepareTierRole, storedNode) {
			t.Fatal("a stored node must satisfy the target guard")
		}
		if err := NewTierGraph(prepareTestRoles, storedNode, nil, testHarnesses).Err(); err != nil {
			t.Fatal(err)
		}
	})
}
