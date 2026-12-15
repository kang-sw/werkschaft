//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCaptureHandoffBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/capture-handoff.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("capture handoff in isolated Chromium: %v", err)
	}
}
