//go:build browser

package wsdashboard_test

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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

	wstestutil.RequirePlaywright(t)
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
	// Seed one stored workspace so Chapters 6 and 7 exercise real workspace-targeted
	// project-scope reads and writes with zero 404s.
	wsRoot := filepath.Join(wstestutil.CanonicalTempDir(t), "demo-ws")
	if out, err := exec.Command("git", "init", "-q", "-b", "main", wsRoot).CombinedOutput(); err != nil {
		t.Fatalf("initialize onboarding workspace: %v\n%s", err, out)
	}
	workspacesFile := filepath.Join(config, "workspaces.json")
	wsJSON, err := json.Marshal(struct {
		Version    int `json:"version"`
		Workspaces []struct {
			Path string `json:"path"`
		} `json:"workspaces"`
	}{Version: 1, Workspaces: []struct {
		Path string `json:"path"`
	}{{Path: wsRoot}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspacesFile, wsJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	wsID := wsdashboard.RailWorkspace{Path: wsRoot}.SettingsID()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), Config: backend, Sessions: sessions,
		Credentials:    wscred.NewStore(filepath.Join(config, wscred.FileName)),
		Support:        support,
		WorkspacesFile: workspacesFile,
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
	out, err := exec.CommandContext(ctx, "node", "testdata/onboarding.browser.cjs", login, shots, wsID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium onboarding wizard: %v", err)
	}
}

// TestOnboardingIntroBrowser serves the real Home iframe from a fresh dashboard.
// ScratchCapture keeps account discovery and remote pricing refreshes off.
// The browser intercepts Intro, including its same-origin proxy, before login.
func TestOnboardingIntroBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_ONBOARDING_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_ONBOARDING_SHOTS must be absolute")
	}
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	sessions := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: cache, ConfigHome: config}, sessions, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: filepath.Join(cache, "dashboard"), Home: t.TempDir(), ScratchCapture: true,
		Config: backend, Sessions: sessions, WorkspacesFile: filepath.Join(config, "workspaces.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	login, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/onboarding-intro.browser.cjs", login, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Home Intro: %v", err)
	}
}

// TestOnboardingProjectDegradationBrowser verifies that Home onboarding with
// zero workspaces registered issues no target-less /api/config/snapshot?scope=project
// requests (zero 4xx errors) and disables Chapters 6 and 7 gracefully.
func TestOnboardingProjectDegradationBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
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
		_, _ = w.Write([]byte(`{"harnesses":[{"harness":"claude","available":true,"lead":true}]}`))
	})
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
	out, err := exec.CommandContext(ctx, "node", "testdata/onboarding-project-degradation.browser.cjs", login).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium onboarding project degradation: %v", err)
	}
}

// TestOnboardingSettingsCompactionBrowser exercises /settings?section=compaction
// via buildCompactionWidget against a live git repository: per-harness bucket
// isolation, real provenance drawer, per-key reset-to-inherit, writable project
// scope with sibling preservation, and repo-proposal draft/discard.
func TestOnboardingSettingsCompactionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	cache, config := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", config)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")

	root := wstestutil.CanonicalTempDir(t)
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
		{"commit", "--allow-empty", "-q", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	source := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: cache, ConfigHome: config}, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "dashboard")
	keys := mcp.NewAgentKeyStore()
	key, err := keys.MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	replyID := wsmailbox.ReplyID(key)
	now := time.Now().UTC().Format(time.RFC3339)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		ReplyID: replyID, Project: root, Harness: "claude", GitCommonDir: filepath.Join(root, ".git"),
		RegisteredAt: now, HeartbeatAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Sessions: source, Worktrees: source, Config: backend,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Registered before the service cleanups so it runs after them.
	t.Cleanup(func() { d.Close() })
	wsdashboard.BindBrowserShellServices(t, d)

	wstestutil.Wait(t, "compaction settings daemon index", func() (bool, string) {
		if !d.Index().Loaded() {
			return false, "index not loaded"
		}
		if len(d.Index().Sessions()) != 1 {
			return false, fmt.Sprintf("sessions=%d", len(d.Index().Sessions()))
		}
		return true, ""
	})

	wsID := wsdashboard.RailWorkspace{Path: root}.SettingsID()
	wtID := wsdashboard.RailWorktree{Path: root}.SettingsID()
	login, err := d.LoginLink("/settings?section=compaction")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/settings-compaction.browser.cjs", login, wsID, wtID, replyID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium settings compaction widget: %v", err)
	}
	repoPath, _ := wsconfig.RepoPath(wsconfig.Options{RepoRoot: root})
	if _, err := os.Stat(repoPath); !os.IsNotExist(err) {
		t.Fatalf("discarded repo proposal touched repo config %s: %v", repoPath, err)
	}
}
