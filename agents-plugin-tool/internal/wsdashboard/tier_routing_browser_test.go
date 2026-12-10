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
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// tierUIAgents makes the daemon host lead sessions, so the rail shows the
// new-session button; the browser script answers the agent and support
// routes itself, so no harness runs.
type tierUIAgents struct{}

func (tierUIAgents) Handler() http.Handler      { return http.NotFoundHandler() }
func (tierUIAgents) Start(func(string, string)) {}
func (tierUIAgents) InboxChanged(string)        {}
func (tierUIAgents) Close()                     {}

// tierUIWorktrees shows the session folder as a worktree row; no git runs.
type tierUIWorktrees struct{}

func (tierUIWorktrees) ReadWorktrees(wsdashboard.Registration) (wsdashboard.WorktreePool, error) {
	return wsdashboard.WorktreePool{}, nil
}
func (tierUIWorktrees) ReadRepoWorktrees(repo string, _ []wsdashboard.Registration) (wsdashboard.RepoWorktrees, error) {
	return wsdashboard.RepoWorktrees{Worktrees: []wsdashboard.RepoWorktree{{Path: repo, Branch: "develop"}}}, nil
}

// The tier routing editor and the new-session named-tier picker in headless
// Chromium against the production settings backend (the daemon's own graph
// view, preview, and validation): pointer edits, passthrough and pinning,
// exceptions, reset, user nodes and bundles, refused deletion with inbound
// references, inline cycle and hop-limit errors, reload against the
// daemon's resolution, and the picker filling the launch fields.
// WS_TIER_ROUTING_SHOTS=<abs dir> saves the captures. Needs
// WS_PLAYWRIGHT_MODULE.
type tierRoutingFixture struct {
	login        string
	projectPath  string
	project2Path string
	ws1ID        string
	ws2ID        string
	wt1ID        string
	wt2ID        string
}

func startTierRoutingFixture(t *testing.T) tierRoutingFixture {
	t.Helper()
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
	root2 := filepath.Join(base, "second-app")
	if out, err := exec.Command("git", "init", "-q", "-b", "main", root2).CombinedOutput(); err != nil {
		t.Fatalf("initialize second workspace: %v\n%s", err, out)
	}
	// The seed: review and explore move to codex, explore:small pins a
	// claude slot, one playbook goes through a user node to a bundle, one to
	// another bundle, and implement and an empty user node keep the caller
	// fallthrough.
	seed := `{"overrides":{"workflow.lang":"English"},"structured_overrides":{"agent.tier_routing":{
		"nodes":{"review":{"*":"codex.*"},"explore":{"*":"codex.*","small":"claude.small"},
			"ticket-reviewer-design":{"*":"deep-review:*"},"deep-review":{"*":"deep-design"},
			"caller":{},"lead":{},"ticket-selector":{"*":"fast-triage"},"lead-explore":{},"budget-review":{"*":"cost-saver:*"}},
		"bundles":{"caller-bundle":{"harness":"claude","model":"sonnet"},"lead-bundle":{"harness":"codex","model":"gpt-5.6-luna"},"deep-design":{"harness":"claude","model":"claude-opus-4-6","effort":"high"},"fast-triage":{"harness":"agy","model":"gemini-flash","effort":"low"},
			"cost-saver":{"slots":{
				"small":{"harness":"claude","model":"haiku","effort":"low"},
				"medium":{"harness":"codex","model":"gpt-5.6-luna","effort":"medium"},
				"xlarge":{"harness":"agy","model":"gemini-4-neon","effort":"high"}}},
			"pi-fast-mix":{"slots":{
				"small":{"harness":"pi-rpc","model":"openai-codex/gpt-5.6-luna","effort":"low"},
				"large":{"harness":"werk","provider":"openrouter","model":"openai/gpt-6-luna-pro","effort":"high"}}},
			"opus-max":{"harness":"claude","model":"opus","effort":"high"}}}}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	projectPath, err := wsconfig.Path(wsconfig.Options{CacheHome: cache, ConfigHome: home, ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	project2Path, err := wsconfig.Path(wsconfig.Options{CacheHome: cache, ConfigHome: home, ProjectRoot: root2})
	if err != nil {
		t.Fatal(err)
	}
	source := mcp.NewDashboardSessionSource()
	// agy cannot spawn here, as on a machine without it: the graph's routes
	// to it say so, as agent.spawn would refuse them.
	agyMissing := func(_, harness string) (string, bool) {
		if harness == "agy" {
			return `harness "agy" is not installed`, true
		}
		return "", true
	}
	backend, err := mcp.DashboardConfigBackend("ws", wsconfig.Options{CacheHome: cache, ConfigHome: home}, source, nil, agyMissing)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cache, "dashboard")
	keys := mcp.NewAgentKeyStore()
	key, err := keys.MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	replyID1 := wsmailbox.ReplyID(key)
	key2, err := keys.MintLead(root2)
	if err != nil {
		t.Fatal(err)
	}
	replyID2 := wsmailbox.ReplyID(key2)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, reg := range []wsdashboard.Registration{
		{ReplyID: replyID1, Project: root, Harness: "claude", GitCommonDir: filepath.Join(root, ".git"), RegisteredAt: now, HeartbeatAt: now},
		{ReplyID: replyID2, Project: root2, Harness: "claude", GitCommonDir: filepath.Join(root2, ".git"), RegisteredAt: now, HeartbeatAt: now},
	} {
		if err := wsdashboard.WriteRegistration(dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Home: t.TempDir(), Sessions: source, Worktrees: tierUIWorktrees{}, Config: backend, Agents: tierUIAgents{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	deadline := time.Now().Add(5 * time.Second)
	for (!d.Index().Loaded() || len(d.Index().Sessions()) < 2) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	ws1ID := wsdashboard.RailWorkspace{Path: root}.SettingsID()
	ws2ID := wsdashboard.RailWorkspace{Path: root2}.SettingsID()
	wt1ID := wsdashboard.RailWorktree{Path: root}.SettingsID()
	wt2ID := wsdashboard.RailWorktree{Path: root2}.SettingsID()
	login, err := d.LoginLink("/settings?worktree=" + wt1ID + "&session=" + replyID1)
	if err != nil {
		t.Fatal(err)
	}
	return tierRoutingFixture{
		login: login, projectPath: projectPath, project2Path: project2Path,
		ws1ID: ws1ID, ws2ID: ws2ID, wt1ID: wt1ID, wt2ID: wt2ID,
	}
}

func TestTierRoutingUIBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the tier routing Chromium acceptance")
	}
	shots := os.Getenv("WS_TIER_ROUTING_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_TIER_ROUTING_SHOTS must be absolute")
	}
	f := startTierRoutingFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/tier-routing.browser.cjs", f.login, shots, f.projectPath, f.ws1ID, f.wt1ID)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tier routing UI in Chromium: %v", err)
	}
}

// TestTierRoutingScopeBrowser verifies unified page-scope behavior on Tier
// Routing (no per-card scope bar, workspace/machine header + save path),
// unsupported repo/session banner with zero tier-routing requests, two-workspace
// project isolation + global worktree shadow context, and legacy-copy notice
// Clear/Keep across Settings sections.
func TestTierRoutingScopeBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the tier routing scope Chromium acceptance")
	}
	f := startTierRoutingFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/tier-routing-scope.browser.cjs", f.login, f.projectPath, f.project2Path, f.ws1ID, f.ws2ID, f.wt1ID, f.wt2ID)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tier routing scope UI in Chromium: %v", err)
	}
}
