//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

func daemonCurrentProcessInJob() (bool, error) { return false, nil }
func daemonServeIgnoreHangup()                 { signal.Ignore(syscall.SIGHUP) }

func daemonServeRedirect(dir string) (*os.File, error) {
	input, output, diagnostic, err := daemonServeFiles(dir)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	defer output.Close()
	defer diagnostic.Close()
	fd, err := unix.FcntlInt(os.Stdout.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return nil, err
	}
	outcome := os.NewFile(uintptr(fd), "daemon-start-outcome")
	for _, pair := range [][2]int{{int(input.Fd()), 0}, {int(output.Fd()), 1}, {int(diagnostic.Fd()), 2}} {
		if err := unix.Dup2(pair[0], pair[1]); err != nil {
			outcome.Close()
			return nil, err
		}
	}
	return outcome, nil
}
