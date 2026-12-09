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
