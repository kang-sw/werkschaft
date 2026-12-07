//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func remotePayloadExit(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return lockSignalCode(status.Signal())
	}
	return state.ExitCode()
}
