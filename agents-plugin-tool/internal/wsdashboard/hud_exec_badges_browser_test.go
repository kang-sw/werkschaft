//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestHUDExecBadgesBrowser verifies the Agent Tree HUD background exec badges
// in Chromium: 24x24 cell parity with agent nodes, the 1-minute threshold
// crossing without a reload or a poll, lead-owned groups leading .hud-roots
// without re-inserting agent nodes, the queued dashed ring, the steps(1)
// cursor blink and its reduced-motion stop, the stacked xN click opening
// #bgpop with every group row highlighted, zero output reads while closed,
// zero list reads from a hidden cached session iframe, and dark/light themes.
func TestHUDExecBadgesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	shots := os.Getenv("WS_HUD_XK_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_HUD_XK_SHOTS must be absolute")
	}
	f := startComposerFixture(t, func(o *DaemonOptions) { o.Config, _ = workflowModeTestBackend(t) })
	now := time.Now().UnixMilli()

	running := func(owner, id, tool, cmd string, age int64) *bgExecBrowserJob {
		return &bgExecBrowserJob{
			Owner: owner, ID: id, Tool: tool, Command: cmd, Cwd: ".",
			State: execjob.HostedRunning, Origin: execjob.OriginAgent, StartedAt: now - age,
		}
	}
	queued := running("childa1", "exec_a1_lock", "exec.locked", "go test ./... -count=1", 75000)
	queued.LockState, queued.EnqueuedAt = "queued", now-70000
	remote := running("granda2", "exec_a2_ssh", "exec.locked", "make check", 100000)
	remote.LockState, remote.LockProfile = "running", "mini"
	jobs := []*bgExecBrowserJob{
		queued,
		remote,
		running("childa1", "exec_a1_young", "exec.shell", "npm run watch", 5000),
	}
	// Young running fillers list above the lead group in #bgpop, so the
	// group rows start below the list's fold until the jump scrolls them in.
	for i := 0; i < 10; i++ {
		jobs = append(jobs, running("granda2", fmt.Sprintf("exec_fill_%02d", i), "exec.shell", "sleep 600", int64(1000+i*500)))
	}
	svc := &bgExecBrowserSvc{
		d:      f.d,
		counts: map[string]int{},
		jobs:   jobs,
		trees: map[string][]ExecTreeNode{
			"livesession": {
				{ID: "livesession", Label: "root-lead", Depth: 0},
				{ID: "childa1", Label: "worker-alpha", Depth: 1, Path: []string{"worker-alpha"}},
				{ID: "granda2", Label: "verify-e2e", Depth: 2, Path: []string{"worker-alpha", "verify-e2e"}},
			},
		},
	}
	f.d.SetExecJobs(svc)

	agent := func(id, parent, label, replyID string, age int64) wslive.Agent {
		ts := time.Now().UnixMilli()
		a := wslive.Agent{
			ID: id, ParentID: parent, Label: label, ReplyID: replyID, Harness: "claude",
			Status: wslive.StatusRunning, Alive: true, ActiveMs: age, StartedAt: ts - age,
		}
		a.Phase, a.TurnStartedAt = wslive.PhaseTool, ts-age
		return a
	}
	writeSnap := func() {
		snap := wslive.Snapshot{
			SchemaVersion: 1,
			ReplyID:       "livesession",
			Adapter:       "pi",
			UpdatedAt:     time.Now().UnixMilli(),
			HeartbeatMs:   30000,
			Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}},
			Agents: []wslive.Agent{
				agent("a1", "", "worker-alpha", "childa1", 90000),
				agent("a2", "a1", "verify-e2e", "granda2", 60000),
			},
			Host: &wslive.Host{BgExecCount: 3, BgExecSelf: 0, BgExecDesc: 3},
		}
		f.d.snapshots.SetLive(f.dir, "livesession", snap)
		f.d.broker.wake(liveDep("livesession"))
	}
	writeSnap()

	ctl := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	ctl.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		svc.mu.Lock()
		cp := map[string]int{}
		for k, v := range svc.counts {
			cp[k] = v
		}
		svc.mu.Unlock()
		reply(w, map[string]any{"counts": cp})
	})
	ctl.HandleFunc("/reset", func(w http.ResponseWriter, r *http.Request) {
		svc.mu.Lock()
		svc.counts = map[string]int{}
		svc.mu.Unlock()
		reply(w, "ok")
	})
	// /add-job adds a running shell job aged AgeMs at the moment of the call,
	// so a near-boundary age does not depend on page-load time.
	ctl.HandleFunc("/add-job", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Owner, ID, Command string
			AgeMs              int64
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		svc.mu.Lock()
		svc.jobs = append(svc.jobs, &bgExecBrowserJob{
			Owner: in.Owner, ID: in.ID, Tool: "exec.shell", Command: in.Command, Cwd: ".",
			State: execjob.HostedRunning, Origin: execjob.OriginAgent, StartedAt: time.Now().UnixMilli() - in.AgeMs,
		})
		svc.mu.Unlock()
		f.d.ExecJobsChanged()
		reply(w, "ok")
	})
	ctl.HandleFunc("/finish", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ ID string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		zero := 0
		svc.mu.Lock()
		for _, j := range svc.jobs {
			if j.ID == in.ID {
				j.State, j.ExitCode, j.EndedAt = execjob.HostedExited, &zero, time.Now().UnixMilli()
			}
		}
		svc.mu.Unlock()
		f.d.ExecJobsChanged()
		reply(w, "ok")
	})
	// /snap re-projects the HUD without an exec revision.
	ctl.HandleFunc("/snap", func(w http.ResponseWriter, r *http.Request) {
		writeSnap()
		reply(w, "ok")
	})
	ctl.HandleFunc("/bump", func(w http.ResponseWriter, r *http.Request) {
		f.d.ExecJobsChanged()
		reply(w, "ok")
	})
	ctlSrv := httptest.NewServer(ctl)
	defer ctlSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	beat := time.NewTicker(3 * time.Second)
	defer beat.Stop()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-beat.C:
				if reg, err := ReadRegistration(f.dir, "livesession"); err == nil {
					reg.HeartbeatAt = stampFor(time.Now())
					_ = WriteRegistration(f.dir, reg)
				}
				writeSnap()
			}
		}
	}()

	cmd := exec.CommandContext(ctx, node, "testdata/hud-exec-badges.browser.cjs", f.base, ctlSrv.URL, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("Chromium HUD exec badges acceptance: %v", err)
	}
}
