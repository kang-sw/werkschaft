//go:build browser

package wsdashboard_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// TestOnboardingReleaseNotesBrowser verifies the Home Tutorial Hub Release
// Notes UI in headless Chromium against a real daemon: always-collapsed initial
// load, badge popover + unread dot + Pin-to-side, wide docked side card (dark
// & light), version switching (v0.55.0 <-> v0.54.1), manual collapse & 1600px
// stage max-width, narrow viewport auto-collapse & Escape focus restore, and
// dashboard language switching (ko, ja) independent of Ch. 2 workflow.lang.
func TestOnboardingReleaseNotesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Release Notes browser tests in cached Chromium")
	}
	shots := os.Getenv("WS_ONBOARDING_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_ONBOARDING_SHOTS must be absolute")
	}
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	options := wsconfig.Options{CacheHome: cache, ConfigHome: config}
	sessions := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", options, sessions, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	support := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/support/choices" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"harnesses":[{"harness":"claude","available":true,"lead":true,"models":[{"id":"haiku","display_name":"Claude Haiku"},{"id":"sonnet","display_name":"Claude Sonnet"}],"efforts":["low","medium","high"]}]}`))
	})
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:            filepath.Join(cache, "dashboard"),
		Home:           t.TempDir(),
		Version:        "0.55.0",
		Config:         backend,
		Sessions:       sessions,
		Credentials:    wscred.NewStore(filepath.Join(config, wscred.FileName)),
		Support:        support,
		WorkspacesFile: filepath.Join(config, "workspaces.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	login, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/onboarding-release-notes.browser.cjs", login, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium release notes: %v", err)
	}
}
