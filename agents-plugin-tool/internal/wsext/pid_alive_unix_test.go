//go:build !windows

package wsext

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
)

func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if runtime.GOOS == "linux" {
		// Check /proc/<pid>/stat so zombie processes ("Z") count as dead.
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return false
		}
		s := string(raw)
		if idx := strings.LastIndex(s, ")"); idx > 0 && idx+2 < len(s) {
			if s[idx+2] == 'Z' {
				return false
			}
		}
		return true
	}
	return syscall.Kill(pid, 0) == nil
}
