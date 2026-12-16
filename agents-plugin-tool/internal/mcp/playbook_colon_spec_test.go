package mcp

import (
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"path/filepath"
	"strings"
	"testing"
)

const tierlessPlaybookContent = `---
kind: render
---
# Tierless Playbook

Body.
`

func renderLinesFor(t *testing.T, f *piRecordFixture, name, init string, extra map[string]any) []string {
	t.Helper()
	return renderResponse(t, f.s, f.leadKey, name, init, extra)
}

func renderErrorFor(t *testing.T, f *piRecordFixture, name string, extra map[string]any) string {
	t.Helper()
	args := map[string]any{"name": name, "session_key": f.leadKey}
	for k, v := range extra {
		args[k] = v
	}
	resp := callToolOnce(t, f.s, 5, "playbook.render", args)
	if !toolIsError(t, resp) {
		t.Fatalf("render %q %v succeeded: %s", name, extra, resp)
	}
	return toolText(t, resp)
}

func TestPlaybookRenderColonSpec(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"role-pb/role-pb.md":         rolePlaybookContent,
		"tierless-pb/tierless-pb.md": tierlessPlaybookContent,
	}))
	f := daemonRenderFixture(t)
	setRouting(t, f.s, `{"nodes":{"design":{"*":"claude.*"}}}`)

	tierLine := func(lines []string) string {
		for _, l := range lines {
			if strings.HasPrefix(l, "recommended-tier: ") {
				return strings.TrimPrefix(l, "recommended-tier: ")
			}
		}
		return ""
	}

	// Default group and size stay on the playbook's role (unmapped design does
	// not apply), an explicit size changes only the size.
	if got := tierLine(renderLinesFor(t, f, "role-pb", codexInitDaemon, nil)); got != "medium" {
		t.Errorf("stem tier = %q", got)
	}
	if got := tierLine(renderLinesFor(t, f, "role-pb:large", codexInitDaemon, nil)); got != "large" {
		t.Errorf("stem:size tier = %q", got)
	}
	// An explicit group routes through that group with the playbook's size.
	if got := tierLine(renderLinesFor(t, f, "role-pb:design", codexInitDaemon, nil)); got != "claude.medium" {
		t.Errorf("stem:group tier = %q", got)
	}
	if got := tierLine(renderLinesFor(t, f, "role-pb:design:large", codexInitDaemon, nil)); got != "claude.large" {
		t.Errorf("stem:group:size tier = %q", got)
	}
	// A native caller has no tier routing: the group does not apply.
	if got := tierLine(renderLinesFor(t, f, "role-pb:design:large", codexInitNative, nil)); got != "large" {
		t.Errorf("native stem:group:size tier = %q", got)
	}

	// Tier-less playbooks need a size with a group.
	if msg := renderErrorFor(t, f, "tierless-pb:design", nil); !strings.Contains(msg, "size is required") {
		t.Errorf("tier-less stem:group error = %q", msg)
	}
	if got := tierLine(renderLinesFor(t, f, "tierless-pb:design:small", codexInitDaemon, nil)); got != "claude.small" {
		t.Errorf("tier-less stem:group:size tier = %q", got)
	}

	// Malformed specs.
	for _, bad := range []string{"role-pb:large:design", "role-pb::large", "role-pb:design:", "role-pb:bogus", "role-pb:a:b:c", ":large", "role-pb:large:large"} {
		if msg := renderErrorFor(t, f, bad, nil); !strings.Contains(msg, "playbook") {
			t.Errorf("%q error = %q", bad, msg)
		}
	}

	// The tmp file name carries only the stem.
	lines := renderLinesFor(t, f, "role-pb:design:large", codexInitDaemon, nil)
	base := filepath.Base(lines[0])
	if strings.Contains(base, ":") || !strings.HasSuffix(base, "-role-pb.md") {
		t.Errorf("tmp file name = %q", base)
	}
}

func TestPlaybookRenderLegacyTierOverrideAndConflict(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{"role-pb/role-pb.md": rolePlaybookContent}))
	f := daemonRenderFixture(t)
	lines := renderLinesFor(t, f, "role-pb", codexInitDaemon, map[string]any{"tier_override": "large"})
	if !strings.Contains(strings.Join(lines, "\n"), "recommended-tier: large") {
		t.Errorf("legacy tier_override ignored: %q", lines)
	}
	for _, name := range []string{"role-pb:large", "role-pb:design", "role-pb:design:large"} {
		if msg := renderErrorFor(t, f, name, map[string]any{"tier_override": "small"}); !strings.Contains(msg, "tier_override") {
			t.Errorf("%q conflict error = %q", name, msg)
		}
	}
}

func TestPlaybookRenderDelegateImplementerColonSpecReservesPlan(t *testing.T) {
	s, _, key := setupPlanRenderServer(t, "ws")
	lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", map[string]any{
		"name":        "delegate-implementer:design:medium",
		"session_key": key,
		"context":     map[string]any{"plan_stem": "ui-leaf"},
	}))
	if base := filepath.Base(lines[0]); strings.Contains(base, ":") || !strings.HasSuffix(base, "-delegate-implementer.md") {
		t.Errorf("tmp file name = %q", base)
	}
	if !strings.HasPrefix(lines[len(lines)-1], "plan-path: ") {
		t.Errorf("plan-path missing: %q", lines)
	}
}

func TestPlaybookRenderSchemaHidesTierOverride(t *testing.T) {
	t.Parallel()

	props, _ := toolInputSchema("playbook.render")["properties"].(map[string]any)
	if _, ok := props["tier_override"]; ok {
		t.Fatal("playbook.render still advertises tier_override")
	}
	if _, ok := props["name"]; !ok {
		t.Fatal("playbook.render lost name")
	}
}

func TestSpawnPlaybookColonSpecArguments(t *testing.T) {
	t.Parallel()

	for _, ok := range []string{"x", "x:large", "x:design", "x:design:large"} {
		if _, err := parseAgentPlaybookSpawn(map[string]any{"playbook": ok, "prompt": "p"}, false); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"x:large:design", "x::large", "x:a:b:c", "x:huge"} {
		if _, err := parseAgentPlaybookSpawn(map[string]any{"playbook": bad, "prompt": "p"}, false); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestGroupRecommendedTier(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		daemon          bool
		group, role, sz string
		want            string
	}{
		{true, "", "ticket-worker", "medium", "ticket-worker:medium"},
		{true, "design", "ticket-worker", "large", "design:large"},
		{false, "design", "ticket-worker", "large", "large"},
	} {
		if got := groupRecommendedTier(tc.daemon, tc.group, tc.role, tc.sz); got != tc.want {
			t.Errorf("%+v = %q", tc, got)
		}
	}
	if err := requirePlaybookSize("p", "design", ""); err == nil || !strings.Contains(err.Error(), "size is required") {
		t.Errorf("requirePlaybookSize = %v", err)
	}
	if err := requirePlaybookSize("p", "design", "small"); err != nil {
		t.Error(err)
	}
}

// The inline spawn path resolves <group>:<size> through loadPlaybook.
func TestInlinePlaybookLoadHonorsGroup(t *testing.T) {
	t.Parallel()

	load := func(tier string) func(string) (wsrsrc.LoadedPlaybook, error) {
		return func(string) (wsrsrc.LoadedPlaybook, error) {
			return wsrsrc.LoadedPlaybook{Meta: wsrsrc.PlaybookMeta{Role: "worker", Tier: tier, TierRole: "probe"}}, nil
		}
	}
	for _, tc := range []struct {
		group, size, metaTier, wantTier, wantErr string
	}{
		{"", "", "small", "probe:small", ""},
		{"design", "", "small", "design:small", ""},
		{"design", "large", "small", "design:large", ""},
		{"design", "", "", "", "size is required"},
		{"", "", "", "", "declares no tier"},
	} {
		var asked string
		r := inlinePlaybookRender{group: tc.group, resolve: func(tier string) (string, error) {
			asked = tier
			return "codex", nil
		}}
		_, _, size, err := r.loadPlaybook("probe", "codex", tc.size, load(tc.metaTier))
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%+v: err = %v", tc, err)
			}
			continue
		}
		if err != nil || asked != tc.wantTier || size == "" {
			t.Errorf("%+v: asked %q size %q err %v", tc, asked, size, err)
		}
	}
}

func TestPlaybookRenderDelegateImplementerColonSpecWithoutPlan(t *testing.T) {
	s, root, key := setupPlanRenderServer(t, "ws")
	lines := renderLines(t, callToolOnce(t, s, 2, "playbook.render", map[string]any{"name": "delegate-implementer:design:medium", "session_key": key}))
	if strings.Contains(strings.Join(lines, "\n"), "plan-path:") {
		t.Fatalf("unexpected plan: %q", lines)
	}
	assertNoPlans(t, root)
}
