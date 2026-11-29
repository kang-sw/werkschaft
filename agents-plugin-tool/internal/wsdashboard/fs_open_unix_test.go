//go:build unix

package wsdashboard

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestFSOpenPlannedNoFollow pins openNoFollow on Unix: a symlink swapped in
// for a planned file is not followed, and a FIFO is refused at once rather
// than blocking the request until a writer comes.
func TestFSOpenPlannedNoFollow(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	target := filepath.Join(dir, "target.txt")
	writeFile(t, target, "T")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if f, _, err := openPlanned(newDenySet(), link, nil); err == nil {
		f.Close()
		t.Error("openPlanned followed a symlink")
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		f, _, err := openPlanned(newDenySet(), fifo, nil)
		if f != nil {
			f.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("openPlanned of a FIFO succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("openPlanned blocked on a FIFO")
	}
}
