//go:build windows

package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func daemonCurrentProcessInJob() (bool, error) {
	var member int32
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&member)))
	if r == 0 {
		return false, err
	}
	return member != 0, nil
}
func daemonServeIgnoreHangup() {}

func daemonServeRedirect(dir string) (*os.File, error) {
	input, output, diagnostic, err := daemonServeFiles(dir)
	if err != nil {
		return nil, err
	}
	var duplicate windows.Handle
	if err := windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(os.Stdout.Fd()), windows.CurrentProcess(), &duplicate, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		input.Close()
		output.Close()
		diagnostic.Close()
		return nil, err
	}
	outcome := os.NewFile(uintptr(duplicate), "daemon-start-outcome")
	for _, pair := range []struct {
		id   uint32
		file *os.File
	}{{windows.STD_INPUT_HANDLE, input}, {windows.STD_OUTPUT_HANDLE, output}, {windows.STD_ERROR_HANDLE, diagnostic}} {
		if err := windows.SetStdHandle(pair.id, windows.Handle(pair.file.Fd())); err != nil {
			outcome.Close()
			return nil, err
		}
	}
	// This runs before dashboard goroutines capture writers. Close the caller's
	// pipe handles as well as replacing the process-wide Win32 standard handles.
	os.Stdin.Close()
	os.Stdout.Close()
	os.Stderr.Close()
	os.Stdin, os.Stdout, os.Stderr = input, output, diagnostic
	return outcome, nil
}
