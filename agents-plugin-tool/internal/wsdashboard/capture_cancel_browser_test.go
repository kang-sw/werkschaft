//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCaptureCancelBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for isolated Chromium acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/capture-cancel.browser.cjs", f.base, sessionInbox(f.dir, "livesession")).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("capture cancellation in isolated Chromium: %v", err)
	}
}
