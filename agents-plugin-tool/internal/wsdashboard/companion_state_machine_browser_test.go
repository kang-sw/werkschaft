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

// TestCompanionStateMachineSandboxBrowser runs the sandbox host, the framed
// bridge and its Worker in headless Chromium: the opaque origin and neutered
// globals, the stall, init and strike fallbacks, the per-etag fallback reset,
// and reference-script parity with the built-in engine.
func TestCompanionStateMachineSandboxBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the state-machine sandbox")
		}
		t.Skip("frontend build has not run")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-state-machine.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion state-machine sandbox browser verification: %v", err)
	}
}
