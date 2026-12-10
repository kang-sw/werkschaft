//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestFilesMkdirBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium folder creation acceptance")
	}
	ensurePlaywrightBrowsersPath(t)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 3*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/files-mkdir.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium folder creation: %v", err)
	}
}
