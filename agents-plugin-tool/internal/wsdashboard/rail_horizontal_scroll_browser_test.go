//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// railScrollWorktrees is the browser fixture's worktree list: no git runs.
type railScrollWorktrees []RepoWorktree

func (w railScrollWorktrees) ReadWorktrees(Registration) (WorktreePool, error) {
	return WorktreePool{}, nil
}

func (w railScrollWorktrees) ReadRepoWorktrees(string, []Registration) (RepoWorktrees, error) {
	return RepoWorktrees{Worktrees: w}, nil
}

func TestRailHorizontalScrollBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run isolated Chromium acceptance")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" && runtime.GOOS == "darwin" {
		if origHome := os.Getenv("HOME"); origHome != "" {
			cached := filepath.Join(origHome, "Library", "Caches", "ms-playwright")
			if info, err := os.Stat(cached); err == nil && info.IsDir() {
				t.Setenv("PLAYWRIGHT_BROWSERS_PATH", cached)
			}
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	dir := t.TempDir()
	root := t.TempDir()
	repoMain := filepath.Join(root, "workspace-with-an-extremely-long-repository-name-feature-scale")
	repoWT := filepath.Join(root, "worktree-folder-with-an-extremely-long-name-feature-scale")
	plainWS := filepath.Join(root, "plain-workspace-with-an-extremely-long-folder-name-feature-scale")
	wtGitDir := filepath.Join(repoMain, ".git", "worktrees", "wt")
	for _, p := range []string{filepath.Join(repoMain, ".git"), wtGitDir, repoWT, plainWS} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repoMain, ".git", "HEAD"), []byte("ref: refs/heads/develop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "commondir"), []byte("../..\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtGitDir, "gitdir"), []byte(filepath.Join(repoWT, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoWT, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := newPageFake()
	seed := func(id, project, label, harness, phase string, lastTool int64, at time.Time) {
		t.Helper()
		if err := WriteRegistration(dir, Registration{
			ReplyID:      id,
			Project:      project,
			Harness:      harness,
			Hosted:       true,
			RegisteredAt: stampFor(at),
			HeartbeatAt:  stampFor(time.Now()),
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeSessionLabel(SessionDir(dir, id), label); err != nil {
			t.Fatal(err)
		}
		lead := wslive.Lead{Activity: wslive.Activity{Phase: phase}}
		if lastTool > 0 {
			lead.Batches = []wslive.BatchView{{Seq: 1, CallCount: 1, StartedAt: lastTool - 5000, EndedAt: lastTool}}
		}
		snap := &wslive.Snapshot{
			SchemaVersion: 1,
			ReplyID:       id,
			Adapter:       harness,
			UpdatedAt:     time.Now().UnixMilli(),
			HeartbeatMs:   3600000,
			Lead:          lead,
		}
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wslive.SnapshotPath(SessionDir(dir, id)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		src.putPage(id, PageContent{})
		src.set(id, SessionData{HasBoard: true, Fingerprint: at.String(), SnapshotUpdatedAt: at})
	}

	now := time.Now()
	seed("rootlong", repoMain, "root-session-long-label", "claude", wslive.PhasePermission, 0, now.Add(-5*time.Minute))
	seed("parentlong", repoWT, "parent-session-with-an-extremely-long-label-feature-scale", "claude", wslive.PhasePermission, 0, now.Add(-4*time.Minute))
	seed("kidlong", repoWT, "nested-child-session-with-an-extremely-long-label-feature-scale", "pi", wslive.PhasePermission, 0, now.Add(-3*time.Minute))
	seed("archivedlong", repoWT, "archived-session-with-an-extremely-long-label-feature-scale", "codex", wslive.PhasePermission, 0, now.Add(-2*time.Minute))
	seed("shortrow", repoWT, "ok", "claude", wslive.PhasePermission, 0, now.Add(-90*time.Second))
	seed("plainlong", plainWS, "plain-folder-session-with-an-extremely-long-label-feature-scale", "claude", wslive.PhaseTool, now.Add(-30*time.Second).UnixMilli(), now.Add(-1*time.Minute))
	if err := WriteSessionHidden(dir, "archivedlong", true); err != nil {
		t.Fatal(err)
	}

	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
		o.noGitBadge = true
		o.Agents = &sessionRowAgents{}
		o.Worktrees = railScrollWorktrees{
			{Path: repoMain, Branch: "develop"},
			{Path: repoWT, Branch: "impl/develop/extremely-long-worktree-branch-name-feature-scale"},
		}
		o.Support = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"harnesses":[{"harness":"pi","lead":true,"available":true,"models":[],"efforts":["off"]}]}`))
		})
	})

	base := endpointURL(d.Endpoint(), "")
	waitFor(t, "rail scroll fixture indexed", func() bool {
		_, ok := d.Index().Session("parentlong")
		return ok && d.Index().Loaded()
	})
	if status, _, body := postJSON(t, base+railLayoutRoute, base, `{"op":"attach","rid":"kidlong","parent":"parentlong"}`); status != http.StatusOK {
		t.Fatalf("attach fixture child: %d %s", status, body)
	}
	if status, html := get(t, base+"/"); status != http.StatusOK || !strings.Contains(html, `id="rlist"`) {
		t.Fatalf("index page must serve #rlist: status %d", status)
	}

	_, tfScript := textFileAsset()
	expectMissingTextFile := "0"
	if len(tfScript) == 0 {
		expectMissingTextFile = "1"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/rail-horizontal-scroll.browser.cjs", base, expectMissingTextFile).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium rail horizontal scroll acceptance: %v", err)
	}
}
