//go:build linux

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslock"
)

func startRemoteProbeTree(cmd *exec.Cmd, _ string, maxCPUCount int, _ func(string)) (*remoteProbeTree, error) {
	if maxCPUCount > 0 {
		return nil, fmt.Errorf("max_cpu_count is enforced only on Windows remote workers")
	}
	// This worker owns no cgroup. Its private PGID is both the CPU accounting
	// source and kill boundary; subreaping lets it join orphaned grandchildren.
	if err := wslock.InitializeSupervisor(); err != nil {
		return nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pgid := cmd.Process.Pid
	stop := func() error {
		err := syscall.Kill(-pgid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	sampler, err := cpubudget.NewProcessGroupSampler(pgid)
	if err != nil {
		_ = stop()
		_ = cmd.Wait()
		return nil, err
	}
	closed := false
	return &remoteProbeTree{sampler: sampler, stop: stop, close: func() error {
		if closed {
			return nil
		}
		closed = true
		// The caller has joined cmd.Wait before reaping the remaining group.
		// SIGKILL prevents new descendants; Wait4 blocks only for our children.
		for {
			_, err := syscall.Wait4(-pgid, nil, 0, nil)
			if errors.Is(err, syscall.ECHILD) {
				return nil
			}
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			if err != nil {
				return fmt.Errorf("probe reap: %w", err)
			}
		}
	}}, nil
}
