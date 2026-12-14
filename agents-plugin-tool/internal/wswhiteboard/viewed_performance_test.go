//go:build browser

package wswhiteboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// requireViewedPerfBrowser validates an explicit WS_VIEWED_PERF_CHROMIUM binary
// (failing loud even when WS_ALLOW_PLAYWRIGHT_SKIP=1) before resolving
// WS_VIEWED_PERF_PLAYWRIGHT via wstestutil.RequirePlaywrightEnv.
func requireViewedPerfBrowser(t testing.TB) {
	t.Helper()
	if chromium := os.Getenv("WS_VIEWED_PERF_CHROMIUM"); chromium != "" {
		if !filepath.IsAbs(chromium) {
			t.Fatalf("WS_VIEWED_PERF_CHROMIUM=%q: must be an absolute path", chromium)
		}
		info, err := os.Stat(chromium)
		if err != nil {
			t.Fatalf("WS_VIEWED_PERF_CHROMIUM=%q: %v", chromium, err)
		}
		if !info.Mode().IsRegular() {
			t.Fatalf("WS_VIEWED_PERF_CHROMIUM=%q: expected a regular file", chromium)
		}
	}
	wstestutil.RequirePlaywrightEnv(t, "WS_VIEWED_PERF_PLAYWRIGHT")
}

// Resolves Playwright via WS_VIEWED_PERF_PLAYWRIGHT, WS_PLAYWRIGHT_MODULE, or
// NODE_PATH (optional WS_VIEWED_PERF_CHROMIUM overrides the browser binary);
// never installs a browser or contacts a server. Geometry and observer delivery
// come from real Chromium.
func TestViewedPerformanceBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	requireViewedPerfBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/viewed-performance.cjs")
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("viewed performance browser: %v", err)
	}
}
