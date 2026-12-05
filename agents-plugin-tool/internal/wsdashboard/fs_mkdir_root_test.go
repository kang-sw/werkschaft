package wsdashboard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestFsMkdirParentSwap(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	outside := t.TempDir()
	parent := filepath.Join(root, "parent")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	// Establish the same preconditions as the handler before opening its root.
	if _, _, ok := containedDir(root, "parent"); !ok {
		t.Fatal("parent rejected")
	}
	rootFS, err := openMkdirRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer rootFS.Close()
	if err := os.Rename(parent, filepath.Join(root, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, parent); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := rootFS.Mkdir(filepath.Join("parent", "escaped"), 0o755); err == nil {
		t.Fatal("outside symlink accepted")
	}
	if _, err := os.Stat(filepath.Join(outside, "escaped")); !os.IsNotExist(err) {
		t.Fatalf("outside path created: %v", err)
	}
	if err := rootFS.Mkdir("safe", 0o755); err != nil {
		t.Fatalf("normal creation: %v", err)
	}
}
