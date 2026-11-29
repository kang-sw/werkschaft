package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestFSOpenPlanned pins the read of a copied file: only through a handle
// that is still the regular file the plan saw.
func TestFSOpenPlanned(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	p := filepath.Join(dir, "a.txt")
	writeFile(t, p, "A")
	planned, _ := os.Lstat(p)
	f, _, err := openPlanned(newDenySet(), p, planned)
	if err != nil {
		t.Fatalf("openPlanned of the planned file = %v", err)
	}
	f.Close()
	// Rewritten in place: the same file by identity on every OS, the shape a
	// Linux delete-and-recreate takes when the freed inode is reused.
	writeFile(t, p, "REWRITTEN")
	if _, _, err := openPlanned(newDenySet(), p, planned); !errors.Is(err, errWriteChanged) {
		t.Errorf("openPlanned of a rewritten file = %v, want errWriteChanged", err)
	}
	os.Remove(p)
	writeFile(t, p, "SWAPPED")
	if _, _, err := openPlanned(newDenySet(), p, planned); !errors.Is(err, errWriteChanged) {
		t.Errorf("openPlanned of a swapped file = %v, want errWriteChanged", err)
	}
	if _, _, err := openPlanned(newDenySet(), dir, nil); err == nil {
		t.Error("openPlanned of a folder succeeded")
	}
}
