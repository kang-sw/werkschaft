//go:build windows

package wsdashboard

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

// The Windows writer puts the paths on the clipboard as a CF_HDROP with the
// Win32 clipboard API, in process: no command is started, and no path is
// ever part of a command line.

const (
	cfHDrop       = 15     // CF_HDROP
	gmemMoveable  = 0x0002 // GMEM_MOVEABLE
	hwndMessage   = ^uintptr(2)
	clipboardOpen = 20 // OpenClipboard attempts, clipboardWait apart (300 ms in all)
	clipboardWait = 15 * time.Millisecond
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
)

// writeFileClipboard replaces the clipboard's content with the absolute
// paths as one CF_HDROP file list, which Explorer pastes as files.
func writeFileClipboard(ctx context.Context, paths []string) error {
	data := buildDropFilesUTF16(paths)
	if len(data) <= dropFilesHeaderSize+2 {
		return fmt.Errorf("no paths to copy")
	}
	// The clipboard is owned by a thread, which must open and close it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// An owner window keeps SetClipboardData valid after EmptyClipboard; a
	// message-only window of the system's STATIC class needs no message loop.
	// Without one the clipboard is opened with no owner.
	var owner uintptr
	class, _ := syscall.UTF16PtrFromString("STATIC")
	if hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, 0, 0); hwnd != 0 {
		owner = hwnd
		defer procDestroyWindow.Call(owner)
	}

	// Build the global block before touching the clipboard, so an allocation
	// failure never leaves the user's clipboard emptied.
	mem, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(data)))
	if mem == 0 {
		return fmt.Errorf("GlobalAlloc: %w", err)
	}
	locked, _, err := procGlobalLock.Call(mem)
	if locked == 0 {
		procGlobalFree.Call(mem)
		return fmt.Errorf("GlobalLock: %w", err)
	}
	// The lock address came from the system as an integer; read it back as
	// the pointer it is, the idiom vet accepts for a foreign allocation.
	dst := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&locked))), len(data))
	copy(dst, data)
	procGlobalUnlock.Call(mem)

	// From here mem is ours until SetClipboardData succeeds, then the
	// clipboard's: free it on every failure before that, never after.
	opened := false
	for i := 0; i < clipboardOpen; i++ {
		if r, _, _ := procOpenClipboard.Call(owner); r != 0 {
			opened = true
			break
		}
		select {
		case <-ctx.Done():
			procGlobalFree.Call(mem)
			return ctx.Err()
		case <-time.After(clipboardWait):
		}
	}
	if !opened {
		procGlobalFree.Call(mem)
		return fmt.Errorf("the clipboard is held by another program")
	}
	defer procCloseClipboard.Call()

	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		procGlobalFree.Call(mem)
		return fmt.Errorf("EmptyClipboard: %w", err)
	}
	if r, _, err := procSetClipboardData.Call(cfHDrop, mem); r == 0 {
		procGlobalFree.Call(mem)
		return fmt.Errorf("SetClipboardData: %w", err)
	}
	return nil
}
