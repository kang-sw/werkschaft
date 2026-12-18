//go:build !windows

package wsagent

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func checkEphemeralWriterContainment(t *testing.T) {
	t.Helper()
	if group, err := unix.Getpgid(0); err != nil || group != os.Getppid() {
		t.Fatalf("grandchild group = %d, %v, want root PID %d", group, err, os.Getppid())
	}
}

func TestEphemeralStreamGroupExplicitStop(t *testing.T) {
	t.Parallel()
	testEphemeralStreamTree(t, true)
}

func TestEphemeralStreamGroupNaturalExit(t *testing.T) {
	t.Parallel()
	testEphemeralStreamTree(t, false)
}
