package wsstate

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"syscall"
)

func processAlive(pid int) bool {
	return processAliveWith(pid, syscall.Kill, os.ReadFile)
}

func processAliveWith(pid int, kill func(int, syscall.Signal) error, readFile func(string) ([]byte, error)) bool {
	err := kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	stat, err := readFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		// hidepid may return ENOENT even though kill confirmed a live owner.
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
