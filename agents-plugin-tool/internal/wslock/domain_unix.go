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
	errUnstableSnapshot = errors.New("wslock: process table churn prevented stable emptiness proof")
)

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

func unixFenceBackoff(ctx context.Context, attempt int) error {
	delay := 5 * time.Millisecond
	for i := 0; i < attempt && delay < 50*time.Millisecond; i++ {
		delay *= 2
	}
	if delay > 50*time.Millisecond {
		delay = 50 * time.Millisecond
	}
	timer := time.NewTimer(delay)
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
