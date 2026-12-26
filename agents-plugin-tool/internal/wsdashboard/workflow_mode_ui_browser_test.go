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

type workflowModeWorkspacesDoc struct {
	Version    int                         `json:"version"`
	Workspaces []workflowModeWorkspaceItem `json:"workspaces"`
}

type workflowModeWorkspaceItem struct {
	Path string `json:"path"`
}

type workflowModeBrowserFixture struct {
	daemon     *wsdashboard.Daemon
	loginHome  string
	gitRoot    string
	plainRoot  string
	gitWsID    string
	gitWtID    string
	gitSessID  string
	plainWsID  string
	plainWtID  string
	plainSess  string
	configHome string
}

func workflowModeSupportStub() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/support/choices" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"harnesses":[` +
			`{"harness":"claude","available":true,"lead":true,"models":[{"id":"haiku","display_name":"Claude Haiku","thinking":false},{"id":"sonnet","display_name":"Claude Sonnet","thinking":true},{"id":"opus","display_name":"Claude Opus","thinking":true}],"efforts":["low","medium","high"]},` +
			`{"harness":"codex","available":true,"models":[{"id":"gpt-5.6-luna","display_name":"GPT-5.6 Luna","thinking":true}],"efforts":["low","medium","high"]},` +
			`{"harness":"agy","available":true,"models":[{"id":"gemini-2.5-flash","thinking":true},{"id":"gemini-2.5-pro","thinking":true}],"efforts":["low","medium","high"]}` +
			`]}`))
	})
}

func initWorkflowModeGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "workflow-mode-test@example.com"},
		{"config", "user.name", "Workflow Mode Test"},
		{"commit", "--allow-empty", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}
}

func startWorkflowModeDaemon(t *testing.T, sharedCache string, name string, withGit bool, withPlain bool, globalConfigJSON string) workflowModeBrowserFixture {
	t.Helper()
	config := t.TempDir()
	daemonHome := t.TempDir()
	base := wstestutil.CanonicalTempDir(t)

	if globalConfigJSON != "" {
		if err := os.WriteFile(filepath.Join(config, "config.json"), []byte(globalConfigJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var workspaces []workflowModeWorkspaceItem
	var f workflowModeBrowserFixture
	f.configHome = config

	dir := filepath.Join(sharedCache, "dashboard-"+name)
	keys := mcp.NewAgentKeyStore()
	now := time.Now().UTC().Format(time.RFC3339)
	expectedSessions := 0

	if withGit {
		gitRoot := filepath.Join(base, "alpha-git-repo")
		initWorkflowModeGitRepo(t, gitRoot)
		workspaces = append(workspaces, workflowModeWorkspaceItem{Path: gitRoot})
		key, err := keys.MintLead(gitRoot)
		if err != nil {
			t.Fatal(err)
		}
		replyID := wsmailbox.ReplyID(key)
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
			ReplyID:      replyID,
			Project:      gitRoot,
			Harness:      "claude",
			GitCommonDir: filepath.Join(gitRoot, ".git"),
			RegisteredAt: now,
			HeartbeatAt:  now,
		}); err != nil {
			t.Fatal(err)
		}
		expectedSessions++
		f.gitRoot = gitRoot
		f.gitWsID = wsdashboard.RailWorkspace{Path: gitRoot}.SettingsID()
		f.gitWtID = wsdashboard.RailWorktree{Path: gitRoot}.SettingsID()
		f.gitSessID = replyID
	}

	if withPlain {
		plainRoot := filepath.Join(base, "beta-plain-folder")
		if err := os.MkdirAll(plainRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		workspaces = append(workspaces, workflowModeWorkspaceItem{Path: plainRoot})
		key, err := keys.MintLead(plainRoot)
		if err != nil {
			t.Fatal(err)
		}
		replyID := wsmailbox.ReplyID(key)
		if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
			ReplyID:      replyID,
			Project:      plainRoot,
			Harness:      "claude",
			GitCommonDir: "",
			RegisteredAt: now,
			HeartbeatAt:  now,
		}); err != nil {
			t.Fatal(err)
		}
		expectedSessions++
		f.plainRoot = plainRoot
		f.plainWsID = wsdashboard.RailWorkspace{Path: plainRoot}.SettingsID()
		f.plainWtID = wsdashboard.RailWorktree{Path: plainRoot}.SettingsID()
		f.plainSess = replyID
	}

	workspacesFile := filepath.Join(config, "workspaces.json")
	wsJSON, err := json.Marshal(workflowModeWorkspacesDoc{Version: 1, Workspaces: workspaces})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workspacesFile, wsJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	source := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: sharedCache, ConfigHome: config}, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:            dir,
		Home:           daemonHome,
		Sessions:       source,
		Worktrees:      source,
		Config:         backend,
		Credentials:    wscred.NewStore(filepath.Join(config, wscred.FileName)),
		Support:        workflowModeSupportStub(),
		WorkspacesFile: workspacesFile,
	})
	if err != nil {
		t.Fatalf("start %s daemon: %v", name, err)
	}
	t.Cleanup(d.Close)

	wstestutil.Wait(t, name+" daemon index loads live sessions", func() (bool, string) {
		if !d.Index().Loaded() {
			return false, "index not loaded"
		}
		got := len(d.Index().Sessions())
		if got != expectedSessions {
			return false, fmt.Sprintf("sessions=%d want=%d", got, expectedSessions)
		}
		return true, ""
	})

	loginHome, err := d.LoginLink("/")
	if err != nil {
		t.Fatal(err)
	}
	f.daemon = d
	f.loginHome = loginHome
	return f
}

// TestWorkflowModeUIBrowser exercises Home Page 0 global mode selection,
// Vanilla (5-chapter) vs wsflow (7-chapter) Tutorial Hub adaptation, returning
// user entry rules, non-Git plain-folder fallback badges (Home Hub and
// Settings, with no rail header badge), Settings workflow.mode 4-tier scope selection/save/reset/repo
// proposal with real persistence, and Tier Routing mode filter chips across
// both shared surfaces (Tutorial Hub Ch. 4 and Settings tier_routing) including
// role counts and hidden-override preservation on save.
//
// Optional WS_WORKFLOW_MODE_SHOTS=<absolute dir> captures light and dark live
// screenshots plus side-by-side comparison pairs against the approved mockup;
// assertions never depend on the mockup and captures are off by default.
func TestWorkflowModeUIBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)

	shots := os.Getenv("WS_WORKFLOW_MODE_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_WORKFLOW_MODE_SHOTS must be an absolute directory path")
	}

	sharedCache := t.TempDir()
	envConfig := t.TempDir()
	t.Setenv("WS_CACHE_HOME", sharedCache)
	t.Setenv("WS_CONFIG_HOME", envConfig)
	t.Setenv("XDG_CACHE_HOME", sharedCache)
	t.Setenv("XDG_CONFIG_HOME", envConfig)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")

	// Primary fresh fixture: overrides stays empty so global workflow.mode is
	// builtin and dashboard.onboarding_completed is false (triggering Page 0),
	// while structured_overrides seeds a custom user group, a wsflow-only role
	// override, and a custom bundle for Tier Routing filter/persistence checks.
	primarySeed := `{"structured_overrides":{"agent.tier_routing":{` +
		`"nodes":{"custom-team":{"*":"claude.*"},"ticket-selector":{"*":"codex.*"}},` +
		`"bundles":{"fast-mix":{"harness":"codex","model":"gpt-5.6-luna","effort":"low"}}` +
		`}}}`
	primary := startWorkflowModeDaemon(t, sharedCache, "primary", true, true, primarySeed)

	// Secondary plain-folder-only fixture: onboarding completed with builtin
	// global workflow.mode so Home opens directly into the plain-folder fallback
	// Vanilla Hub (5 chapters + Hub mode-bar fallback badge; no rail header badge).
	plainHomeSeed := `{"overrides":{"dashboard.onboarding_completed":"true"}}`
	plainHome := startWorkflowModeDaemon(t, sharedCache, "plain-home", false, true, plainHomeSeed)

	payload, err := json.Marshal(struct {
		Shots        string `json:"shots"`
		PrimaryLogin string `json:"primaryLogin"`
		GitWsID      string `json:"gitWsID"`
		GitWtID      string `json:"gitWtID"`
		GitSessID    string `json:"gitSessID"`
		PlainWsID    string `json:"plainWsID"`
		PlainWtID    string `json:"plainWtID"`
		PlainSessID  string `json:"plainSessID"`
		PlainLogin   string `json:"plainLogin"`
		PlainOnlyWs  string `json:"plainOnlyWsID"`
		PlainOnlyWt  string `json:"plainOnlyWtID"`
		PlainOnlySid string `json:"plainOnlySessID"`
	}{
		Shots:        shots,
		PrimaryLogin: primary.loginHome,
		GitWsID:      primary.gitWsID,
		GitWtID:      primary.gitWtID,
		GitSessID:    primary.gitSessID,
		PlainWsID:    primary.plainWsID,
		PlainWtID:    primary.plainWtID,
		PlainSessID:  primary.plainSess,
		PlainLogin:   plainHome.loginHome,
		PlainOnlyWs:  plainHome.plainWsID,
		PlainOnlyWt:  plainHome.plainWtID,
		PlainOnlySid: plainHome.plainSess,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/workflow-mode-ui.browser.cjs", string(payload))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("workflow-mode UI browser acceptance: %v", err)
	}

	// Discarded repo proposal on the Git workspace must never touch repo config on disk.
	repoPath, _ := wsconfig.RepoPath(wsconfig.Options{RepoRoot: primary.gitRoot})
	if _, statErr := os.Stat(repoPath); !os.IsNotExist(statErr) {
		t.Fatalf("discarded repo proposal unexpectedly wrote %s: %v", repoPath, statErr)
	}
}
