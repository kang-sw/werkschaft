//go:build windows

package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func listHostProcessSnapshot() ([]guardProcess, error) {
	var h windows.Handle
	var err error
	for i := 0; i < 16; i++ {
		h, err = windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
		if !errors.Is(err, windows.ERROR_BAD_LENGTH) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	err = windows.Process32First(h, &pe)
	var names []guardProcess
	for err == nil {
		names = append(names, guardProcess{PID: pe.ProcessID, ParentPID: pe.ParentProcessID, Name: windows.UTF16ToString(pe.ExeFile[:])})
		err = windows.Process32Next(h, &pe)
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return names, nil
}

func listHostProcesses() ([]string, error) {
	entries, err := listHostProcessSnapshot()
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names, err
}
