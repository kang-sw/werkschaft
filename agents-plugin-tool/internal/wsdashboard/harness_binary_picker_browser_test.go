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

// TestHarnessBinaryPickerBrowser verifies the Settings -> Account Option A
// binary picker, catalog synchronization, and Home Onboarding rescan +
// missing_override flows in headless Chromium. Set WS_BINARY_PICKER_SHOTS to
// an absolute directory to capture dark/light screenshots alongside the mockup.
func TestHarnessBinaryPickerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run harness binary picker in cached Chromium")
	}
	if _, err := os.Stat(filepath.Join("assets", "generated", "harness-binary-picker-classic.mjs")); err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatalf("harness-binary-picker-classic.mjs missing: %v", err)
		}
		t.Skipf("harness-binary-picker-classic.mjs not built (node agents-plugin-tool/frontend/build.mjs): %v", err)
	}
	shots := os.Getenv("WS_BINARY_PICKER_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_BINARY_PICKER_SHOTS must be absolute")
	}
	mockupHTML, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261206", "harness-binary-picker", "index.html"))
	if err != nil {
		t.Fatal(err)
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
		_, _ = w.Write([]byte(`{"harnesses":[{"harness":"claude","available":true,"lead":true},{"harness":"codex","available":false,"error":"codex: executable not found"},{"harness":"agy","available":false,"error":"configured path missing"}]}`))
	})
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:         filepath.Join(cache, "dashboard"),
		Home:        t.TempDir(),
		Config:      backend,
		Sessions:    sessions,
		Credentials: wscred.NewStore(filepath.Join(config, wscred.FileName)),
		Support:     support,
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
	out, err := exec.CommandContext(ctx, "node", "testdata/harness-binary-picker.browser.cjs", login, shots, mockupHTML).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium harness binary picker: %v", err)
	}
}
