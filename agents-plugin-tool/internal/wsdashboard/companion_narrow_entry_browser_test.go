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

// TestCompanionNarrowEntryBrowser drives the real shell below 1600px in
// Chromium: the rail companion slot is hidden there, so the compact narrow
// entry must be visible, open the Companion Messenger onto a ready Brain frame
// with zero console errors, and stay on a wide viewport while no VRM is docked
// (this fixture's pack is empty).
// WS_COMPANION_SHOTS (absolute) keeps the captures.
func TestCompanionNarrowEntryBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_COMPANION_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_SHOTS must be absolute")
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	backend := companionSettingsBackend(t, CompanionConfig{
		Enabled: true, Director: "rules", Pack: "", AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
	})
	bindTestAlertHistory(t, f.d)
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "boardsession", PersonaName: "Aria", Ready: true}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-narrow-entry.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium companion narrow entry: %v", err)
	}
}
