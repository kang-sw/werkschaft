//go:build unix

package wsattach

import (
	"path/filepath"
	"syscall"
	"testing"
)

func TestResolveRejectsFIFO(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	requireRejected(t, path, []string{root}, "not a regular file")
}
