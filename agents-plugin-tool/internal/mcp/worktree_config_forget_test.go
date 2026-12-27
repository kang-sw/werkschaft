package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// configWatchTracker observes wsconfig directory watchers through the
// process-global probe; its callbacks run synchronously in start/stop.
type configWatchTracker struct {
	mu      sync.Mutex
	live    map[string]int
	started map[string]int
}

func trackConfigWatchers(t *testing.T) *configWatchTracker {
	t.Helper()
	wsconfig.CloseWatchers()
	tr := &configWatchTracker{live: map[string]int{}, started: map[string]int{}}
	restore := wsconfig.SetWatchProbeForTest(
		func(dir string) {
			tr.mu.Lock()
			tr.live[dir]++
			tr.started[dir]++
			tr.mu.Unlock()
		},
		func(dir string) {
			tr.mu.Lock()
			tr.live[dir]--
			tr.mu.Unlock()
		},
	)
	t.Cleanup(restore)
	t.Cleanup(wsconfig.CloseWatchers)
	return tr
}

func beneath(dir, root string) bool {
	return dir == root || strings.HasPrefix(dir, root+string(filepath.Separator))
}

// counts returns (watchers ever started, watchers still live) at or beneath root.
func (tr *configWatchTracker) counts(root string) (started, live int) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for dir, n := range tr.started {
		if beneath(dir, root) {
			started += n
		}
	}
	for dir, n := range tr.live {
		if beneath(dir, root) {
			live += n
		}
	}
	return
}

// warmRepoConfig reads the repo layer of root through the cached resolver path,
// arming a watcher at the nearest existing ancestor of <root>/.ws-workflow.
func warmRepoConfig(t *testing.T, root string) {
	t.Helper()
	r := wsconfig.NewResolver(wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}, nil, nil, nil)
	if _, err := r.Get("", "worktree.forget.probe"); err != nil {
		t.Fatal(err)
	}
}

// overrideRenameAside records the live-watcher count beneath target at the
// first forward rename of target, then delegates to os.Rename.
func overrideRenameAside(t *testing.T, tr *configWatchTracker, target string) (liveAtRename func() int) {
	t.Helper()
	orig := renameWorktreeAside
	var mu sync.Mutex
	recorded := -1
	renameWorktreeAside = func(oldpath, newpath string) error {
		if oldpath == target {
			mu.Lock()
			if recorded < 0 {
				_, recorded = tr.counts(target)
			}
			mu.Unlock()
		}
		return os.Rename(oldpath, newpath)
	}
	t.Cleanup(func() { renameWorktreeAside = orig })
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return recorded
	}
}

func TestWorktreeReleaseForgetsConfigWatchers(t *testing.T) {
	root := profileWorktreeFixture(t)
	ctx := context.Background()
	runner := wsgit.ExecRunner{}
	tr := trackConfigWatchers(t)
	profile := builtinProfile(t, worktreeProfileFull)
	acq, err := provisionWorktree(ctx, runner, nil, root, "develop", "", profile, "")
	if err != nil {
		t.Fatal(err)
	}
	warmRepoConfig(t, acq.Path)
	if started, live := tr.counts(acq.Path); started < 1 || live < 1 {
		t.Fatalf("watchers beneath %s: started=%d live=%d, want >=1 armed", acq.Path, started, live)
	}
	if _, err := releaseWorktree(ctx, runner, nil, acq.Path, "", lookupOf(profile)); err != nil {
		t.Fatal(err)
	}
	if started, live := tr.counts(acq.Path); started < 1 || live != 0 {
		t.Fatalf("after release: started=%d live=%d, want live 0", started, live)
	}
}

func TestWorktreeRemoveForgetsConfigWatchersBeforeRename(t *testing.T) {
	root := profileWorktreeFixture(t)
	ctx := context.Background()
	runner := wsgit.ExecRunner{}
	tr := trackConfigWatchers(t)
	profile := builtinProfile(t, worktreeProfileFull)
	acq, err := provisionWorktree(ctx, runner, nil, root, "develop", "", profile, "")
	if err != nil {
		t.Fatal(err)
	}
	warmRepoConfig(t, acq.Path)
	liveAtRename := overrideRenameAside(t, tr, acq.Path)
	res, err := removeWorktree(ctx, runner, nil, acq.Path, "", testStaleAfter, time.Now(), lookupOf(profile))
	if err != nil || !res.Removed {
		t.Fatalf("remove = %+v, %v", res, err)
	}
	if got := liveAtRename(); got != 0 {
		t.Fatalf("live config watchers beneath target at rename = %d, want 0 (recorded -1 means no rename seen)", got)
	}
	if started, _ := tr.counts(acq.Path); started < 1 {
		t.Fatalf("no config watcher was ever started beneath %s", acq.Path)
	}
}

func TestRemoveOrphanPoolDirectoryForgetsConfigWatchersBeforeRename(t *testing.T) {
	root := profileWorktreeFixture(t)
	tr := trackConfigWatchers(t)
	useTrashBin(t, nil)
	pool := resolvePoolRoot("", root)
	orphan := mkdirForTest(t, filepath.Join(pool, "orphan-watched", "src"))
	orphan = filepath.Dir(orphan)
	warmRepoConfig(t, orphan)
	target := canonicalPath(orphan)
	if started, live := tr.counts(target); started < 1 || live < 1 {
		t.Fatalf("parent-watch fallback armed no watcher beneath %s (started=%d live=%d)", target, started, live)
	}
	liveAtRename := overrideRenameAside(t, tr, target)
	res, err := removeOrphanForTest(t, root, orphan)
	if err != nil || !res.Removed {
		t.Fatalf("remove orphan = %+v, %v", res, err)
	}
	if got := liveAtRename(); got != 0 {
		t.Fatalf("live config watchers beneath orphan at rename = %d, want 0 (recorded -1 means no rename seen)", got)
	}
}
