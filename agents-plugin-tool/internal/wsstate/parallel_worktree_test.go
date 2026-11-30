package wsstate

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestParallelWorktreeModePersistenceAndUnknownFields(t *testing.T) {
	ClearParallelWorktreeModeCache()
	repo := initRepo(t)
	cache := filepath.Join(t.TempDir(), "cache")
	mgr := NewManager(Options{
		CacheHome: cache,
		Now:       func() time.Time { return fixedNow },
	})

	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("default ParallelWorktreeMode = true, want false")
	}

	layout, _, _, err := mgr.Ensure(repo)
	if err != nil {
		t.Fatalf("Ensure failed: %v", err)
	}

	// Simulate a future binary's unknown field in worktree.json (T0).
	rawBytes, err := os.ReadFile(layout.WorktreeMeta)
	if err != nil {
		t.Fatalf("ReadFile(worktree.json): %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(rawBytes, &obj); err != nil {
		t.Fatalf("Unmarshal(worktree.json): %v", err)
	}
	obj["future_t0_field"] = map[string]any{"nested": "keep-me"}
	patched, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent: %v", err)
	}
	if err := os.WriteFile(layout.WorktreeMeta, append(patched, '\n'), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Enable -> Ensure (beyond lastSeenRefresh) -> Disable -> Ensure must all
	// preserve future_t0_field and track parallel_worktree_mode accurately.
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatalf("SetParallelWorktreeMode(true): %v", err)
	}
	if !mgr.ParallelWorktreeMode(repo) {
		t.Fatal("ParallelWorktreeMode after enable = false, want true")
	}

	laterMgr := NewManager(Options{
		CacheHome: cache,
		Now:       func() time.Time { return fixedNow.Add(10 * time.Minute) },
	})
	_, _, ensuredWT, err := laterMgr.Ensure(repo)
	if err != nil {
		t.Fatalf("Ensure after enable failed: %v", err)
	}
	if !ensuredWT.ParallelWorktreeMode {
		t.Fatal("Ensure wiped ParallelWorktreeMode; want preserved true")
	}

	afterEnableBytes, err := os.ReadFile(layout.WorktreeMeta)
	if err != nil {
		t.Fatalf("ReadFile after Ensure: %v", err)
	}
	var afterEnable map[string]any
	if err := json.Unmarshal(afterEnableBytes, &afterEnable); err != nil {
		t.Fatalf("Unmarshal after Ensure: %v", err)
	}
	if nested, ok := afterEnable["future_t0_field"].(map[string]any); !ok || nested["nested"] != "keep-me" {
		t.Fatalf("unknown T0 field lost across Set/Ensure: %+v", afterEnable["future_t0_field"])
	}
	if afterEnable["parallel_worktree_mode"] != true {
		t.Fatalf("parallel_worktree_mode = %v, want true", afterEnable["parallel_worktree_mode"])
	}

	if err := laterMgr.SetParallelWorktreeMode(repo, false); err != nil {
		t.Fatalf("SetParallelWorktreeMode(false): %v", err)
	}
	if laterMgr.ParallelWorktreeMode(repo) {
		t.Fatal("ParallelWorktreeMode after disable = true, want false")
	}
	afterDisableBytes, err := os.ReadFile(layout.WorktreeMeta)
	if err != nil {
		t.Fatalf("ReadFile after disable: %v", err)
	}
	var afterDisable map[string]any
	if err := json.Unmarshal(afterDisableBytes, &afterDisable); err != nil {
		t.Fatalf("Unmarshal after disable: %v", err)
	}
	if _, exists := afterDisable["parallel_worktree_mode"]; exists {
		t.Fatalf("parallel_worktree_mode present after disable: %v", afterDisable["parallel_worktree_mode"])
	}
	if nested, ok := afterDisable["future_t0_field"].(map[string]any); !ok || nested["nested"] != "keep-me" {
		t.Fatalf("unknown T0 field lost after disable: %+v", afterDisable["future_t0_field"])
	}

	// Plain non-Git folders are ignored/refused.
	plain := t.TempDir()
	if mgr.ParallelWorktreeMode(plain) {
		t.Fatal("plain folder ParallelWorktreeMode = true, want false")
	}
	if err := mgr.SetParallelWorktreeMode(plain, true); !errors.Is(err, ErrNotGitWorktree) {
		t.Fatalf("SetParallelWorktreeMode(plain) = %v, want ErrNotGitWorktree", err)
	}
}

func TestParallelWorktreeModePerWorktreeIsolation(t *testing.T) {
	ClearParallelWorktreeModeCache()
	repo := initRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	cmd := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "topic/isolated", linked)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add failed: %v\n%s", err, out)
	}

	cache := filepath.Join(t.TempDir(), "cache")
	mgr := NewManager(Options{CacheHome: cache})

	if err := mgr.SetParallelWorktreeMode(linked, true); err != nil {
		t.Fatalf("SetParallelWorktreeMode(linked, true): %v", err)
	}
	if !mgr.ParallelWorktreeMode(linked) {
		t.Fatal("linked worktree ParallelWorktreeMode = false, want true")
	}
	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("main worktree ParallelWorktreeMode = true when only linked was enabled")
	}
	// A subdirectory resolves to the linked worktree's own state.
	sub := filepath.Join(linked, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !mgr.ParallelWorktreeMode(sub) {
		t.Fatal("subdirectory inside enabled worktree returned false")
	}
}

func TestParallelWorktreeModeInMemoryCacheAndInvalidation(t *testing.T) {
	ClearParallelWorktreeModeCache()
	repo := initRepo(t)
	cache := filepath.Join(t.TempDir(), "cache")
	mgr := NewManager(Options{
		CacheHome: cache,
		Now:       func() time.Time { return fixedNow },
	})
	layout, _, _, err := mgr.Ensure(repo)
	if err != nil {
		t.Fatal(err)
	}

	// Clear cache populated by Ensure, then warm cache via one ParallelWorktreeMode call.
	ClearParallelWorktreeModeCache()
	beforeWarm := FileIOCounters()["file_io_read_file"]
	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("initial state = true, want false")
	}
	afterWarm := FileIOCounters()["file_io_read_file"]
	if afterWarm <= beforeWarm {
		t.Fatalf("expected initial read to populate cache: before=%d after=%d", beforeWarm, afterWarm)
	}

	// Modify file externally on disk; cached reads should perform zero ReadFile calls
	// and continue serving the cached value until invalidated or refreshed.
	if err := os.WriteFile(layout.WorktreeMeta, []byte(`{"schema_version":1,"parallel_worktree_mode":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeLoop := FileIOCounters()["file_io_read_file"]
	for range 10 {
		if mgr.ParallelWorktreeMode(repo) {
			t.Fatal("cached read bypassed in-memory cache")
		}
	}
	if afterLoop := FileIOCounters()["file_io_read_file"]; afterLoop != beforeLoop {
		t.Fatalf("cached ParallelWorktreeMode performed %d disk reads, want 0", afterLoop-beforeLoop)
	}

	// ParallelWorktreeModeFresh sees external cross-process toggle and updates cache.
	if !mgr.ParallelWorktreeModeFresh(repo) {
		t.Fatal("ParallelWorktreeModeFresh did not observe external update")
	}
	if !mgr.ParallelWorktreeMode(repo) {
		t.Fatal("cache was not updated after ParallelWorktreeModeFresh")
	}

	// Explicit invalidation also drops the cache cleanly.
	if err := os.WriteFile(layout.WorktreeMeta, []byte(`{"schema_version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mgr.InvalidateParallelWorktreeMode(repo)
	if mgr.ParallelWorktreeMode(repo) {
		t.Fatal("InvalidateParallelWorktreeMode left stale true in cache")
	}
}
