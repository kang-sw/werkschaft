//go:build browser

package wsdashboard

import (
	"context"
	"flag"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var captureRetirementCase = flag.String("capture-retirement-case", "", "Run matching capture retirement scenarios")

func TestCaptureRetirementBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/capture-retirement.browser.cjs", f.base, *captureRetirementCase).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("capture retirement in Chromium: %v", err)
	}
}
