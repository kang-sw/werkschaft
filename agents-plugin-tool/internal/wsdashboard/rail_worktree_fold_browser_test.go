package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// TestRailWorktreeFoldBrowser verifies in headless Chromium the Option D+B
// worktree gutter fold toggle and collapsed status roll-up:
//   - zero horizontal shift of the branch icon across idle, hover, and fold;
//   - toggle opacity transitions (0 idle, 0.82 hover/focus, 1 collapsed);
//   - toggle click collapses without navigating or starting a row drag;
//   - fold state persists across reload and survives SSE rail-rows swaps;
//   - roll-up count, attention dot, working dot, subagent badge, and wtcur bar;
//   - hover hides the roll-up and reveals controls without overlap;
//   - conversation reveal expands a collapsed worktree.
//
// When WS_RAIL_FOLD_CAPTURES is set to an absolute directory, writes small PNG
// screenshots of the rail states there.
func TestRailWorktreeFoldBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	captures := os.Getenv("WS_RAIL_FOLD_CAPTURES")
	if captures != "" && !filepath.IsAbs(captures) {
		t.Fatal("WS_RAIL_FOLD_CAPTURES must be absolute")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	base, root := worktreeRepo(t)
	linkedAlpha := filepath.Join(base, "feat-alpha")
	linkedWork := filepath.Join(base, "feat-work")
	linkedEmpty := filepath.Join(base, "chore-empty")
	gitRun(t, root, "worktree", "add", "-q", "-b", "feat/alpha", linkedAlpha)
	gitRun(t, root, "worktree", "add", "-q", "-b", "feat/work", linkedWork)
	gitRun(t, root, "worktree", "add", "-q", "-b", "chore/empty", linkedEmpty)

	dir := filepath.Join(t.TempDir(), "dashboard")
	src := newPageFake()
	now := time.Now()

	register(t, dir, "rootsess", root, now)
	register(t, dir, "attnsess", linkedAlpha, now)
	register(t, dir, "idlesess", linkedAlpha, now)
	register(t, dir, "worksess", linkedWork, now)

	_ = writeSessionLabel(SessionDir(dir, "rootsess"), "root-lead")
	_ = writeSessionLabel(SessionDir(dir, "attnsess"), "attn-lead")
	_ = writeSessionLabel(SessionDir(dir, "idlesess"), "idle-lead")
	_ = writeSessionLabel(SessionDir(dir, "worksess"), "work-lead")

	for _, id := range []string{"rootsess", "attnsess", "idlesess", "worksess"} {
		src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "board "+id)})
	}
	src.set("attnsess", SessionData{HasBoard: true, CountPolicy: 1, CountUnheldAcks: 2, Fingerprint: "attn-1", SnapshotUpdatedAt: now})
	src.set("worksess", SessionData{HasBoard: true, Fingerprint: "work-1", SnapshotUpdatedAt: now})

	writeSnapshot(t, dir, "rootsess", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	writeSnapshot(t, dir, "attnsess", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, TurnStartedAt: now.UnixMilli()},
		Agents: []wslive.Agent{
			{ID: "sub-one", Status: wslive.StatusRunning, StartedAt: now.UnixMilli()},
			{ID: "sub-two", Status: wslive.StatusRunning, StartedAt: now.UnixMilli()},
		},
		Repo: &wslive.Repo{Modified: 2, Untracked: 1, Branch: "feat/alpha"},
	})
	writeSnapshot(t, dir, "idlesess", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
	})
	writeSnapshot(t, dir, "worksess", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   30000,
		Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseThinking}, TurnStartedAt: now.UnixMilli()},
	})

	d := startIndexedDaemon(t, dir, src, time.Hour, withWorkspaces(t), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Worktrees = gitWorktreeSource{}
		o.Agents = &convUIFakeAgents{}
		o.Tracker = &fakeTracker{}
		o.noGitBadge = true
	})
	if _, err := d.workspaces.add(root, false); err != nil {
		t.Fatal(err)
	}
	for _, wt := range [][2]string{
		{linkedAlpha, "feat/alpha"},
		{linkedWork, "feat/work"},
		{linkedEmpty, "chore/empty"},
	} {
		if err := d.recordUserWorktree(root, wt[0], wt[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := wsstate.NewManager(d.stateOptions()).SetParallelWorktreeMode(linkedAlpha, true); err != nil {
		t.Fatal(err)
	}
	d.Index().Refresh()
	waitFor(t, "worktree fold fixture sessions indexed", func() bool {
		_, r := d.Index().Session("rootsess")
		_, a := d.Index().Session("attnsess")
		_, i := d.Index().Session("idlesess")
		_, w := d.Index().Session("worksess")
		return d.Index().Loaded() && r && a && i && w
	})
	rel := d.rail.watch()
	defer rel()
	waitFor(t, "worktree list read for root repo", func() bool {
		view := d.railView(d.pages())
		for _, ws := range view.Workspaces {
			if samePath(ws.Path, root) {
				return len(ws.AdmittedWorktrees()) == 4
			}
		}
		return false
	})

	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/swap":
			ts := time.Now()
			writeSnapshot(t, dir, "attnsess", &wslive.Snapshot{
				SchemaVersion: 1,
				Adapter:       "pi",
				UpdatedAt:     ts.UnixMilli(),
				HeartbeatMs:   30000,
				Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, TurnStartedAt: ts.UnixMilli()},
				Agents: []wslive.Agent{
					{ID: "sub-one", Status: wslive.StatusRunning, StartedAt: ts.UnixMilli()},
					{ID: "sub-two", Status: wslive.StatusRunning, StartedAt: ts.UnixMilli()},
				},
				Repo: &wslive.Repo{Modified: 3, Untracked: 1, Branch: "feat/alpha"},
			})
			src.set("attnsess", SessionData{HasBoard: true, CountPolicy: 1, CountUnheldAcks: 2, Fingerprint: "attn-swap-" + ts.String(), SnapshotUpdatedAt: ts})
			d.Index().Refresh()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"changes": 4})
		case "/reveal":
			var ev ConvReveal
			if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			ok := d.PublishConvReveal(ev)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": ok})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctrl.Close()

	baseURL := endpointURL(d.Endpoint(), "")
	cfg, _ := json.Marshal(map[string]string{
		"base":      baseURL,
		"ctrl":      ctrl.URL,
		"captures":  captures,
		"rootPath":  root,
		"alphaPath": linkedAlpha,
		"workPath":  linkedWork,
		"emptyPath": linkedEmpty,
		"rootSess":  "rootsess",
		"attnSess":  "attnsess",
		"workSess":  "worksess",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/rail-worktree-fold.browser.cjs", string(cfg))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium worktree fold acceptance: %v", err)
	}
}
