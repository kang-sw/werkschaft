package wsdashboard

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRailRenderWarmParallelWorktreeAliasesMakeNoFileIO(t *testing.T) {
	wsstate.EnableGitIdentityWindow()
	wsstate.ClearParallelWorktreeModeCache()
	t.Cleanup(wsstate.ClearParallelWorktreeModeCache)
	base, root := worktreeRepo(t)
	entries := []railWorktreeEntry{{Path: root}}
	for i := range 3 {
		path := filepath.Join(base, fmt.Sprintf("rail-linked-%d", i))
		gitRun(t, root, "worktree", "add", "--detach", path, "HEAD")
		entries = append(entries, railWorktreeEntry{Path: path, Detached: true})
	}
	opts := wsstate.Options{CacheHome: t.TempDir()}
	mgr := wsstate.NewManager(opts)
	if err := mgr.SetParallelWorktreeMode(entries[2].Path, true); err != nil {
		t.Fatal(err)
	}
	repos := map[string]railRepo{root: {Read: true, Entries: entries}}
	stored := []storedWorkspace{{Path: root, Repo: true}}
	render := func() {
		t.Helper()
		view := buildRailViewWith(nil, repos, stored, time.Now(), opts)
		if len(view.Workspaces) != 1 || len(view.Workspaces[0].Worktrees) != len(entries) {
			t.Fatalf("incomplete rail: %+v", view)
		}
		for _, wt := range view.Workspaces[0].Worktrees {
			if wt.ParallelWorktreeMode != (wt.Path == entries[2].Path) {
				t.Fatalf("wrong mode for %s: %v", wt.Path, wt.ParallelWorktreeMode)
			}
		}
	}
	render()
	sum := func() int64 {
		var total int64
		for site, n := range wsstate.FileIOCounters() {
			if strings.HasPrefix(site, "file_io_site:") {
				total += n
			}
		}
		return total
	}
	before := sum()
	for range 10 {
		render()
	}
	if delta := sum() - before; delta != 0 {
		t.Fatalf("warm rail file operations=%d, want 0", delta)
	}
}
