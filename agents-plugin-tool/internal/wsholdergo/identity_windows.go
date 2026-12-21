package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"time"
)

func queryProcessIdentity(pid int) (processIdentity, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return processIdentity{}, os.ErrNotExist
	}
	if err != nil {
		return processIdentity{}, err
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return processIdentity{}, err
	}
	if exit.HighDateTime != 0 || exit.LowDateTime != 0 {
		return processIdentity{}, os.ErrNotExist
	}
	return processIdentity{started: time.Unix(0, creation.Nanoseconds()).UTC()}, nil
}

// processImagePathOnHandle returns the full image path for the exact
// process the handle names, so no PID reuse between query and use.
func processImagePathOnHandle(handle windows.Handle) (string, error) {
	var size uint32 = 1024
	for {
		buf := make([]uint16, size)
		n := size
		if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &n); err != nil {
			if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) && n > size {
				size = n
				continue
			}
			return "", err
		}
		return windows.UTF16ToString(buf[:n]), nil
	}
}

func processImagePath(pid int) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	return processImagePathOnHandle(h)
}

// terminateVerifiedProcess is the Windows arm of the verified
// termination. One handle with TERMINATE|SYNCHRONIZE|QUERY_LIMITED is
// held across the creation-time check, the image-hash check and
// TerminateProcess, so the signal can only ever reach the exact process
// incarnation that was verified; exit is waited on the same handle.
func terminateVerifiedProcess(ctx context.Context, record Record, observe Observer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(record.PID))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return nil // died between the caller's dead check and here; caller re-verifies exit
	}
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d cannot be opened for verified termination: %w", record.PID, err)
	}
	defer windows.CloseHandle(handle)
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d identity is indeterminate: %w", record.PID, err)
	}
	if exit.HighDateTime != 0 || exit.LowDateTime != 0 {
		return nil
	}
	started := time.Unix(0, creation.Nanoseconds()).UTC()
	recorded, _ := time.Parse(time.RFC3339Nano, record.StartedAt)
	if !started.Equal(recorded) {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d start identity does not match its record (reused)", record.PID)
	}
	image, err := processImagePathOnHandle(handle)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d image is unverifiable: %w", record.PID, err)
	}
	observed, err := HashExecutable(image, observe)
	if err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d image is unreadable: %w", record.PID, err)
	}
	if observed.Hash != record.BinaryHash {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d image hash does not match its record", record.PID)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := windows.TerminateProcess(handle, 1); err != nil {
		return fmt.Errorf("holderhub cutover terminate: holder pid %d signal failed: %w", record.PID, err)
	}
	wait := time.NewTimer(cutoverTerminateWait)
	defer wait.Stop()
	for {
		state, err := windows.WaitForSingleObject(handle, 50)
		if err != nil {
			return fmt.Errorf("holderhub cutover terminate: holder pid %d exit wait failed: %w", record.PID, err)
		}
		if state == uint32(windows.WAIT_OBJECT_0) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait.C:
			return fmt.Errorf("holderhub cutover terminate: holder pid %d is still alive after verified termination", record.PID)
		default:
		}
	}
}
