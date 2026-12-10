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

// TestRemoteChatGroupSenderGeometryBrowser renders the real timeline and stylesheet in
// Chromium and checks that sender headers, bubbles and receipts never overlap.
func TestRemoteChatGroupSenderGeometryBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium group sender geometry")
	}
	if _, err := os.Stat(filepath.Join("..", "..", "frontend", "node_modules", "esbuild")); err != nil {
		t.Skip("frontend toolchain not installed (npm ci)")
	}
	ensurePlaywrightBrowsersPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/remote-chat-group-sender.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium group sender geometry: %v", err)
	}
}
