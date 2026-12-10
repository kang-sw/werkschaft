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

// TestFrontendDumpBrowser clicks Diagnostics -> Frontend dump in headless
// Chromium against a disposable fixture daemon and validates the downloaded
// zip (shell and iframe DOM, early console errors, failed resources, resource
// timings, redacted storage). The primary flow is the daemon's own disk save
// (POST ?save=1 into a temp Downloads folder); a declined save (404, as for a
// remote viewer) covers the plain-tab blob download and the desktop webview
// stand-in (daemon echo, no blob: URL). SHOTS names a screenshot dir.
func TestFrontendDumpBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	wsdevassets.Revert()
	// The daemon runs in-process: point its disk save at a temp folder so the
	// acceptance never writes into the real ~/Downloads.
	downloads := filepath.Join(t.TempDir(), "Downloads")
	oldDownloads := frontendDumpDownloads
	frontendDumpDownloads = func() (string, error) { return downloads, nil }
	t.Cleanup(func() { frontendDumpDownloads = oldDownloads })
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/frontend-dump.browser.cjs", f.base, downloads).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium frontend dump acceptance: %v", err)
	}
}
