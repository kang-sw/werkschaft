//go:build browser

package wsdashboard_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// instructionBrowserAgents reports a fixed instruction status per session,
// standing in for the resident runner's in-memory status.
type instructionBrowserAgents struct {
	mu     sync.Mutex
	status map[string]wsdashboard.InstructionStatus
}

var _ wsdashboard.AgentInstructionHost = (*instructionBrowserAgents)(nil)

func (a *instructionBrowserAgents) Handler() http.Handler      { return http.NotFoundHandler() }
func (a *instructionBrowserAgents) Start(func(string, string)) {}
func (a *instructionBrowserAgents) InboxChanged(string)        {}
func (a *instructionBrowserAgents) Close()                     {}
func (a *instructionBrowserAgents) InstructionStatus(replyID string) wsdashboard.InstructionStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status[replyID]
}

// TestSettingsHarnessInstructionsBrowser drives the production Settings >
// Prompts harness instruction card and the session header instruction chip in
// Chromium. Settings uses the production config backend over an isolated
// config and cache home; only the agent.harness_instructions.<harness> family
// is served by the script's page.route fixture (snapshot rows and set/reset
// responses), so the test keeps working once the backend registers the family:
// real family rows are dropped in favour of the fixture's. Set
// WS_PLAYWRIGHT_MODULE (and PLAYWRIGHT_BROWSERS_PATH when HOME is isolated);
// WS_CONFIG_SETTINGS_CAPTURES optionally names a directory for screenshots
// (TestMain's audited environment allowlist keeps it).
func TestSettingsHarnessInstructionsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the harness instruction Chromium acceptance")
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
	source := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: cache, ConfigHome: home}, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "dashboard")
	keys := mcp.NewAgentKeyStore()
	// One lead per status, the pending_model session as its child.
	statuses := []wsdashboard.InstructionStatus{
		wsdashboard.InstructionsPendingBoth, wsdashboard.InstructionsPendingModel, wsdashboard.InstructionsPendingHarness,
		wsdashboard.InstructionsUnknown, wsdashboard.InstructionsCurrent, "",
	}
	agents := &instructionBrowserAgents{status: map[string]wsdashboard.InstructionStatus{}}
	var replyIDs []string
	for i, status := range statuses {
		key, err := keys.MintLead(root)
		if err != nil {
			t.Fatal(err)
		}
		id := wsmailbox.ReplyID(key)
		now := time.Now().UTC().Format(time.RFC3339)
		reg := wsdashboard.Registration{
			ReplyID: id, Project: root, Harness: "codex", GitCommonDir: filepath.Join(root, ".git"),
			RegisteredAt: now, HeartbeatAt: now,
		}
		if i == 1 {
			reg.ParentReplyID = replyIDs[0]
		}
		if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
		agents.status[id] = status
		replyIDs = append(replyIDs, id)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Sessions: source, Worktrees: source, Config: backend, Agents: agents,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	wstestutil.Wait(t, "dashboard index admits every fixture session", func() (bool, string) {
		n := len(d.Index().Sessions())
		return d.Index().Loaded() && n == len(replyIDs), fmt.Sprintf("loaded=%v sessions=%d", d.Index().Loaded(), n)
	})
	// Each browser context signs in with its own one-time link.
	var logins []string
	for range 2 {
		login, err := d.LoginLink("/settings")
		if err != nil {
			t.Fatal(err)
		}
		logins = append(logins, login)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	args := append([]string{"testdata/settings-harness-instructions.browser.cjs", logins[0], logins[1], (wsdashboard.RailWorktree{Path: root}).SettingsID(), captures}, replyIDs...)
	out, err := exec.CommandContext(ctx, "node", args...).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("harness instruction Chromium acceptance: %v", err)
	}
}
