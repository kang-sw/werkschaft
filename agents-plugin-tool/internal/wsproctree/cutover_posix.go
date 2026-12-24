//go:build darwin || linux

package wsproctree

import (
	"context"
	"errors"
	"fmt"
	"syscall"
)

// POSIX snapshots reparent orphans to a live init, so a missing or
// recycled ancestor link is a genuine proof gap there, unlike the
// Windows Toolhelp exited-creator case.
const cutoverExitedParentOK = false

// terminateCutoverPosix re-verifies the exact incarnation immediately
// before signalling a single PID. Process groups are never signalled:
// every group member in scope is enumerated and proven individually.
// SIGTERM is the polite round; force escalates to SIGKILL.
func terminateCutoverPosix(ctx context.Context, p ProcInfo, force bool, verify func(pid int, expectBirth, expectUID string) (bool, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.PID <= 1 {
		return fmt.Errorf("refusing to signal pid %d", p.PID)
	}
	if p.Birth == "" || p.UID == "" {
		return fmt.Errorf("refusing to signal pid %d without nonempty birth/owner proof", p.PID)
	}
	gone, err := verify(p.PID, p.Birth, p.UID)
	if err != nil {
		return err
	}
	if gone {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(p.PID, sig); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil // died between verify and signal; enumeration re-proves
		}
		return err
	}
	return nil
}
