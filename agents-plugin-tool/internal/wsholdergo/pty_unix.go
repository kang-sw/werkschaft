//go:build linux || darwin

package wsholdergo

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type unixPTY struct{ *unixProcess }

func startPTY(ctx context.Context, spec SpawnSpec) (Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	exe, err := executableFor(spec)
	if err != nil {
		return nil, err
	}
	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	defer slave.Close()
	if err = unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(spec.Rows), Col: uint16(spec.Cols)}); err != nil {
		master.Close()
		return nil, err
	}
	// Independent pollable handles let lifecycle cancellation interrupt a writer
	// without closing the reader before final output has drained.
	raw, err := master.SyscallConn()
	if err != nil {
		master.Close()
		return nil, err
	}
	var fd int
	var dupErr error
	err = raw.Control(func(handle uintptr) { fd, dupErr = unix.FcntlInt(handle, unix.F_DUPFD_CLOEXEC, 0) })
	if err == nil {
		err = dupErr
	}
	if err != nil {
		master.Close()
		return nil, err
	}
	in := os.NewFile(uintptr(fd), "pty-input")
	cmd := exec.Command(exe, spec.Argv[1:]...)
	cmd.Args = append([]string(nil), spec.Argv...)
	cmd.Dir, cmd.Env = spec.Cwd, append([]string{}, spec.Env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	err = cmd.Start()
	cmd.Env, cmd.Args = nil, nil
	if err != nil {
		master.Close()
		in.Close()
		return nil, err
	}
	return &unixPTY{&unixProcess{cmd: cmd, in: in, out: master}}, nil
}
func (p *unixPTY) Stderr() io.ReadCloser { return io.NopCloser(strings.NewReader("")) }
func (p *unixPTY) Resize(rows, cols int) error {
	if err := validateSize(rows, cols); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return refusal("not_running", "PTY process has closed")
	}
	raw, err := p.out.SyscallConn()
	if err != nil {
		return err
	}
	var ioctlErr error
	err = raw.Control(func(fd uintptr) {
		ioctlErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
	})
	if err != nil {
		return err
	}
	return ioctlErr
}
