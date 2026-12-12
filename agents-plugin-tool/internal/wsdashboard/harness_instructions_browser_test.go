//go:build browser

package wsdashboard_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type hiBrowserAgents struct {
	tierUIAgents
	mu             sync.RWMutex
	replyID        string
	root           string
	opts           wsconfig.Options
	harness        string
	appliedHarness string
	appliedModelID string
	appliedModelTx string
	currentModel   string
	unknown        bool
	notify         func(replyID, project string)
}

func (a *hiBrowserAgents) Start(notify func(replyID, project string)) {
	a.mu.Lock()
	a.notify = notify
	a.mu.Unlock()
}

func (a *hiBrowserAgents) NotifyChanged() {
	a.mu.RLock()
	fn, id, root := a.notify, a.replyID, a.root
	a.mu.RUnlock()
	if fn != nil {
		fn(id, root)
	}
}

func (a *hiBrowserAgents) SessionMeta(replyID string) (wsdashboard.AgentSessionMeta, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if replyID != a.replyID {
		return wsdashboard.AgentSessionMeta{}, false
	}
	meta := wsdashboard.AgentSessionMeta{
		Hosted:     true,
		HasProcess: true,
		Backend:    a.harness,
		Model:      a.currentModel,
	}
	if a.unknown {
		meta.HarnessInstructions = &wsdashboard.AgentHarnessInstructionsStatus{State: "unknown"}
		return meta, true
	}
	h, err := wsconfig.GlobalHarnessInstructions(a.opts, a.harness)
	if err != nil {
		meta.HarnessInstructions = &wsdashboard.AgentHarnessInstructionsStatus{State: "unknown"}
		return meta, true
	}
	curHarness, curModel := h.Effective(a.currentModel)
	st := &wsdashboard.AgentHarnessInstructionsStatus{State: "current"}
	if strings.TrimSpace(curHarness) != strings.TrimSpace(a.appliedHarness) {
		st.Stale = append(st.Stale, "harness")
	}
	if strings.TrimSpace(curModel) != strings.TrimSpace(a.appliedModelTx) {
		st.Stale = append(st.Stale, "model")
	}
	if a.appliedModelID != a.currentModel {
		st.AppliedModel = a.appliedModelID
	}
	if len(st.Stale) > 0 {
		st.State = "pending"
	}
	meta.HarnessInstructions = st
	return meta, true
}

func TestHarnessInstructionsUIBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run harness instructions Chromium acceptance")
	}
	cache, home := t.TempDir(), t.TempDir()
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", home)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")

	root := filepath.Join(wstestutil.CanonicalTempDir(t), "devenv")
	if out, err := exec.Command("git", "init", "-q", "-b", "develop", root).CombinedOutput(); err != nil {
		t.Fatalf("initialize isolated worktree: %v\n%s", err, out)
	}
	opts := wsconfig.Options{CacheHome: cache, ConfigHome: home}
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
	replyID := wsmailbox.ReplyID(key)
	now := time.Now().UTC().Format(time.RFC3339)
	if err := wsdashboard.WriteRegistration(dir, wsdashboard.Registration{
		ReplyID:      replyID,
		Project:      root,
		Harness:      "codex",
		Hosted:       true,
		GitCommonDir: filepath.Join(root, ".git"),
		RegisteredAt: now,
		HeartbeatAt:  now,
	}); err != nil {
		t.Fatal(err)
	}

	agents := &hiBrowserAgents{
		replyID:        replyID,
		root:           root,
		opts:           opts,
		harness:        "codex",
		appliedHarness: wsconfig.ShippedHarnessInstruction("codex"),
		appliedModelID: "vendor/model-initial",
		appliedModelTx: "",
		currentModel:   "vendor/model-initial",
	}
	backend.HarnessInstructionHarnesses = func() []string { return []string{"codex", "extension-fixture"} }
	backend.HarnessInstructionsChanged = agents.NotifyChanged

	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir:       dir,
		Home:      t.TempDir(),
		Sessions:  source,
		Worktrees: tierUIWorktrees{},
		Config:    backend,
		Agents:    agents,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	wstestutil.Wait(t, "isolated dashboard index to load", func() (bool, string) {
		if d.Index().Loaded() {
			return true, "loaded"
		}
		return false, "still loading"
	})

	// Control endpoint for the Playwright script to simulate live model switch and unknown stamp.
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Action string `json:"action"`
			Model  string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		agents.mu.Lock()
		switch body.Action {
		case "switch_model":
			agents.unknown = false
			agents.currentModel = body.Model
		case "unknown":
			agents.unknown = true
		case "reset_current":
			agents.unknown = false
			h, _ := wsconfig.GlobalHarnessInstructions(opts, agents.harness)
			curH, curM := h.Effective(agents.currentModel)
			agents.appliedHarness = curH
			agents.appliedModelID = agents.currentModel
			agents.appliedModelTx = curM
		default:
			agents.mu.Unlock()
			http.Error(w, "unknown action", http.StatusBadRequest)
			return
		}
		agents.mu.Unlock()
		agents.NotifyChanged()
		w.WriteHeader(http.StatusOK)
	}))
	defer ctrl.Close()

	wtID := wsdashboard.RailWorktree{Path: root}.SettingsID()
	login, err := d.LoginLink("/settings?scope=global&section=prompts&worktree=" + wtID)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/harness-instructions.browser.cjs", login, replyID, ctrl.URL, wtID)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("harness instructions UI in Chromium: %v", err)
	}
}
