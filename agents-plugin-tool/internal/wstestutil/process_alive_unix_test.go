//go:build unix

package wstestutil

import (
	"os"
	"testing"
)

// TestProcessAliveTreatsPermissionDeniedAsAlive pins the conservative rule:
// PID 1 answers kill(1, 0) with EPERM for non-root callers (nil for root), and
// either way must count as alive so another user's live run is never swept.
func TestProcessAliveTreatsPermissionDeniedAsAlive(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Log("running as root: kill(1, 0) succeeds; EPERM branch not exercised")
	}
	if !processAlive(1) {
		t.Fatal("processAlive(1) = false, want true (EPERM must count as alive)")
	}
}
