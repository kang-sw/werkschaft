package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStudioFilePinnedParentSwapWindows(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "file"), []byte("pinned"), 0600); err != nil {
		t.Fatal(err)
	}
	dir, name, err := studioPinParent(root, "parent/file")
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := os.Rename(parent, filepath.Join(root, "pinned")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "file"), []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := studioRemoveAt(dir, name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "pinned", "file")); !os.IsNotExist(err) {
		t.Fatalf("pinned file survived: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(parent, "file"))
	if err != nil || string(got) != "replacement" {
		t.Fatalf("replacement changed: %q %v", got, err)
	}
}
