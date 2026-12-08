//go:build !linux && !windows

package main

import (
	"os/exec"

	"github.com/kang-sw/devenv/internal/cpubudget"
)

func startRemoteProbeTree(_ *exec.Cmd, _ string) (*remoteProbeTree, error) {
	return nil, cpubudget.ErrUnsupported
}
