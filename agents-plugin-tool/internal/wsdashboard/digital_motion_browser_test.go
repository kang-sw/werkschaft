//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// The daemon serves production templates, assembled CSS and client scripts.
// Only session/job data is fixed; Chromium builds the HUD using the real client.
func TestDigitalMotionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy Chromium motion acceptance")
	}
	module := os.Getenv("WS_PLAYWRIGHT_MODULE")
	if module == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium motion acceptance")
	}
	module, err := filepath.Abs(module)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_PLAYWRIGHT_MODULE", module)
	// Resolve Chromium before isolating HOME. Never let a temp HOME change the
	// caller's explicitly selected browser cache.
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	shots := os.Getenv("WS_MOTION_SHOTS_DIR")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_MOTION_SHOTS_DIR must be absolute")
	}

	f := startComposerFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.HostedExecJobs = func() map[string]int { return map[string]int{"livesession": 1} }
	})
	// ws-view CSS belongs to its opaque-origin document, not the session
	// stylesheet. Render a real panel so Chromium follows that asset boundary.
	state := &wswhiteboard.State{Seq: 4, Topics: []wswhiteboard.TopicDoc{{Name: "Motion", Entries: []wswhiteboard.Entry{{
		ID: "motion-graph", Kind: wswhiteboard.EntryPanel, PanelID: "motion-graph",
		Text: "<ws:view><v:card title=\"Motion\">Active graph edge</v:card></ws:view>",
	}}}}}
	regions, err := wswhiteboard.RenderRegions(wswhiteboard.BuildView(state, wswhiteboard.ViewInput{Layout: wswhiteboard.LayoutFull}))
	if err != nil {
		t.Fatal(err)
	}
	f.src.setPage("livesession", PageContent{HasBoard: true, Seq: 4, Board: regions})
	now := time.Now()
	agents := []wslive.Agent{
		{ID: "motion-thinking", Harness: "codex", Label: "Thinking", Status: wslive.StatusRunning, Activity: wslive.Activity{Phase: wslive.PhaseThinking}},
		{ID: "motion-tool", ParentID: "motion-thinking", Harness: "codex", Label: "Tool", Status: wslive.StatusRunning, Activity: wslive.Activity{Phase: wslive.PhaseTool}},
		{ID: "motion-holding", ParentID: "motion-thinking", Harness: "codex", Label: "Holding", Status: wslive.StatusDone, Holding: true, Alive: true},
		{ID: "motion-permission", ParentID: "motion-thinking", Harness: "codex", Label: "Permission", Status: wslive.StatusRunning, Activity: wslive.Activity{Permission: &wslive.Permission{ToolName: "exec.shell"}}},
		{ID: "motion-idle", ParentID: "motion-thinking", Harness: "codex", Label: "Idle", Status: wslive.StatusDone, Alive: true},
		{ID: "motion-failed", ParentID: "motion-thinking", Harness: "codex", Label: "Failed", Status: wslive.StatusFailed},
	}
	for i := range agents {
		a := &agents[i]
		a.StartedAt, a.ActiveMs = now.UnixMilli()-60000, 60000
		if a.Status == wslive.StatusRunning {
			a.Alive = true
			a.TurnStartedAt = now.UnixMilli() - 1000
		} else {
			a.EndedAt = now.UnixMilli() - 10000
		}
	}
	f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{
		SchemaVersion: 1, Adapter: "codex", UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}}, Agents: agents,
	})
	f.d.broker.wake(liveDep("livesession"))
	f.d.Index().Refresh()
	wstestutil.Wait(t, "six-state rendered motion tree", func() (bool, string) {
		tree := string(sharedRender(t, f.pageFixture, "livesession").regions[regionTree].HTML)
		for _, state := range []string{"ag-hud-data", "thinking", "tool", "holding", "permission", "idle", "failed"} {
			if !strings.Contains(tree, state) {
				return false, "missing " + state + " in " + tree
			}
		}
		return true, ""
	})
	zero, one := 0, 1
	f.d.SetExecJobs(&motionExecJobs{execJobsFake: &execJobsFake{jobs: map[string][]execjob.HostedSummary{"livesession": {
		{ID: "motion-running", Command: "go test", State: execjob.HostedRunning, Origin: execjob.OriginUser, StartedAt: now.UnixMilli()},
		{ID: "motion-ok", Command: "build ok", State: execjob.HostedExited, ExitCode: &zero, Origin: execjob.OriginUser, StartedAt: now.UnixMilli(), EndedAt: now.UnixMilli()},
		{ID: "motion-failed", Command: "build failed", State: execjob.HostedExited, ExitCode: &one, Origin: execjob.OriginUser, StartedAt: now.UnixMilli(), EndedAt: now.UnixMilli()},
	}}}})

	mockup, err := filepath.Abs("../../../ai-docs/assets/mockups/261205/digital-spinner-restyle")
	if err != nil {
		t.Fatal(err)
	}
	ref := httptest.NewServer(http.FileServer(http.Dir(mockup)))
	defer ref.Close()
	// Real elapsed measurement is opt-in via WS_PLAYWRIGHT_MODULE, as with the
	// existing browser acceptance suites. The child bounds its two 10s traces.
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/digital-motion.browser.cjs")
	cmd.Env = append(os.Environ(), "MOTION_BASE="+f.base, "MOTION_TOKEN="+f.d.Endpoint().Token, "MOTION_REFERENCE="+ref.URL, "WS_MOTION_SHOTS_DIR="+shots)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		t.Fatalf("digital motion Chromium acceptance: %v", err)
	}
}

// Each newly loaded theme gets a freshly completed success job. A completion
// captured before the dark trace would otherwise expire from the real HUD's
// visibility window before the light page loads.
type motionExecJobs struct{ *execJobsFake }

func (f *motionExecJobs) Jobs(owner string) []execjob.HostedSummary {
	jobs := f.execJobsFake.Jobs(owner)
	for i := range jobs {
		if jobs[i].ID == "motion-ok" {
			jobs[i].EndedAt = time.Now().UnixMilli()
		}
	}
	return jobs
}
