//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestCompanionChoiceContracts runs the node suites for the compact Companion
// Brain choice on the shared harness card, the card's ordinary switch, and the
// read-only Brain row in Settings.
func TestCompanionChoiceContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-companion-choice.test.js")
	runNodeTestSuite(t, "frontend-harness-switch.test.js")
	runNodeTestSuite(t, "frontend-settings-companion-agents.test.js")
}

// TestCompanionChoiceBrowser drives the real composer card in Chromium: the
// compact Companion frame's presets, saving and refused states, the explicit
// harness default, staged cross-harness presets, the saved choice pending
// behind the live session, and the unchanged ordinary main composer.
// WS_COMPANION_CHOICE_SHOTS keeps the dark and light captures.
func TestCompanionChoiceBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	shots := os.Getenv("WS_COMPANION_CHOICE_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-choice.browser.cjs", shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion choice: %v", err)
	}
}
