package wsdashboard

import (
	"strings"
	"testing"
)

func TestCompanionBrainPromptPeerDiscovery(t *testing.T) {
	sheet := CharacteristicSheet{Name: "Luna"}
	wants := []string{"`conv.sessions`", "`mailbox.send`", "`id:<reply-id>` mailbox address"}
	for name, got := range map[string]string{
		"head":   BuildCompanionBrainPromptHead(sheet, "en"),
		"system": BuildCompanionBrainSystemPrompt(sheet, "en", ""),
	} {
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s prompt missing %q", name, w)
			}
		}
		// The identity section is the one peer-discovery line; the stale
		// duplicate call recipe is gone.
		if strings.Contains(got, `workspace="all"`) || strings.Contains(got, "(metadata only)") {
			t.Errorf("%s prompt still carries the duplicate conv.sessions recipe", name)
		}
	}
	if body := BuildCompanionBodyLaunchPrompt(sheet, "en"); strings.Contains(body, "conv.sessions") {
		t.Errorf("companion-body launch prompt must not mention conv.sessions")
	}
}

// The Brain runs in a plain (non-git) global workspace where git.* and
// worktree.* tools are refused, so its prompt must not advertise them; it
// must still carry the static global identity and peek guidance.
func TestCompanionBrainPromptGlobalIdentityAndToolHygiene(t *testing.T) {
	sheet := CharacteristicSheet{Name: "Luna"}
	for name, got := range map[string]string{
		"head":   BuildCompanionBrainPromptHead(sheet, "en"),
		"system": BuildCompanionBrainSystemPrompt(sheet, "en", ""),
	} {
		for _, w := range []string{"Global companion identity:", "guest session", "`conv.board`", "`conv.workspace`", "a plain folder reports as plain", "advisory Companion Brain context"} {
			if !strings.Contains(got, w) {
				t.Errorf("%s prompt missing %q", name, w)
			}
		}
		for _, bad := range []string{"`git.", "git.*", "`worktree.", "worktree.*", "subagents/worktrees"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s prompt advertises %q, which a plain workspace refuses", name, bad)
			}
		}
		// The two cross-session interactions the Brain is allowed, advisory
		// mail and dashboard focus, are both named; ticket work and mutating
		// dashboard actions are not advertised.
		for _, w := range []string{"exactly two ways", "(1) advisory mail — `mailbox.send`", "(2) dashboard focus — `daemon.ui` with `focus_session`", "`navigate`"} {
			if !strings.Contains(got, w) {
				t.Errorf("%s prompt missing the allowed interaction %q", name, w)
			}
		}
		for _, bad := range []string{"`tickets.", "tickets.*", "ws/daemon.*", "`daemon.*`", "mutating dashboard actions", "click_ref", "fill_ref", "full Lead capabilities"} {
			if strings.Contains(got, bad) {
				t.Errorf("%s prompt advertises %q, outside the Brain's allowed interactions", name, bad)
			}
		}
	}
}
