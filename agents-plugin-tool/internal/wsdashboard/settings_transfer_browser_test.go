//go:build browser

package wsdashboard_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This fixture owns a daemon and both config roots. Node uses real catalog,
// export, preview, scalar-update and apply routes; no config route is mocked.
func TestSettingsTransferUIBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run settings transfer Chromium acceptance")
	}
	shots := os.Getenv("WS_SETTINGS_TRANSFER_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_SETTINGS_TRANSFER_SHOTS must be absolute")
	}
	cache, home, fixtures := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", home)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "devenv")
	if out, err := exec.Command("git", "init", "-q", "-b", "develop", root).CombinedOutput(); err != nil {
		t.Fatalf("initialize isolated worktree: %v\n%s", err, out)
	}
	opts := wsconfig.Options{CacheHome: cache, ConfigHome: home}
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	projectPath, err := wsconfig.Path(wsconfig.Options{CacheHome: cache, ConfigHome: home, ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, raw string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(globalPath, `{"schema_version":1,"overrides":{"workflow.lang":"English","workflow.profile.codex":"orchestrate","agent.tier_routing_expose":"on","agent.tier_routing_guidance":"global guidance","dashboard.voice_openrouter_shared_key":"NEVER_EXPORT_SECRET","preference.keep":"unchanged"},"agents":{"tiers":{"small":{"backend":"werk","provider":"local/missing","model":"raw-legacy"}},"model_aliases":{"large":{"werk":{"backend":"werk","provider":"local/missing","model":"raw-alias"}}}},"structured_overrides":{"agent.tier_routing":{"nodes":{"review":{"*":"codex.*","large":"portable:large"},"portable":{"*":"claude.*"},"global-only":{"*":"claude.*"}}}},"future":{"preserved":true}}`)
	write(projectPath, `{"schema_version":1,"overrides":{"workflow.lang":"Korean","workflow.profile.codex":"direct","preference.keep":"unchanged"},"structured_overrides":{"agent.tier_routing":{"bare":{"large":"codex.large"},"nodes":{"review":{"*":"claude.*"},"project-only":{"*":"codex.*","large":"review:large"}}}}}`)
	record := func(scope wsconfig.Scope, key, raw string, selectors map[string]string) wsconfigservice.TransferRecord {
		r := wsconfigservice.TransferRecord{Scope: scope, Key: key, Selectors: selectors, Value: json.RawMessage(raw)}
		r.ID = wsconfigservice.TransferRecordID(r)
		return r
	}
	bundle := func(name string, records ...wsconfigservice.TransferRecord) {
		t.Helper()
		raw, err := wsconfigservice.EncodeTransferBundle(wsconfigservice.TransferBundle{Records: records})
		if err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(fixtures, name+".zip"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bundle("policy",
		record(wsconfig.ScopeGlobal, "unknown.key", `"NEVER_UNKNOWN_SECRET"`, nil),
		record(wsconfig.ScopeGlobal, "agent.werk_endpoints", `"NEVER_ENDPOINT_SECRET"`, nil),
		record(wsconfig.ScopeGlobal, "workflow.profile", `"/Users/private/NEVER_UNSAFE_SECRET"`, map[string]string{"harness": "codex"}),
		record(wsconfig.ScopeGlobal, "agent.tier_aliases", `"portable=codex.large"`, nil),
		record(wsconfig.ScopeGlobal, "agent.tier_routing", `{"nodes":{"portable":{"*":"portable-bundle"}},"bundles":{"portable-bundle":{"harness":"codex","model":"portable-model"}}}`, nil),
		record(wsconfig.ScopeGlobal, "agents.tier", `{"backend":"werk","provider":"local/missing","model":"raw-legacy"}`, map[string]string{"tier": "small"}),
		record(wsconfig.ScopeGlobal, "agents.model_aliases", `{"backend":"werk","provider":"local/missing","model":"raw-alias"}`, map[string]string{"tier": "large", "harness": "werk"}),
		record(wsconfig.ScopeGlobal, "workflow.lang", `"<img src=x onerror=window.transferInjected=true>"`, nil),
		record(wsconfig.ScopeGlobal, "preference.keep", `"unchanged"`, nil),
	)
	bundle("missing-reference", record(wsconfig.ScopeGlobal, "agent.tier_routing", `{"nodes":{"portable":{"*":"absent:small"}}}`, nil))
	bundle("empty")
	callerSupported := false
	relative := `{"nodes":{"review":{"*":"codex.*","large":"portable:large"},"portable":{"*":"claude.*"}}}`
	caller := `{"nodes":{"review":{"*":"@caller.*","large":"@lead.large"}}}`
	if _, err := wsconfig.ParseTierRouting([]byte(caller)); err == nil {
		callerSupported = true
		relative = caller
	}
	bundle("relative", record(wsconfig.ScopeGlobal, "agent.tier_routing", relative, nil))
	t.Logf("@caller/@lead parser accepted: %v (only these fixtures defer when false)", callerSupported)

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
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	wstestutil.Wait(t, "isolated dashboard index to load", func() (bool, string) {
		loaded := d.Index().Loaded()
		if loaded {
			return true, "loaded"
		}
		return false, "still loading"
	})
	if !d.Index().Loaded() {
		t.Fatal("isolated dashboard index did not load")
	}
	wsID := wsdashboard.RailWorkspace{Path: root}.SettingsID()
	wtID := wsdashboard.RailWorktree{Path: root}.SettingsID()
	login, err := d.LoginLink("/settings?worktree=" + wtID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/settings-transfer.browser.cjs", login, shots, fixtures, globalPath, projectPath, relative, wsID, wtID)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("settings transfer UI in Chromium: %v", err)
	}
	// Decode the browser's actual download with the production codec too.
	raw, err := os.ReadFile(filepath.Join(fixtures, "roundtrip.zip"))
	if err != nil {
		t.Fatal(err)
	}
	downloaded, err := wsconfigservice.DecodeTransferBundle(raw)
	if err != nil || len(downloaded.Records) != 5 {
		t.Fatalf("browser ZIP roundtrip: records=%d err=%v", len(downloaded.Records), err)
	}
	for _, r := range downloaded.Records {
		if r.Scope != wsconfig.ScopeGlobal || r.Key == "dashboard.voice_openrouter_shared_key" {
			t.Fatalf("download included unselected record: %+v", r)
		}
	}
}
