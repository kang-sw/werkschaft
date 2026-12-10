//go:build windows

package main

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslock"
	"golang.org/x/sys/windows"
)

func startRemoteProbeTree(cmd *exec.Cmd, id string, maxCPUCount int, notice func(string)) (*remoteProbeTree, error) {
	// StartDomain assigns a suspended payload to a no-breakaway, kill-on-close
	// JobObject before resuming it. It does not acquire or open a lock.
	domain, message, err := wslock.StartDomainWithOptions(cmd, id, wslock.StartDomainOptions{MaxCPUCount: maxCPUCount})
	if message != "" && notice != nil {
		notice(message)
	}
	if err != nil {
		return nil, err
	}
	accounting, ok := domain.(interface{ JobObjectHandle() windows.Handle })
	if !ok {
		_ = domain.Close()
		_ = cmd.Wait()
		return nil, errors.New("probe JobObject accounting handle unavailable")
	}
	sampler, err := cpubudget.NewJobObjectSampler(accounting.JobObjectHandle())
	if err != nil {
		_ = domain.Close()
		_ = cmd.Wait()
		return nil, err
	}
	stop := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return domain.Fence(ctx)
	}
	return &remoteProbeTree{selfPIDs: guardDomainDeps(remoteGuardDeps{}, domain).SelfPIDs, sampler: sampler, stop: stop, close: domain.Close}, nil
}
