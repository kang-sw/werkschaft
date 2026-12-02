//go:build linux || darwin

package wsdashboard

import (
	"golang.org/x/sys/unix"
	"os"
)

func terminalNativeSize() (int, int, error) {
	v, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(v.Row), int(v.Col), nil
}
func terminalNativeLine(s string) []byte { return []byte(s + "\n") }
