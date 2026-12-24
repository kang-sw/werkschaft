//go:build darwin || linux

package wsholdergo

import (
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"golang.org/x/sys/unix"
)

func (p *unixProcess) CPUResources() (cpubudget.Sampler, func() bool) {
	sampler, err := cpubudget.NewProcessGroupSampler(p.PID())
	if err != nil {
		return nil, nil
	}
	return sampler, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.closed || p.waited {
			return false
		}
		return demoteUnixGroup(p.PID(), cpuGroupMembers, func(pid int) (int, error) {
			raw, err := unix.Getpriority(unix.PRIO_PROCESS, pid)
			return cpuSignedNice(raw), err
		}, func(pid, nice int) error {
			// Check membership again immediately before touching a member;
			// never act on unrelated processes returned by a stale snapshot.
			pgid, err := unix.Getpgid(pid)
			if err != nil {
				return err
			}
			if pgid != p.PID() {
				return unix.ESRCH
			}
			raw, err := unix.Getpriority(unix.PRIO_PROCESS, pid)
			if err != nil {
				return err
			}
			if cpuSignedNice(raw) >= nice {
				return nil
			}
			return unix.Setpriority(unix.PRIO_PROCESS, pid, nice)
		}, func(pgid, nice int) error {
			return unix.Setpriority(unix.PRIO_PGRP, pgid, nice)
		})
	}
}

func (p *unixProcess) CPUTimeAfterWait() time.Duration {
	if p.cmd.ProcessState == nil {
		return 0
	}
	return p.cmd.ProcessState.UserTime() + p.cmd.ProcessState.SystemTime()
}

// A group-wide setpriority(10) could raise a nice-15 member when privileged.
// Use the group operation only when every member can safely move to nice 10.
// Mixed groups leave every already-nicer process alone using member operations.
// Denials and vanished members fail open; report success only if all surviving
// members are at background priority, with at least one member observed.
func demoteUnixGroup(pgid int, members func(int) ([]int, error), get func(int) (int, error), set func(int, int) error, groupSet func(int, int) error) bool {
	pids, err := members(pgid)
	if err != nil || len(pids) == 0 {
		return false
	}
	ok := true
	nices := make([]int, len(pids))
	groupSafe, needsChange := true, false
	for i, pid := range pids {
		nice, err := get(pid)
		if err != nil {
			return false
		}
		nices[i] = nice
		groupSafe = groupSafe && nice <= 10
		needsChange = needsChange || nice < 10
	}
	if !needsChange {
		return true
	}
	if groupSafe {
		return groupSet(pgid, 10) == nil
	}
	for i, pid := range pids {
		if nices[i] < 10 && set(pid, 10) != nil {
			ok = false
		}
	}
	return ok
}
