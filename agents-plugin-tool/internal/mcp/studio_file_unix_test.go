//go:build unix

package mcp

import (
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"strings"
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

// Replace the source after its descriptor has passed Fstat and while the
// staging copy runs, before destination publication. No scheduler timing is
// involved: the reader performs the replacement on its first Read.
type studioSwapReader struct {
	io.Reader
	swap func()
}

func (r *studioSwapReader) Read(p []byte) (int, error) {
	if r.swap != nil {
		swap := r.swap
		r.swap = nil
		swap()
	}
	return r.Reader.Read(p)
}

func TestStudioFileRenameSourceSwap(t *testing.T) {
	for _, kind := range []string{"directory", "symlink"} {
		for _, overwrite := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/overwrite=%v", kind, overwrite), func(t *testing.T) {
				root := t.TempDir()
				source := filepath.Join(root, "source")
				if err := os.WriteFile(source, []byte("pinned"), 0600); err != nil {
					t.Fatal(err)
				}
				dir, base, err := studioPinParent(root, "source")
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(dir)
				fd, err := unix.Openat(dir, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
				if err != nil {
					t.Fatal(err)
				}
				file := os.NewFile(uintptr(fd), source)
				defer file.Close()
				var st unix.Stat_t
				if err := unix.Fstat(fd, &st); err != nil {
					t.Fatal(err)
				}
				if st.Mode&unix.S_IFMT != unix.S_IFREG {
					t.Fatal("fixture not regular")
				}
				if overwrite {
					if err := os.WriteFile(filepath.Join(root, "dest"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				reader := &studioSwapReader{Reader: file, swap: func() {
					if err := os.Rename(source, filepath.Join(root, "original")); err != nil {
						t.Fatal(err)
					}
					if kind == "directory" {
						err = os.Mkdir(source, 0700)
					} else {
						err = os.Symlink("original", source)
					}
					if err != nil {
						t.Fatal(err)
					}
				}}
				if err := studioRenamePinned(dir, base, dir, "dest", overwrite, reader, &st); err == nil {
					t.Fatal("source substitution accepted")
				}
				info, err := os.Lstat(source)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "directory" && !info.IsDir() || kind == "symlink" && info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("replacement moved")
				}
				if overwrite {
					data, err := os.ReadFile(filepath.Join(root, "dest"))
					if err != nil || string(data) != "keep" {
						t.Fatalf("destination changed: %q %v", data, err)
					}
				} else if _, err := os.Lstat(filepath.Join(root, "dest")); !os.IsNotExist(err) {
					t.Fatalf("destination created: %v", err)
				}
				entries, err := os.ReadDir(root)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".studio-rename-") {
						t.Fatal("staging file leaked")
					}
				}
			})
		}
	}
}
