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

func TestResolveLinkCountAdmission(t *testing.T) {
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
			if kind == "single" {
				requireResolved(t, path, root)
			} else {
				requireRejected(t, path, []string{root}, "protected location")
			}
		})
	}
}
