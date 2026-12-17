//go:build darwin || linux

package wslock

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type gateState uint8

const (
	gateWaiting gateState = iota
	gateAdmitting
	gateAdmitted
	gateAborted
)

const (
	gateWriteTimeout = 5 * time.Second
	gateCommit       = "G\n"
)

var errGateTooLarge = errors.New("wslock: anchor admission message exceeds 16 KiB")

func (a *unixAnchor) sendGate(ctx context.Context, pipe *os.File, deadline time.Time, message []byte, commit bool) error {
	// os.Pipe supplies a nonblocking, close-on-exec writer. Require poller
	// support and keep it nonblocking by never calling File.Fd on this end.
	if err := pipe.SetWriteDeadline(deadline); err != nil {
		return err
	}
	raw, err := pipe.SyscallConn()
	if err != nil {
		return err
	}
	// A prior descriptor inspection via File.Fd can restore blocking
	// mode without disabling deadline support. Enforce the invariant
	// before issuing any write while holding the admission mutex.
	var nonblockErr error
	if err := raw.Control(func(fd uintptr) {
		nonblockErr = unix.SetNonblock(int(fd), true)
	}); err != nil {
		return err
	}
	if nonblockErr != nil {
		return nonblockErr
	}
	if err := a.writeGate(ctx, raw, message, false); err != nil || !commit {
		return err
	}
	if a.beforeCommit != nil {
		a.beforeCommit()
	}
	if err := a.writeGate(ctx, raw, []byte(gateCommit), true); err != nil {
		return err
	}
	// The successful syscall transferred ownership from Abort. Neither
	// cancellation nor a close error can retract the atomic go line.
	_ = pipe.Close()
	if a.afterCommit != nil {
		a.afterCommit()
	}
	return nil
}

func (a *unixAnchor) writeGate(ctx context.Context, raw syscall.RawConn, data []byte, commit bool) error {
	done := ctx.Done()
	var writeErr error
	err := raw.Write(func(fd uintptr) bool {
		for {
			// Only the nonblocking syscall and state transition are
			// serialized with Abort. RawConn polls outside a.mu and
			// re-enters here on readiness, so recheck on every attempt.
			a.mu.Lock()
			if a.state != gateAdmitting {
				a.mu.Unlock()
				writeErr = os.ErrClosed
				return true
			}
			select {
			case <-done:
				a.mu.Unlock()
				writeErr = ctx.Err()
				return true
			default:
			}
			n, err := unix.Write(int(fd), data)
			if commit && err == nil && n == len(data) {
				a.state = gateAdmitted
				a.pipe = nil
			}
			a.mu.Unlock()

			switch err {
			case unix.EINTR:
				continue
			case unix.EAGAIN:
				if a.onWouldBlock != nil {
					a.onWouldBlock()
				}
				return false
			case nil:
				if n == len(data) {
					return true
				}
				if n == 0 || commit {
					// G fits in PIPE_BUF and must never be split.
					writeErr = io.ErrShortWrite
					return true
				}
				data = data[n:]
			default:
				writeErr = err
				return true
			}
		}
	})
	if err != nil {
		return err
	}
	return writeErr
}

// Stderr belongs to the caller and is also inherited by the shell. Do not
// change its flags or deadlines. Keep diagnostics best-effort when the reader
// has stopped draining a pipe, checking readiness in POSIX PIPE_BUF chunks.
func (a *unixAnchor) gateDiagnostic(ctx context.Context, text string) {
	if a.spec.Stderr == nil {
		return
	}
	raw, err := a.spec.Stderr.SyscallConn()
	if err != nil {
		return
	}
	data := []byte(text + "\n")
	_ = raw.Control(func(fd uintptr) {
		poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		for len(data) > 0 && ctx.Err() == nil {
			if _, err := unix.Poll(poll, 0); err != nil || poll[0].Revents&unix.POLLOUT == 0 {
				return
			}
			n, err := unix.Write(int(fd), data[:min(len(data), 512)])
			if err != nil || n <= 0 {
				return
			}
			data = data[n:]
		}
	})
}
