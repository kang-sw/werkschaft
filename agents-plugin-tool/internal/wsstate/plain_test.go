package wsstate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// plainFolder is a fresh directory outside any Git repository.
func plainFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := PlainRoot(nil, dir); err != nil {
		t.Skipf("temp dir is not a plain folder on this machine (inside a repository?): %v", err)
	}
	return dir
}

func TestPlainFolderResolvesToItsCanonicalPathHash(t *testing.T) {
	dir := plainFolder(t)
	cache := filepath.Join(t.TempDir(), "cache")
	manager := NewManager(Options{CacheHome: cache, Now: func() time.Time { return fixedNow }})

	layout, project, worktree, err := manager.Ensure(dir)
	if err != nil {
		t.Fatalf("Ensure(plain folder) = %v", err)
	}
	canon := canonicalForTest(t, dir)
	want := wantKey(canon)
	if !layout.Plain {
		t.Fatal("Ensure(plain folder) did not report plain mode")
	}
	if layout.ProjectKey != want || layout.WorktreeKey != want || project.ProjectKey != want || worktree.WorktreeKey != want {
		t.Fatalf("plain keys = %q/%q, want main-checkout shape %q", layout.ProjectKey, layout.WorktreeKey, want)
	}
	if layout.WorktreeDir != layout.ProjectDir || layout.SharedDir != filepath.Join(layout.ProjectDir, "shared") {
		t.Fatalf("plain layout is not main-checkout shaped: %+v", layout)
	}
	if project.RootPath != canon || worktree.RootPath != canon || worktree.WorktreePath != canon || project.RepoBasename != "notes" {
		t.Fatalf("plain metadata = %+v %+v, want root %q", project, worktree, canon)
	}
	var stored ProjectMetadata
	readJSON(t, layout.ProjectMeta, &stored)
	if stored != project {
		t.Fatalf("stored project.json = %+v, want %+v (no extra field)", stored, project)
	}
	var fields map[string]any
	readJSON(t, layout.WorktreeMeta, &fields)
	for name := range fields {
		if strings.Contains(strings.ToLower(name), "plain") || strings.Contains(name, "mode") {
			t.Fatalf("worktree.json persists a plain marker %q: %v", name, fields)
		}
	}

	// A symlink to the folder resolves to the same identity.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	linked, _, _, err := manager.Resolve(link)
	if err != nil {
		t.Fatalf("Resolve(symlink to plain folder) = %v", err)
	}
	if linked.ProjectKey != want || !linked.Plain {
		t.Fatalf("symlinked plain key = %q plain=%v, want %q", linked.ProjectKey, linked.Plain, want)
	}
}

// TestPlainFolderCaseVariantsShareAKeyOnWindows pins (1896): Windows case
// normalization comes from EvalSymlinks' on-disk spelling, not a separate
// fold, so a differently cased path yields the same key.
func TestPlainFolderCaseVariantsShareAKeyOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("EvalSymlinks returns the on-disk spelling only on Windows")
	}
	dir := plainFolder(t)
	manager := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Now: func() time.Time { return fixedNow }})
	a, _, _, err := manager.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, _, _, err := manager.Resolve(strings.ToUpper(dir))
	if err != nil {
		t.Fatal(err)
	}
	if a.ProjectKey != b.ProjectKey {
		t.Fatalf("case variants resolve to %q and %q", a.ProjectKey, b.ProjectKey)
	}
}

func TestPlainFolderPromotionKeepsTheSameKeys(t *testing.T) {
	dir := plainFolder(t)
	cache := filepath.Join(t.TempDir(), "cache")
	manager := NewManager(Options{CacheHome: cache, Now: func() time.Time { return fixedNow }})
	plainLayout, plainProject, plainWorktree, err := manager.Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(plainLayout.SharedDir, "notes.json")
	if err := os.WriteFile(marker, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runGit(t, dir, "init")
	ForgetPlainRoot(dir)

	gitLayout, gitProject, gitWorktree, err := manager.Ensure(dir)
	if err != nil {
		t.Fatalf("Ensure after git init = %v", err)
	}
	if gitLayout.Plain {
		t.Fatal("Ensure after git init still reports plain mode")
	}
	if gitLayout.ProjectKey != plainLayout.ProjectKey || gitLayout.WorktreeKey != plainLayout.WorktreeKey {
		t.Fatalf("keys changed on promotion: plain %q/%q, git %q/%q", plainLayout.ProjectKey, plainLayout.WorktreeKey, gitLayout.ProjectKey, gitLayout.WorktreeKey)
	}
	if gitProject != plainProject || gitWorktree != plainWorktree {
		t.Fatalf("metadata changed on promotion:\nplain %+v %+v\ngit   %+v %+v", plainProject, plainWorktree, gitProject, gitWorktree)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("plain-era state not inherited by the Git key: %v", err)
	}
}

func TestPlainIdentityIsRememberedAndRevalidated(t *testing.T) {
	dir := plainFolder(t)
	cache := filepath.Join(t.TempDir(), "cache")
	now := time.Now()
	plainNow = func() time.Time { return now }
	t.Cleanup(func() { plainNow = time.Now })

	withGit := NewManager(Options{CacheHome: cache, Now: func() time.Time { return fixedNow }})
	noGit := NewManager(Options{CacheHome: cache, Now: func() time.Time { return fixedNow }, Env: gitEnvWithoutGit(t)})
	ForgetPlainRoot(dir)
	want, _, _, err := withGit.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}

	// No git on PATH: only the remembered plain answer can answer.
	got, _, _, err := noGit.Resolve(dir)
	if err != nil {
		t.Fatalf("Resolve without git did not use the remembered plain answer: %v", err)
	}
	if got.ProjectKey != want.ProjectKey || !got.Plain {
		t.Fatalf("remembered plain answer = %+v, want %+v", got, want)
	}

	// Past the TTL Git is asked again.
	now = now.Add(plainIdentityTTL)
	if _, _, _, err := noGit.Resolve(dir); err == nil {
		t.Fatal("Resolve past the TTL answered without running git")
	}
	if _, _, _, err := withGit.Resolve(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := noGit.Resolve(dir); err != nil {
		t.Fatalf("re-probed plain answer not remembered: %v", err)
	}

	// A .git entry created in the folder is seen on the next hit.
	runGit(t, dir, "init")
	if _, _, _, err := noGit.Resolve(dir); err == nil {
		t.Fatal("Resolve after git init answered from the plain cache")
	}
	promoted, _, _, err := withGit.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	if promoted.Plain || promoted.ProjectKey != want.ProjectKey {
		t.Fatalf("promoted resolution = %+v, want Git mode under key %q", promoted, want.ProjectKey)
	}
}

func TestPlainFallbackRefusesEverythingButGitsExplicitNonRepository(t *testing.T) {
	manager := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Now: func() time.Time { return fixedNow }})

	t.Run("missing folder", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")
		if _, _, _, err := manager.Resolve(missing); err == nil {
			t.Fatal("Resolve(missing folder) succeeded")
		}
	})
	t.Run("regular file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := PlainRoot(nil, file); err == nil {
			t.Fatal("PlainRoot(regular file) succeeded")
		}
	})
	t.Run("invalid .git directory git skips", func(t *testing.T) {
		dir := plainFolder(t)
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := manager.Resolve(dir); err == nil {
			t.Fatal("Resolve(folder with an invalid .git directory) succeeded")
		}
	})
	t.Run("gitfile naming a missing gitdir", func(t *testing.T) {
		dir := plainFolder(t)
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+filepath.Join(dir, "gone")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, _, err := manager.Resolve(dir)
		if err == nil {
			t.Fatal("Resolve(folder with a dangling gitfile) succeeded")
		}
		if !strings.Contains(err.Error(), "git rev-parse") {
			t.Fatalf("Resolve error = %v, want the original Git failure", err)
		}
	})
	t.Run("inside a repository", func(t *testing.T) {
		repo := initRepo(t)
		if _, err := PlainRoot(nil, repo); err == nil {
			t.Fatal("PlainRoot(repository) succeeded")
		}
		layout, _, _, err := manager.Resolve(repo)
		if err != nil || layout.Plain {
			t.Fatalf("Resolve(repository) = plain %v, err %v", layout.Plain, err)
		}
	})
	t.Run("missing git binary", func(t *testing.T) {
		dir := plainFolder(t)
		ForgetPlainRoot(dir)
		noGit := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Env: gitEnvWithoutGit(t)})
		if _, _, _, err := noGit.Resolve(dir); err == nil {
			t.Fatal("Resolve without git succeeded")
		}
	})
	t.Run("invalid gitfile format", func(t *testing.T) {
		dir := plainFolder(t)
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("not-a-gitdir\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := manager.Resolve(dir); err == nil {
			t.Fatal("Resolve(invalid gitfile format) succeeded")
		}
	})
	t.Run("bare repository", func(t *testing.T) {
		bare := filepath.Join(t.TempDir(), "bare.git")
		if err := os.MkdirAll(bare, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(t, bare, "init", "--bare")
		if _, _, _, err := manager.Resolve(bare); err == nil {
			t.Fatal("Resolve(bare repository) succeeded")
		}
	})
	t.Run("unsearchable directory", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX non-root chmod permission check")
		}
		dir := plainFolder(t)
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		if _, _, _, err := manager.Resolve(dir); err == nil {
			t.Fatal("Resolve(unsearchable directory) succeeded")
		}
	})
}

func TestPlainFolderResolveInvokesGitAtMostOnceAndUsesCLocale(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX git wrapper fixture")
	}
	dir := filepath.Join(t.TempDir(), "notes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git-invocations.log")
	script := "#!/bin/sh\n" +
		"printf '%s\\t%s\\n' \"${LC_ALL:-}\" \"$*\" >> \"$WS_TEST_GIT_LOG\"\n" +
		"printf 'fatal: not a git repository (or any of the parent directories): .git\\n' >&2\n" +
		"exit 128\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	env := []string{
		"PATH=" + bin,
		"LC_ALL=ko_KR.UTF-8",
		"WS_TEST_GIT_LOG=" + logPath,
	}
	manager := NewManager(Options{
		CacheHome: filepath.Join(t.TempDir(), "cache"),
		Now:       func() time.Time { return fixedNow },
		Env:       env,
	})
	layout, _, _, err := manager.Resolve(dir)
	if err != nil {
		t.Fatalf("Resolve(plain) = %v", err)
	}
	if !layout.Plain {
		t.Fatal("Resolve(plain) did not report plain mode")
	}
	// Warm hit uses plainIdentities without spawning git again.
	if layout2, _, _, err := manager.Resolve(dir); err != nil || !layout2.Plain || layout2.ProjectKey != layout.ProjectKey {
		t.Fatalf("warm Resolve(plain) = %+v, %v", layout2, err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("git invoked %d times for plain folder Resolve, want 1:\n%s", len(lines), string(raw))
	}
	if got, want := lines[0], "C\trev-parse --show-toplevel"; got != want {
		t.Fatalf("git invocation = %q, want %q", got, want)
	}
}

func TestPlainResolutionFailsClosedOnNon128ExitAndDoesNotMaskPlainErrors(t *testing.T) {
	t.Run("invalid .git directory preserves distinct plain error", func(t *testing.T) {
		dir := plainFolder(t)
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		manager := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Now: func() time.Time { return fixedNow }})
		_, _, _, err := manager.Resolve(dir)
		if err == nil {
			t.Fatal("Resolve(invalid .git dir) succeeded")
		}
		if strings.Contains(err.Error(), "fatal: not a git repository") {
			t.Fatalf("Resolve masked distinct plain error with git non-repo error: %v", err)
		}
		if !strings.Contains(err.Error(), ".git entry Git does not recognize as a repository") {
			t.Fatalf("Resolve error = %v, want unrecognized .git entry diagnostic", err)
		}
	})

	t.Run("dangling .git symlink preserves distinct plain error", func(t *testing.T) {
		dir := plainFolder(t)
		if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, ".git")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		ForgetPlainRoot(dir)
		manager := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Now: func() time.Time { return fixedNow }})
		_, _, _, err := manager.Resolve(dir)
		if err == nil {
			t.Fatal("Resolve(dangling .git symlink) succeeded")
		}
		if strings.Contains(err.Error(), "fatal: not a git repository") {
			t.Fatalf("Resolve masked dangling .git symlink error: %v", err)
		}
		if !strings.Contains(err.Error(), ".git entry Git does not recognize as a repository") {
			t.Fatalf("Resolve error = %v, want unrecognized .git entry diagnostic", err)
		}
	})

	if runtime.GOOS == "windows" {
		return
	}

	t.Run("non-128 exit fails closed in one invocation", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "notes")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		logPath := filepath.Join(t.TempDir(), "calls.log")
		script := "#!/bin/sh\n" +
			"echo call >> \"$WS_TEST_GIT_LOG\"\n" +
			"printf 'fatal: transient fork failure\\n' >&2\n" +
			"exit 1\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		manager := NewManager(Options{
			CacheHome: filepath.Join(t.TempDir(), "cache"),
			Env:       []string{"PATH=" + bin, "WS_TEST_GIT_LOG=" + logPath},
		})
		_, _, _, err := manager.Resolve(dir)
		if err == nil {
			t.Fatal("Resolve(non-128 git exit) succeeded")
		}
		if !strings.Contains(err.Error(), "transient fork failure") {
			t.Fatalf("Resolve error = %v, want transient git failure", err)
		}
		raw, readErr := os.ReadFile(logPath)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if count := len(strings.Split(strings.TrimSpace(string(raw)), "\n")); count != 1 {
			t.Fatalf("git invoked %d times on non-128 exit, want 1", count)
		}
	})

	t.Run("stat failure after non-repo exit is not masked as not a git repository", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "vanishing")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		script := "#!/bin/sh\n" +
			"rmdir \"$WS_TEST_TARGET\" || exit 99\n" +
			"printf 'fatal: not a git repository (or any of the parent directories): .git\\n' >&2\n" +
			"exit 128\n"
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		manager := NewManager(Options{
			CacheHome: filepath.Join(t.TempDir(), "cache"),
			Env:       []string{"PATH=" + bin + ":/bin:/usr/bin", "WS_TEST_TARGET=" + dir},
		})
		_, _, _, err := manager.Resolve(dir)
		if err == nil {
			t.Fatal("Resolve(vanished dir) succeeded")
		}
		if strings.Contains(err.Error(), "fatal: not a git repository") {
			t.Fatalf("Resolve masked post-git stat failure as git non-repo error: %v", err)
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Resolve error = %v, want os.ErrNotExist", err)
		}
	})
}

func TestPlainFolderResolutionConcurrent(t *testing.T) {
	dir := plainFolder(t)
	canon := canonicalForTest(t, dir)
	cache := filepath.Join(t.TempDir(), "cache")
	manager := NewManager(Options{CacheHome: cache, Now: func() time.Time { return fixedNow }})
	wantKeyHex := wantKey(canon)
	ForgetPlainRoot(dir)

	const workers = 16
	start := make(chan struct{})
	errs := make(chan error, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			layout, _, _, err := manager.Resolve(dir)
			if err != nil {
				errs <- err
				return
			}
			if !layout.Plain || layout.ProjectKey != wantKeyHex || layout.WorktreeKey != wantKeyHex {
				errs <- fmt.Errorf("unexpected layout %+v", layout)
				return
			}
			if idx%2 == 0 {
				root, err := PlainRoot(nil, dir)
				if err != nil {
					errs <- err
					return
				}
				if root != canon {
					errs <- fmt.Errorf("PlainRoot = %q, want %q", root, canon)
					return
				}
			} else if !IsPlainFolder(nil, dir) {
				errs <- fmt.Errorf("IsPlainFolder(%q) = false", dir)
				return
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent plain resolution failed: %v", err)
		}
	}
}

func TestIsNotRepositoryOutput(t *testing.T) {
	for out, want := range map[string]bool{
		"fatal: not a git repository (or any of the parent directories): .git\n":             true,
		"fatal: not a git repository (or any parent up to mount point /mnt)\nStopping at...": true,
		"fatal: not a git repository: /x/.git/worktrees/gone":                                false,
		"fatal: detected dubious ownership in repository at '/x'":                            false,
		"fatal: invalid gitfile format: /x/.git":                                             false,
		"":                                                                                   false,
	} {
		if got := IsNotRepositoryOutput(out); got != want {
			t.Errorf("IsNotRepositoryOutput(%q) = %v, want %v", out, got, want)
		}
	}
}
