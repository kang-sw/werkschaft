//go:build browser

package wsdashboard_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSettingsAboutBrowser deep-links to /settings?section=about against a
// real daemon, then expands and filters the production notices route.
func TestSettingsAboutBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_SETTINGS_ABOUT_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_SETTINGS_ABOUT_SHOTS must be absolute")
	}
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	options := wsconfig.Options{CacheHome: cache, ConfigHome: config}
	backend, err := mcp.DashboardConfigBackend("ws", options, mcp.NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Config: backend,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	login, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/settings-about.browser.cjs", login, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium About settings: %v", err)
	}
}
