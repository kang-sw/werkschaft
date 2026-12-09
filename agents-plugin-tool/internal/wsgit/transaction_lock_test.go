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

	"github.com/kang-sw/devenv/internal/wsstate"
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

func TestGitTransactionMetadata(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	path := filepath.Join(root, ".git", "ws-repo-git-tx.lock")
	before := wsstate.FileIOCounters()
	unlock, err := LockGitTransaction(context.Background(), ExecRunner{}, root)
	if err != nil {
		t.Fatal(err)
	}
	held, err := os.Stat(path)
	if err != nil || held.Size() != 0 {
		t.Fatalf("lock file: %v", err)
	}
	unlock()
	unlock()
	after := wsstate.FileIOCounters()
	for _, kind := range []string{"create_temp", "atomic_replace", "read_file", "remove"} {
		delta := after["file_io_"+kind] - before["file_io_"+kind]
		t.Logf("acquire+release %s=%d", kind, delta)
		if delta != 1 {
			t.Fatalf("%s=%d", kind, delta)
		}
	}
	current, err := os.Stat(path)
	if err != nil || !os.SameFile(held, current) || current.Size() != 0 {
		t.Fatalf("lock inode changed: %v", err)
	}
	for _, custom := range []bool{false, true} {
		var release func()
		if custom {
			release, err = LockGitTransactionWithMeta(context.Background(), ExecRunner{}, root, LockHolderMeta{Operation: "custom", SessionKey: "session", Worktree: "some path", Branch: "topic"})
		} else {
			release, err = LockGitTransaction(context.Background(), ExecRunner{}, root)
		}
		if err != nil {
			t.Fatal(err)
		}
		meta, ok := ReadLockHolderMeta(path)
		if !ok || meta.PID != os.Getpid() || meta.Token == "" || meta.AcquiredAt == "" {
			t.Fatalf("metadata: %+v", meta)
		}
		if _, err := time.Parse(time.RFC3339, meta.AcquiredAt); err != nil {
			t.Fatal(err)
		}
		if custom {
			if meta.Operation != "custom" || meta.SessionKey != "session" || meta.Worktree != "some path" || meta.Branch != "topic" {
				t.Fatalf("custom: %+v", meta)
			}
		} else if meta.Operation != "git.transaction" || meta.Worktree != root {
			t.Fatalf("default: %+v", meta)
		}
		ClearLockHolderMeta(path, "other-token")
		if _, ok := ReadLockHolderMeta(path); !ok {
			t.Fatal("mismatch cleared holder")
		}
		before = wsstate.FileIOCounters()
		_, err = lockGitTransaction(context.Background(), ExecRunner{}, root, time.Second)
		after = wsstate.FileIOCounters()
		t.Logf("timeout read_file=%d", after["file_io_read_file"]-before["file_io_read_file"])
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "last_observed_holder") || after["file_io_read_file"]-before["file_io_read_file"] != 1 {
			t.Fatalf("timeout: %v", err)
		}
		release()
		if _, ok := ReadLockHolderMeta(path); ok {
			t.Fatal("metadata survived unlock")
		}
	}
	for _, payload := range []string{"{", "{}"} {
		if err := os.WriteFile(LockMetaPath(path), []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
		if FormatLockHolderMeta(path) != "" {
			t.Fatal("corrupt metadata formatted")
		}
	}
}

func TestGitTransactionMetadataBestEffort(t *testing.T) {
	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	commitFile(t, root, "seed")
	path := filepath.Join(root, ".git", "ws-repo-git-tx.lock")
	for _, failure := range []string{"create", "rename", "remove"} {
		t.Run(failure, func(t *testing.T) {
			create, rename, remove := lockMetaCreateTemp, lockMetaRename, lockMetaRemove
			defer func() { lockMetaCreateTemp, lockMetaRename, lockMetaRemove = create, rename, remove }()
			switch failure {
			case "create":
				lockMetaCreateTemp = func(string, string) (*os.File, error) { return nil, os.ErrPermission }
			case "rename":
				lockMetaRename = func(string, string) error { return os.ErrPermission }
			case "remove":
				lockMetaRemove = func(string) error { return os.ErrPermission }
			}
			unlock, err := LockGitTransaction(context.Background(), ExecRunner{}, root)
			if err != nil {
				t.Fatal(err)
			}
			gitIn(t, root, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--allow-empty", "-qm", failure)
			unlock()
			files, err := filepath.Glob(path + ".*.tmp")
			if err != nil || len(files) != 0 {
				t.Fatalf("temporary files: %v %v", files, err)
			}
			next, err := LockGitTransaction(context.Background(), ExecRunner{}, root)
			if err != nil {
				t.Fatal(err)
			}
			next()
		})
	}
}
