//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestRailWsbarGearLayoutBrowser verifies in headless Chromium that the
// workspace bar (.wsbar) orders its right-edge cluster as [gear] [memo-count]
// [ct], keeps [memo-count] and [ct] adjacent at the right edge both with and
// without data-can-control, reveals the gear on hover with zero horizontal
// shift, and produces zero console/page errors or overflow. It also pins the
// default (Scenery-off) card rail: rounded borderless --wb-card .rws cards on
// the --wb-bg rail backdrop with equal 8px gutters and gaps.
// WS_RAIL_WSBAR_SHOTS, when set to an absolute directory, writes idle/hover
// dark/light PNG captures there.
func TestRailWsbarGearLayoutBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_RAIL_WSBAR_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_RAIL_WSBAR_SHOTS must be absolute")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	wsdevassets.Revert()
	backend, _ := workflowModeTestBackend(t)
	backend.Options = wsconfig.Options{CacheHome: cache, ConfigHome: config}
	// Home's project snapshot includes the active rail session, and
	// configLayers refuses a session context without an available session layer.
	backend.Session = func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
		return wsconfigservice.SessionLayer{}, nil, "", true
	}
	f := startPageFixture(t, withWorkspaces(t), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Tracker = &fakeTracker{}
		o.Config = backend
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/support/choices" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"harnesses":[]}`))
		})
	})
	// Add a second short-named folder workspace with 0 live sessions so the test
	// covers both a multi-session workspace and a short path with idle 0 counts.
	shortWS := filepath.Join(t.TempDir(), "my-app")
	if err := os.MkdirAll(shortWS, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.workspaces.add(f.project, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.workspaces.add(shortWS, false); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/rail-wsbar.browser.cjs", f.base, shots, shortWS)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium rail wsbar acceptance: %v", err)
	}
}
