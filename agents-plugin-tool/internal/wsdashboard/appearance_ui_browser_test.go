//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAppearanceUIBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	backend := companionSettingsBackend(t, CompanionConfig{Level: "messenger", Enabled: true, Director: "agent", AgentCooldownSeconds: 30, AgentHourlyCap: 20})
	manager := newTermGoHub(t, filepath.Join(t.TempDir(), wsholder.DirName), 0)
	f := startPageFixture(t, withHolders(manager), func(o *DaemonOptions) { o.Config = backend; o.terminalShell = termTestShell })
	for _, rid := range []string{"livesession", "boardsession"} {
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, rid)), []wslive.RingEntry{
			{Kind: wslive.RingUser, Text: "Appearance UI sample"},
			{Kind: wslive.RingReply, Text: "Code span: `sample_token`"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000})
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "boardsession", Ready: true}, nil
	})
	f.d.Index().Refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/appearance-ui.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium appearance UI: %v", err)
	}
}

func TestAppearanceBadgeStyleBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	backend := companionSettingsBackend(t, CompanionConfig{Level: "messenger", Enabled: true, Director: "agent"})
	f := startPageFixture(t, func(o *DaemonOptions) { o.Config = backend })
	// Only hosted sessions and children render the composer harness emblem.
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	// The compact frame needs an active session for its composer.
	writeSnapshot(t, f.dir, "boardsession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000})
	f.d.Index().Refresh()
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "boardsession", Ready: true}, nil
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/appearance-badge-style.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium badge shading: %v", err)
	}
}
