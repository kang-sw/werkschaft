//go:build darwin || linux

package wslock

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

var (
	errIdentityMismatch = errors.New("wslock: process start time mismatch; refusing to fence unrelated session")
	errDomainUnknown    = errors.New("wslock: supervisor liveness is unknown")
)

// unixSupervisorWaiter is the single owner of cmd.Wait for a supervisor
// started through startDomainWithOptions on Unix. The waiter goroutine is
// launched only after the supervisor's complete identity has been captured
// (Darwin exit watch plus start time, Linux pidfd plus /proc start time), so
// an immediate exit cannot race identity capture; it then publishes waitErr
// by closing waitDone. Callers join through waitSupervisor, never by calling
// cmd.Wait themselves (a second Wait fails). Peer domains built by
// openDomain leave the embedded waiter nil: supervisorDone is false and
// waitSupervisor returns nil without blocking.
type unixSupervisorWaiter struct {
	waitDone chan struct{}
	waitErr  error
}

func newUnixSupervisorWaiter(cmd *exec.Cmd) *unixSupervisorWaiter {
	w := &unixSupervisorWaiter{waitDone: make(chan struct{})}
	go func() {
		w.waitErr = cmd.Wait()
		close(w.waitDone)
	}()
	return w
}

func (w *unixSupervisorWaiter) waitSupervisor() error {
	if w == nil || w.waitDone == nil {
		return nil
	}
	<-w.waitDone
	return w.waitErr
}

// supervisorDone reports whether the waiter has already reaped the
// supervisor, without blocking. It is safe on a nil peer waiter.
func (w *unixSupervisorWaiter) supervisorDone() bool {
	if w == nil || w.waitDone == nil {
		return false
	}
	select {
	case <-w.waitDone:
		return true
	default:
		return false
	}
}

type unixProcMember struct {
	pid       int
	pgid      int
	start     uint64
	fromCache bool
}

// prepareSessionCmd configures cmd to start as a new session leader (SID == PID).
// Unix sessions contain descendants across background process groups (e.g. set -m),
// but a descendant that deliberately calls setsid(2) leaves the session; arbitrary
// setsid escape is a known Unix containment limitation outside session guarantees.
func prepareSessionCmd(cmd *exec.Cmd, extra func(*syscall.SysProcAttr)) {
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.Setsid = true
	attr.Setpgid = false
	if extra != nil {
		extra(&attr)
	}
	cmd.SysProcAttr = &attr
}

func unixFenceDelay(attempt int) time.Duration {
	delay := 5 * time.Millisecond
	for i := 0; i < attempt && delay < 50*time.Millisecond; i++ {
		delay *= 2
	}
	if delay > 50*time.Millisecond {
		delay = 50 * time.Millisecond
	}
	return delay
}

func unixFenceBackoff(ctx context.Context, attempt int) error {
	timer := time.NewTimer(unixFenceDelay(attempt))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// signalUnixMembers signals each live member through an identity-verified
// per-PID callback rather than an unchecked negative-pgid kill, avoiding
// signaling a reused process group after snapshot time.
func signalUnixMembers(members []unixProcMember, killVerified func(unixProcMember) error) error {
	var denied error
	selfPID := os.Getpid()
	for _, m := range members {
		if m.pid <= 1 || m.pid == selfPID {
			continue
		}
		if err := classifyAccessDenied(killVerified(m)); errors.Is(err, ErrAccessDenied) {
			denied = errors.Join(denied, err)
		}
	}
	return denied
}

// unixProofWindow records evidence across all retries, including S2 restarts.
type unixProofWindow struct {
	attempts   int
	memberSeen bool
}

func (w *unixProofWindow) classify(ctx context.Context, state Liveness, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == errUnstableSnapshot && !w.memberSeen && state == Dead {
		return &ProofChurnError{Attempts: w.attempts}
	}
	return err
}

// Leave room for another pass pair and classification before the drain deadline.
// This is admission control, not a promise that a kernel syscall cannot stall.
func unixProofRetryFits(ctx context.Context, now time.Time, elapsed time.Duration, attempt int) bool {
	deadline, ok := ctx.Deadline()
	return !ok || deadline.Sub(now) > unixFenceDelay(attempt)+elapsed+10*time.Millisecond
}
