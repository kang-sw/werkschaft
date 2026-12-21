//go:build !windows

package wsholdergo

import (
	"context"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"
)

// terminateVerifiedProcess is the POSIX arm of the verified termination:
// it proves the record's start+image identity, proves the PID is the
// session/group leader a holder publishes as (holders are spawned with
// Setsid), re-proves identity immediately before signalling so a reused
// PID cannot inherit the kill, then SIGKILLs the whole holder group.
// There is no handle to bind on POSIX; the leader guard plus the
// back-to-back recheck is the guard. Exit is verified by the caller.
func terminateVerifiedProcess(ctx context.Context, record Record, observe Observer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkVerifiedHolderIdentity(record, observe); err != nil {
		return err
	}
	sid, err := unix.Getsid(record.PID)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d session is unverifiable: %w", record.PID, err)
	}
	pgid, err := unix.Getpgid(record.PID)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d group is unverifiable: %w", record.PID, err)
	}
	if sid != record.PID || pgid != record.PID {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d is not a detached session leader; refusing", record.PID)
	}
	if err := checkVerifiedHolderIdentity(record, observe); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := signalGroup(record.PID, syscall.SIGKILL); err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d signal failed: %w", record.PID, err)
	}
	return nil
}
