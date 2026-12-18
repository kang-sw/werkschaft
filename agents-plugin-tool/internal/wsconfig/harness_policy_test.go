package wsconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type disabledHarnessSessionReader struct {
	value string
}

func (r disabledHarnessSessionReader) GetOverride(sessionKey, itemKey string) (string, bool) {
	if sessionKey == "s1" && itemKey == ItemAgentDisabledHarnesses {
		return r.value, true
	}
	return "", false
}

func writeDisabledHarnessConfig(t *testing.T, path, raw string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledHarnessPolicyReadsOnlyGlobalScalar(t *testing.T) {
	opts := Options{
		ConfigHome:  filepath.Join(t.TempDir(), "config"),
		CacheHome:   filepath.Join(t.TempDir(), "cache"),
		ProjectRoot: t.TempDir(),
		RepoRoot:    t.TempDir(),
	}
	if !GlobalOnly(ItemAgentDisabledHarnesses) || DefaultScope(ItemAgentDisabledHarnesses) != ScopeGlobal {
		t.Fatalf("disabled harness key scope: globalOnly=%v default=%s", GlobalOnly(ItemAgentDisabledHarnesses), DefaultScope(ItemAgentDisabledHarnesses))
	}
	session := disabledHarnessSessionReader{value: "agy"}
	resolver := NewResolver(opts, nil, session, nil)

	if policy := LoadHarnessPolicy(opts); policy.Disabled("claude") || policy.Check("claude") != nil {
		t.Fatal("empty policy disabled a harness")
	}
	for _, scope := range []Scope{ScopeProject, ScopeRepo, ScopeSession} {
		if err := resolver.Set(ItemAgentDisabledHarnesses, "claude", SetOptions{ExplicitScope: scope, SessionKey: "s1"}); err == nil || !strings.Contains(err.Error(), "global-only") {
			t.Fatalf("%s write = %v, want global-only refusal", scope, err)
		}
	}
	if err := resolver.Set(ItemAgentDisabledHarnesses, "claude, codex", SetOptions{}); err != nil {
		t.Fatalf("global scalar write: %v", err)
	}
	globalPath, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	projectPath, err := Path(opts)
	if err != nil {
		t.Fatal(err)
	}
	writeDisabledHarnessConfig(t, projectPath, `{"schema_version":1,"overrides":{"`+ItemAgentDisabledHarnesses+`":"werk"}}`)
	writeDisabledHarnessConfig(t, filepath.Join(opts.RepoRoot, ".ws-workflow", "config.json"), `{"schema_version":1,"overrides":{"`+ItemAgentDisabledHarnesses+`":"werk"}}`)

	policy := LoadHarnessPolicy(opts)
	for _, name := range []string{"claude", "CODEX"} {
		if !policy.Disabled(name) {
			t.Fatalf("policy did not disable %q", name)
		}
		err := policy.Check(name)
		if !errors.Is(err, ErrDisabledHarness) || !strings.Contains(err.Error(), "disabled_harness") || !strings.Contains(err.Error(), strings.ToLower(name)) || !strings.Contains(err.Error(), "Harness adapters settings") {
			t.Fatalf("Check(%q) = %v, want wrapped ErrDisabledHarness naming the harness and Harness adapters settings", name, err)
		}
	}
	for _, name := range []string{"agy", "werk", "pi-rpc"} {
		if policy.Disabled(name) || policy.Check(name) != nil {
			t.Fatalf("project/repo/session value shadowed the global policy for %q", name)
		}
	}
	got, err := resolver.Get("s1", ItemAgentDisabledHarnesses)
	if err != nil || got.Value != "claude, codex" || got.Scope != ScopeGlobal {
		t.Fatalf("global-only read = %+v, %v; want global claude, codex", got, err)
	}

	// The raw scalar is T0 storage; wsconfig itself does not validate names.
	if err := resolver.Set(ItemAgentDisabledHarnesses, "claude,123,bogus", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("raw invalid scalar write: %v", err)
	}
	raw := LoadHarnessPolicy(opts)
	if !raw.Disabled("claude") || !raw.Disabled("123") || raw.Disabled("codex") {
		t.Fatalf("raw scalar policy disabled set mismatch")
	}
	if err := raw.Check("claude"); !errors.Is(err, ErrDisabledHarness) {
		t.Fatalf("raw scalar Check(claude) = %v", err)
	}

	if err := resolver.Unset(ItemAgentDisabledHarnesses, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatalf("reset global scalar: %v", err)
	}
	if got, err := resolver.Get("s1", ItemAgentDisabledHarnesses); err != nil || got.Value != "" || got.Scope != ScopeBuiltin {
		t.Fatalf("reset read = %+v, %v; want builtin empty", got, err)
	}
	cleared := LoadHarnessPolicy(opts)
	for _, name := range []string{"claude", "codex", "agy", "werk", "pi-rpc", "123"} {
		if cleared.Disabled(name) || cleared.Check(name) != nil {
			t.Fatalf("reset did not clear %q", name)
		}
	}
	if _, err := os.Stat(globalPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("stat global config: %v", err)
	}
}

func TestDisabledHarnessResolveAgentAliasFallbackAndPiRedirect(t *testing.T) {
	opts := Options{
		ConfigHome:  filepath.Join(t.TempDir(), "config"),
		CacheHome:   filepath.Join(t.TempDir(), "cache"),
		ProjectRoot: t.TempDir(),
	}
	// The default medium bucket is overridden to claude; codex keeps its own.
	if _, err := SetGlobalAgentsTierForHarness(opts, "medium", "claude", "claude-medium", "", "high"); err != nil {
		t.Fatalf("set default medium: %v", err)
	}
	resolver := NewResolver(opts, nil, nil, nil)
	setDisabled := func(value string) {
		t.Helper()
		if err := resolver.Set(ItemAgentDisabledHarnesses, value, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
			t.Fatalf("disable %q: %v", value, err)
		}
	}
	resetDisabled := func() {
		t.Helper()
		if err := resolver.Unset(ItemAgentDisabledHarnesses, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
			t.Fatalf("reset disabled harnesses: %v", err)
		}
	}

	// Disabling claude skips the default medium target and falls back to codex.
	setDisabled("claude")
	backend, model, effort, from, err := ResolveAgentTierForHarness(opts, "medium", "werk")
	if err != nil || backend != "codex" || model != "gpt-6.1-terra" || effort != "high" || from != "codex" {
		t.Fatalf("alias fallback = %s/%s/%s from %q, %v; want codex fallback", backend, model, effort, from, err)
	}
	if _, _, _, _, err := ResolveAgentTierForHarness(opts, "medium", "claude"); !errors.Is(err, ErrDisabledHarness) {
		t.Fatalf("explicit disabled claude = %v, want ErrDisabledHarness", err)
	}
	setDisabled("claude,codex")
	if _, _, _, _, err := ResolveAgentTierForHarness(opts, "medium", "werk"); !errors.Is(err, ErrDisabledHarness) {
		t.Fatalf("all fallback targets disabled = %v, want ErrDisabledHarness", err)
	}
	resetDisabled()
	backend, model, effort, from, err = ResolveAgentTierForHarness(opts, "medium", "werk")
	if err != nil || backend != "claude" || model != "claude-medium" || effort != "high" || from != "default" {
		t.Fatalf("restored default fallback = %s/%s/%s from %q, %v", backend, model, effort, from, err)
	}

	// Stored pi redirects to werk; a fresh direct pi argument expands to pi-rpc.
	if DirectTierHarness("pi") != "pi-rpc" || policyConcreteHarness("pi", false) != "werk" || policyConcreteHarness("pi", true) != "pi-rpc" {
		t.Fatal("pi direct/stored alias mapping changed")
	}
	setDisabled("pi-rpc")
	if backend, model, effort, from, err = ResolveAgentTierForHarness(opts, "small", "pi"); err != nil || backend != "codex" || model != "gpt-5.6-luna" || effort != "high" || from != "default" {
		t.Fatalf("stored pi with pi-rpc disabled = %s/%s/%s from %q, %v; want werk-usable resolution", backend, model, effort, from, err)
	}
	if _, _, _, _, err := ResolveAgentTierForHarness(opts, "small", DirectTierHarness("pi")); !errors.Is(err, ErrDisabledHarness) {
		t.Fatalf("direct pi with pi-rpc disabled = %v, want ErrDisabledHarness", err)
	}
	if backend, _, _, err := ResolveAgentForHarnessConfig(opts, "small", "pi", "", ""); !errors.Is(err, ErrDisabledHarness) {
		t.Fatalf("explicit backend pi with pi-rpc disabled = %s, %v; want ErrDisabledHarness", backend, err)
	}
	if _, _, _, err := ResolveAgentForHarnessConfig(opts, "small", "", "", "pi"); err != nil {
		t.Fatalf("stored harness pi with pi-rpc disabled = %v, want werk resolution", err)
	}

	resetDisabled()
	if _, err := SetGlobalAgentsTierForHarness(opts, "small", "pi-rpc", "pi-small", "pi-rpc", "low"); err != nil {
		t.Fatalf("set pi-rpc small: %v", err)
	}
	setDisabled("werk")
	if _, _, _, _, err := ResolveAgentTierForHarness(opts, "small", "pi"); !errors.Is(err, ErrDisabledHarness) {
		t.Fatalf("stored pi with werk disabled = %v, want ErrDisabledHarness", err)
	}
	if backend, model, _, from, err := ResolveAgentTierForHarness(opts, "small", DirectTierHarness("pi")); err != nil || backend != "pi-rpc" || model != "pi-small" || from != "pi-rpc" {
		t.Fatalf("direct pi with werk disabled = %s/%s from %q, %v; want pi-rpc resolution", backend, model, from, err)
	}
	if backend, model, _, err := ResolveAgentForHarnessConfig(opts, "small", "pi", "", ""); err != nil || backend != "pi-rpc" || model != "pi-small" {
		t.Fatalf("explicit backend pi with werk disabled = %s/%s, %v; want pi-rpc resolution", backend, model, err)
	}
}
