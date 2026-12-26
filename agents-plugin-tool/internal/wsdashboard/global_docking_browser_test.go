//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestGlobalDockingBrowser runs the example adapter against the assembled
// session frame and the real panel store. Set WS_DOCKING_CAPTURES to save PNGs.
func TestGlobalDockingBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	if raw, err := generatedAssetFrom(nil, globalDockingModule); err != nil || len(raw) == 0 {
		t.Fatalf("build the frontend before running the docking browser test (%s, %d bytes, %v)", globalDockingModule, len(raw), err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f, _ := startGalleryFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	bindGalleryShellServices(t, f.d)
	addLivePeer(t, f)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/global-docking.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium global docking: %v", err)
	}
}
