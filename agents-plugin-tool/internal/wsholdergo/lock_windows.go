package wsholdergo

import (
	"context"
	"errors"
	"io"

	"golang.org/x/sys/windows"
)

type windowsLock windows.Handle

func (h windowsLock) Close() error { return windows.CloseHandle(windows.Handle(h)) }
func platformLock(ctx context.Context, path string, wait bool, observe Observer) (io.Closer, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			windows.CloseHandle(h)
		}
	}()
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(event)
	o := windows.Overlapped{HEvent: event}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err = runOverlappedLock(ctx, func() (bool, error) {
		err := windows.LockFileEx(h, flags, 0, 1, 0, &o)
		observe.emit("coordination", "lock_watch_ready")
		if errors.Is(err, windows.ERROR_IO_PENDING) {
			return true, nil
		}
		return false, err
	}, func() error { var n uint32; return windows.GetOverlappedResult(h, &o, &n, true) }, func() { windows.CancelIoEx(h, &o) }, func() error { return windows.UnlockFileEx(h, 0, 1, 0, &o) })
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return nil, errLockBusy
	}
	if err != nil {
		return nil, err
	}
	ok = true
	return windowsLock(h), nil
}
