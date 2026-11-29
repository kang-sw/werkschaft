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
