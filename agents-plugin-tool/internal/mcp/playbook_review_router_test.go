package mcp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestPlaybookRenderGoldenReviewRouterAndBoundary(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)

	root := t.TempDir()
	initGit(t, root)
	cacheHome := filepath.Join(t.TempDir(), "cache")
	configHome := filepath.Join(t.TempDir(), "config")
	env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+configHome)

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(s.Close)
	key, _ := parseLoginResponse(t, callLogin(t, s, 941100, root, nil))
	s.observeHarness("test", "claude")

	rsrcFS := os.DirFS(shippedRsrcRootForTest())
	opts := s.sessionConfigOptions(key)

	// 1. Default render of shipped review-router receives all 5 built-in slots,
	// overwrites caller-supplied ReviewRules, renders at tier "small",
	// delegates: false (no Continuity tip), and leaves zero "{{." tokens.
	body, tier, err := renderPlaybookBodyForCaller(
		s, key, "", rsrcFS, "review-router",
		map[string]string{"ReviewRules": "CALLER-SPOOF-SHOULD-BE-OVERWRITTEN"},
		opts, "", "", "", nil, "", false,
	)
	if err != nil {
		t.Fatalf("render review-router: %v", err)
	}
	if tier != "small" {
		t.Fatalf("review-router tier = %q, want small", tier)
	}
	if strings.Contains(body, "{{.") {
		t.Fatalf("review-router retained unsubstituted placeholder:\n%s", body)
	}
	if strings.Contains(body, "Continuity tip") {
		t.Fatalf("review-router (delegates: false) unexpectedly included Continuity tip:\n%s", body)
	}
	if strings.Contains(body, "CALLER-SPOOF-SHOULD-BE-OVERWRITTEN") {
		t.Fatalf("caller-supplied ReviewRules leaked into rendered review-router:\n%s", body)
	}
	for _, slot := range []string{"default_posture", "high_risk", "lenses", "sage", "sweep"} {
		want := "- " + slot + " [scope:builtin]:"
		if !strings.Contains(body, want) {
			t.Errorf("review-router missing built-in slot %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "cross-version compatibility") {
		t.Errorf("review-router high_risk default missing downstream-neutral cross-version compatibility:\n%s", body)
	}
	if strings.Contains(body, "T3/T4") {
		t.Errorf("review-router leaked devenv-internal T3/T4 vocabulary:\n%s", body)
	}
	for _, field := range []string{"decision:", "lenses:", "tier:", "matched_rules:", "rationale:", "escalate:", "omitted:"} {
		if !strings.Contains(body, field) {
			t.Errorf("review-router missing structured output field %q", field)
		}
	}

	// 2. Overrides and tombstones flow into review-router cleanly.
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	if err := resolver.Set("review.rules.custom_slot", "Always check schema migrations.", wsconfig.SetOptions{
		ExplicitScope: wsconfig.ScopeSession,
		SessionKey:    key,
	}); err != nil {
		t.Fatalf("set custom_slot: %v", err)
	}
	if err := resolver.Set("review.rules.lenses", "", wsconfig.SetOptions{
		ExplicitScope: wsconfig.ScopeSession,
		SessionKey:    key,
	}); err != nil {
		t.Fatalf("tombstone lenses: %v", err)
	}
	overridden, _, err := renderPlaybookBodyForCaller(s, key, "", rsrcFS, "review-router", nil, opts, "", "", "", nil, "", false)
	if err != nil {
		t.Fatalf("render review-router with override/tombstone: %v", err)
	}
	if !strings.Contains(overridden, "- custom_slot [scope:session]: Always check schema migrations.") {
		t.Errorf("review-router missing session custom_slot:\n%s", overridden)
	}
	if strings.Contains(overridden, "- lenses [scope:") {
		t.Errorf("review-router still rendered tombstoned lenses slot:\n%s", overridden)
	}

	// 3. Zero-bloat boundary: leads, workers, and handlers do NOT declare
	// ReviewRules and do NOT inject review.rules.* slot text.
	sentinel := "UNIQUE_REVIEW_RULES_SENTINEL_NEVER_LEAK"
	if err := resolver.Set("review.rules.default_posture", sentinel, wsconfig.SetOptions{
		ExplicitScope: wsconfig.ScopeSession,
		SessionKey:    key,
	}); err != nil {
		t.Fatalf("set sentinel rule: %v", err)
	}
	nonRouterPlaybooks := []string{
		"lead-workflow-manual",
		"ticket-worker",
		"ticket-worker-elevated",
		"delegate-implementer",
		"review-handler",
		"ticket-handler",
	}
	for _, name := range nonRouterPlaybooks {
		t.Run("no-bloat/"+name, func(t *testing.T) {
			pb, err := wsrsrc.LoadFS(rsrcFS, name, "", "", nil)
			if err != nil {
				t.Fatalf("LoadFS(%s): %v", name, err)
			}
			if slices.Contains(pb.Meta.Variables, "ReviewRules") {
				t.Fatalf("%s unexpectedly declares ReviewRules in frontmatter variables: %v", name, pb.Meta.Variables)
			}
			var rendered string
			if name == "lead-workflow-manual" {
				rendered, _, err = printPlaybook(s, rsrcFS, name, nil, opts, "", nil)
			} else {
				rendered, _, err = renderPlaybookBodyForCaller(s, key, "", rsrcFS, name, nil, opts, "", "", "", nil, "", false)
			}
			if err != nil {
				t.Fatalf("render %s: %v", name, err)
			}
			if strings.Contains(rendered, sentinel) {
				t.Fatalf("%s injected review.rules.* rule prose (prompt bloat violation)", name)
			}
			if strings.Contains(rendered, "{{.") {
				t.Fatalf("%s retained unsubstituted placeholder", name)
			}
		})
	}
}
