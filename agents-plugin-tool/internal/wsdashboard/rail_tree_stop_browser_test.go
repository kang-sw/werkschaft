//go:build browser

package wsdashboard

import (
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

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type treeStopWorktrees []RepoWorktree

func (w treeStopWorktrees) ReadWorktrees(Registration) (WorktreePool, error) {
	return WorktreePool{}, nil
}
func (w treeStopWorktrees) ReadRepoWorktrees(string, []Registration) (RepoWorktrees, error) {
	return RepoWorktrees{Worktrees: w}, nil
}

type treeStopAgents struct {
	mu     sync.Mutex
	metas  map[string]AgentSessionMeta
	notify func(string, string)
}

func (a *treeStopAgents) SessionMeta(id string) (AgentSessionMeta, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	meta, ok := a.metas[id]
	return meta, ok
}

func (a *treeStopAgents) setLiveTree(id string, on bool) {
	a.mu.Lock()
	meta := a.metas[id]
	meta.HasLiveTree = on
	a.metas[id] = meta
	a.mu.Unlock()
}

func (a *treeStopAgents) Start(notify func(string, string)) {
	a.mu.Lock()
	a.notify = notify
	a.mu.Unlock()
}
func (*treeStopAgents) InboxChanged(string) {}
func (*treeStopAgents) Close()              {}

func (a *treeStopAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, AgentRoutePrefix+"/")
		id, action, _ := strings.Cut(rest, "/")
		if !ValidReplyID(id) {
			http.NotFound(w, r)
			return
		}
		meta, _ := a.SessionMeta(id)
		if r.Method == http.MethodGet && action == "" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": id, "lead": true, "backend": "pi", "status": "running",
				"can_control": true, "process": meta.HasProcess, "safe_stop": meta.SafeStop,
				"has_live_tree": meta.HasLiveTree, "hidden": false, "model": "pi-5",
			})
			return
		}
		if r.Method == http.MethodPost && action == "stop" {
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			resp := map[string]any{"id": id, "can_control": true, "process": false, "safe_stop": false}
			if tree, _ := req["tree"].(bool); tree {
				resp["tree_stopped"] = true
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.NotFound(w, r)
	})
}

func TestRailTreeStopBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_RAIL_CAPTURE_DIR")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_RAIL_CAPTURE_DIR must be an absolute directory")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	dir, project := t.TempDir(), filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		id, label string
		meta      AgentSessionMeta
	}{
		{"saferow", "안전한 세션", AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: true}},
		{"treerow", "트리 세션", AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: true, HasLiveTree: true}},
		{"execrow", "실행 작업 세션", AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: true}},
		{"unsaferow", "바쁜 세션", AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: false}},
	}
	agents := &treeStopAgents{metas: map[string]AgentSessionMeta{}}
	src := newPageFake()
	now := time.Now()
	for i, row := range rows {
		if err := WriteRegistration(dir, Registration{
			ReplyID: row.id, Project: project, Harness: "pi", Hosted: true,
			RegisteredAt: stampFor(now.Add(-time.Duration(i+1) * time.Minute)),
			HeartbeatAt:  stampFor(now),
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeSessionLabel(SessionDir(dir, row.id), row.label); err != nil {
			t.Fatal(err)
		}
		writeSnapshot(t, dir, row.id, &wslive.Snapshot{
			SchemaVersion: 1, ReplyID: row.id, Adapter: "pi",
			UpdatedAt: now.UnixMilli(), HeartbeatMs: 3600000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		})
		src.putPage(row.id, PageContent{})
		src.set(row.id, SessionData{Fingerprint: row.id, SnapshotUpdatedAt: now})
		agents.metas[row.id] = row.meta
	}
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		// Hosted fixture rows carry stub registration metadata only (no wsmeta
		// record), so seed the committed 0.56 floor through the production floor
		// writer: the daemon starts as a post-cutover compatible restart instead
		// of a first-crossing candidate the fail-closed holder-cutover preflight
		// would refuse.
		if err := updateMinorFloor(o.Dir, "0.56.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
		o.noGitBadge = true
		o.Agents = agents
		o.Worktrees = treeStopWorktrees{{Path: project, Branch: "develop"}}
		o.HostedExecJobs = func() map[string]int { return map[string]int{"execrow": 1} }
		o.HostedAgentExecJobs = func() map[string]int { return map[string]int{"execrow": 1} }
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"harnesses":[{"harness":"pi","lead":true,"available":true,"models":[],"efforts":["off"]}]}`))
		})
	})
	base := endpointURL(d.Endpoint(), "")
	wstestutil.Wait(t, "tree-stop fixture indexed", func() (bool, string) {
		_, ok := d.Index().Session("saferow")
		if !ok || !d.Index().Loaded() {
			return false, "index loading"
		}
		return true, ""
	})
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("saferow_live_tree") {
		case "1":
			agents.setLiveTree("saferow", true)
		case "0":
			agents.setLiveTree("saferow", false)
		default:
			http.Error(w, "bad control", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer control.Close()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/rail-tree-stop.browser.cjs", base, control.URL, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium tree-stop acceptance: %v", err)
	}
}
