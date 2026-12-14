//go:build windows

package wssplash

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	uoiFlags   = 1      // UOI_FLAGS
	wsfVisible = 0x0001 // WSF_VISIBLE
)

type userObjectFlags struct {
	fInherit  int32
	fReserved int32
	dwFlags   uint32
}

var (
	sessionKernel32DLL       = windows.NewLazySystemDLL("kernel32.dll")
	sessionUser32DLL         = windows.NewLazySystemDLL("user32.dll")
	procProcessIdToSessionId = sessionKernel32DLL.NewProc("ProcessIdToSessionId")
	procGetProcessWinStation = sessionUser32DLL.NewProc("GetProcessWindowStation")
	procGetUserObjectInfoW   = sessionUser32DLL.NewProc("GetUserObjectInformationW")
)

// osInteractiveSession performs a fail-closed check that the current process
// runs in a non-zero Windows session attached to a visible window station.
func osInteractiveSession() bool {
	if procProcessIdToSessionId.Find() != nil {
		return false
	}
	var sessionID uint32
	pid := windows.GetCurrentProcessId()
	r, _, _ := procProcessIdToSessionId.Call(
		uintptr(pid),
		uintptr(unsafe.Pointer(&sessionID)),
	)
	if r == 0 || sessionID == 0 {
		return false
	}

	if procGetProcessWinStation.Find() != nil || procGetUserObjectInfoW.Find() != nil {
		return false
	}
	hwinsta, _, _ := procGetProcessWinStation.Call()
	if hwinsta == 0 {
		return false
	}
	var uof userObjectFlags
	var needed uint32
	r, _, _ = procGetUserObjectInfoW.Call(
		hwinsta,
		uoiFlags,
		uintptr(unsafe.Pointer(&uof)),
		uintptr(uint32(unsafe.Sizeof(uof))),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r == 0 {
		return false
	}
	return uof.dwFlags&wsfVisible != 0
}
