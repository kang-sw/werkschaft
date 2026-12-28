//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Offline reports must switch variants even when the renderer has no runtime.
func TestInsightsReportOfflineVariantsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	doc := reportTestDocument()
	doc.Preset = "shareable"
	doc.Sections = []string{"01"}
	raw, _, _, err := renderInsightsReport(doc, insightsReportPrivacy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "offline report variants", `
const assert = require('node:assert/strict');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({ javaScriptEnabled: false });
    await page.setContent(`+strconv.Quote(string(raw))+`);
    const toggle = page.locator('#d-report-shareable');
    const snapshot = page.locator('details');
    assert.ok(await toggle.isChecked());
    assert.ok(await snapshot.isHidden());
    await page.locator('label').click();
    assert.ok(await snapshot.isVisible());
    assert.ok(await page.locator('[data-report-private]').isHidden());
    await toggle.check();
    await page.emulateMedia({ media: 'print' });
    assert.ok(await toggle.isHidden());
    assert.ok(await snapshot.isHidden());
    assert.ok(await page.locator('[data-section="01"]').isVisible());
  } finally {
    await browser.close();
  }
})().catch(err => { console.error(err); process.exitCode = 1; });
`)
}

// TestInsightsPageBrowser drives /insights in cached Chromium through the
// real shell, with a fixture overview (testdata/insights.browser.cjs); report
// generation, the Viewer frame and deletion run against this daemon's own
// report store. WS_INSIGHTS_SHOTS (absolute) also writes Tabs 1–3 in both
// themes at two widths and the stored report opened standalone.
func TestInsightsPageBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_INSIGHTS_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_INSIGHTS_SHOTS must be absolute")
	}
	cache := t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	cfg, _ := workflowModeTestBackend(t)
	d, err := StartDaemon(DaemonOptions{Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Log: os.Stderr, Config: cfg})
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
