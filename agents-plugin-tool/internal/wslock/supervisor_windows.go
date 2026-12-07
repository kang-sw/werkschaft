//go:build windows

package wslock

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

func attachStartChannel(cmd *exec.Cmd, child *os.File) (string, error) {
	handle := windows.Handle(child.Fd())
	if err := windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return "", err
	}
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.AdditionalInheritedHandles = append(append([]syscall.Handle(nil), attr.AdditionalInheritedHandles...), syscall.Handle(handle))
	attr.NoInheritHandles = false
	cmd.SysProcAttr = &attr
	return strconv.FormatUint(uint64(handle), 10), nil
}
func payloadExitCode(state *os.ProcessState) int { return state.ExitCode() }
