//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestWheelZoomBrowser verifies in headless Chromium that a discrete Ctrl+mouse-wheel notch
// (Windows deltaY=-120 / deltaMode=0, line-mode deltaY=-3 / deltaMode=1) steps ONE ZOOM_STEPS
// notch on the preview stage instead of the old continuous exponential that jumped a single
// notch to 200%, that a smooth trackpad pinch (|deltaY| < 48, deltaMode=0) stays continuous,
// that interleaved pinch and notch never snap back to a stale fractional accumulator, and that
// the real sandboxed-iframe bridge (fs_capability.go previewZoomBridgeScript) forwards a notch
// to the parent as one step. Needs WS_PLAYWRIGHT_MODULE; skips under -short.
func TestWheelZoomBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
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

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/wheel-zoom.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium wheel-zoom acceptance: %v", err)
	}
}
