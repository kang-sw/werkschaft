//go:build unix

package mcp

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
)

func TestStudioFilePinnedParentSwap(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for _, dir := range []string{filepath.Join(root, "parent"), outside} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "file"), []byte("safe"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fd, name, err := studioPinParent(root, "parent/file")
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := os.Rename(filepath.Join(root, "parent"), filepath.Join(root, "pinned")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "parent")); err != nil {
		t.Fatal(err)
	}
	if err := studioRegularAt(fd, name, false); err != nil {
		t.Fatal(err)
	}
	if err := unix.Unlinkat(fd, name, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "pinned", "file")); !os.IsNotExist(err) {
		t.Fatalf("pinned file survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "file")); err != nil {
		t.Fatal(err)
	}
}
