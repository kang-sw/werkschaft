//go:build linux || darwin

package wsholdergo

import (
	"golang.org/x/sys/unix"
	"os"
	"os/signal"
	"syscall"
	"testing"
)

func ptyChildSize() (int, int, error) {
	v, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(v.Row), int(v.Col), nil
}
func ptyIgnoreHangup() { signal.Ignore(syscall.SIGHUP) }

func ptyChildSpecial(mode string) bool { return false }

func ptyLine(line string) []byte      { return []byte(line + "\n") }
func ptyEnableInterrupt(t *testing.T) {}
