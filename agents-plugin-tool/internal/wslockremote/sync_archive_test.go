package wslockremote

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriteTarBumpedToleratesDirDrift(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "dir/file", "body")
	info, err := os.Stat(filepath.Join(root, "dir"))
	mustSync(t, err)
	e, err := describe(root, "dir", info)
	mustSync(t, err)
	if e.Type != "dir" {
		t.Fatalf("type=%q want dir", e.Type)
	}
	// NTFS-style drift between the initial scan and the tar write: the
	// directory mtime moves on transient child churn and the mode drifts.
	// Neither is a conflict; only a type replacement is.
	stamp := time.Unix(e.Mtime+30, 0)
	mustSync(t, os.Chtimes(filepath.Join(root, "dir"), stamp, stamp))
	mustSync(t, os.Chmod(filepath.Join(root, "dir"), 0750))
	var buf bytes.Buffer
	mustSync(t, writeTarBumped(context.Background(), &buf, root, []entry{e}, nil, nil))
	h, err := tar.NewReader(&buf).Next()
	mustSync(t, err)
	if h.Typeflag != tar.TypeDir || h.Name != "dir" {
		t.Fatalf("header=%+v", h)
	}
}

func TestWriteTarBumpedRejectsDirTypeReplacement(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "dir/file", "body")
	info, err := os.Stat(filepath.Join(root, "dir"))
	mustSync(t, err)
	e, err := describe(root, "dir", info)
	mustSync(t, err)
	// A directory swapped for a regular file mid-sync is a real structural
	// conflict and must still fail the sync.
	mustSync(t, os.RemoveAll(filepath.Join(root, "dir")))
	putSync(t, root, "dir", "body")
	if err := writeTarBumped(context.Background(), io.Discard, root, []entry{e}, nil, nil); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("dir type replacement accepted: %v", err)
	}
}

func TestApplyTarAtomicNonDestructiveMerge(t *testing.T) {
	root := t.TempDir()
	putSync(t, root, "out/app.exe", "old-binary")
	putSync(t, root, "out/unrelated.txt", "keep-local")
	putSync(t, root, "out/dirkeep/item", "inside-dir")

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, item := range []struct {
		name, body string
	}{
		{"out/app.exe", "new-binary"},
		{"out/added.txt", "fetched-extra"},
	} {
		hdr := &tar.Header{
			Name:     item.name,
			Typeflag: tar.TypeReg,
			Mode:     0644,
			Size:     int64(len(item.body)),
			ModTime:  time.Unix(1700000200, 0),
		}
		mustSync(t, tw.WriteHeader(hdr))
		_, err := tw.Write([]byte(item.body))
		mustSync(t, err)
	}
	mustSync(t, tw.Close())

	mustSync(t, applyTar(context.Background(), root, bytes.NewReader(buf.Bytes()), "out", nil, nil))

	for path, want := range map[string]string{
		"out/app.exe":       "new-binary",
		"out/added.txt":     "fetched-extra",
		"out/unrelated.txt": "keep-local",
		"out/dirkeep/item":  "inside-dir",
	} {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q (err=%v), want %q", path, got, err, want)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "out"))
	mustSync(t, err)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".ws-sync-") {
			t.Fatalf("stale temp file left behind: %s", e.Name())
		}
	}
}
