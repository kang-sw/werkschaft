package wsgit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestGitTransactionLockLinkedWorktreesAndCancellation(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	commitFile(t, root, "seed")
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, root, "worktree", "add", "-q", "--detach", linked)
	unlock, err := LockGitTransaction(context.Background(), ExecRunner{}, root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	// A second linked checkout must contend on the same persistent inode.
	_, err = lockGitTransaction(context.Background(), ExecRunner{}, linked, time.Second)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("linked checkout contention: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = LockGitTransaction(ctx, ExecRunner{}, linked)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	unlock()
	next, err := LockGitTransaction(context.Background(), ExecRunner{}, linked)
	if err != nil {
		t.Fatal(err)
	}
	next()
}

func TestGitTransactionLockSerializesWholeCommits(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	commitFile(t, root, "seed")
	runner := ExecRunner{Env: []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}}
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			unlock, err := LockGitTransaction(context.Background(), runner, root)
			if err != nil {
				errs <- err
				return
			}
			defer unlock()
			_, err = (Client{Runner: runner}).Commit(context.Background(), root, CommitOptions{Paths: []string{name}, Title: "test: " + name, AIContext: []string{"serialize staging through commit"}, ExpectedBranch: "main"})
			errs <- err
		}(name)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(errs); close(done) }()
	wstestutil.WaitSignal(t, "all serialized commits complete", done)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := gitIn(t, root, "status", "--porcelain"); got != "" {
		t.Fatalf("dirty: %s", got)
	}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		got := gitIn(t, root, "show", "--format=", "--name-only", ":/test: "+name)
		if got != name {
			t.Fatalf("cross-staged commit %s: %q", name, got)
		}
	}
}

func TestGitTransactionLockHookReentry(t *testing.T) {
	if os.Getenv("WS_GIT_TX_HOOK_HELPER") == "1" {
		_, err := lockGitTransaction(context.Background(), ExecRunner{}, os.Getenv("WS_GIT_TX_ROOT"), time.Second)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "ws-repo-git-tx.lock") {
			t.Fatalf("hook reentry: %v", err)
		}
		return
	}
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	commitFile(t, root, "seed")
	hook := "#!/bin/sh\nexec \"$WS_GIT_TX_TEST_BINARY\" -test.run '^TestGitTransactionLockHookReentry$'\n"
	if err := os.WriteFile(filepath.Join(root, ".git", "hooks", "pre-commit"), []byte(hook), 0755); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runner := ExecRunner{Env: []string{"WS_GIT_TX_HOOK_HELPER=1", "WS_GIT_TX_ROOT=" + root, "WS_GIT_TX_TEST_BINARY=" + binary, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}}
	unlock, err := LockGitTransaction(context.Background(), runner, root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := os.WriteFile(filepath.Join(root, "new"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err = (Client{Runner: runner}).Commit(context.Background(), root, CommitOptions{Paths: []string{"new"}, Title: "test: hook", AIContext: []string{"bounded reentry"}, ExpectedBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, root, "status", "--porcelain"); got != "" {
		t.Fatalf("dirty after hook: %q", got)
	}
}
