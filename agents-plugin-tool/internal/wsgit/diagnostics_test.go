package wsgit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIndexLockDiagnosticWorktree(t *testing.T) {
	ctx := context.Background()
	r := ExecRunner{}
	root := t.TempDir()
	for _, args := range [][]string{{"init"}, {"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "init"}} {
		if _, err := r.RunGit(ctx, root, args...); err != nil {
			t.Fatal(err)
		}
	}
	wt := filepath.Join(t.TempDir(), "worktree")
	if _, err := r.RunGit(ctx, root, "worktree", "add", "-b", "diagnostic", wt); err != nil {
		t.Fatal(err)
	}
	out, err := r.RunGit(ctx, wt, "rev-parse", "--git-path", "index.lock")
	if err != nil {
		t.Fatal(err)
	}
	lock := strings.TrimSpace(string(out))
	if !filepath.IsAbs(lock) {
		lock = filepath.Join(wt, lock)
	}
	if err := os.WriteFile(lock, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "new.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = (Client{Runner: r}).Commit(ctx, wt, CommitOptions{Paths: []string{"new.txt"}, Title: "test", AIContext: []string{"test"}, ExpectedBranch: "diagnostic"})
	if err == nil {
		t.Fatal("commit ignored lock")
	}
	for _, want := range []string{lock, "age=2h", "Verify no live Git process", "only if stale"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q: %v", want, err)
		}
	}
	data, err := os.ReadFile(lock)
	if err != nil || string(data) != "retained" {
		t.Fatalf("lock changed: %q %v", data, err)
	}
	cause := errors.New("unrelated")
	if diagnoseIndexLock(ctx, r, wt, cause) != cause {
		t.Fatal("changed unrelated error")
	}
}
func TestLockHolderDiagnosticStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	WriteLockHolderMeta(path, LockHolderMeta{PID: os.Getpid(), AcquiredAt: time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)})
	got := FormatLockHolderMeta(path)
	for _, want := range []string{"pid_status=alive", "held_for=1h", "best-effort"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q: %s", want, got)
		}
	}
	WriteLockHolderMeta(path, LockHolderMeta{PID: os.Getpid(), AcquiredAt: "invalid"})
	if got := FormatLockHolderMeta(path); strings.Contains(got, "held_for=") {
		t.Fatal(got)
	}
	if got := lockPIDStatus(0); got != "unknown" {
		t.Fatal(fmt.Sprint(got))
	}
}
