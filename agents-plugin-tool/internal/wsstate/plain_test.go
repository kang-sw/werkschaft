package wsstate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
