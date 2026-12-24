//go:build !windows

package wsholdergo

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
)

type unixProcess struct {
	cmd     *exec.Cmd
	in      *os.File
	out     *os.File
	errout  *os.File
	closeMu sync.Mutex
	mu      sync.Mutex
	closed  bool
	waited  bool // fences CPU reprioritization after the root waiter returns
}

func (nativeStarter) Start(ctx context.Context, spec SpawnSpec) (Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := prepareReaping(); err != nil {
		return nil, err
	}
	if spec.Mode == modePTY {
		return startPTY(ctx, spec)
	}
	exe, err := executableFor(spec)
	if err != nil {
		return nil, err
	}
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		inRead.Close()
		inWrite.Close()
		return nil, err
	}
	errRead, errWrite, err := os.Pipe()
	if err != nil {
		inRead.Close()
		inWrite.Close()
		outRead.Close()
		outWrite.Close()
		return nil, err
	}
	cmd := exec.Command(exe, spec.Argv[1:]...)
	cmd.Args = append([]string(nil), spec.Argv...)
	cmd.Dir = spec.Cwd
	cmd.Env = append([]string{}, spec.Env...)
	cmd.Stdin = inRead
	cmd.Stdout = outWrite
	cmd.Stderr = errWrite
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	cmd.Env = nil
	cmd.Args = nil
	inRead.Close()
	outWrite.Close()
	errWrite.Close()
	if err != nil {
		inWrite.Close()
		outRead.Close()
		errRead.Close()
		return nil, err
	}
	return &unixProcess{cmd: cmd, in: inWrite, out: outRead, errout: errRead}, nil
}
func (p *unixProcess) PID() int              { return p.cmd.Process.Pid }
func (p *unixProcess) Stdin() io.WriteCloser { return p.in }
func (p *unixProcess) Stdout() io.ReadCloser { return p.out }
func (p *unixProcess) Stderr() io.ReadCloser { return p.errout }
func (p *unixProcess) Wait() ExitStatus {
	err := p.cmd.Wait()
	p.mu.Lock()
	p.waited = true
	p.mu.Unlock()
	if p.cmd.ProcessState == nil {
		return ExitStatus{Code: -1, Reason: "wait_failed"}
	}
	v := ExitStatus{Code: p.cmd.ProcessState.ExitCode()}
	if status, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		v.Signal = signalName(status.Signal())
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			v.Reason = "wait_failed"
		}
	}
	return v
}
func (p *unixProcess) SignalTree(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	if err := validateSignal(name); err != nil {
		return err
	}
	return signalGroup(p.PID(), unixSignal(name))
}
func (p *unixProcess) Close() error {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return nil
	}
	p.in.Close()
	p.out.Close()
	if p.errout != nil {
		p.errout.Close()
	}
	// Reaping can block until the group is empty. Do not hold the handle
	// fence while waiting: a concurrent Stop must still be able to kill it.
	if err := reapGroup(p.PID()); err != nil {
		return err
	}
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	return nil
}
func platformSignal(string) error { return nil }

func terminalEOF() []byte { return []byte{4} }

func signalInput(pty bool, name string) ([]byte, error) {
	return nil, validateSignal(name)
}
func (p *unixProcess) CleanupReady() <-chan struct{} { return retryCleanupEvent() }
func unixSignal(name string) syscall.Signal {
	switch name {
	case "INT":
		return syscall.SIGINT
	case "TERM":
		return syscall.SIGTERM
	case "KILL":
		return syscall.SIGKILL
	case "HUP":
		return syscall.SIGHUP
	case "QUIT":
		return syscall.SIGQUIT
	}
	return 0
}
func signalName(sig syscall.Signal) string {
	for _, name := range []string{"INT", "TERM", "KILL", "HUP", "QUIT"} {
		if unixSignal(name) == sig {
			return name
		}
	}
	return sig.String()
}

// Unix groups contain ordinary descendants, not children deliberately escaping
// through setsid. This ownership mechanism is not a sandbox.
