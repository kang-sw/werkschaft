//go:build darwin || linux

package wslock

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

func verifyPayloadContainment() bool {
	sid, err := unix.Getsid(0)
	return err == nil && sid == os.Getppid()
}

func TestSupervisorSignalExitCode(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=gate-supervisor", "WSLOCK_PAYLOAD_MODE=signal")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	gate, err := NewStartGate(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Abort()
	d, err := StartDomain(cmd, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Fence(testContext(t)); _ = d.Close() })
	if err = gate.Started(); err != nil {
		t.Fatal(err)
	}
	if err = gate.Open(); err != nil {
		t.Fatal(err)
	}
	err = waitGatedCommand(t, newOwnedWaiter(d, cmd))
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != 128+int(syscall.SIGTERM) {
		t.Fatal("signal exit", err)
	}
}

func TestUnixAccessDeniedFenceClassification(t *testing.T) {
	// The callback stands in for an identity-verified kill returning EPERM.
	err := signalUnixMembers([]unixProcMember{{pid: os.Getpid() + 10000}}, func(unixProcMember) error { return syscall.EPERM })
	if !errors.Is(err, ErrAccessDenied) || !errors.Is(err, syscall.EPERM) {
		t.Fatal("lost denial cause", err)
	}
	if err := signalUnixMembers([]unixProcMember{{pid: os.Getpid() + 10000}}, func(unixProcMember) error { return syscall.ESRCH }); err != nil {
		t.Fatal("benign disappearance", err)
	}
}
