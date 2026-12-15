//go:build linux || darwin || windows

package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStudioFilePlatform(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	write("a", "source")
	write("b", "target")
	if err := studioFileRename(root, "a", "b", false); err == nil {
		t.Fatal("no-replace overwrote target")
	}
	read("a", "source")
	read("b", "target")
	if err := studioFileRename(root, "a", "b", true); err != nil {
		t.Fatal(err)
	}
	read("b", "source")
	if err := studioFileRename(root, "b", "c", false); err != nil {
		t.Fatal(err)
	}
	if err := studioFileDelete(root, "c"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	write("a", "safe")
	for _, path := range []string{"dir", ".", "../escape", "dir/../a", filepath.Join(root, "a")} {
		if err := studioFileDelete(root, path); err == nil {
			t.Fatalf("delete accepted %q", path)
		}
		if err := studioFileRename(root, "a", path, true); err == nil {
			t.Fatalf("rename accepted %q", path)
		}
	}
	read("a", "safe")
}

func TestStudioFileSymlinkPlatform(t *testing.T) {
	t.Parallel()

	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := studioFileDelete(root, "link/keep"); err == nil {
		t.Fatal("followed directory symlink")
	}
	if err := studioFileDelete(filepath.Join(root, "link"), "keep"); err == nil {
		t.Fatal("followed root symlink")
	}
	if err := os.Symlink(filepath.Join(outside, "keep"), filepath.Join(root, "file")); err != nil {
		t.Fatal(err)
	}
	if err := studioFileDelete(root, "file"); err == nil {
		t.Fatal("accepted file symlink")
	}
	if err := studioFileRename(root, "file", "new", false); err == nil {
		t.Fatal("renamed symlink")
	}
	if err := os.WriteFile(filepath.Join(root, "source"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := studioFileRename(root, "source", "file", true); err == nil {
		t.Fatal("replaced symlink")
	}
	got, err := os.ReadFile(filepath.Join(outside, "keep"))
	if err != nil || string(got) != "safe" {
		t.Fatalf("outside changed: %q %v", got, err)
	}
}
