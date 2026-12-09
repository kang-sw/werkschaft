package wsstate

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"syscall"
)

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err != nil && err != syscall.EPERM {
		return false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// A missing PID means exit only when procfs itself is available.
			if _, procErr := os.Stat("/proc/self/stat"); procErr == nil {
				return false
			}
		}
		// Restricted or unavailable procfs must not mark a live owner dead.
		return true
	}
	return !processStatExited(stat)
}

// The comm field may contain spaces and parentheses, so its final closing
// parenthesis, rather than a fixed whitespace field, delimits the state.
func processStatExited(stat []byte) bool {
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return false
	}
	fields := bytes.Fields(stat[end+1:])
	return len(fields) > 0 && len(fields[0]) == 1 && (fields[0][0] == 'Z' || fields[0][0] == 'X')
}
