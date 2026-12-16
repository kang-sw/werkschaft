//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestTrackerDockingBrowser uses the real session and gallery with two
// deterministic Tracker projections. WS_DOCKING_CAPTURES enables cropped PNGs.
func TestTrackerDockingBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	if raw, err := generatedAssetFrom(nil, globalDockingModule); err != nil || len(raw) == 0 {
		t.Fatalf("build the frontend before testing Tracker docking (%s, %d bytes, %v)", globalDockingModule, len(raw), err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t)
	bindGalleryShellServices(t, f.d)
	addLivePeer(t, f)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/tracker-docking.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Tracker docking: %v", err)
	}
}
