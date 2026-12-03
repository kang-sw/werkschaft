//go:build linux

package wsholdergo

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

// The remote supervisor can itself be a subreaper. Give this fixture its own
// isolated OS-reaper stand-in so its orphan never belongs to that supervisor.
func runNativeStopGuardian(t *testing.T) bool {
	t.Helper()
	if os.Getenv("WS_HOLDER_STOP_GUARDIAN") == "1" {
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNativeTargetedStopAndRootExitDescendantCleanup$")
	cmd.Env = append(os.Environ(), "WS_HOLDER_STOP_GUARDIAN=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("stop guardian: %v\n%s", err, output)
	}
	return true
}

func reapNativeDescendant(t *testing.T, pid int) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		status := linuxWaitOrphan(t, pid)
		if !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Errorf("descendant was not killed: %v", status)
		}
	}()
	t.Cleanup(func() {
		// Also release the exact orphan after an earlier fixture assertion fails.
		select {
		case <-done:
		default:
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		wstestutil.WaitSignal(t, "guardian reaped descendant", done)
	})
}
