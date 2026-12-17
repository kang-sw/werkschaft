//go:build darwin || linux

package main

import (
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Conn closes the reader before the writer. Give both inherited pipe or
// socket ends interruptible I/O, even when the peer keeps both ends open.
func remoteWorkerStdio(stdin io.Reader, stdout io.Writer) (io.Reader, io.Writer, error) {
	in, _ := stdin.(*os.File)
	out, _ := stdout.(*os.File)
	reader, err := remoteWorkerPollFile(in)
	if err != nil {
		if out != nil {
			_ = out.Close()
		}
		return nil, nil, err
	}
	writer, err := remoteWorkerPollFile(out)
	if err != nil {
		if reader != nil {
			_ = reader.Close()
		}
		return nil, nil, err
	}
	if reader != nil {
		stdin = reader
	}
	if writer != nil {
		stdout = writer
	}
	return stdin, stdout, nil
}

type remoteWorkerStream struct {
	original, poll *os.File
	raw            syscall.RawConn
}

// remoteWorkerPollFile takes ownership of f, including on setup failure.
func remoteWorkerPollFile(f *os.File) (_ io.ReadWriteCloser, err error) {
	if f == nil {
		return nil, nil
	}
	defer func() {
		if err != nil {
			_ = f.Close()
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
		return f, nil
	}
	// Changing flags alone cannot register an inherited blocking *os.File
	// with the runtime poller. NewFile sees O_NONBLOCK on the fresh fd.
	raw, err := f.SyscallConn()
	if err != nil {
		return nil, err
	}
	var fd int
	var dupErr error
	if err := raw.Control(func(src uintptr) {
		fd, dupErr = unix.FcntlInt(src, unix.F_DUPFD_CLOEXEC, 3)
	}); err != nil {
		return nil, err
	}
	if dupErr != nil {
		return nil, dupErr
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	poll := os.NewFile(uintptr(fd), f.Name())
	// Fail before hello if poll registration failed.
	if err := poll.SetDeadline(time.Time{}); err != nil {
		_ = poll.Close()
		return nil, err
	}
	raw, err = poll.SyscallConn()
	if err != nil {
		_ = poll.Close()
		return nil, err
	}
	return &remoteWorkerStream{original: f, poll: poll, raw: raw}, nil
}

func (s *remoteWorkerStream) Close() error {
	// Keep the standard descriptor reserved until the mux closes its end.
	return errors.Join(s.poll.Close(), s.original.Close())
}

func (s *remoteWorkerStream) Read(p []byte) (int, error) {
	n, err := s.transfer(p, false)
	if n == 0 && err == nil && len(p) > 0 {
		err = io.EOF
	}
	return n, err
}

func (s *remoteWorkerStream) Write(p []byte) (int, error) {
	return s.transfer(p, true)
}

func (s *remoteWorkerStream) transfer(p []byte, write bool) (int, error) {
	wait, op := s.raw.Read, unix.Read
	if write {
		wait, op = s.raw.Write, unix.Write
	}
	var total int
	var opErr error
	err := wait(func(fd uintptr) bool {
		for total < len(p) {
			// A launcher retaining a duplicate can restore blocking mode
			// after hello, even on a shared stdin/stdout socket. Recheck
			// O_NONBLOCK before each syscall, including poll retries.
			if opErr = unix.SetNonblock(int(fd), true); opErr != nil {
				return true
			}
			n, err := op(int(fd), p[total:])
			switch err {
			case unix.EINTR:
				continue
			case unix.EAGAIN:
				return false // Poll outside the syscall so Close can wake us.
			case nil:
				total += n
				if !write {
					return true
				}
				if n == 0 {
					opErr = io.ErrShortWrite
					return true
				}
			default:
				opErr = err
				return true
			}
		}
		return true
	})
	if err != nil {
		return total, err
	}
	return total, opErr
}
