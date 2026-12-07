package wsattach

import (
	"os"
	"path/filepath"
	"testing"
)

func hardlinkPaths(t *testing.T) (home, root string) {
	t.Helper()
	base := t.TempDir()
	home, root = filepath.Join(base, "home"), filepath.Join(base, "worktree")
	homeEnv(t, home)
	t.Setenv("WS_CACHE_HOME", filepath.Join(base, "cache"))
	// Keep the fixture independent of the user's credential overrides. In
	// particular, no override may register the sensitive child's own inode.
	for _, key := range []string{"GH_CONFIG_DIR", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "XDG_CONFIG_HOME", "APPDATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "KUBECONFIG"} {
		t.Setenv(key, "")
	}
	for _, dir := range []string{home, root} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return home, root
}

func hardlinkFile(t *testing.T, source, target string) {
	t.Helper()
	if err := os.Link(source, target); err != nil {
		t.Skipf("filesystem cannot create hard links: %v", err)
	}
}

func requireResolved(t *testing.T, path, root string) {
	t.Helper()
	r, err := Resolve(path, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestResolveSensitiveChildHardlinks(t *testing.T) {
	for _, name := range []string{".ssh/id_rsa", ".aws/sub/credentials", ".gnupg/private-keys-v1.d/k.key"} {
		t.Run(name, func(t *testing.T) {
			home, root := hardlinkPaths(t)
			source := filepath.Join(home, filepath.FromSlash(name))
			writeTestFile(t, source, []byte("secret"))
			alias := filepath.Join(root, "key.txt")
			hardlinkFile(t, source, alias)
			requireRejected(t, alias, []string{root}, "protected location")
		})
	}
}

func TestResolveOrdinaryLinks(t *testing.T) {
	for _, kind := range []string{"single", "same-worktree", "unrelated-directory"} {
		t.Run(kind, func(t *testing.T) {
			home, root := hardlinkPaths(t)
			writeTestFile(t, filepath.Join(home, ".ssh", "id_rsa"), []byte("another inode"))
			source := filepath.Join(root, "source.txt")
			if kind == "unrelated-directory" {
				source = filepath.Join(filepath.Dir(root), "unrelated", "source.txt")
			}
			writeTestFile(t, source, []byte("ordinary"))
			path := source
			if kind != "single" {
				path = filepath.Join(root, "alias.txt")
				hardlinkFile(t, source, path)
			}
			requireResolved(t, path, root)
		})
	}
}

func TestResolveHardlinkWalkTotalCap(t *testing.T) {
	home, root := hardlinkPaths(t)
	// Each directory alone fits a one-entry budget. Their combined walk does
	// not, proving the cap applies across bases instead of resetting per base.
	for _, name := range []string{".ssh", ".aws"} {
		if err := os.Mkdir(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	source, alias := filepath.Join(root, "source"), filepath.Join(root, "alias")
	writeTestFile(t, source, []byte("ordinary"))
	hardlinkFile(t, source, alias)
	previous := sensitiveWalkMaxEntries
	sensitiveWalkMaxEntries = 1
	t.Cleanup(func() { sensitiveWalkMaxEntries = previous })
	requireRejected(t, alias, []string{root}, "protected location")
}

func TestResolveHardlinkWalkDepth(t *testing.T) {
	home, root := hardlinkPaths(t)
	dir := filepath.Join(home, ".ssh")
	for i := 0; i <= sensitiveWalkMaxDepth; i++ {
		dir = filepath.Join(dir, "nested")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	source, alias := filepath.Join(root, "source"), filepath.Join(root, "alias")
	writeTestFile(t, source, []byte("ordinary"))
	hardlinkFile(t, source, alias)
	requireRejected(t, alias, []string{root}, "protected location")
}

func TestSensitiveHardlinkWalkMissingAndFileBases(t *testing.T) {
	_, root := hardlinkPaths(t)
	source, alias := filepath.Join(root, "source"), filepath.Join(root, "alias")
	writeTestFile(t, source, []byte("ordinary"))
	hardlinkFile(t, source, alias)
	f, err := os.Open(alias)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(root, "unrelated-file")
	writeTestFile(t, unrelated, nil)
	s := sensitivePaths{bases: []string{filepath.Join(root, "missing"), unrelated}}
	if s.hardlinkBlocked(info) {
		t.Fatal("missing or unrelated file base blocked an ordinary hard link")
	}
	s.bases = append(s.bases, source)
	if !s.hardlinkBlocked(info) {
		t.Fatal("explicit sensitive file identity was ignored")
	}
}
