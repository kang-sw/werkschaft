package wsagent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func orphanFixture(t *testing.T) (*Runner, string, time.Time) {
	t.Helper()
	dir := nativeDiscardTempDir(t)
	return &Runner{opts: Options{Dir: dir}}, filepath.Join(dir, "slots"), time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
}

func orphanFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("evidence"), 0600); err != nil {
		t.Fatal(err)
	}
}

func orphanAge(t *testing.T, root string, at time.Time) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(p, at, at)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func orphanExists(t *testing.T, p string, want bool) {
	t.Helper()
	_, err := os.Lstat(p)
	if want && err != nil {
		t.Fatalf("expected retained %s: %v", p, err)
	}
	if !want && !os.IsNotExist(err) {
		t.Fatalf("expected removed %s: %v", p, err)
	}
}

func TestOrphanNativeArtifactsAllHarnesses(t *testing.T) {
	t.Parallel()
	r, root, now := orphanFixture(t)
	agy := filepath.Join(root, BackendAgy, "slot-a", ".gemini")
	claude := filepath.Join(root, BackendClaude, "slot-a")
	codex := filepath.Join(root, BackendCodex, "slot-a")
	var gone, keep []string
	for _, id := range []string{"orphan", "protected"} {
		paths := []string{
			filepath.Join(agy, "antigravity-cli", "conversations", id+".db"),
			filepath.Join(agy, "antigravity-cli", "conversations", id+".db-wal"),
			filepath.Join(agy, "antigravity-cli", "conversations", id+".db-shm"),
			filepath.Join(agy, "antigravity-cli", "brain", id, "inner", "trace"),
			filepath.Join(agy, "brain", id, "trace"),
			filepath.Join(claude, "projects", "project", id+".jsonl"),
			filepath.Join(claude, "projects", "project", id, "subagents", "trace.jsonl"),
			filepath.Join(claude, "file-history", id, "version"),
			filepath.Join(codex, "sessions", "2026", "rollout-date-"+id+".jsonl"),
		}
		for _, p := range paths {
			orphanFile(t, p)
		}
		if id == "orphan" {
			gone = paths
		} else {
			keep = paths
		}
	}
	// A depth-one project whose name matches a session ID is never a session.
	for _, p := range []string{
		filepath.Join(claude, "projects", "depth1.jsonl"),
		filepath.Join(claude, "projects", "protected", "README"),
		filepath.Join(claude, "projects", "project", "memory", "orphan.jsonl"),
		filepath.Join(claude, "projects", "project", ".hidden", "orphan.jsonl"),
		filepath.Join(claude, "projects", "project", ".hidden.jsonl"),
		filepath.Join(codex, "sessions", "other.txt"),
	} {
		orphanFile(t, p)
		keep = append(keep, p)
	}
	orphanAge(t, root, now.Add(-48*time.Hour))
	protected := map[string]map[string]bool{BackendAgy: {"protected": true}, BackendClaude: {"protected": true}, BackendCodex: {"protected": true}}
	if n := r.sweepOrphanNativeArtifacts(context.Background(), protected, now); n != 3 {
		t.Fatalf("removed groups = %d, want 3", n)
	}
	for _, p := range gone {
		orphanExists(t, p, false)
	}
	for _, p := range keep {
		orphanExists(t, p, true)
	}
	orphanExists(t, filepath.Join(claude, "projects", "project"), true)
	if n := r.sweepOrphanNativeArtifacts(context.Background(), protected, now); n != 0 {
		t.Fatalf("repeat removed %d", n)
	}
}

func TestOrphanNativeGroupMaximumAge(t *testing.T) {
	t.Parallel()
	for _, fresh := range []string{"wal", "agy-inner", "agy-legacy", "claude-inner", "history", "boundary"} {
		t.Run(fresh, func(t *testing.T) {
			r, root, now := orphanFixture(t)
			agy := filepath.Join(root, BackendAgy, "slot-a", ".gemini")
			claude := filepath.Join(root, BackendClaude, "slot-a")
			paths := map[string]string{
				"db":           filepath.Join(agy, "antigravity-cli", "conversations", "s.db"),
				"wal":          filepath.Join(agy, "antigravity-cli", "conversations", "s.db-wal"),
				"agy-inner":    filepath.Join(agy, "antigravity-cli", "brain", "s", "nested", "trace"),
				"agy-legacy":   filepath.Join(agy, "brain", "s", "trace"),
				"jsonl":        filepath.Join(claude, "projects", "project", "s.jsonl"),
				"claude-inner": filepath.Join(claude, "projects", "project", "s", "nested", "trace"),
				"history":      filepath.Join(claude, "file-history", "s", "version"),
			}
			for _, p := range paths {
				orphanFile(t, p)
			}
			orphanAge(t, root, now.Add(-48*time.Hour))
			key := fresh
			at := now
			if fresh == "boundary" {
				key = "wal"
				at = now.Add(-orphanNativeSessionGrace)
			}
			if err := os.Chtimes(paths[key], at, at); err != nil {
				t.Fatal(err)
			}
			r.sweepOrphanNativeArtifacts(context.Background(), nil, now)
			agyProtected := key == "wal" || key == "agy-inner" || key == "agy-legacy"
			for k, p := range paths {
				agyPath := k == "db" || k == "wal" || k == "agy-inner" || k == "agy-legacy"
				orphanExists(t, p, agyPath == agyProtected)
			}
		})
	}
}

func TestOrphanNativeLinksAndUnmanaged(t *testing.T) {
	t.Parallel()
	r, root, now := orphanFixture(t)
	outside := t.TempDir()
	victim := filepath.Join(outside, "sessions", "old.jsonl")
	orphanFile(t, victim)
	slot := filepath.Join(root, BackendCodex, "slot-a")
	orphanFile(t, filepath.Join(slot, "sessions", "safe.jsonl"))
	if err := os.Symlink(outside, filepath.Join(root, BackendCodex, "linked-slot")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(slot, "sessions", "linked-tree")); err != nil {
		t.Fatal(err)
	}
	orphanAge(t, outside, now.Add(-48*time.Hour))
	// Age only real files: never follow test links while setting timestamps.
	old := filepath.Join(slot, "sessions", "safe.jsonl")
	if err := os.Chtimes(old, now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := r.sweepOrphanNativeArtifacts(context.Background(), nil, now); n != 1 {
		t.Fatalf("removed %d", n)
	}
	orphanExists(t, victim, true)
	orphanExists(t, old, false)
	tree := filepath.Join(root, BackendAgy, "slot-a", ".gemini", "brain", "s")
	orphanFile(t, filepath.Join(tree, "trace"))
	if err := os.Symlink(outside, filepath.Join(tree, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := maxTreeModTime(filepath.Join(root, BackendAgy, "slot-a"), tree); ok || err != nil {
		t.Fatalf("linked tree: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := maxTreeModTime(slot, outside); ok {
		t.Fatal("accepted unmanaged tree")
	}
}

func TestOrphanNativeCancellationAndTreeAge(t *testing.T) {
	t.Parallel()
	r, root, now := orphanFixture(t)
	slot := filepath.Join(root, BackendCodex, "slot-a")
	file := filepath.Join(slot, "sessions", "s.jsonl")
	orphanFile(t, file)
	orphanAge(t, root, now.Add(-48*time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n := r.sweepOrphanNativeArtifacts(ctx, nil, now); n != 0 {
		t.Fatalf("cancelled removed %d", n)
	}
	orphanExists(t, file, true)
	if err := os.Chtimes(file, now, now); err != nil {
		t.Fatal(err)
	}
	at, ok, err := maxTreeModTime(slot, filepath.Dir(file))
	if err != nil || !ok || !at.Equal(now) {
		t.Fatalf("max time: %v %v %v", at, ok, err)
	}
	if _, ok, err := maxTreeModTime(slot, filepath.Join(slot, "absent")); ok || err != nil {
		t.Fatalf("absent: %v %v", ok, err)
	}
	if _, ok, err := maxNativeTreeModTime(ctx, slot, filepath.Dir(file)); ok || err != context.Canceled {
		t.Fatalf("cancelled tree: %v %v", ok, err)
	}
}

func TestOrphanNativeCodexAgeAndSuffixProtection(t *testing.T) {
	t.Parallel()
	r, root, now := orphanFixture(t)
	sessions := filepath.Join(root, BackendCodex, "slot-a", "sessions", "2026")
	for _, name := range []string{"id.jsonl", "rollout-date-id.jsonl", "rollout-date-otherid.jsonl", "fresh.jsonl", "boundary.jsonl"} {
		orphanFile(t, filepath.Join(sessions, name))
	}
	orphanAge(t, root, now.Add(-48*time.Hour))
	for name, at := range map[string]time.Time{"fresh.jsonl": now, "boundary.jsonl": now.Add(-orphanNativeSessionGrace)} {
		if err := os.Chtimes(filepath.Join(sessions, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.sweepOrphanNativeArtifacts(context.Background(), map[string]map[string]bool{BackendCodex: {"id": true}}, now); n != 1 {
		t.Fatalf("removed %d", n)
	}
	for _, name := range []string{"id.jsonl", "rollout-date-id.jsonl", "fresh.jsonl", "boundary.jsonl"} {
		orphanExists(t, filepath.Join(sessions, name), true)
	}
	orphanExists(t, filepath.Join(sessions, "rollout-date-otherid.jsonl"), false)
}

func TestOrphanNativeRejectsManagedRootAlias(t *testing.T) {
	t.Parallel()
	r, root, now := orphanFixture(t)
	outside := t.TempDir()
	victim := filepath.Join(outside, BackendCodex, "slot-a", "sessions", "old.jsonl")
	orphanFile(t, victim)
	orphanAge(t, outside, now.Add(-48*time.Hour))
	if err := os.Symlink(outside, root); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if n := r.sweepOrphanNativeArtifacts(context.Background(), nil, now); n != 0 {
		t.Fatalf("aliased root removed %d", n)
	}
	orphanExists(t, victim, true)
}

// Cancel synchronously at the boundary after age validation, before deletion.
// No scheduling or elapsed-time assumption is needed.
type orphanBoundaryContext struct {
	context.Context
	checks int
}

func (c *orphanBoundaryContext) Err() error {
	c.checks++
	if c.checks >= 2 {
		return context.Canceled
	}
	return nil
}

func TestOrphanNativeCancellationBeforeMutation(t *testing.T) {
	t.Parallel()
	_, root, now := orphanFixture(t)
	slot := filepath.Join(root, BackendCodex, "slot-a")
	p := filepath.Join(slot, "sessions", "old.jsonl")
	orphanFile(t, p)
	orphanAge(t, root, now.Add(-48*time.Hour))
	ctx := &orphanBoundaryContext{Context: context.Background()}
	if removeOrphanNativeGroup(ctx, slot, []orphanNativeArtifact{{p, false}}, now.Add(-orphanNativeSessionGrace)) {
		t.Fatal("cancelled group removed")
	}
	orphanExists(t, p, true)
}
