//go:build !linux && !windows

package main

import (
	"fmt"
	"os/exec"

	"github.com/kang-sw/devenv/internal/cpubudget"
)

func startRemoteProbeTree(_ *exec.Cmd, _ string, maxCPUCount int, _ func(string)) (*remoteProbeTree, error) {
	if maxCPUCount > 0 {
		return nil, fmt.Errorf("max_cpu_count is enforced only on Windows remote workers")
	}
	return nil, cpubudget.ErrUnsupported
}
