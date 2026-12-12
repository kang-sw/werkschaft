//go:build !windows

package mcp

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

func deadlinePIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		// /proc/<pid>/stat places the state after the parenthesized command name.
		stateLine := string(raw)
		if idx := strings.LastIndex(stateLine, ") "); idx >= 0 && idx+2 < len(stateLine) {
			state := stateLine[idx+2]
			return state != 'Z' && state != 'X' && state != 'x'
		}
	}
	return syscall.Kill(pid, 0) == nil
}
