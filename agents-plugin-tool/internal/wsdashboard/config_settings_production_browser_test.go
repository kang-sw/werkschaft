//go:build browser

package wsdashboard_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSettingsInteractionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the settings Chromium acceptance")
	}
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{}, mcp.NewDashboardSessionSource(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wsdashboard.RunSettingsVisualBrowser(t, backend)
}

// TestSettingsProductionBrowser drives Settings in Chromium against the
// production config backend, routes and assets with no mocked Settings route,
// over isolated config, cache and user homes. The harness instruction family is
// exercised against the registered backends the backend itself admits. Set
// WS_PLAYWRIGHT_MODULE (and PLAYWRIGHT_BROWSERS_PATH when HOME is isolated);
// WS_CONFIG_SETTINGS_CAPTURES optionally names a screenshot directory.
func TestSettingsProductionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium against the production settings backend")
	}
	captures := os.Getenv("WS_CONFIG_SETTINGS_CAPTURES")
	if captures != "" {
		if err := os.MkdirAll(captures, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Chromium lives under the real user cache; keep finding it once HOME is
	// isolated below.
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if userCache, err := os.UserCacheDir(); err == nil {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(userCache, "ms-playwright"))
		}
	}
	cache, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg-config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(cache, "xdg-cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "xdg-data"))
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	root := wstestutil.CanonicalTempDir(t)
	if out, err := exec.Command("git", "-C", root, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
		t.Fatalf("initialize session worktree: %v\n%s", err, out)
	}
	global := filepath.Join(home, "config.json")
	if err := os.WriteFile(global, []byte(`{"overrides":{
		"workflow.lang":"English",
		"prompt.UserPreferenceSection":"A preference saved before harness buckets.",
		"prompt.UserPreferenceSection.all":"Shared legacy preference.",
		"prompt.UserPreferenceSection.codex":"Codex-only legacy preference."
	}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	source := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: cache, ConfigHome: home}, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "dashboard")
	keys := mcp.NewAgentKeyStore()
	var replyIDs []string
	for range 2 {
		key, err := keys.MintLead(root)
		if err != nil {
			t.Fatal(err)
		}
		id := wsmailbox.ReplyID(key)
		now := time.Now().UTC().Format(time.RFC3339)
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
			ReplyID: id, Project: root, Harness: "codex", GitCommonDir: filepath.Join(root, ".git"),
			RegisteredAt: now, HeartbeatAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		replyIDs = append(replyIDs, id)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Sessions: source, Worktrees: source, Config: backend,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	wstestutil.Wait(t, "production dashboard index admits both live leads", func() (bool, string) {
		n := len(d.Index().Sessions())
		return d.Index().Loaded() && n == len(replyIDs), fmt.Sprintf("loaded=%v sessions=%d", d.Index().Loaded(), n)
	})
	// The backend registers one instruction row per admitted backend; the
	// script compares the served family with this exact set and seed.
	seed := wsconfig.DefaultHarnessInstructions("codex").Text
	if seed == nil {
		t.Fatal("missing Codex instruction seed")
	}
	fixture, err := json.Marshal(map[string]any{
		"harnesses": slices.Sorted(maps.Keys(wsagent.BuiltinBackendRegistrations())),
		"codexSeed": *seed,
		"captures":  captures,
	})
	if err != nil {
		t.Fatal(err)
	}
	login, err := d.LoginLink("/settings")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/settings-production.browser.cjs", login, replyIDs[0], replyIDs[1], string(fixture))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("production settings Chromium acceptance: %v", err)
	}
}
