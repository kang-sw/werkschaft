package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestConfigReviewRulesTuneCatalogAndScopes(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+configHome)

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 940100, root, nil))

	id := 1
	call := func(tool string, args map[string]any) string {
		t.Helper()
		id++
		resp := keyedCall(t, s, id, key, tool, args)
		if toolIsError(t, resp) {
			t.Fatalf("%s(%+v) failed: %s", tool, args, resp)
		}
		return toolText(t, resp)
	}
	tune := func(k, value, scope string) string {
		t.Helper()
		args := map[string]any{"key": k, "value": value}
		if scope != "" {
			args["scope"] = scope
		}
		return call("config.tune", args)
	}
	reset := func(k, scope string) {
		t.Helper()
		call("config.tune", map[string]any{"key": k, "scope": scope, "reset": true})
	}

	// Default scope for review.rules.* is project.
	if echo := tune("review.rules.custom", "Project custom", ""); !strings.Contains(echo, "[scope:project]") {
		t.Fatalf("expected default project scope, got: %s", echo)
	}

	// Five-scope precedence + "" tombstone + reset.
	tune("review.rules.lenses", "global lenses", "global")
	tune("review.rules.lenses", "repo lenses", "repo")
	tune("review.rules.lenses", "project lenses", "project")
	tune("review.rules.lenses", "session lenses", "session")

	opts := s.sessionConfigOptions(key)
	resolved, err := s.resolveReviewRulesVar(key, opts)
	if err != nil {
		t.Fatalf("resolveReviewRulesVar: %v", err)
	}
	if !strings.Contains(resolved, "- lenses [scope:session]: session lenses") {
		t.Fatalf("expected session winner, got:\n%s", resolved)
	}
	if !strings.Contains(resolved, "- default_posture [scope:builtin]:") {
		t.Fatalf("expected builtin default_posture, got:\n%s", resolved)
	}
	if !strings.Contains(resolved, "- custom [scope:project]: Project custom") {
		t.Fatalf("expected project custom slot, got:\n%s", resolved)
	}

	// Tombstone masks lower scopes.
	tune("review.rules.lenses", "", "session")
	resolved, err = s.resolveReviewRulesVar(key, opts)
	if err != nil {
		t.Fatalf("resolveReviewRulesVar after tombstone: %v", err)
	}
	if strings.Contains(resolved, "lenses") {
		t.Fatalf("expected tombstoned lenses slot hidden, got:\n%s", resolved)
	}

	// Resetting each scope reveals the next lower scope down to builtin.
	for _, tc := range []struct {
		remove string
		want   string
	}{
		{"session", "- lenses [scope:project]: project lenses"},
		{"project", "- lenses [scope:repo]: repo lenses"},
		{"repo", "- lenses [scope:global]: global lenses"},
		{"global", "- lenses [scope:builtin]:"},
	} {
		reset("review.rules.lenses", tc.remove)
		resolved, err = s.resolveReviewRulesVar(key, opts)
		if err != nil {
			t.Fatalf("resolveReviewRulesVar after reset %s: %v", tc.remove, err)
		}
		if !strings.Contains(resolved, tc.want) {
			t.Fatalf("after reset %s want %q in:\n%s", tc.remove, tc.want, resolved)
		}
	}

	// Verbatim preservation (no trim/lowercase).
	tune("review.rules.exact", "  Mixed Case\nRule  ", "session")
	r := s.sessionResolver(key, builtinConfigDefaults())
	if rv, err := r.Get(key, "review.rules.exact"); err != nil || rv.Value != "  Mixed Case\nRule  " || rv.Scope != wsconfig.ScopeSession {
		t.Fatalf("verbatim slot = %+v, err=%v", rv, err)
	}

	// Invalid key/value rejections.
	for _, args := range []map[string]any{
		{"key": "review.rules.", "value": "x"},
		{"key": "review.rules.Bad", "value": "x"},
		{"key": "review.rules.a.b", "value": "x"},
		{"key": "review.rules._bad", "value": "x"},
		{"key": "review.rules.-bad", "value": "x"},
		{"key": "review.rules.valid"},
		{"key": "review.rules.valid", "value": nil},
		{"key": "review.rules.valid", "value": 42},
	} {
		id++
		if resp := keyedCall(t, s, id, key, "config.tune", args); !toolIsError(t, resp) {
			t.Fatalf("config.tune accepted invalid args %+v: %s", args, resp)
		}
	}

	// Catalog exposes review.rules.<slot> with Kind=="review_rules" (not review_watermark).
	catalog := parseTuningCatalogResponse(t, keyedCall(t, s, 940199, key, "config.list", map[string]any{"format": "json"}))
	knob := requireTuningKnob(t, catalog, "review.rules.<slot>")
	if knob.Kind != "review_rules" {
		t.Fatalf("knob.Kind = %q, want review_rules", knob.Kind)
	}
	if !knob.RepoScope || knob.Reset == nil || fieldEnum(knob.SelectorFields, "harness") != nil {
		t.Fatalf("unexpected review.rules.<slot> knob metadata: %+v", knob)
	}
	rawCurrent := mustMarshalJSON(t, knob.Current)
	for _, slot := range []string{"default_posture", "high_risk", "lenses", "sage", "sweep"} {
		want := `"key":"` + wsconfig.ReviewRulePrefix + slot + `"`
		if !strings.Contains(rawCurrent, want) {
			t.Errorf("catalog current missing built-in slot %s: %s", slot, rawCurrent)
		}
	}
}

func TestReviewRulesPlaybookInjectionAndFailClosed(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+configHome)

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 940200, root, nil))

	withRulesData := []byte("---\nname: with-rules\nrole: leaf\ntier: small\nvariables:\n  - ReviewRules\n---\n\nRules:\n{{.ReviewRules}}\n")
	withoutRulesData := []byte("---\nname: without-rules\nrole: leaf\ntier: small\n---\n\nPlain body.\n")
	sumHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	manifestBytes, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"files": map[string]string{
			"with-rules/with-rules.md":       sumHex(withRulesData),
			"without-rules/without-rules.md": sumHex(withoutRulesData),
		},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	mapFS := fstest.MapFS{
		"manifest.json":                  &fstest.MapFile{Data: manifestBytes},
		"with-rules/with-rules.md":       &fstest.MapFile{Data: withRulesData},
		"without-rules/without-rules.md": &fstest.MapFile{Data: withoutRulesData},
	}

	opts := s.sessionConfigOptions(key)

	// buildPlaybookVars: non-declaring rejects caller-supplied ReviewRules.
	if _, err := buildPlaybookVars(nil, map[string]string{"ReviewRules": "spoof"}, "codex", nil, "small", opts, "", "ws", nil, "ignored"); err == nil {
		t.Fatal("expected ErrUndeclaredVar for ReviewRules on non-declaring playbook")
	} else {
		var undeclared wsrsrc.ErrUndeclaredVar
		if !errors.As(err, &undeclared) || undeclared.Name != "ReviewRules" {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// buildPlaybookVars: non-declaring omits ReviewRules even when server passes one.
	varsNoDecl, err := buildPlaybookVars(nil, nil, "codex", nil, "small", opts, "", "ws", nil, "should-not-appear")
	if err != nil {
		t.Fatalf("buildPlaybookVars(no decl): %v", err)
	}
	if _, exists := varsNoDecl["ReviewRules"]; exists {
		t.Fatalf("ReviewRules leaked into non-declaring playbook vars: %+v", varsNoDecl)
	}

	// buildPlaybookVars: declaring overwrites caller-supplied spoof value and substitutes empty fallback.
	varsEmpty, err := buildPlaybookVars([]string{"ReviewRules"}, map[string]string{"ReviewRules": "spoof"}, "codex", nil, "small", opts, "", "ws", nil, "")
	if err != nil {
		t.Fatalf("buildPlaybookVars(decl empty): %v", err)
	}
	if varsEmpty["ReviewRules"] != emptyReviewRulesFallback {
		t.Fatalf("empty ReviewRules = %q, want %q", varsEmpty["ReviewRules"], emptyReviewRulesFallback)
	}

	// renderPlaybookBodyForCaller: declaring playbook gets server-resolved rules, overwriting spoof.
	body, _, err := renderPlaybookBodyForCaller(s, key, "", mapFS, "with-rules", map[string]string{"ReviewRules": "SPOOFED"}, opts, "", "", "", nil, "", false)
	if err != nil {
		t.Fatalf("render with-rules: %v", err)
	}
	if strings.Contains(body, "SPOOFED") {
		t.Fatalf("caller-supplied ReviewRules was not overwritten:\n%s", body)
	}
	for _, slot := range []string{"default_posture", "high_risk", "lenses", "sage", "sweep"} {
		if !strings.Contains(body, "- "+slot+" [scope:builtin]:") {
			t.Errorf("rendered body missing built-in slot %s:\n%s", slot, body)
		}
	}

	// renderPlaybookBodyForCaller: non-declaring playbook rejects caller-supplied ReviewRules.
	if _, _, err := renderPlaybookBodyForCaller(s, key, "", mapFS, "without-rules", map[string]string{"ReviewRules": "SPOOFED"}, opts, "", "", "", nil, "", false); err == nil {
		t.Fatal("expected ErrUndeclaredVar rendering without-rules with ReviewRules")
	} else {
		var undeclared wsrsrc.ErrUndeclaredVar
		if !errors.As(err, &undeclared) || undeclared.Name != "ReviewRules" {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	// All slots tombstoned -> non-empty fallback, no ErrUnprovidedVar.
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	for _, slot := range []string{"default_posture", "high_risk", "lenses", "sage", "sweep"} {
		if err := resolver.Set(wsconfig.ReviewRulePrefix+slot, "", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
			t.Fatalf("tombstone %s: %v", slot, err)
		}
	}
	bodyHidden, _, err := renderPlaybookBodyForCaller(s, key, "", mapFS, "with-rules", nil, opts, "", "", "", nil, "", false)
	if err != nil {
		t.Fatalf("render all-tombstoned with-rules: %v", err)
	}
	if !strings.Contains(bodyHidden, emptyReviewRulesFallback) {
		t.Fatalf("expected fallback %q, got:\n%s", emptyReviewRulesFallback, bodyHidden)
	}

	// Malformed committed repo config fails closed on declaring playbook.
	mustWrite(t, root, ".ws-workflow/config.json", "{not valid json\n")
	if _, _, err := renderPlaybookBodyForCaller(s, key, "", mapFS, "with-rules", nil, opts, "", "", "", nil, "", false); err == nil {
		t.Fatal("expected config-load error on malformed .ws-workflow/config.json")
	}
}

func TestConfigReviewRulesBuiltinSageDesignAutoAndOffOverride(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+configHome)

	if got := builtinConfigDefaults()[wsconfig.ItemSageReviewDesign]; got != "auto" {
		t.Fatalf("builtin ItemSageReviewDesign = %q, want auto", got)
	}

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 940300, root, nil))

	cfg, err := s.resolveSageReviewConfig(key)
	if err != nil {
		t.Fatalf("resolveSageReviewConfig default: %v", err)
	}
	if cfg.Design != "auto" {
		t.Fatalf("default Design = %q, want auto", cfg.Design)
	}

	if resp := keyedCall(t, s, 1, key, "config.tune", map[string]any{
		"key":   wsconfig.ItemSageReviewDesign,
		"value": "off",
		"scope": "project",
	}); toolIsError(t, resp) {
		t.Fatalf("config.tune off failed: %s", resp)
	}
	cfg, err = s.resolveSageReviewConfig(key)
	if err != nil {
		t.Fatalf("resolveSageReviewConfig off: %v", err)
	}
	if cfg.Design != "off" {
		t.Fatalf("explicit override Design = %q, want off", cfg.Design)
	}
}
