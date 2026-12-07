//go:build darwin || linux

package wslock

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func attachStartChannel(cmd *exec.Cmd, child *os.File) (string, error) {
	fd := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, child)
	return strconv.Itoa(fd), nil
}
func payloadExitCode(state *os.ProcessState) int {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return state.ExitCode()
}
