//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestLocksTimelineBrowserSharedPools uses the shipped renderer in Chromium.
// Only lock/collector responses are replaced, so unverified identity, duplicate
// queue observations and disconnected capacity can be changed independently.
func TestLocksTimelineBrowserSharedPools(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess and browser")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "WS_CACHE_HOME", "WS_CONFIG_HOME"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	wsdevassets.Revert()
	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/locks-shared-pools.browser.cjs", f.base)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium shared queue cards: %v", err)
	}
}
