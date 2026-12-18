//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestLocksTimelineBrowserSharedPools uses the shipped renderer in Chromium.
// Only lock/collector responses are replaced, so unverified identity, duplicate
// queue observations and disconnected capacity can be changed independently.
func TestLocksTimelineBrowserSharedPools(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess and browser")
	}
	wstestutil.RequirePlaywright(t)
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "WS_CACHE_HOME", "WS_CONFIG_HOME"} {
		t.Setenv(name, filepath.Join(home, name))
	}
	shots := os.Getenv("WS_LOCKS_TIMELINE_SHOTS")
	previousAssets := wsdevassets.Current().Root
	t.Cleanup(func() { wsdevassets.Swap(previousAssets) })
	wsdevassets.Revert()
	if shots != "" {
		if !filepath.IsAbs(shots) {
			t.Fatal("WS_LOCKS_TIMELINE_SHOTS must be absolute")
		}
		source, err := wsdevassets.Open(filepath.Join("..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		wsdevassets.Swap(source)
	}
	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/locks-shared-pools.browser.cjs", f.base, shots)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium shared queue cards: %v", err)
	}
}
