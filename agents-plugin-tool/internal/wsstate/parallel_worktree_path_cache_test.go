package wsstate

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParallelWorktreeModeWarmPathTTLAndInvalidation(t *testing.T) {
	ClearParallelWorktreeModeCache()
	t.Cleanup(ClearParallelWorktreeModeCache)
	now := fixedNow
	mgr := NewManager(Options{CacheHome: t.TempDir(), Now: func() time.Time { return now }})
	repo := initRepo(t)
	if _, _, _, err := mgr.Ensure(repo); err != nil {
		t.Fatal(err)
	}
	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("initial mode")
	}
	before := FileIOCounters()["file_io_stat"]
	for range 20 {
		mgr.ParallelWorktreeMode(repo)
	}
	if delta := FileIOCounters()["file_io_stat"] - before; delta != 0 {
		t.Fatalf("warm stats=%d", delta)
	}
	now = now.Add(parallelWorktreePathTTL)
	// The path clock is injected; expire the independent Git lease too.
	key := gitIdentityKey(mgr.opts.Env, repo)
	cached, ok := gitIdentities.Load(key)
	if !ok {
		t.Fatal("missing Git identity")
	}
	identity := cached.(gitIdentityEntry)
	identity.checkedAt = time.Now().Add(-parallelWorktreePathTTL)
	gitIdentities.Store(key, identity)
	mgr.ParallelWorktreeMode(repo)
	if FileIOCounters()["file_io_stat"] <= before {
		t.Fatal("expired identity was not revalidated")
	}
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatal(err)
	}
	if !mgr.ParallelWorktreeMode(repo) {
		t.Fatal("write did not refresh alias")
	}
	mgr.InvalidateParallelWorktreeMode(repo)
	if !mgr.ParallelWorktreeMode(repo) {
		t.Fatal("invalidation lost persisted mode")
	}
	other := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "other"), Now: func() time.Time { return now }})
	if other.ParallelWorktreeMode(repo) {
		t.Fatal("cache-home aliases leaked mode")
	}
}
