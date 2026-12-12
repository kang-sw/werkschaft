package main

import (
	"golang.org/x/sys/windows"
)

func lockTestAnchorImage(pid int) (string, error) {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e != nil {
		return "", e
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	e = windows.QueryFullProcessImageName(h, 0, &buf[0], &n)
	return windows.UTF16ToString(buf[:n]), e
}
func lockTestAnchorBase() string { return "cmd.exe" }

func lockTestAnchorCommand() []string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		panic(err)
	}
	return []string{dir + `\cmd.exe`, "/d", "/c", "echo anchor-payload"}
}
