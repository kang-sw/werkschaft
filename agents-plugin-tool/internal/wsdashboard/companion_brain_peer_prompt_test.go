package wsdashboard

import (
	"strings"
	"testing"
)

func TestCompanionBrainPromptPeerDiscovery(t *testing.T) {
	sheet := CharacteristicSheet{Name: "Luna"}
	wants := []string{`conv.sessions(workspace="all", status="active", format="json")`, "`mailbox`", "`mailbox.send`"}
	for name, got := range map[string]string{
		"head":   BuildCompanionBrainPromptHead(sheet, "en"),
		"system": BuildCompanionBrainSystemPrompt(sheet, "en", ""),
	} {
		for _, w := range wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s prompt missing %q", name, w)
			}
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
	}
}
