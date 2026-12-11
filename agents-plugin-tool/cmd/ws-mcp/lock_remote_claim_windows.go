//go:build windows

package main

import (
	"errors"
	"os"
)

// remoteClaimLock opens path without following reparse points, refuses any
// non-regular file, and takes a non-blocking exclusive LockFileEx lock.
// Contention returns errRemoteClaimBusy. Windows locks belong to the handle and
// are never inherited, so inherit is accepted for signature parity only.
func remoteClaimLock(path string, inherit bool) (*os.File, error) {
	// SPINE STUB: implemented by the worker/adapter leaf.
	return nil, errors.New("remote claim lock: not implemented")
}
