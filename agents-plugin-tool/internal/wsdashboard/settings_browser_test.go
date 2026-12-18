//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Requires an installed Playwright module and browser. Both daemons
// own temporary stores/listeners; usage is fulfilled by the browser fixture.
func TestSettingsAndEmptyRootBrowser(t *testing.T) {
	runSettingsBrowserFixture(t)
}

func TestSettingsOutsidePointerBrowser(t *testing.T) {
	runSettingsBrowserFixture(t, "pointer-only")
}

func runSettingsBrowserFixture(t *testing.T, args ...string) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	f := startPageFixture(t)
	empty := startIndexedDaemon(t, t.TempDir(), newPageFake(), time.Hour)
	fixtureArgs := []string{"testdata/settings-root.browser.cjs", f.base, endpointURL(empty.Endpoint(), "")}
	fixtureArgs = append(fixtureArgs, args...)
	cmd := exec.Command("node", fixtureArgs...)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Settings/root browser: %v", err)
	}
}
