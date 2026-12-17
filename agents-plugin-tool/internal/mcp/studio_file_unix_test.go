//go:build unix

package mcp

import (
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioFilePinnedParentSwap(t *testing.T) {
	t.Parallel()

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

// Interpose after source open/Fstat and immediately before link publication.
func TestStudioFileRenameSourceSwap(t *testing.T) {
	t.Parallel()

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
				if overwrite {
					if err := os.WriteFile(filepath.Join(root, "dest"), []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				swap := func() {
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
				}
				if err := studioRenamePinned(dir, base, dir, "dest", overwrite, file, &st, swap, nil); err == nil {
					t.Fatal("source substitution not reported")
				}
				info, err := os.Lstat(source)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "directory" && !info.IsDir() || kind == "symlink" && info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("replacement moved")
				}
				dest := filepath.Join(root, "dest")
				if studioDirectPinnedLink && kind == "symlink" {
					// Linux can publish the pinned original, but never the substitute.
					info, err := os.Lstat(dest)
					if err != nil || !info.Mode().IsRegular() {
						t.Fatalf("destination: %v %v", info, err)
					}
					var dst unix.Stat_t
					if err := unix.Stat(dest, &dst); err != nil || dst.Dev != st.Dev || dst.Ino != st.Ino {
						t.Fatal("inode changed", err)
					}
				} else if overwrite {
					data, err := os.ReadFile(dest)
					if err != nil || string(data) != "keep" {
						t.Fatalf("destination changed: %q %v", data, err)
					}
				} else if _, err := os.Lstat(dest); !os.IsNotExist(err) {
					t.Fatalf("destination created: %v", err)
				}
				entries, err := os.ReadDir(root)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".studio-rename-") {
						t.Fatal("stage leaked")
					}
				}
			})
		}
	}
}

func TestStudioFileRenamePreservesOpenWriter(t *testing.T) {
	t.Parallel()

	for _, overwrite := range []bool{false, true} {
		t.Run(fmt.Sprint(overwrite), func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			writer, err := os.OpenFile(source, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			if _, err := writer.WriteString("original"); err != nil {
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
			if overwrite {
				if err := os.WriteFile(filepath.Join(root, "dest"), []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			appendBeforeLink := func() {
				if _, err := writer.WriteString("+during"); err != nil {
					t.Fatal(err)
				}
			}
			if err := studioRenamePinned(dir, base, dir, "dest", overwrite, file, &st, appendBeforeLink, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.WriteString("+after"); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(root, "dest"))
			if err != nil || string(data) != "original+during+after" {
				t.Fatalf("lost append: %q %v", data, err)
			}
			var dst unix.Stat_t
			if err := unix.Stat(filepath.Join(root, "dest"), &dst); err != nil || dst.Dev != st.Dev || dst.Ino != st.Ino {
				t.Fatal("inode changed", err)
			}
			if _, err := os.Lstat(source); !os.IsNotExist(err) {
				t.Fatal("source retained", err)
			}
		})
	}
}

func TestStudioFileRenameCleanupSwap(t *testing.T) {
	t.Parallel()

	for _, overwrite := range []bool{false, true} {
		t.Run(fmt.Sprintf("overwrite=%v", overwrite), func(t *testing.T) {
			root := t.TempDir()
			source := filepath.Join(root, "source")
			if err := os.WriteFile(source, []byte("pinned"), 0600); err != nil {
				t.Fatal(err)
			}
			if overwrite {
				if err := os.WriteFile(filepath.Join(root, "dest"), []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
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
			swap := func() {
				if err := os.Rename(source, filepath.Join(root, "original")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(source, []byte("replacement"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := studioRenamePinned(dir, base, dir, "dest", overwrite, file, &st, nil, swap); err == nil {
				t.Fatal("cleanup source substitution not reported")
			}
			if data, err := os.ReadFile(filepath.Join(root, "dest")); err != nil || string(data) != "pinned" {
				t.Fatalf("destination: %q %v", data, err)
			}
			if data, err := os.ReadFile(source); err != nil || string(data) != "replacement" {
				t.Fatalf("replacement source: %q %v", data, err)
			}
		})
	}
}
