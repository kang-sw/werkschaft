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

// Requires Playwright.
// WS_USAGE_CAPTURE_DIR saves A/C reference pairs and independent Telemetry pricing captures.
// The browser exercises the real asset bundle with a synthetic /rail/usage payload.
func TestUsageTokenMatrixBrowser(t *testing.T) {
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     time.Now().UnixMilli(),
		HeartbeatMs:   3600000,
	})
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 1})
	f.d.Index().Refresh()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/usage-token-matrix.browser.cjs", f.base)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium token usage matrix acceptance: %v", err)
	}
}
