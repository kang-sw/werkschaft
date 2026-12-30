//go:build browser

package wsdashboard_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestMain scrubs unlisted WS_* variables. Preserve only this test's opt-in
// screenshot directory and pass it directly to the fixture.
var harnessInstallShots = os.Getenv("WS_HARNESS_INSTALL_SHOTS")

// TestHarnessInstallBrowser drives the shipped Home and Settings pages. Only
// previews cross into the browser. Playwright answers every install and login.
func TestHarnessInstallBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("headless Chromium dashboard fixture")
	}
	wstestutil.RequirePlaywright(t)
	if _, err := os.Stat(filepath.Join("assets", "generated", "harness-install-classic.mjs")); err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal(err)
		}
		t.Skipf("build the dashboard frontend first: %v", err)
	}
	if harnessInstallShots != "" && !filepath.IsAbs(harnessInstallShots) {
		t.Fatal("WS_HARNESS_INSTALL_SHOTS must be absolute")
	}

	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	sessions := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: cache, ConfigHome: config}, sessions, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Config: backend, Sessions: sessions,
		Credentials: wscred.NewStore(filepath.Join(config, wscred.FileName)),
		Support:     http.NotFoundHandler(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	login, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	previews := make(map[string]wsharnessupdate.InstallPreview)
	for _, name := range []string{"claude", "codex", "agy"} {
		preview, ok := wsharnessupdate.PreviewInstall("windows", name)
		if !ok {
			t.Fatalf("no Windows preview for %s", name)
		}
		previews[name] = preview
	}
	// Keep the one-use fixture link out of argv and browser navigation logs.
	var input bytes.Buffer
	if err := json.NewEncoder(&input).Encode(map[string]any{"login": login, "previews": previews, "shots": harnessInstallShots}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/harness-install.browser.cjs")
	cmd.Stdin = &input
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Chromium harness installation: %v\n%s", err, bytes.ReplaceAll(out, []byte(login), []byte("[fixture login]")))
	}
}
