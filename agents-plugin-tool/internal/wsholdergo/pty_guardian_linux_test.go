package wsholdergo

import (
	"os"
	"os/exec"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
	"syscall"
	"testing"
)

func runPTYGuardian(t *testing.T) bool {
	t.Helper()
	if os.Getenv("PTY_GUARDIAN") == "1" {
		if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		// The holder only probes its process group. This isolated stand-in for the
		// OS reaper owns all fixture orphans and must run while service cleanup waits.
		return false
	}
	exe, _ := os.Executable()
	cmd := exec.CommandContext(integrationContext(t), exe, "-test.run=^TestPTYNativeDescendantCleanup$")
	cmd.Env = append(os.Environ(), "PTY_GUARDIAN=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PTY guardian: %v\n%s", err, out)
	}
	return true
}
func reapPTYDescendant(t *testing.T, pid int) func() {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		status := linuxWaitOrphan(t, pid)
		if !status.Signaled() {
			t.Errorf("descendant was not killed: %v", status)
		}
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		wstestutil.WaitSignal(t, "PTY orphan reaped", done)
	})
	return func() { wstestutil.WaitSignal(t, "PTY descendant killed and reaped", done) }
}
