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

// TestCompactMessengerSubagentToolRowBrowser pins two Companion Messenger
// regressions in headless Chromium: the compact subagent island keeps its
// JS-measured box (pill and full popover fit the 360-460px pane), and the
// collapsed turn summary shows its tool count, meta and time instead of a blank
// gap.
func TestCompactMessengerSubagentToolRowBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Playwright browser tests")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/compact-messenger-subagent-toolrow.browser.cjs", os.Getenv("WS_MESSENGER_DOGFOOD_SHOTS")).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("compact messenger subagent/toolrow browser test failed: %v", err)
	}
}
