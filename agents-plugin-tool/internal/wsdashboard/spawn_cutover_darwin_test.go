package wsdashboard

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCutoverDetachedDashboardRetainsStarterParent(t *testing.T) {
	dir := t.TempDir()
	// A successful synthetic launchctl would hide the child exit and
	// sever its parent link. Never submit a real job in this test.
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "launchctl"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "ws-mcp-dashboard")
	// The launcher runs the published canonical copy and awaits its identity
	// line before spawn returns; echo the expected hash it was handed.
	script := "#!/bin/sh\necho \"WS_EXECUTABLE_IDENTITY $WS_DASHBOARD_EXPECTED_HASH\"\necho \"$PPID\" > parent\n"
	if err := os.WriteFile(child, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done, err := SpawnDetachedContextWithExit(ctx, child, DaemonArgs(0, false, 0), dir, false)
	if err != nil || done == nil {
		t.Fatalf("expected direct spawn with child exit, got done=%v err=%v", done, err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "parent"))
	if err != nil || strings.TrimSpace(string(raw)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("child PPID = %q, want starter %d, err = %v", raw, os.Getpid(), err)
	}
}
