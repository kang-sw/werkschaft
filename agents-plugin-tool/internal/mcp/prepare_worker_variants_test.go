package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestPrepareCorePromptAllEligibleVariants(t *testing.T) {
	for _, sidecar := range []bool{false, true} {
		for _, cardsOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("sidecar=%t/cards-only=%t", sidecar, cardsOnly), func(t *testing.T) {
				s, f := hostedBackendConnection(t, wsagent.BackendClaude, wsagent.BuiltinBackendRegistrations())
				key := f.hosted
				bindPrepareTestCapabilities(t, s, key)
				// Trusted discovery names this open hosted lead. No forged key or
				// unbound conversation can make the command family eligible.
				host := &userCommandTestHost{leads: map[string]bool{s.conversation: true}}
				s.userCommandsDiscovery = func() UserCommandHost { return host }
				s.userCommands = func() UserCommandHost { return host }
				allowed := "do,prepare,fs.read,workflow_manual,workflow_state,session.register_user_command"
				if !cardsOnly {
					allowed += ",session.request_hire,session.roster"
				}
				s.env = newProcEnv(append(s.environ(), envAllowedTools+"="+allowed))
				enableCatalogMode(t, s, key)
				setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
				for _, item := range []string{wsconfig.ItemWorkflowWhiteboardEnabled, wsconfig.ItemWorkflowTrackerEnabled} {
					setPrepareConfig(t, s, key, item, "on")
				}
				if err := wsstate.NewManager(s.stateOptions()).SetParallelWorktreeMode(s.root, true); err != nil {
					t.Fatal(err)
				}
				rec, _ := f.records.RecordByReplyID(s.conversation)
				rec.BoardSidecarEnabled = sidecar
				f.records.Set(rec)
				entry, found := s.lookupSession(key)
				snapshot := s.livePrepareEligibilitySnapshot(key, entry, found)
				if !s.sessionToolEligibility(snapshot, registerUserCommandTool).Eligible || s.sessionToolEligibility(snapshot, "session.roster").Eligible == cardsOnly {
					t.Fatal("fixture did not prove the requested live capability combination")
				}
				if s.effectivePrepareMode(key) != PrepareModeEnforce {
					t.Fatal("fixture did not activate enforce")
				}
				resolver := s.sessionResolver(key, builtinConfigDefaults())
				const preference = "actual-stored-variant-preference"
				if err := resolver.Set("prompt.UserPreferenceSection.all", preference, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeSession, SessionKey: key}); err != nil {
					t.Fatal(err)
				}
				setPrepareConfig(t, s, key, wsconfig.ItemWorkflowLang, "Korean")
				root, err := s.resolveRsrcRoot("")
				if err != nil {
					t.Fatal(err)
				}
				body, _, err := s.renderLeadCoreBody(root, key, true, s.sessionConfigOptions(key), &resolver)
				if err != nil {
					t.Fatal(err)
				}
				if words := len(strings.Fields(body)); words < 500 || words > 800 {
					t.Fatalf("all-eligible core has %d words", words)
				} else {
					t.Logf("all-eligible core: %d words", words)
				}
				for _, selected := range []string{"request_hire", "<ws:ucmd-add>", "tracker", preference, resolveWorkflowLangVar("Korean")} {
					if !strings.Contains(body, selected) {
						t.Errorf("core lost selected capability/substitution %q", selected)
					}
				}
				if strings.Contains(body, "whiteboard.execute") != sidecar || strings.Contains(body, "{{") || strings.Contains(body, "<!--") {
					t.Fatal("board variant or template expansion is incorrect")
				}
				actual := catalogResponseText(t, s.handleWorkflowManual(nil, map[string]any{"session_key": key}))
				if strings.Count(actual, "# Workflow Core") != 1 || !strings.Contains(actual, preference) || !strings.Contains(actual, wsagent.ParallelWorktreeDirective) {
					t.Fatal("actual manual handler lost the core, preference or parallel trigger")
				}
			})
		}
	}
}
