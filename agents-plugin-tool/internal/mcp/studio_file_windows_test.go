package mcp

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
	"path/filepath"
	"testing"
)

func TestStudioFilePinnedParentSwapWindows(t *testing.T) {
	t.Parallel()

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

func TestStudioFileRenameSourceSwapWindows(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"directory", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			if err := os.WriteFile(source, []byte("pinned"), 0600); err != nil {
				t.Fatal(err)
			}
			dir, base, err := studioPinParent(root, "source")
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			file, err := studioOpenRegular(dir, base)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := os.Rename(source, filepath.Join(root, "original")); err != nil {
				t.Fatal(err)
			}
			if kind == "directory" {
				err = os.Mkdir(source, 0700)
			} else {
				err = os.Symlink("original", source)
			}
			if err != nil {
				if kind == "symlink" {
					t.Skipf("symlink unavailable: %v", err)
				}
				t.Fatal(err)
			}
			// Production uses this handle operation, never the source basename.
			if err := wsstate.RenameFileAt(dir, file, "dest", false); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(root, "dest"))
			if err != nil || string(data) != "pinned" {
				t.Fatalf("destination: %q %v", data, err)
			}
			info, err := os.Lstat(source)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "directory" && !info.IsDir() || kind == "symlink" && info.Mode()&os.ModeSymlink == 0 {
				t.Fatal("substitute moved")
			}
		})
	}
}
