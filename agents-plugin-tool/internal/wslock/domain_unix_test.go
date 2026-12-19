//go:build darwin || linux

package wslock

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// TestUnixDomainWaitDirectStartReapsExactlyOnce is the causal reaping
// evidence for direct StartDomainWithOptions callers: the caller never
// calls cmd.Wait, joins the single domain waiter after killing the
// supervisor, and only then may observe ECHILD from Wait4(WNOHANG) — proof
// the waiter (not the caller, and not a second Wait) reaped the child
// exactly once and no zombie remains.
func TestUnixDomainWaitDirectStartReapsExactlyOnce(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessFixture$")
	cmd.Env = append(os.Environ(), "WSLOCK_FIXTURE=supervisor")
	pipes, err := attachOwnedDomainPipes(cmd, true)
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	d, _, err := StartDomainWithOptions(cmd, uuid.NewString(), StartDomainOptions{})
	if err != nil {
		pipes.closeAfterFailedStart()
		t.Fatal(err)
	}
	pipes.closeChildCopies()
	waiter, ok := d.(interface{ waitSupervisor() error })
	if !ok {
		t.Fatal("owned Unix domain does not expose the single-waiter join")
	}
	t.Cleanup(func() {
		_ = d.Fence(testContext(t))
		_ = pipes.input.Close()
		_ = waiter.waitSupervisor()
		_ = pipes.output.Close()
		_ = d.Close()
	})

	s := &supervisor{domain: d, cmd: cmd, input: pipes.input, output: bufio.NewReader(pipes.output)}
	if line := s.line(t); line != "READY" {
		t.Fatal(line)
	}
	pid := cmd.Process.Pid

	// While the supervisor is live and ours, Wait4(WNOHANG) reports a live
	// (not exited, not yet reaped) child: pid 0, no error.
	var ws unix.WaitStatus
	if gotPID, err := unix.Wait4(pid, &ws, unix.WNOHANG, nil); err != nil || gotPID != 0 {
		t.Fatalf("live child Wait4 = (%d, %v), want (0, nil)", gotPID, err)
	}
	if got := d.Probe(); got != Alive {
		t.Fatalf("live supervisor Probe() = %v, want Alive", got)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// Causal join: ECHILD is only asserted after the single waiter returns,
	// so the waiter — never this caller — has reaped the supervisor.
	waitErr := waiter.waitSupervisor()
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("waitSupervisor error = %v, want *exec.ExitError from killed supervisor", waitErr)
	}
	if gotPID, err := unix.Wait4(pid, &ws, unix.WNOHANG, nil); !errors.Is(err, unix.ECHILD) || gotPID != -1 {
		t.Fatalf("post-join Wait4 = (%d, %v), want (-1, ECHILD): caller Wait must not own a second reap", gotPID, err)
	}
	// The join is idempotent: a second waitSupervisor returns the same
	// error promptly instead of a fresh (failing) cmd.Wait.
	if err := waiter.waitSupervisor(); err == nil || err.Error() != waitErr.Error() {
		t.Fatalf("second waitSupervisor = %v, want same error %v", err, waitErr)
	}
	for i := 0; i < 3; i++ {
		if got := d.Probe(); got != Dead {
			t.Fatalf("post-join Probe() #%d = %v, want stable Dead", i, got)
		}
	}
}
