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

// TestCompactComposerBrowser drives the shared compact composer (the Companion
// Messenger panel and the Tracker chat card) in headless Chromium at 320px and
// 560px: idle badges cost 0px, the active rail straddles the card's top edge,
// the model name keeps its suffix, effort shortens progressively, the context
// ring is 18px, nothing overflows, and the panel resizes within 320-760 x
// 340-85vh with a single storage write per drag.
func TestCompactComposerBrowser(t *testing.T) {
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
	shots := os.Getenv("WS_COMPACT_COMPOSER_SHOTS")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/compact-composer.browser.cjs", shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("compact composer browser test failed: %v", err)
	}
}
