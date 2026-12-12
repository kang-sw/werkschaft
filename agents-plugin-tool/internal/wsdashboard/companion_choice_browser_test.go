//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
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

// companionChoiceShots is WS_COMPANION_CHOICE_SHOTS (absolute), else a
// discarded directory so the captures still run.
func companionChoiceShots(t *testing.T) string {
	t.Helper()
	shots := os.Getenv("WS_COMPANION_CHOICE_SHOTS")
	if shots == "" {
		return t.TempDir()
	}
	if !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_CHOICE_SHOTS must be absolute")
	}
	return shots
}

// TestCompanionChoiceBrowser drives the real composer card in Chromium: the
// compact Companion frame's presets, saving and refused states, the explicit
// harness default, staged cross-harness presets, the saved choice pending
// behind the live session, and the unchanged ordinary main composer.
// WS_COMPANION_CHOICE_SHOTS (absolute) keeps the dark and light captures.
func TestCompanionChoiceBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium")
	}
	shots := companionChoiceShots(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-choice.browser.cjs", shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion choice: %v", err)
	}
}

// TestCompanionChoiceViewsBrowser runs the read-only Brain rows on the real
// Companion Settings page fixture (the one TestCompanionSettingsBrowser uses):
// Settings' Companion General and Home's Step 3, the Messenger picker link
// opened only by a click, a saved direct choice with its raw provider, and the
// Body row at the avatar level. WS_COMPANION_CHOICE_SHOTS (absolute) keeps
// the views-*.png captures.
func TestCompanionChoiceViewsBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium")
	}
	shots := companionChoiceShots(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	backend := companionSettingsBackend(t, CompanionConfig{
		Enabled:              true,
		Director:             "rules",
		Pack:                 "studio-vrm",
		AgentCooldownSeconds: 30,
		AgentHourlyCap:       20,
	})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	stageSyntheticVrmPack(t, paths.packs, "studio-vrm", "Fixture Fox", true)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
	})
	bindTestAlertHistory(t, f.d)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-choice-views.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium companion choice views: %v", err)
	}
}
