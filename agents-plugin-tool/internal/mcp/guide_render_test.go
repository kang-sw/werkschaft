package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestGuideRenderContracts(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	resources := os.DirFS(root)
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(s.Close)
	s.observeHarness("test", "claude")
	pb, err := wsrsrc.LoadFS(resources, "wsflow-guide", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pb.Meta.Role != "leaf" || pb.Meta.TierRole != "wsflow-guide" || pb.Meta.TierParent != "explore:*" {
		t.Fatalf("unsafe guide metadata: %+v", pb.Meta)
	}
	path, _, tier, err := renderPlaybookWithPlan(s, "", "", resources, t.TempDir(), "wsflow-guide", nil, isolatedPlaybookConfigOptions(t), "", "", "", nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	guide := string(raw)
	if tier != "small" {
		t.Fatalf("tier = %q", tier)
	}
	assertContains(t, "guide", guide, wsagent.PlaybookMetaMarker("wsflow-guide", "leaf"), wsagent.PlaybookNoDelegatesMarker, wsagent.PlaybookNoRepoContextMarker, "label the catalog harness", "provisional")
	assertLacks(t, "guide", guide, wsagent.PlaybookNoMailboxMarker, "{{.")
	manual, _, err := printPlaybook(s, resources, "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertLacks(t, "manual", manual, "{{.")
	topics, err := wsrsrc.GuideTopics(resources)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, topic := range topics {
		seen[topic.Stem] = true
		assertContains(t, "manual topic", manual, topic.Stem)
		assertContains(t, "guide index", guide, topic.Stem, topic.Summary)
		body, err := wsdoc.ReadInfraForPackage(topic.Stem, "wsflow")
		if err != nil {
			t.Fatal(err)
		}
		assertLacks(t, topic.Stem, body, "{{.")
	}
	for _, stem := range []string{"wsflow-guide-config-tuning", "wsflow-guide-worktrees", "wsflow-guide-capabilities-and-flows"} {
		if !seen[stem] {
			t.Errorf("missing topic %s", stem)
		}
	}
	tune, _, err := printPlaybook(s, resources, "lead-tune", nil, isolatedPlaybookConfigOptions(t), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, "tune handoff", tune, "wsflow-guide:small", "naming your harness", "read-only", "verify its knob, writer, and selectors against your own", "config.list", "Confirm the exact proposal", "before any write")
}

func TestGuideTuningProposalContracts(t *testing.T) {
	t.Parallel()

	body, err := wsdoc.ReadInfraForPackage("wsflow-guide-config-tuning", "wsflow")
	if err != nil {
		t.Fatal(err)
	}
	for heading, fields := range map[string][]string{
		"### Tuning Proposal":     {"knob:", "writer:", "selectors:", "scope:", "change:"},
		"### Repo-Scope Proposal": {"knob:", "file:", "change:", "commit:"},
	} {
		_, section, ok := strings.Cut(body, heading)
		if !ok {
			t.Fatalf("missing %s", heading)
		}
		section, _, _ = strings.Cut(section, "\n### ")
		assertContains(t, heading, section, fields...)
	}
	assertContains(t, "tuning", body, "judge: proactive-propose", "judge: tune-target", "a stored override replaces that point's seed block for the matching "+"`(pointId, harness)`")
}
