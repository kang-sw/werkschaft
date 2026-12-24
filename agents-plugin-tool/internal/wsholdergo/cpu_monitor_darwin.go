//go:build darwin

package wsholdergo

import "golang.org/x/sys/unix"

func cpuSignedNice(raw int) int { return int(int32(raw)) }

func cpuGroupMembers(pgid int) ([]int, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return nil, err
	}
	pids := make([]int, 0, len(procs))
	for _, p := range procs {
		pids = append(pids, int(p.Proc.P_pid))
	}
	return pids, nil
}
