//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// remoteClaimLock opens path without following a final symlink, refuses any
// non-regular file, and takes a non-blocking exclusive flock(2). Contention
// wraps errRemoteClaimBusy. Worker claims/probes are close-on-exec; the adapter
// opens inheritably and passes the locked file through cmd.ExtraFiles.
func remoteClaimLock(path string, inherit bool) (*os.File, error) {
	flags := syscall.O_RDWR | syscall.O_CREAT | syscall.O_NOFOLLOW
	if !inherit {
		flags |= syscall.O_CLOEXEC
	}
	fd, err := syscall.Open(path, flags, 0600)
	if err != nil {
		return nil, fmt.Errorf("open remote claim: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat remote claim: %w", err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("remote claim is not a regular file: %s", path)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("lock remote claim %s: %w", path, errRemoteClaimBusy)
		}
		return nil, fmt.Errorf("lock remote claim: %w", err)
	}
	return f, nil
}

// exec.Cmd only guarantees Stdin/Stdout/Stderr and ExtraFiles to the child, so
// the lock is passed explicitly: ExtraFiles maps this shared open-file
// description to fd 3 in the payload, without CLOEXEC, and descendants that
// outlive the adapter keep the flock until their last reference closes. (The
// inherit=true original descriptor may also leak as a duplicate reference to
// the same description, which is harmless.) The adapter keeps its own
// reference through cmd.Run.
func remotePayloadInheritClaim(cmd *exec.Cmd, claim *os.File) {
	cmd.ExtraFiles = []*os.File{claim}
}
