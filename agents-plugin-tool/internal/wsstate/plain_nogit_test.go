package wsstate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// coldPlainDir is a proven plain folder with every remembered plain answer
// dropped, so a caller observes a genuinely cold resolution.
func coldPlainDir(t *testing.T) string {
	t.Helper()
	dir := plainFolder(t)
	ForgetPlainRoot(dir)
	return dir
}

func noGitTestManager(t *testing.T) (Manager, []string) {
	t.Helper()
	env := gitEnvWithoutGit(t)
	return NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Env: env}), env
}

func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The missing-git fixture must yield a real exec.ErrNotFound even on a
// Windows host whose Git lives under %ProgramFiles%\Git\cmd: the fixture
// disables the wsexec standard-directory fallback for the test.
func TestGitWithExitReportsErrNotFoundWithoutGit(t *testing.T) {
	env := gitEnvWithoutGit(t)
	_, _, err := gitWithExit(env, t.TempDir(), "rev-parse", "--show-toplevel")
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("gitWithExit without git = %v, want exec.ErrNotFound", err)
	}
}

// Each entry point resolves a true plain folder cold, with no Git binary
// and no remembered plain answer seeded by a with-Git resolution.
func TestMissingGitColdPlainResolvesViaAllEntryPoints(t *testing.T) {
	manager, env := noGitTestManager(t)

	dir := coldPlainDir(t)
	layout, _, _, err := manager.Resolve(dir)
	if err != nil {
		t.Fatalf("cold Manager.Resolve without git = %v", err)
	}
	if !layout.Plain || layout.ProjectKey != wantKey(canonicalForTest(t, dir)) {
		t.Fatalf("cold Resolve plain layout = %+v", layout)
	}

	dir = coldPlainDir(t)
	if !IsPlainFolder(env, dir) {
		t.Fatalf("cold IsPlainFolder(%q) without git = false", dir)
	}

	dir = coldPlainDir(t)
	root, err := PlainRoot(env, dir)
	if err != nil {
		t.Fatalf("cold PlainRoot without git = %v", err)
	}
	if root != canonicalForTest(t, dir) {
		t.Fatalf("cold PlainRoot = %q, want %q", root, canonicalForTest(t, dir))
	}

	dir = coldPlainDir(t)
	cloneOpts := Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Env: env}
	cacheRoot, err := CacheRoot(cloneOpts)
	if err != nil {
		t.Fatal(err)
	}
	got, err := CloneProjectDir(cloneOpts, dir)
	if err != nil {
		t.Fatalf("cold CloneProjectDir without git = %v", err)
	}
	want := filepath.Join(cacheRoot, "proj", wantKey(canonicalForTest(t, dir)))
	if got != want {
		t.Fatalf("cold CloneProjectDir = %q, want %q", got, want)
	}
}

func TestMissingGitColdRejectsRepositoryEvidence(t *testing.T) {
	manager, env := noGitTestManager(t)
	reject := func(t *testing.T, dir string) {
		t.Helper()
		ForgetPlainRoot(dir)
		if _, _, _, err := manager.Resolve(dir); err == nil {
			t.Fatalf("Resolve(%q) without git succeeded", dir)
		}
		if IsPlainFolder(env, dir) {
			t.Fatalf("IsPlainFolder(%q) without git = true", dir)
		}
		if _, err := PlainRoot(env, dir); err == nil {
			t.Fatalf("PlainRoot(%q) without git succeeded", dir)
		}
	}

	t.Run("normal repository control with git", func(t *testing.T) {
		repo := initRepo(t)
		sub := filepath.Join(repo, "sub")
		mkdirAll(t, sub)
		// With Git the descendant resolves as a repository, never plain.
		layout, _, _, err := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache")}).Resolve(sub)
		if err != nil || layout.Plain {
			t.Fatalf("Resolve(repo descendant) with git = plain %v, err %v", layout.Plain, err)
		}
		// Without Git the nested descendant must not become plain, even
		// though the with-Git resolution above succeeded.
		reject(t, sub)
	})

	t.Run("nested descendant of a repository", func(t *testing.T) {
		repo := initRepo(t)
		sub := filepath.Join(repo, "a", "b")
		mkdirAll(t, sub)
		reject(t, sub)
	})

	t.Run("descendant of a linked worktree", func(t *testing.T) {
		repo := initRepo(t)
		wt := filepath.Join(t.TempDir(), "linked")
		runGit(t, repo, "worktree", "add", "-b", "feature/nogit", wt, "HEAD")
		sub := filepath.Join(wt, "sub")
		mkdirAll(t, sub)
		reject(t, sub)
	})

	t.Run("linked worktree gitdir metadata", func(t *testing.T) {
		repo := initRepo(t)
		wt := filepath.Join(t.TempDir(), "linkedmeta")
		runGit(t, repo, "worktree", "add", "-b", "feature/nogitmeta", wt, "HEAD")
		meta := filepath.Join(repo, ".git", "worktrees", filepath.Base(wt))
		if _, err := os.Stat(filepath.Join(meta, "commondir")); err != nil {
			t.Skipf("linked worktree metadata shape differs: %v", err)
		}
		reject(t, meta)
	})

	t.Run("bare repository selected", func(t *testing.T) {
		bare := filepath.Join(t.TempDir(), "bare.git")
		mkdirAll(t, bare)
		runGit(t, bare, "init", "--bare")
		reject(t, bare)
	})

	t.Run("descendant of a bare repository", func(t *testing.T) {
		bare := filepath.Join(t.TempDir(), "bare.git")
		mkdirAll(t, bare)
		runGit(t, bare, "init", "--bare")
		sub := filepath.Join(bare, "hooks")
		reject(t, sub)
	})

	t.Run("hand-made bare layout", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		mkdirAll(t, filepath.Join(dir, "objects"))
		mkdirAll(t, filepath.Join(dir, "refs"))
		reject(t, dir)
	})

	// A partial bare layout is uncertainty, not ordinary content: HEAD
	// beside only objects/, or only refs/, must not become plain.
	t.Run("HEAD with only objects directory", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		mkdirAll(t, filepath.Join(dir, "objects"))
		reject(t, dir)
	})

	t.Run("HEAD with only refs directory", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		mkdirAll(t, filepath.Join(dir, "refs"))
		reject(t, dir)
	})

	// A symlink at objects/ or refs/ is judged by Lstat metadata alone:
	// its target might be a directory, so HEAD beside it is uncertainty.
	t.Run("HEAD with objects symlink", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		target := filepath.Join(t.TempDir(), "objects-target")
		mkdirAll(t, target)
		if err := os.Symlink(target, filepath.Join(dir, "objects")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		reject(t, dir)
	})

	t.Run("HEAD with refs symlink", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		target := filepath.Join(t.TempDir(), "refs-target")
		mkdirAll(t, target)
		if err := os.Symlink(target, filepath.Join(dir, "refs")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		reject(t, dir)
	})

	// A HEAD symlink counts as a HEAD file/link beside objects/.
	t.Run("HEAD symlink with objects directory", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "head-target"), "ref: refs/heads/main\n")
		if err := os.Symlink(filepath.Join(dir, "head-target"), filepath.Join(dir, "HEAD")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		mkdirAll(t, filepath.Join(dir, "objects"))
		reject(t, dir)
	})

	t.Run("HEAD with gitdir metadata", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		writeTestFile(t, filepath.Join(dir, "gitdir"), filepath.Join(dir, ".git")+"\n")
		reject(t, dir)
	})

	t.Run(".git directory invalid", func(t *testing.T) {
		dir := coldPlainDir(t)
		mkdirAll(t, filepath.Join(dir, ".git"))
		reject(t, dir)
	})

	t.Run(".git file invalid format", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, ".git"), "not-a-gitdir\n")
		reject(t, dir)
	})

	t.Run(".git file dangling gitdir", func(t *testing.T) {
		dir := coldPlainDir(t)
		writeTestFile(t, filepath.Join(dir, ".git"), "gitdir: "+filepath.Join(dir, "gone")+"\n")
		reject(t, dir)
	})

	t.Run(".git dangling symlink", func(t *testing.T) {
		dir := coldPlainDir(t)
		if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, ".git")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		reject(t, dir)
	})

	t.Run("ancestor .git dangling symlink", func(t *testing.T) {
		base := coldPlainDir(t)
		sub := filepath.Join(base, "sub")
		mkdirAll(t, sub)
		if err := os.Symlink(filepath.Join(base, "missing-target"), filepath.Join(base, ".git")); err != nil {
			t.Skipf("symlink: %v", err)
		}
		reject(t, sub)
	})

	t.Run("ancestor .git file", func(t *testing.T) {
		base := coldPlainDir(t)
		sub := filepath.Join(base, "sub")
		mkdirAll(t, sub)
		writeTestFile(t, filepath.Join(base, ".git"), "gitdir: "+filepath.Join(base, "gone")+"\n")
		reject(t, sub)
	})

	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"} {
		t.Run("env redirection "+name, func(t *testing.T) {
			dir := coldPlainDir(t)
			redirected := NewManager(Options{
				CacheHome: filepath.Join(t.TempDir(), "cache"),
				Env:       append(append([]string{}, env...), name+"="+t.TempDir()),
			})
			if _, _, _, err := redirected.Resolve(dir); err == nil {
				t.Fatalf("Resolve with %s set succeeded without git", name)
			}
		})
	}

	t.Run("unsearchable ancestor", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX non-root chmod permission check")
		}
		base := coldPlainDir(t)
		sub := filepath.Join(base, "sub")
		mkdirAll(t, sub)
		if err := os.Chmod(base, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(base, 0o755) })
		reject(t, sub)
	})
}

func TestAmbiguousGitRedirectionNames(t *testing.T) {
	for env, want := range map[string]string{
		"GIT_DIR=/x":                "GIT_DIR",
		"GIT_WORK_TREE=/x":          "GIT_WORK_TREE",
		"git_common_dir=/x":         "GIT_COMMON_DIR",
		"GIT_DIR=":                  "GIT_DIR",
		"GIT_DIR=  ":                "GIT_DIR",
		"GIT_WORK_TREE=":            "GIT_WORK_TREE",
		"GIT_COMMON_DIR=  ":         "GIT_COMMON_DIR",
		"GIT_DIR":                   "",
		"PATH=/x":                   "",
		"GIT_OBJECT_DIRECTORY=/x":   "",
		"GIT_CEILING_DIRECTORIES=/": "",
	} {
		if got := ambiguousGitRedirection([]string{env}); got != want {
			t.Errorf("ambiguousGitRedirection(%q) = %q, want %q", env, got, want)
		}
	}
}

// Empty or whitespace-only redirection values are still Git assignments:
// Git reads "  " as a literal path and "" as an error, never as absence,
// so the cold no-Git entry points must reject them without needing a real
// whitespace-named path (which Windows may not allow).
func TestMissingGitColdRejectsEmptyOrWhitespaceRedirection(t *testing.T) {
	_, env := noGitTestManager(t)
	// Strip any inherited redirection so the case below is the only one.
	base := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, found := strings.Cut(kv, "=")
		skip := false
		if found {
			for _, want := range ambiguousGitRedirectionNames {
				skip = skip || strings.EqualFold(name, want)
			}
		}
		if !skip {
			base = append(base, kv)
		}
	}
	for _, name := range ambiguousGitRedirectionNames {
		for _, tc := range []struct{ label, value string }{{"empty", ""}, {"whitespace", "  "}} {
			t.Run(tc.label+" "+name, func(t *testing.T) {
				testEnv := append(append([]string{}, base...), name+"="+tc.value)
				dir := coldPlainDir(t)
				redirected := NewManager(Options{CacheHome: filepath.Join(t.TempDir(), "cache"), Env: testEnv})
				if _, _, _, err := redirected.Resolve(dir); err == nil {
					t.Fatalf("cold Resolve with %s=%q succeeded without git", name, tc.value)
				}
				if IsPlainFolder(testEnv, dir) {
					t.Fatalf("cold IsPlainFolder with %s=%q succeeded without git", name, tc.value)
				}
				if _, err := PlainRoot(testEnv, dir); err == nil {
					t.Fatalf("cold PlainRoot with %s=%q succeeded without git", name, tc.value)
				}
			})
		}
	}
}

// Ordinary folder content that merely resembles pieces of a Git directory
// is not bare-repository evidence and must stay plain without Git.
func TestMissingGitOrdinaryFilesAreNotBareEvidence(t *testing.T) {
	manager, _ := noGitTestManager(t)
	cases := map[string]func(t *testing.T, dir string){
		"lone HEAD file": func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, "HEAD"), "just a note\n")
		},
		"HEAD ref file alone": func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
		},
		"objects and refs as files": func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, "objects"), "not a directory\n")
			writeTestFile(t, filepath.Join(dir, "refs"), "not a directory\n")
		},
		"config declaring bare alone": func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, "config"), "[core]\n\tbare = true\n")
		},
		"commondir file alone": func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, "commondir"), "../.git\n")
		},
		"folder named bare.git": func(t *testing.T, dir string) {
			writeTestFile(t, filepath.Join(dir, "readme.txt"), "notes\n")
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			dir := coldPlainDir(t)
			arrange(t, dir)
			ForgetPlainRoot(dir)
			layout, _, _, err := manager.Resolve(dir)
			if err != nil {
				t.Fatalf("Resolve(%q) with ordinary files without git = %v", dir, err)
			}
			if !layout.Plain {
				t.Fatalf("Resolve(%q) did not report plain", dir)
			}
		})
	}
}

// A remembered plain answer is reused inside its TTL without any ancestor
// inspection, and is re-probed (finding new ancestor evidence) after it.
func TestMissingGitPlainCacheReuseAndTTLReprobe(t *testing.T) {
	dir := coldPlainDir(t)
	base := filepath.Dir(dir)
	now := time.Now()
	plainNow = func() time.Time { return now }
	t.Cleanup(func() { plainNow = time.Now })

	manager, _ := noGitTestManager(t)
	if _, _, _, err := manager.Resolve(dir); err != nil {
		t.Fatalf("cold Resolve without git = %v", err)
	}

	// Ancestor repository evidence created inside the TTL is not seen on
	// a warm hit: no probes beyond the selected folder's own .git Lstat.
	mkdirAll(t, filepath.Join(base, ".git"))
	if _, _, _, err := manager.Resolve(dir); err != nil {
		t.Fatalf("warm Resolve inside TTL = %v, want remembered plain answer", err)
	}

	// Past the TTL the cold classifier runs again and finds the ancestor.
	now = now.Add(plainIdentityTTL)
	if _, _, _, err := manager.Resolve(dir); err == nil {
		t.Fatal("Resolve past TTL ignored new ancestor .git evidence")
	}

	// With the evidence gone the reprobe succeeds and is remembered again.
	if err := os.RemoveAll(filepath.Join(base, ".git")); err != nil {
		t.Fatal(err)
	}
	layout, _, _, err := manager.Resolve(dir)
	if err != nil {
		t.Fatalf("reprobe after evidence removal = %v", err)
	}
	if !layout.Plain {
		t.Fatal("reprobe after evidence removal did not report plain")
	}
}

// A dangling .git symlink created after a plain answer was remembered must
// invalidate it on the next hit (Lstat sees the entry; Stat followed it to
// non-existence and would have served the stale cache).
func TestMissingGitPlainCacheInvalidatedByDanglingDotGit(t *testing.T) {
	dir := coldPlainDir(t)
	manager, env := noGitTestManager(t)
	if _, _, _, err := manager.Resolve(dir); err != nil {
		t.Fatalf("cold Resolve without git = %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, ".git")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if _, _, _, err := manager.Resolve(dir); err == nil {
		t.Fatal("Resolve served remembered plain answer past a dangling .git symlink")
	}
	if _, err := PlainRoot(env, dir); err == nil {
		t.Fatal("PlainRoot served remembered plain answer past a dangling .git symlink")
	}
	if IsPlainFolder(env, dir) {
		t.Fatal("IsPlainFolder served remembered plain answer past a dangling .git symlink")
	}
	if err := os.Remove(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := manager.Resolve(dir); err != nil {
		t.Fatalf("Resolve after dangling .git removal = %v", err)
	}
}

// A warm plain hit pays exactly one counted file operation — the .git
// Lstat cachedPlain performs for a remembered candidate — not a
// Stat+Lstat pair, and no Git run on the cached path.
func TestMissingGitWarmPlainSingleFileOperation(t *testing.T) {
	dir := coldPlainDir(t)
	manager, _ := noGitTestManager(t)
	if _, _, _, err := manager.Resolve(dir); err != nil {
		t.Fatalf("cold Resolve without git = %v", err)
	}
	before := FileIOTotal()
	layout, _, _, err := manager.Resolve(dir)
	if err != nil {
		t.Fatalf("warm Resolve without git = %v", err)
	}
	if !layout.Plain {
		t.Fatal("warm Resolve without git did not report plain")
	}
	if delta := FileIOTotal() - before; delta != 1 {
		t.Fatalf("warm plain Resolve file operations = %d, want 1", delta)
	}
}
