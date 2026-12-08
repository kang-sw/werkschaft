package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

// Identity and termination use the same opened kernel object. PID reuse after
// OpenProcess cannot redirect TerminateProcess to a replacement process.
func signalFixtureProcess(pid int, stamp string, signal os.Signal) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return signalVerifiedFixture(pid, stamp, signal, func(int) (string, error) {
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
			return "", err
		}
		return fmt.Sprintf("%d:%d", creation.HighDateTime, creation.LowDateTime), nil
	}, func(int, os.Signal) error { return windows.TerminateProcess(h, 1) })
}
