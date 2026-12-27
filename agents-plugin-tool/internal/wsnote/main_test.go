package wsnote

import (
	"fmt"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestMain roots repo-layer lock files in a suite home so repo writes against
// t.TempDir() targets never leave ws-notes-locks entries in the host $TMPDIR.
func TestMain(m *testing.M) {
	os.Exit(runTestMain(m))
}

func runTestMain(m *testing.M) int {
	home, err := wstestutil.NewSuiteHome("wsnote-test-home-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "TestMain: create suite home: %v\n", err)
		return 1
	}
	defer os.RemoveAll(home)
	defer SetRepoLockRootForTest(home)()
	return m.Run()
}
