package wsholdergo

import (
	"errors"
	"golang.org/x/sys/windows"
	"os/exec"
	"syscall"
	"unsafe"
)

var serviceKernel = windows.NewLazySystemDLL("kernel32.dll")

func PrepareServiceProcess() (restartSafe bool, err error) {
	return checkWindowsServiceOwnership(func() (bool, error) {
		var inJob int32
		r, _, err := serviceKernel.NewProc("IsProcessInJob").Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob)))
		if r == 0 {
			return false, err
		}
		return inJob != 0, nil
	}, func() error {
		r, _, err := serviceKernel.NewProc("FreeConsole").Call()
		if r == 0 && !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
			return err
		}
		// CREATE_NEW_PROCESS_GROUP disables Ctrl+C with an inheritable process
		// attribute. Detaching resets the handler table, not that attribute.
		// Clear it in the detached holder so ordinary ConPTY descendants need
		// no application-specific reset. The holder has no console to signal.
		r, _, err = serviceKernel.NewProc("SetConsoleCtrlHandler").Call(0, 0)
		if r == 0 {
			return err
		}
		return nil
	})
}

func startServiceCommand(newCommand func() *exec.Cmd) (*exec.Cmd, error) {
	return startWindowsServiceWith(newCommand, func(cmd *exec.Cmd, flags uint32) error {
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, HideWindow: true}
		return cmd.Start()
	}, func(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) })
}
