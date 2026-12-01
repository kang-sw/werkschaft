package wsholdergo

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"time"
)

func queryProcessIdentity(pid int) (processIdentity, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return processIdentity{}, os.ErrNotExist
	}
	if err != nil {
		return processIdentity{}, err
	}
	defer windows.CloseHandle(h)
	var creation, exit, kernel, user windows.Filetime
	if err = windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return processIdentity{}, err
	}
	if exit.HighDateTime != 0 || exit.LowDateTime != 0 {
		return processIdentity{}, os.ErrNotExist
	}
	return processIdentity{started: time.Unix(0, creation.Nanoseconds()).UTC()}, nil
}
