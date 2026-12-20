//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Requires Playwright.
// Captures paired baseline/+OpenRouter 7D progress and timeline views (wide and
// narrow) into a temporary directory (or WS_OPENROUTER_CAPTURE_DIR when set)
// and exercises synthetic OpenRouter quota scenarios.
func TestUsageOpenRouterQuotaBrowser(t *testing.T) {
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

	captureDir := os.Getenv("WS_OPENROUTER_CAPTURE_DIR")
	if captureDir == "" {
		captureDir = t.TempDir()
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "testdata/usage-openrouter-quota.browser.cjs", f.base, captureDir)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium OpenRouter quota acceptance: %v", err)
	}
}
