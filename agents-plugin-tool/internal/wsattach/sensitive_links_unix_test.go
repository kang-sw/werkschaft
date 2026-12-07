//go:build unix

package wsattach

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveSingleLinkSkipsSensitiveWalk(t *testing.T) {
	home, root := hardlinkPaths(t)
	writeTestFile(t, filepath.Join(home, ".ssh", "id_rsa"), []byte("secret"))
	path := filepath.Join(root, "ordinary")
	writeTestFile(t, path, []byte("ordinary"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !singleLink(f, info) {
		t.Fatalf("fixture must have exactly one known link: %v", err)
	}
	previous := sensitiveWalkMaxEntries
	sensitiveWalkMaxEntries = 0
	t.Cleanup(func() { sensitiveWalkMaxEntries = previous })
	// Any walk of the existing .ssh directory would exceed this budget.
	// Successful resolution proves the single-link path performs no walk.
	requireResolved(t, path, root)
}

func TestResolveHardlinkUnreadableSensitiveDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000 directories")
	}
	home, root := hardlinkPaths(t)
	dir := filepath.Join(home, ".ssh")
	writeTestFile(t, filepath.Join(dir, "id_rsa"), []byte("unrelated secret"))
	source, alias := filepath.Join(root, "source"), filepath.Join(root, "alias")
	writeTestFile(t, source, []byte("ordinary"))
	hardlinkFile(t, source, alias)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("chmod does not prevent directory reads on this filesystem")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	requireRejected(t, alias, []string{root}, "protected location")
}

func TestResolveHardlinkSensitiveDirectorySymlinks(t *testing.T) {
	for _, baseAlias := range []bool{false, true} {
		name := "child-not-followed"
		if baseAlias {
			name = "base-resolved"
		}
		t.Run(name, func(t *testing.T) {
			home, root := hardlinkPaths(t)
			source := filepath.Join(filepath.Dir(root), "elsewhere", "key")
			writeTestFile(t, source, []byte("key bytes"))
			alias := filepath.Join(root, "key.txt")
			hardlinkFile(t, source, alias)
			link := filepath.Join(home, ".ssh")
			if !baseAlias {
				if err := os.Mkdir(link, 0700); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(link, "child")
			}
			if err := os.Symlink(filepath.Dir(source), link); err != nil {
				t.Fatal(err)
			}
			if baseAlias {
				requireRejected(t, alias, []string{root}, "protected location")
			} else {
				requireResolved(t, alias, root)
			}
		})
	}
}

type unknownLinkInfo struct{ os.FileInfo }

func (unknownLinkInfo) Sys() any { return nil }

func TestUnknownLinkCountRequiresSensitiveWalk(t *testing.T) {
	_, root := hardlinkPaths(t)
	path := filepath.Join(root, "ordinary")
	writeTestFile(t, path, []byte("ordinary"))
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if singleLink(f, unknownLinkInfo{info}) {
		t.Fatal("unknown link metadata bypassed the scan")
	}
}
