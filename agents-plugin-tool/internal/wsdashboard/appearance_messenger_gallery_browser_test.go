//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestAppearanceMessengerGalleryBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium messenger gallery acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	backend := companionSettingsBackend(t, CompanionConfig{
		Level:                "messenger",
		Enabled:              true,
		Director:             "agent",
		AgentCooldownSeconds: 30,
		AgentHourlyCap:       20,
		MessengerTheme:       "default",
	})
	cfgPath := filepath.Join(backend.Options.ConfigHome, "config.json")
	manager := newTermGoHub(t, filepath.Join(t.TempDir(), wsholder.DirName), 0)
	f := startPageFixture(t, withHolders(manager), func(o *DaemonOptions) {
		o.Config = backend
		o.terminalShell = termTestShell
	})
	for _, rid := range []string{"livesession", "boardsession"} {
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, rid)), []wslive.RingEntry{
			{Kind: wslive.RingUser, Text: "Messenger gallery sample"},
			{Kind: wslive.RingReply, Text: "Preset live sync check."},
		}); err != nil {
			t.Fatal(err)
		}
	}
	writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     time.Now().UnixMilli(),
		HeartbeatMs:   30000,
	})
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{
			ReplyID:     "boardsession",
			Ready:       true,
			Harness:     "codex",
			Model:       "gpt-5.4",
			PersonaName: "Companion",
		}, nil
	})
	f.d.Index().Refresh()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/appearance-messenger-gallery.browser.cjs", f.base, cfgPath)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium messenger gallery: %v", err)
	}
}
