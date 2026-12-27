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
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestBand3BoardWidthDoesNotLeakBrowser verifies in headless Chromium that
// legacy persisted bb / bw board widths are ignored under the always-open
// Band 4 model (>= 1600px): data-boardw / --boardw are never written, #bgal
// stays open in 4-column mode at 1660px, 1920px, and 2560px with --bgal-w,
// and .dcv-edge shifts width between conversation and board without shrinking
// the stage or shifting #bgal. WS_BAND3_BOARDW_SHOTS, when set to an absolute
// directory, writes verification PNG captures there.
func TestBand3BoardWidthDoesNotLeakBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_BAND3_BOARDW_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_BAND3_BOARDW_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if realHome, err := os.UserHomeDir(); err == nil && realHome != "" {
			for _, candidate := range []string{
				filepath.Join(realHome, "Library", "Caches", "ms-playwright"),
				filepath.Join(realHome, ".cache", "ms-playwright"),
			} {
				if info, err := os.Stat(candidate); err == nil && info.IsDir() {
					t.Setenv("PLAYWRIGHT_BROWSERS_PATH", candidate)
					break
				}
			}
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config, _ = workflowModeTestBackend(t)
	})
	bindGalleryShellServices(t, f.d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/band3-boardw.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Band 3 boardw acceptance: %v", err)
	}
}
