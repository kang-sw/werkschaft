//go:build linux

package wsholdergo

import (
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// Linux's raw getpriority syscall returns 20-nice, unlike Darwin's signed nice.
func cpuSignedNice(raw int) int { return 20 - raw }

func cpuGroupMembers(pgid int) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if group, err := unix.Getpgid(pid); err == nil && group == pgid {
			// Linux nice is per-thread. Include every current thread, not just
			// group leaders, so a busy multithreaded payload is demoted too.
			tasks, err := os.ReadDir("/proc/" + e.Name() + "/task")
			if err != nil {
				return nil, err
			}
			for _, task := range tasks {
				if tid, err := strconv.Atoi(task.Name()); err == nil {
					pids = append(pids, tid)
				}
			}
		}
	}
	return pids, nil
}
