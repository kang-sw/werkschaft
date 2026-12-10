//go:build browser

package wsdashboard_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in acceptance covers localized pill layout and the packaged role in
// Settings using the production daemon, translations, and graph renderer.
func TestProseWriterRoutingBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("browser acceptance")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	shots := os.Getenv("WS_PROSE_WRITER_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_PROSE_WRITER_SHOTS must be absolute")
	}
	f := startTierRoutingFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/prose-writer.browser.cjs", f.login, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("prose writer routing browser: %v", err)
	}
}
