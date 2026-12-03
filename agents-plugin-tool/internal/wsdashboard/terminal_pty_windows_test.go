package wsdashboard

import (
	"golang.org/x/sys/windows"
	"os"
)

func terminalNativeSize() (int, int, error) {
	var v windows.ConsoleScreenBufferInfo
	err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &v)
	return int(v.Window.Bottom - v.Window.Top + 1), int(v.Window.Right - v.Window.Left + 1), err
}
func terminalNativeLine(s string) []byte { return []byte(s + "\r") }
