package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCompanionSentinelComparisonBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	shots := os.Getenv("WS_SENTINEL_QA_SHOTS")
	if shots == "" {
		shots = t.TempDir()
	}
	if !filepath.IsAbs(shots) {
		t.Fatal("WS_SENTINEL_QA_SHOTS must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "sentinel-qa")
	// Bound a subprocess that waits for rendered-state events, including model loading.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-sentinels.browser.cjs", fx.base, shots, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("sentinel comparison browser: %v", err)
	}
}
