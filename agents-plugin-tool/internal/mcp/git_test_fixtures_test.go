package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

type testFixtureCacheEntry struct {
	once  sync.Once
	val   any
	built bool
}

var (
	testFixtureCacheMu sync.Mutex
	testFixtureCache   = make(map[string]*testFixtureCacheEntry)

	testFixtureDirsMu       sync.Mutex
	testFixtureTemplateDirs []string
)

func registerTestTemplateDir(dir string) {
	testFixtureDirsMu.Lock()
	testFixtureTemplateDirs = append(testFixtureTemplateDirs, dir)
	testFixtureDirsMu.Unlock()
}

func cleanupTestTemplates() {
	testFixtureDirsMu.Lock()
	dirs := append([]string(nil), testFixtureTemplateDirs...)
	testFixtureTemplateDirs = nil
	testFixtureDirsMu.Unlock()

	testFixtureCacheMu.Lock()
	testFixtureCache = make(map[string]*testFixtureCacheEntry)
	testFixtureCacheMu.Unlock()

	for _, dir := range dirs {
		removeTestTreeAll(dir)
	}
}

func removeTestTreeAll(dir string) {
	if err := os.RemoveAll(dir); err == nil {
		return
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(path, 0o700)
		} else {
			_ = os.Chmod(path, 0o600)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

func newTestTemplateDir(t *testing.T, prefix string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		t.Fatalf("create template temp dir %s: %v", prefix, err)
	}
	registerTestTemplateDir(dir)
	return dir
}

func cachedTestFixture[T any](t *testing.T, key string, build func(t *testing.T) T) T {
	t.Helper()
	testFixtureCacheMu.Lock()
	entry, ok := testFixtureCache[key]
	if !ok {
		entry = &testFixtureCacheEntry{}
		testFixtureCache[key] = entry
	}
	testFixtureCacheMu.Unlock()

	entry.once.Do(func() {
		entry.val = build(t)
		entry.built = true
	})
	if !entry.built {
		t.Fatalf("cached test fixture %q failed during template construction", key)
	}
	return entry.val.(T)
}

// copyTestTree recursively duplicates src into dst with independent file
// inodes (no hardlinks) while preserving directory/file permissions and symlinks.
func copyTestTree(t *testing.T, src, dst string) {
	t.Helper()
	if err := copyTestTreeErr(src, dst); err != nil {
		t.Fatalf("copyTestTree(%q, %q): %v", src, dst, err)
	}
}

func copyTestTreeErr(src, dst string) error {
	return copyTestTreeNode(src, dst, false)
}

func copyTestTreeNode(src, dst string, child bool) error {
	// Only reads of a vanished source child are optional. Destination writes
	// must propagate their errors even when they also report ErrNotExist.
	sourceError := func(err error) error {
		if child && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return sourceError(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return sourceError(err)
		}
		return os.Symlink(target, dst)
	}
	if !info.IsDir() {
		data, err := os.ReadFile(src)
		if err != nil {
			return sourceError(err)
		}
		return os.WriteFile(dst, data, info.Mode().Perm())
	}
	origPerm := info.Mode().Perm()
	createPerm := origPerm | 0o700
	if err := os.MkdirAll(dst, createPerm); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return sourceError(err)
	}
	if err := copyTestTreeEntries(src, dst, entries); err != nil {
		return err
	}
	if createPerm != origPerm {
		if err := os.Chmod(dst, origPerm); err != nil {
			return err
		}
	}
	return nil
}

// A directory snapshot may contain transient Git maintenance locks that vanish.
func copyTestTreeEntries(src, dst string, entries []os.DirEntry) error {
	for _, entry := range entries {
		if err := copyTestTreeNode(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), true); err != nil {
			return err
		}
	}
	return nil
}

func TestCopyTestTree(t *testing.T) {
	t.Parallel()

	src, dst := t.TempDir(), t.TempDir()
	missing := filepath.Join(src, "missing")
	if err := copyTestTreeErr(missing, dst); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing root: %v", err)
	}
	child := filepath.Join(src, "maintenance.lock")
	if err := os.WriteFile(child, []byte("lock"), 0600); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := copyTestTreeEntries(src, filepath.Join(dst, "missing", "parent"), entries); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing destination parent: %v", err)
	}
	if err := os.Remove(child); err != nil {
		t.Fatal(err)
	}
	if err := copyTestTreeEntries(src, dst, entries); err != nil {
		t.Fatalf("vanished child: %v", err)
	}
}

// testGitEnvKey builds a cache key capturing environment variables and config
// files that affect git init/commit/branch behavior. Returns ("", false) when
// path-redirecting or per-invocation git overrides are active so callers fall
// back to raw git.
func testGitEnvKey(kind string) (string, bool) {
	for _, redirectVar := range []string{
		"GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_COMMON_DIR",
		"GIT_NAMESPACE",
		"GIT_CONFIG",
		"GIT_CONFIG_COUNT",
		"GIT_CONFIG_PARAMETERS",
	} {
		if os.Getenv(redirectVar) != "" {
			return "", false
		}
	}
	h := sha256.New()
	writeKV := func(k, v string) {
		_, _ = fmt.Fprintf(h, "%s=%d:%s\n", k, len(v), v)
	}
	hashFile := func(label, path string) bool {
		if path == "" || path == os.DevNull {
			writeKV(label, "<none>")
			return true
		}
		data, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				writeKV(label, "<none>")
				return true
			}
			return false
		}
		lower := strings.ToLower(string(data))
		if strings.Contains(lower, "[include") || strings.Contains(string(data), "~/") {
			return false
		}
		if len(strings.TrimSpace(string(data))) > 0 {
			writeKV(label+":path", path)
			writeKV(label+":HOME", os.Getenv("HOME"))
			writeKV(label+":USERPROFILE", os.Getenv("USERPROFILE"))
		}
		sum := sha256.Sum256(data)
		writeKV(label, hex.EncodeToString(sum[:]))
		return true
	}
	writeKV("kind", kind)
	for _, k := range []string{
		"GIT_CONFIG_NOSYSTEM",
		"GIT_TEMPLATE_DIR",
		"GIT_DEFAULT_HASH",
	} {
		writeKV(k, os.Getenv(k))
	}
	if os.Getenv("GIT_CONFIG_NOSYSTEM") != "1" {
		if sysCfg := os.Getenv("GIT_CONFIG_SYSTEM"); sysCfg != "" {
			if !hashFile("file:GIT_CONFIG_SYSTEM", sysCfg) {
				return "", false
			}
		}
	}
	if global := os.Getenv("GIT_CONFIG_GLOBAL"); global != "" {
		writeKV("has:GIT_CONFIG_GLOBAL", "1")
		if !hashFile("file:GIT_CONFIG_GLOBAL", global) {
			return "", false
		}
	} else {
		writeKV("has:GIT_CONFIG_GLOBAL", "0")
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			if !hashFile("file:XDG_GIT_CONFIG", filepath.Join(xdg, "git", "config")) {
				return "", false
			}
		}
		if home := os.Getenv("HOME"); home != "" {
			if !hashFile("file:HOME_GITCONFIG", filepath.Join(home, ".gitconfig")) {
				return "", false
			}
			if os.Getenv("XDG_CONFIG_HOME") == "" {
				if !hashFile("file:HOME_XDG_GIT_CONFIG", filepath.Join(home, ".config", "git", "config")) {
					return "", false
				}
			}
		}
		if prof := os.Getenv("USERPROFILE"); prof != "" {
			if !hashFile("file:USERPROFILE_GITCONFIG", filepath.Join(prof, ".gitconfig")) {
				return "", false
			}
			if os.Getenv("XDG_CONFIG_HOME") == "" && os.Getenv("HOME") == "" {
				if !hashFile("file:USERPROFILE_XDG_GIT_CONFIG", filepath.Join(prof, ".config", "git", "config")) {
					return "", false
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// refreshCopiedGitIndex updates the copied repo's .git/index stat cache to
// match the newly created working-tree file inodes/timestamps so commands like
// `git sparse-checkout` never treat copied clean files as locally modified.
func refreshCopiedGitIndex(t *testing.T, root string) {
	t.Helper()
	runGit(t, root, "update-index", "-q", "--refresh")
}

func testTreeExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestGitFixtureTemplateCopyIsolation(t *testing.T) {
	t.Run("copyTestTree-isolates-files-modes-links-and-template", func(t *testing.T) {
		tpl := newTestTemplateDir(t, "ws-mcp-tpl-iso-test-")
		if err := os.MkdirAll(filepath.Join(tpl, ".git", "refs", "heads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tpl, ".git", "config"), []byte("[core]\n\tbare = false\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tpl, "run.sh"), []byte("#!/bin/sh\necho tpl\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		hasSymlink := os.Symlink("run.sh", filepath.Join(tpl, "link.sh")) == nil

		copyA := filepath.Join(t.TempDir(), "a")
		copyB := filepath.Join(t.TempDir(), "b")
		copyTestTree(t, tpl, copyA)
		copyTestTree(t, tpl, copyB)

		// Mutate files, modes, symlinks, and .git config/refs in copyA.
		if err := os.WriteFile(filepath.Join(copyA, ".git", "config"), []byte("[core]\n\tbare = true\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(copyA, ".git", "refs", "heads", "extra"), []byte("deadbeef\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(copyA, "run.sh"), []byte("#!/bin/sh\necho mutated\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if hasSymlink {
			_ = os.Remove(filepath.Join(copyA, "link.sh"))
			if err := os.Symlink("other.sh", filepath.Join(copyA, "link.sh")); err != nil {
				t.Fatal(err)
			}
		}

		// Verify sibling copyB and underlying template remain completely intact.
		for _, root := range []string{tpl, copyB} {
			cfg, err := os.ReadFile(filepath.Join(root, ".git", "config"))
			if err != nil {
				t.Fatal(err)
			}
			if string(cfg) != "[core]\n\tbare = false\n" {
				t.Fatalf("%s .git/config mutated: %q", root, string(cfg))
			}
			if testTreeExists(filepath.Join(root, ".git", "refs", "heads", "extra")) {
				t.Fatalf("%s leaked extra ref from sibling copy", root)
			}
			info, err := os.Stat(filepath.Join(root, "run.sh"))
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
				t.Fatalf("%s lost executable bit: %v", root, info.Mode().Perm())
			}
			data, err := os.ReadFile(filepath.Join(root, "run.sh"))
			if err != nil || string(data) != "#!/bin/sh\necho tpl\n" {
				t.Fatalf("%s run.sh mutated: %q (err=%v)", root, string(data), err)
			}
			if hasSymlink {
				linkInfo, err := os.Lstat(filepath.Join(root, "link.sh"))
				if err != nil || linkInfo.Mode()&fs.ModeSymlink == 0 {
					t.Fatalf("%s lost symlink mode: %v err=%v", root, linkInfo, err)
				}
				target, err := os.Readlink(filepath.Join(root, "link.sh"))
				if err != nil || target != "run.sh" {
					t.Fatalf("%s symlink target changed to %q (err=%v)", root, target, err)
				}
			}
		}
	})

	t.Run("initGit-and-initGitRepo-copies-isolate-commits-config-and-branches", func(t *testing.T) {
		a := t.TempDir()
		if err := os.WriteFile(filepath.Join(a, "preexisting.txt"), []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		initGit(t, a)
		if got, err := os.ReadFile(filepath.Join(a, "preexisting.txt")); err != nil || string(got) != "keep\n" {
			t.Fatalf("initGit disturbed preexisting file: %q err=%v", string(got), err)
		}
		b := t.TempDir()
		initGit(t, b)

		// Mutate repo a config, commits, branches.
		runGit(t, a, "config", "user.email", "mutated@example.com")
		runGit(t, a, "switch", "-C", "mutated-branch")
		runGit(t, a, "add", "preexisting.txt")
		runGit(t, a, "commit", "-m", "mutated commit")

		// Sibling repo b must retain clean default config and no commits/branches.
		emailB := strings.TrimSpace(string(runGitOutput(t, b, "config", "user.email")))
		if emailB != "test@example.com" {
			t.Fatalf("sibling initGit user.email = %q, want test@example.com", emailB)
		}
		if err := exec.Command("git", "-C", b, "rev-parse", "--verify", "mutated-branch").Run(); err == nil {
			t.Fatal("sibling initGit repo leaked mutated-branch")
		}
		if statusB := strings.TrimSpace(string(runGitOutput(t, b, "status", "--porcelain"))); statusB != "" {
			t.Fatalf("sibling initGit dirty status: %q", statusB)
		}

		// Verify initGitRepo copies are equally isolated.
		r1 := initGitRepo(t)
		r2 := initGitRepo(t)
		runGit(t, r1, "config", "user.name", "Mutated Name")
		if err := os.WriteFile(filepath.Join(r1, "only-r1.txt"), []byte("1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, r1, "add", "only-r1.txt")
		runGit(t, r1, "commit", "-m", "r1")

		nameR2 := strings.TrimSpace(string(runGitOutput(t, r2, "config", "user.name")))
		if nameR2 != "Test" {
			t.Fatalf("sibling initGitRepo user.name = %q, want Test", nameR2)
		}
		if testTreeExists(filepath.Join(r2, "only-r1.txt")) {
			t.Fatal("sibling initGitRepo leaked working tree file")
		}
	})

	t.Run("sparse-checkout-and-temp-config-path-cache-key", func(t *testing.T) {
		homeA := t.TempDir()
		homeB := t.TempDir()
		// Only the empty test homes participate; an ambient Windows profile
		// config deliberately makes HOME part of the conservative cache key.
		t.Setenv("GIT_CONFIG_GLOBAL", "")
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		t.Setenv("USERPROFILE", homeA)
		t.Setenv("HOME", homeA)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(homeA, ".config"))
		k1, ok1 := testGitEnvKey("sparseCheck")
		t.Setenv("USERPROFILE", homeB)
		t.Setenv("HOME", homeB)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(homeB, ".config"))
		k2, ok2 := testGitEnvKey("sparseCheck")
		if !ok1 || !ok2 || k1 != k2 {
			t.Fatalf("empty temp HOME paths should reuse cache key: ok=(%t,%t) k1=%s k2=%s", ok1, ok2, k1, k2)
		}
		incCfg := filepath.Join(homeA, "inc.gitconfig")
		if err := os.WriteFile(incCfg, []byte("[include]\n\tpath = other.gitconfig\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_CONFIG_GLOBAL", incCfg)
		if _, okInc := testGitEnvKey("sparseCheck"); okInc {
			t.Fatal("config containing [include] must fall back instead of caching")
		}

		// A copied seeded working tree with refreshed index must allow sparse-checkout to hide tracked files cleanly.
		tpl := newTestTemplateDir(t, "ws-mcp-sparse-tpl-")
		initGitDirect(t, tpl)
		if err := os.WriteFile(filepath.Join(tpl, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tpl, "secret.txt"), []byte("secret\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, tpl, "add", "-A")
		runGit(t, tpl, "commit", "-qm", "seed")

		copied := t.TempDir()
		copyTestTree(t, tpl, copied)
		refreshCopiedGitIndex(t, copied)
		runGit(t, copied, "sparse-checkout", "set", "--no-cone", "/*", "!/secret.txt")
		if testTreeExists(filepath.Join(copied, "secret.txt")) {
			t.Fatal("sparse-checkout did not hide secret.txt after copy+refresh")
		}
	})
}

func snapshotGitRefs(gitDir string) (string, error) {
	var b bytes.Buffer
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err == nil {
		b.WriteString("HEAD:")
		b.Write(head)
		b.WriteByte('\n')
	}
	if packed, err := os.ReadFile(filepath.Join(gitDir, "packed-refs")); err == nil {
		b.WriteString("packed:")
		b.Write(packed)
		b.WriteByte('\n')
	}
	refsRoot := filepath.Join(gitDir, "refs")
	err = filepath.WalkDir(refsRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(refsRoot, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		b.WriteString(filepath.ToSlash(rel))
		b.WriteByte('=')
		b.Write(data)
		b.WriteByte('\n')
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:]), nil
}
