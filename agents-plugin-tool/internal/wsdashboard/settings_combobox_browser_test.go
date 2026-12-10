//go:build browser

package wsdashboard_test

import (
	"context"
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

func TestSettingsComboboxBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the settings combobox Chromium acceptance")
	}
	shots := os.Getenv("WS_COMBOBOX_SHOTS")
	if shots == "" {
		shots = os.Getenv("WS_LOOK_SHOTS")
	}
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMBOBOX_SHOTS / WS_LOOK_SHOTS must be absolute")
	}
	cache, home := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", home)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	base := wstestutil.CanonicalTempDir(t)
	root := filepath.Join(base, "devenv")
	if out, err := exec.Command("git", "init", "-q", "-b", "develop", root).CombinedOutput(); err != nil {
		t.Fatalf("initialize session worktree: %v\n%s", err, out)
	}
	opts := wsconfig.Options{CacheHome: cache, ConfigHome: home}
	seed := `{"overrides":{"workflow.lang":"English"},"structured_overrides":{"agent.tier_routing":{"bundles":{"deep-design":{"harness":"claude","model":"claude-opus-4-6","effort":"high"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wsconfig.SetAgentTierValue(opts, true, "small", "werk", wsconfig.AgentTier{Backend: "werk", Model: "same", Provider: "local/desk"}); err != nil {
		t.Fatal(err)
	}
	source := mcp.NewDashboardSessionSource()
	backend, err := mcp.DashboardConfigBackend("ws", opts, source, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "dashboard")
	key, err := mcp.NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		ReplyID: wsmailbox.ReplyID(key), Project: root, Harness: "claude", GitCommonDir: filepath.Join(root, ".git"),
		RegisteredAt: now, HeartbeatAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Sessions: source, Worktrees: tierUIWorktrees{}, Config: backend, Agents: tierUIAgents{},
		Credentials: wscred.NewStore(filepath.Join(home, wscred.FileName)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	deadline := time.Now().Add(5 * time.Second)
	for !d.Index().Loaded() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	login, err := d.LoginLink("/settings")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/settings-combobox.browser.cjs", login, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("settings combobox Chromium acceptance: %v", err)
	}
}

func TestSettingsLegacyCleanupBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the settings legacy cleanup Chromium acceptance")
	}
	shots := os.Getenv("WS_LOOK_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_LOOK_SHOTS must be absolute")
	}
	startClean := func(t *testing.T, project bool, seed func(wsconfig.Options)) (wsconfig.Options, string) {
		t.Helper()
		cache, home := t.TempDir(), t.TempDir()
		t.Setenv("WS_CACHE_HOME", cache)
		t.Setenv("WS_CONFIG_HOME", home)
		t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
		t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
		opts := wsconfig.Options{CacheHome: cache, ConfigHome: home}
		if project {
			opts.ProjectRoot = filepath.Join(wstestutil.CanonicalTempDir(t), "clone")
			if out, err := exec.Command("git", "init", "-q", opts.ProjectRoot).CombinedOutput(); err != nil {
				t.Fatalf("initialize cleanup clone: %v\n%s", err, out)
			}
		}
		seed(opts)
		source := mcp.NewDashboardSessionSource()
		backendOpts := opts
		backendOpts.ProjectRoot = ""
		backend, err := mcp.DashboardConfigBackend("ws", backendOpts, source, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(cache, "dashboard")
		// Project cleanup uses Global settings with a selected clone. The
		// global-only case retains plain /settings with no registered workspace.
		settingsPath := "/settings"
		if project {
			// The session source admits only minted lead keys, as in the sibling fixtures.
			key, err := mcp.NewAgentKeyStore().MintLead(opts.ProjectRoot)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC().Format(time.RFC3339)
			if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
				ReplyID: wsmailbox.ReplyID(key), Project: opts.ProjectRoot, Harness: "claude",
				GitCommonDir: filepath.Join(opts.ProjectRoot, ".git"), RegisteredAt: now, HeartbeatAt: now,
			}); err != nil {
				t.Fatal(err)
			}
			settingsPath += "?scope=global&worktree=" + (wsdashboard.RailWorktree{Path: opts.ProjectRoot}).SettingsID()
		}
		d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
			Dir: dir, Home: t.TempDir(), Sessions: source, Worktrees: tierUIWorktrees{}, Config: backend, Agents: tierUIAgents{},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		if project {
			wstestutil.Wait(t, "cleanup clone indexed", func() (bool, string) {
				return d.Index().Loaded() && len(d.Index().Sessions()) == 1, "waiting for registered clone"
			})
		}
		login, err := d.LoginLink(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		return opts, login
	}

	runCase := func(t *testing.T, mode, login string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", "testdata/settings-combobox.browser.cjs", login, shots, mode)
		cmd.WaitDelay = 5 * time.Second
		out, err := cmd.CombinedOutput()
		t.Log(string(out))
		if err != nil {
			t.Fatalf("settings legacy cleanup (%s): %v", mode, err)
		}
	}

	t.Run("project-only", func(t *testing.T) {
		opts, login := startClean(t, true, func(opts wsconfig.Options) {
			if _, err := wsconfig.SetAgentTierValue(opts, false, "small", "default", wsconfig.AgentTier{Backend: "codex", Model: "legacy-project-small"}); err != nil {
				t.Fatal(err)
			}
		})
		runCase(t, "legacy-project-only", login)
		files, err := wsconfig.FileLayers(opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, exists := files[wsconfig.ScopeProject].Agents.ModelAliases["small"]["default"]; exists {
			t.Fatalf("project legacy override still persisted after cleanup: %+v", files[wsconfig.ScopeProject].Agents.ModelAliases)
		}
	})

	t.Run("mixed-global-and-project", func(t *testing.T) {
		opts, login := startClean(t, true, func(opts wsconfig.Options) {
			if _, err := wsconfig.SetAgentTierValue(opts, true, "small", "default", wsconfig.AgentTier{Backend: "codex", Model: "legacy-global-small"}); err != nil {
				t.Fatal(err)
			}
			if _, err := wsconfig.SetAgentTierValue(opts, false, "medium", "default", wsconfig.AgentTier{Backend: "claude", Model: "legacy-project-medium"}); err != nil {
				t.Fatal(err)
			}
		})
		runCase(t, "legacy-mixed", login)
		files, err := wsconfig.FileLayers(opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, exists := files[wsconfig.ScopeGlobal].Agents.ModelAliases["small"]["default"]; exists {
			t.Fatalf("global legacy override still persisted after mixed cleanup: %+v", files[wsconfig.ScopeGlobal].Agents.ModelAliases)
		}
		if _, exists := files[wsconfig.ScopeProject].Agents.ModelAliases["medium"]["default"]; exists {
			t.Fatalf("project legacy override still persisted after mixed cleanup: %+v", files[wsconfig.ScopeProject].Agents.ModelAliases)
		}
	})

	t.Run("global-only-and-builtin-readonly", func(t *testing.T) {
		opts, login := startClean(t, false, func(opts wsconfig.Options) {
			if _, err := wsconfig.SetAgentTierValue(opts, true, "small", "default", wsconfig.AgentTier{Backend: "codex", Model: "legacy-global-only"}); err != nil {
				t.Fatal(err)
			}
		})
		runCase(t, "legacy-global-and-builtin", login)
		files, err := wsconfig.FileLayers(opts)
		if err != nil {
			t.Fatal(err)
		}
		if _, exists := files[wsconfig.ScopeGlobal].Agents.ModelAliases["small"]["default"]; exists {
			t.Fatalf("global legacy override still persisted after global cleanup: %+v", files[wsconfig.ScopeGlobal].Agents.ModelAliases)
		}
	})
}
