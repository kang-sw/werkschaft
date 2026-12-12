package wsgit

import "golang.org/x/sys/windows"

func lockPIDStatus(pid int) string {
	if pid <= 0 {
		return "unknown"
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err == windows.ERROR_INVALID_PARAMETER {
		return "exited"
	}
	if err != nil {
		return "unknown"
	}
	defer windows.CloseHandle(h)
	state, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return "unknown"
	}
	if state == uint32(windows.WAIT_TIMEOUT) {
		return "alive"
	}
	if state == windows.WAIT_OBJECT_0 {
		return "exited"
	}
	return "unknown"
}
