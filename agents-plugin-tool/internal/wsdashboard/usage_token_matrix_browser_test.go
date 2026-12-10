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

// Opt in with WS_PLAYWRIGHT_MODULE pointing at an installed playwright module.
// WS_USAGE_CAPTURE_DIR saves A/C reference pairs and independent Telemetry pricing captures.
// The browser exercises the real asset bundle with a synthetic /rail/usage payload.
func TestUsageTokenMatrixBrowser(t *testing.T) {
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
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
