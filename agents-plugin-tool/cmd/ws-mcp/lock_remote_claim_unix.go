//go:build darwin || linux

package main

import (
	"errors"
	"os"
)

// remoteClaimLock opens path without following a final symlink, refuses any
// non-regular file, and takes a non-blocking exclusive flock(2). Contention
// returns errRemoteClaimBusy. inherit=false opens close-on-exec (worker claim
// and probe); inherit=true leaves the descriptor inheritable so payload
// descendants share the lock (lock-remote-payload adapter). Closing the
// returned file releases this descriptor's reference to the lock.
func remoteClaimLock(path string, inherit bool) (*os.File, error) {
	// SPINE STUB: implemented by the worker/adapter leaf.
	return nil, errors.New("remote claim lock: not implemented")
}
