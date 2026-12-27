package wsfs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStreamAtomicReplacement(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "out")
	must(t, os.WriteFile(path, []byte("before"), 0o600))
	files := &Files{Root: root, Authority: AuthorityWorkdirWrite}
	admitted, released := false, false
	n, err := files.WriteStream(context.Background(), path, func(w io.Writer) error {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "before" {
			t.Fatalf("visible before publish: %q, %v", data, err)
		}
		_, err = io.WriteString(w, "after")
		return err
	}, func() (func(), error) {
		admitted = true
		return func() { released = true }, nil
	})
	must(t, err)
	if n != 5 || !admitted || !released {
		t.Fatalf("result = %d, admission %v, release %v", n, admitted, released)
	}
	data, err := os.ReadFile(path)
	must(t, err)
	if string(data) != "after" {
		t.Fatalf("output = %q", data)
	}
	in, err := files.OpenRead(path)
	must(t, err)
	defer in.Close()
	data, err = io.ReadAll(in)
	must(t, err)
	if string(data) != "after" {
		t.Fatal("pinned read differs")
	}
}

func TestStreamRollback(t *testing.T) {
	for _, mode := range []string{"fill", "cancel", "revoke", "parent", "target"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "parent" && runtime.GOOS == "windows" {
				t.Skip("Windows cannot rename a directory holding open staging and target files")
			}
			root := t.TempDir()
			parent := filepath.Join(root, "dir")
			must(t, os.Mkdir(parent, 0o700))
			path := filepath.Join(parent, "out")
			must(t, os.WriteFile(path, []byte("before"), 0o600))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			files := &Files{Root: root, Authority: AuthorityWorkdirWrite}
			_, err := files.WriteStream(ctx, path, func(w io.Writer) error {
				if _, err := io.WriteString(w, "partial"); err != nil {
					return err
				}
				switch mode {
				case "fill":
					return errors.New("stream failed")
				case "cancel":
					cancel()
				case "parent":
					must(t, os.Rename(parent, parent+"-saved"))
					must(t, os.Mkdir(parent, 0o700))
					must(t, os.WriteFile(path, []byte("other"), 0o600))
				case "target":
					must(t, os.Rename(path, path+"-saved"))
					must(t, os.WriteFile(path, []byte("other"), 0o600))
				}
				return nil
			}, func() (func(), error) {
				if mode == "revoke" {
					return nil, errors.New("revoked")
				}
				return nil, nil
			})
			if err == nil {
				t.Fatal("unsafe stream published")
			}
			want := "before"
			if mode == "parent" || mode == "target" {
				want = "other"
			}
			data, err := os.ReadFile(path)
			must(t, err)
			if string(data) != want {
				t.Fatalf("output = %q, want %q", data, want)
			}
			must(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
				if err == nil && entry.Name() != "out" && entry.Name() != "out-saved" && !entry.IsDir() {
					t.Errorf("leaked staging file %s", path)
				}
				return err
			}))
		})
	}
}
