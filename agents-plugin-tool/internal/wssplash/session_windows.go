//go:build windows

package wssplash

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	uoiFlags   = 1      // UOI_FLAGS
	uoiIO      = 6      // UOI_IO: TRUE if desktop is currently receiving input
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
	procGetThreadDesktop     = sessionUser32DLL.NewProc("GetThreadDesktop")
	procGetUserObjectInfoW   = sessionUser32DLL.NewProc("GetUserObjectInformationW")
)

// osInteractiveSession performs a fail-closed check that the current process
// runs in a non-zero Windows session attached to a visible window station and
// that the current thread's desktop is actively receiving input (UOI_IO).
func osInteractiveSession() bool {
	return evaluateInteractiveSession(windowsInteractiveProbes())
}

func windowsInteractiveProbes() InteractiveSessionProbes {
	return InteractiveSessionProbes{
		SessionID:       queryWindowsSessionID,
		StationVisible:  queryWindowsStationVisible,
		DesktopHasInput: queryWindowsThreadDesktopInput,
	}
}

func queryWindowsSessionID() (uint32, bool) {
	if procProcessIdToSessionId.Find() != nil {
		return 0, false
	}
	var sessionID uint32
	pid := windows.GetCurrentProcessId()
	r, _, _ := procProcessIdToSessionId.Call(
		uintptr(pid),
		uintptr(unsafe.Pointer(&sessionID)),
	)
	if r == 0 {
		return 0, false
	}
	return sessionID, true
}

func queryWindowsStationVisible() (bool, bool) {
	if procGetProcessWinStation.Find() != nil || procGetUserObjectInfoW.Find() != nil {
		return false, false
	}
	hwinsta, _, _ := procGetProcessWinStation.Call()
	if hwinsta == 0 {
		return false, false
	}
	var uof userObjectFlags
	var needed uint32
	r, _, _ := procGetUserObjectInfoW.Call(
		hwinsta,
		uoiFlags,
		uintptr(unsafe.Pointer(&uof)),
		uintptr(uint32(unsafe.Sizeof(uof))),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r == 0 {
		return false, false
	}
	return uof.dwFlags&wsfVisible != 0, true
}

func queryWindowsThreadDesktopInput() (bool, bool) {
	if procGetThreadDesktop.Find() != nil || procGetUserObjectInfoW.Find() != nil {
		return false, false
	}
	// GetThreadDesktop returns a handle owned by the system; callers must not
	// close it with CloseDesktop.
	hdesk, _, _ := procGetThreadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	if hdesk == 0 {
		return false, false
	}
	var receivingInput int32
	var needed uint32
	r, _, _ := procGetUserObjectInfoW.Call(
		hdesk,
		uoiIO,
		uintptr(unsafe.Pointer(&receivingInput)),
		uintptr(uint32(unsafe.Sizeof(receivingInput))),
		uintptr(unsafe.Pointer(&needed)),
	)
	if r == 0 {
		return false, false
	}
	return receivingInput != 0, true
}
