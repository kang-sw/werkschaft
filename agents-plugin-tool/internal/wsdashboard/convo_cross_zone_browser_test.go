//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestConvoCrossZoneBrowser drives cross-zone drags between the board
// gallery and the conversation gallery (convo-cross-zone.browser.cjs) on the
// gallery fixture: a docked topic dragged onto the strip opens a new tab, onto
// a conversation pane splits it, a conversation topic dragged onto the rail's
// + docks it back, a drop on Page 0 is refused with its toast, and at
// 900x900 the one-column strip mirrors the rail (the rail itself hidden) and
// its system dot shows that page. WS_L4_SHOTS=<dir> also writes the live and
// mockup captures at 900x900 in both themes.
func TestConvoCrossZoneBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	bindGalleryShellServices(t, f.d)
	mockup, _ := filepath.Abs("../../../ai-docs/assets/mockups/261204/unified-card-dashboard/index.html")
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/convo-cross-zone.browser.cjs", f.base, mockup).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium conversation cross-zone: %v", err)
	}
}
