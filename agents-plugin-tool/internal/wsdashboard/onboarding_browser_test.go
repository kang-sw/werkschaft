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

// TestOnboardingWizardBrowser drives the permanent Home setup card on a fresh
// daemon in headless Chromium: the card opening on the first unfinished Setup
// step with live marks, the session rail docked open on Home at 1440, 1024,
// and 1700 (a collapsed preference applies elsewhere and stays stored),
// Harnesses readiness with the Option A inline 4-tier & effort mapping drawer
// (defaults, calm plan notice, edits/saves via /api/config/set, per-row reset
// via /api/config/reset), the Companion tiers with the official catalog
// stubbed empty in the browser, the live tour over the real rail with its
// title card and Previous/Next, persisted completion, and reload state.
// WS_ONBOARDING_SHOTS (an absolute directory) keeps the screenshots.
func TestOnboardingWizardBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the onboarding wizard in cached Chromium")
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
	// The support stub answers the harness choices: Claude Code installed,
	// Codex missing, Antigravity installed (its sign-in state comes from the
	// fixture's account status).
	support := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/support/choices" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"harnesses":[{"harness":"claude","available":true,"lead":true,"models":[{"id":"haiku","display_name":"Claude Haiku","thinking":false},{"id":"sonnet","display_name":"Claude Sonnet","thinking":true},{"id":"opus","display_name":"Claude Opus","thinking":true}],"efforts":["low","medium","high","xhigh"]},{"harness":"codex","available":false,"error":"codex: executable not found"},{"harness":"agy","available":true,"models":[{"id":"gemini-2.5-flash","thinking":true},{"id":"gemini-2.5-pro","thinking":true}],"efforts":["low","medium","high"]}]}`))
	})
	// A session source and stored workspaces put the add-workspace + on the
	// rail, as a real daemon does, so the tour can frame it.
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Config: backend, Sessions: sessions,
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
	out, err := exec.CommandContext(ctx, "node", "testdata/onboarding.browser.cjs", login, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium onboarding wizard: %v", err)
	}
}
