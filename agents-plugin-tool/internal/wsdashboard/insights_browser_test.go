//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// TestInsightsPageBrowser drives /insights in cached Chromium through the
// real shell, with a fixture overview (testdata/insights.browser.cjs); report
// generation, the Viewer frame and deletion run against this daemon's own
// report store. WS_INSIGHTS_SHOTS (absolute) also writes Tabs 1–3 in both
// themes at two widths and the stored report opened standalone.
func TestInsightsPageBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium acceptance")
	}
	shots := os.Getenv("WS_INSIGHTS_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_INSIGHTS_SHOTS must be absolute")
	}
	cache := t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	d, err := StartDaemon(DaemonOptions{Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Log: os.Stderr})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	bindBrowserShellServices(t, d)
	login, err := d.LoginLink("/insights")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/insights.browser.cjs", login, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium insights page: %v", err)
	}
}

// Browser shells fetch these independent services at boot, before any page action.
func bindBrowserShellServices(t *testing.T, d *Daemon) {
	t.Helper()
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { projection.Close() })
	d.SetLockService(wakeLockService{projection})
	bindTestAlertHistory(t, d)
}
