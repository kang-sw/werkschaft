package wsstate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParallelWorktreeModeWarmAliasAndInvalidation(t *testing.T) {
	ClearParallelWorktreeModeCache()
	t.Cleanup(ClearParallelWorktreeModeCache)
	now := identityTestWindow(t)
	mgr := NewManager(Options{CacheHome: t.TempDir()})
	repo := canonicalForTest(t, initRepo(t))
	layout, _, _, err := mgr.Ensure(repo)
	if err != nil {
		t.Fatal(err)
	}
	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("initial mode")
	}
	*now = now.Add(time.Hour) // the alias has no TTL, even beyond the identity window
	before := identityTestIO("")
	for range 20 {
		mgr.ParallelWorktreeMode(repo)
	}
	if delta := identityTestIO("") - before; delta != 0 {
		t.Fatalf("warm alias operations=%d", delta)
	}
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatal(err)
	}
	if !mgr.ParallelWorktreeMode(repo) {
		t.Fatal("write did not update alias value")
	}
	if err := os.WriteFile(layout.WorktreeMeta, []byte(`{"parallel_worktree_mode":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mgr.InvalidateParallelWorktreeMode(repo)
	if _, ok := gitIdentities.Load(gitIdentityKey(nil, repo)); ok {
		t.Fatal("invalidation republished identity")
	}
	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("invalidation retained stale true")
	}
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.WorktreeMeta, []byte(`{"parallel_worktree_mode":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if mgr.ParallelWorktreeModeFresh(repo) || mgr.ParallelWorktreeMode(repo) {
		t.Fatal("fresh read retained old alias value")
	}
	other := NewManager(Options{CacheHome: t.TempDir()})
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatal(err)
	}
	if other.ParallelWorktreeMode(repo) {
		t.Fatal("cache-home aliases leaked mode")
	}
}

func TestParallelWorktreeModeAliasOnlyTopLevels(t *testing.T) {
	ClearParallelWorktreeModeCache()
	t.Cleanup(ClearParallelWorktreeModeCache)
	identityTestWindow(t)
	mgr := NewManager(Options{CacheHome: t.TempDir()})
	repo := canonicalForTest(t, initRepo(t))
	sub := filepath.Join(repo, "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := canonicalForTest(t, t.TempDir())
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !mgr.ParallelWorktreeMode(sub) || mgr.ParallelWorktreeMode(plain) {
			t.Fatal("subdirectory or plain result")
		}
	}
	parallelWorktreeCache.mu.RLock()
	count := len(parallelWorktreeCache.paths)
	parallelWorktreeCache.mu.RUnlock()
	if count != 0 {
		t.Fatalf("subdirectory/plain aliases = %d, want 0", count)
	}
	initRepoAt(t, sub)
	if mgr.ParallelWorktreeMode(sub) {
		t.Fatal("subdirectory alias hid a new nested repository")
	}
	initRepoAt(t, plain)
	ForgetPlainRoot(plain) // railgitinit's hook
	if layout, _, _, err := mgr.Resolve(plain); err != nil || layout.Plain {
		t.Fatalf("plain promotion = %+v, %v", layout, err)
	}
}

func TestParallelWorktreeModeRemovedAndReaddedLinkedWorktree(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "external-git", true: "daemon-invalidation"}[explicit], func(t *testing.T) {
			ClearParallelWorktreeModeCache()
			t.Cleanup(ClearParallelWorktreeModeCache)
			now := identityTestWindow(t)
			repo := canonicalForTest(t, initRepo(t))
			linked := filepath.Join(canonicalForTest(t, t.TempDir()), "linked")
			runGit(t, repo, "worktree", "add", "--detach", linked, "HEAD")
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(filepath.Join(linked, ".git"), old, old); err != nil {
				t.Fatal(err)
			}
			mgr := NewManager(Options{CacheHome: t.TempDir()})
			if err := mgr.SetParallelWorktreeMode(linked, true); err != nil {
				t.Fatal(err)
			}
			before, _, _, err := mgr.Resolve(linked)
			if err != nil || !mgr.ParallelWorktreeMode(linked) {
				t.Fatalf("warm: %v", err)
			}
			runGit(t, repo, "worktree", "remove", linked)
			if explicit {
				mgr.InvalidateParallelWorktreeMode(linked)
				if mgr.ParallelWorktreeMode(linked) {
					t.Fatal("removed alias survived")
				}
				if _, _, _, err := mgr.Resolve(linked); err == nil {
					t.Fatal("removed identity survived")
				}
			}
			runGit(t, repo, "worktree", "add", "--detach", linked, "HEAD")
			*now = now.Add(3 * time.Second)
			after, _, _, err := mgr.Resolve(linked)
			if err != nil {
				t.Fatal(err)
			}
			if before.WorktreeMeta != after.WorktreeMeta {
				t.Fatalf("path-derived meta changed: %s -> %s", before.WorktreeMeta, after.WorktreeMeta)
			}
			if !mgr.ParallelWorktreeMode(linked) {
				t.Fatal("same-path re-add lost its persisted mode")
			}
		})
	}
}
