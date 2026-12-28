package mcp

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wspackage"
)

const guideLookupsPart = "guide-lookups"

var productGuideStems = []string{"wsflow-guide-werkschaft-product", "wsflow-guide-companion-and-vrm"}

// embeddedAuthoringGuide reads the file the dashboard embeds, not its accessor.
func embeddedAuthoringGuide(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "wsdashboard", "assets", "companion", "authoring", "guide.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("empty authoring guide")
	}
	return string(raw)
}

// TestInfraReadProductGuides: infra.read serves the product guides, the pack
// authoring guide byte for byte, and the documents it served before.
func TestInfraReadProductGuides(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	s, key := prepareSession{mode: wsflowmode.ModeWSFlow}.open(t)
	read := func(name string) (string, bool) {
		return invokeCompanionTestTool(t, s, "infra.read", map[string]any{"session_key": key, "name": name})
	}

	authoring := embeddedAuthoringGuide(t)
	const stem = "companion-pack-authoring-guide"
	for _, name := range []string{stem, stem + ".md", "  " + stem + "\n", "\t" + stem + ".md "} {
		if got, isErr := read(name); isErr || got != authoring {
			t.Errorf("infra.read(%q): isErr=%v, %d bytes, want the %d embedded bytes", name, isErr, len(got), len(authoring))
		}
	}
	for _, name := range []string{
		"", ".md", "../" + stem, "companion/" + stem, `..\` + stem, "/" + stem, stem + "/..", stem + ".md.md", stem + " .md",
		stem + "s", strings.ToUpper(stem), "companion-pack-authoring", "wsflow-guide-unknown-topic",
	} {
		if got, isErr := read(name); !isErr || strings.Contains(got, authoring) {
			t.Errorf("infra.read(%q) was accepted", name)
		}
	}

	for _, name := range productGuideStems {
		body, isErr := read(name)
		if isErr || strings.TrimSpace(body) == "" {
			t.Fatalf("infra.read(%q) = %q", name, body)
		}
		assertLacks(t, name, body, "guide_summary", "{{")
		if strings.HasPrefix(strings.TrimSpace(body), "---") {
			t.Errorf("%s still carries front matter", name)
		}
	}
	for _, name := range []string{"impl-playbook", "exec-locked-setup.md", "wsflow-guide-worktrees", "lead-bootstrap-agents-template"} {
		if body, isErr := read(name); isErr || strings.TrimSpace(body) == "" {
			t.Errorf("infra.read(%q) = %q, isErr=%v", name, body, isErr)
		}
	}
}

// manualParts renders the session's workflow manual and splits it by part.
func manualParts(t *testing.T, s *Server, key string) []preparePartText {
	t.Helper()
	root, err := s.resolveRsrcRoot("")
	if err != nil {
		t.Fatal(err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	body, _, err := s.renderManualBody(&preparePartCollector{}, root, key, true, s.sessionConfigOptions(key), &resolver)
	if err != nil {
		t.Fatal(err)
	}
	return splitCollectedParts(workflowManualPlaybookName, body)
}

// TestGuideLookupsInWorkflowManual: both manual variants carry the shared
// guide lookup part once, and it brings no repository lookups with it.
func TestGuideLookupsInWorkflowManual(t *testing.T) {
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeVanilla, wsflowmode.ModeWSFlow} {
		for _, prefer := range []string{preferSubagentEnabledValue, "off"} {
			t.Run(string(mode)+"/prefer_subagent="+prefer, func(t *testing.T) {
				t.Setenv(wspackage.EnvDevCheckout, "")
				s, key := prepareSession{mode: mode}.open(t)
				setPrepareConfig(t, s, key, wsconfig.ItemWorkflowPreferSubagent, prefer)

				count, lookup := map[string]int{}, ""
				for _, part := range manualParts(t, s, key) {
					count[part.id]++
					if part.id == guideLookupsPart {
						lookup = part.text
					}
				}
				if count[guideLookupsPart] != 1 {
					t.Fatalf("%s appears %d times", guideLookupsPart, count[guideLookupsPart])
				}
				assertContains(t, guideLookupsPart, lookup, "wsflow-guide:small", "read-only", "mailbox.send", "/doc", "/config.list", "/config.get")
				assertLacks(t, guideLookupsPart, lookup, "{{", "ai-docs", ".deps", "tickets.", "path.generate", "api.list", "rationale.query", "project_tree")

				vanilla := mode == wsflowmode.ModeVanilla
				// wsflow expands the full topic list. Vanilla leaves stem
				// enumeration to wsflow-guide:small, whose prompt carries the
				// GuideIndex, and states when and for which non-SW scope to ask.
				if vanilla {
					assertContains(t, guideLookupsPart, lookup, "unsupported", "config", "permission", "UI/companion", "workflow", "name harness")
					assertLacks(t, guideLookupsPart, lookup, "worktree")
				} else {
					assertContains(t, guideLookupsPart, lookup, append([]string{"wsflow-guide-worktrees"}, productGuideStems...)...)
				}
				if got := count["wsflow-lookups-and-artifacts"]; (got == 0) != vanilla || got > 1 {
					t.Errorf("repository lookups part appears %d times in %s", got, mode)
				}
				if got, want := count["vanilla-delegation"] == 1, vanilla && prefer == preferSubagentEnabledValue; got != want {
					t.Errorf("vanilla-delegation present = %v, want %v", got, want)
				}

				manual := callToolWithKey(t, s, 2, key, "workflow_manual", nil)
				if got := strings.Count(manual, lookup); got != 1 {
					t.Errorf("workflow_manual carries the lookup part %d times", got)
				}
				if vanilla {
					assertLacks(t, "vanilla manual", manual, "tickets.query", "ai-docs/.deps")
				}
			})
		}
	}
}

// TestPrepareCodeLookupDeliversGuideLookups: a Selector that picks only the
// code-lookup bundle gets the guide lookup part to the session verbatim.
func TestPrepareCodeLookupDeliversGuideLookups(t *testing.T) {
	for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
		t.Run(string(mode), func(t *testing.T) {
			t.Setenv(wspackage.EnvDevCheckout, "")
			s, key := prepareSession{mode: mode}.open(t)
			r := &prepareRig{s: s, key: key, clock: newPrepareFakeClock(), records: newTestRecordReader()}
			s.recordReader, s.prepareClock = r.records, r.clock
			setPrepareSlots(t, s.sessionConfigOptions(key))
			setPrepareMode(t, s, key, PrepareModeShadow, wsconfig.ScopeGlobal)
			r.setCaller("claude", "claude-self")
			r.selector(prepareReplies(`{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":["code-lookup"],"unlock_tools":[],"situational_note":""}`))
			part, ok := mustPreparePalette(t, s, key).Parts[guideLookupsPart]
			if !ok {
				t.Fatalf("the palette has no %s part", guideLookupsPart)
			}

			// The byte cap may defer the part; later turns must drain it.
			for turn := 0; turn < 4; turn++ {
				resp := r.call(t, map[string]any{"intent": "find where a limit is set"})
				if resp.FallbackMode != PrepareFallbackNone {
					t.Fatalf("fallback mode %q", resp.FallbackMode)
				}
				if i := slices.Index(prepareRuleIDs(resp), guideLookupsPart); i >= 0 {
					if resp.RulesVerbatim[i].Text != part.Text {
						t.Fatal("the delivered part is not the manual's text")
					}
					return
				}
				if !slices.Contains(resp.DeferredRuleIDs, guideLookupsPart) {
					t.Fatalf("turn %d neither delivered nor deferred %s: %+v", turn, guideLookupsPart, resp)
				}
			}
			t.Fatalf("%s was never delivered", guideLookupsPart)
		})
	}
}

// TestCompanionBrainSelfKnowledgeAccess: the Brain reads every guide its
// prompt names without a confirmation, still cannot drive the stage, and
// still needs the user's approval to change a setting.
func TestCompanionBrainSelfKnowledgeAccess(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	s.companion = &testCompanionHost{}
	denied := wsdashboard.DaemonConfirmResult{Code: "denied", Reason: "denied"}
	host := &fakeDaemonControlHost{confirmResp: denied}
	s.daemonControl = host
	key := mintCompanionTestKey(t, s, root, CompanionRoleWork)
	entry, ok := s.lookupSession(key)
	if !ok {
		t.Fatal("companion-work session not found")
	}
	listed := discoveryToolNames(s.callDiscoveryTools(key, entry, true))

	for _, tool := range []string{"infra.read", "doc", "config.get", "config.list"} {
		if !listed[tool] {
			t.Errorf("companion-work discovery lacks %s", tool)
		}
	}
	for _, tool := range []string{"infra.read", "doc", "config.get", "config.list", "agent.spawn_playbook"} {
		if refusal := s.companionMarkerAllowsTool(entry, tool); refusal != "" || !companionWorkAllowsWithoutApproval(tool, nil) {
			t.Errorf("companion-work cannot freely call %s: %q", tool, refusal)
		}
	}
	for _, stem := range append([]string{"companion-pack-authoring-guide"}, productGuideStems...) {
		if body, isErr := invokeCompanionTestTool(t, s, "infra.read", map[string]any{"session_key": key, "name": stem}); isErr || strings.TrimSpace(body) == "" {
			t.Errorf("companion-work infra.read(%s) = %q, isErr=%v", stem, body, isErr)
		}
	}
	if host.confirmCalls != 0 {
		t.Errorf("reading guides asked for %d confirmations", host.confirmCalls)
	}

	for _, tool := range []string{companionFaceTool, companionMotionTool, companionSpeakTool} {
		if listed[tool] || s.companionMarkerAllowsTool(entry, tool) == "" {
			t.Errorf("companion-work can see or call %s", tool)
		}
		if resp := invokeCompanionTestToolRaw(t, s, tool, map[string]any{"session_key": key}); resp.Error == nil {
			t.Errorf("companion-work reached %s", tool)
		}
	}

	if companionWorkAllowsWithoutApproval("config.tune", nil) {
		t.Error("config.tune skips the approval gate")
	}
	text, isErr := invokeCompanionTestTool(t, s, "config.tune", map[string]any{
		"session_key": key, "key": "dashboard.companion_level", "scope": "global", "value": "avatar",
	})
	if !isErr || !strings.Contains(text, `"error":"denied"`) || host.confirmCalls != 1 || host.lastConfirmReq.Tool != "config.tune" {
		t.Errorf("config.tune = (%q, isErr=%v) after %d confirmations, want one refused confirmation", text, isErr, host.confirmCalls)
	}
}
