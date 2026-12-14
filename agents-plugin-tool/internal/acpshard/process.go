package acpshard

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

const (
	defaultMaxChildLineBytes   = defaultMaxHostStdinBytes - 1
	defaultMaxChildStdoutBytes = 4 << 20
	defaultMaxChildStdoutLines = 1024
)

var errInputLineTooLarge = errors.New("acpshard: input line exceeds maximum size")

type virtualProcess struct {
	host *Host
	id   string
	pid  int

	stdin  *childStdin
	stdout *childStdout
	stderr *childStderr

	stopOnce sync.Once
	exited   atomic.Bool
	exit     wsholdergo.ExitStatus
	done     chan struct{}
}

func newVirtualProcess(host *Host, id string, pid int) *virtualProcess {
	p := &virtualProcess{
		host:   host,
		id:     id,
		pid:    pid,
		stdout: newChildStdout(defaultMaxChildStdoutLines, defaultMaxChildStdoutBytes),
		stderr: newChildStderr(),
		done:   make(chan struct{}),
	}
	p.stdin = newChildStdin(p, defaultMaxChildLineBytes)
	return p
}

func (p *virtualProcess) PID() int              { return p.pid }
func (p *virtualProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *virtualProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *virtualProcess) Stderr() io.ReadCloser { return p.stderr }

func (p *virtualProcess) Wait() wsholdergo.ExitStatus {
	<-p.done
	return p.exit
}

func (p *virtualProcess) SignalTree(sig string) error {
	switch sig {
	case "INT", "TERM", "KILL", "HUP", "QUIT":
	default:
		return fmt.Errorf("acpshard: unsupported signal %q", sig)
	}
	if p.exited.Load() {
		return nil
	}
	p.host.stopChild(p, wsholdergo.ExitStatus{Code: -1, Signal: sig})
	return nil
}

func (p *virtualProcess) Close() error {
	p.host.stopChild(p, wsholdergo.ExitStatus{Code: 0})
	_ = p.stdin.closePipeOnly()
	_ = p.stdout.Close()
	_ = p.stderr.Close()
	return nil
}

func (p *virtualProcess) finishLocked(exit wsholdergo.ExitStatus) {
	p.stopOnce.Do(func() {
		p.exit = exit
		p.exited.Store(true)
		p.stdin.closePipeOnly()
		p.stdout.closeWrite()
		_ = p.stderr.Close()
		close(p.done)
	})
}

type childStdin struct {
	proc      *virtualProcess
	maxLine   int
	writeMu   sync.Mutex
	mu        sync.Mutex
	closed    bool
	closedCh  chan struct{}
	closeOnce sync.Once
	buf       []byte
}

func newChildStdin(proc *virtualProcess, maxLine int) *childStdin {
	return &childStdin{
		proc:     proc,
		maxLine:  maxLine,
		closedCh: make(chan struct{}),
	}
}

func (s *childStdin) closePipeOnly() error {
	s.mu.Lock()
	s.closed = true
	s.buf = nil
	s.mu.Unlock()
	s.closeOnce.Do(func() { close(s.closedCh) })
	return nil
}

func (s *childStdin) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if len(p) == 0 {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return 0, io.ErrClosedPipe
		}
		return 0, nil
	}

	var lines [][]byte
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	rem := p
	for len(rem) > 0 {
		idx := bytes.IndexByte(rem, '\n')
		if idx < 0 {
			if len(s.buf)+len(rem) > s.maxLine {
				s.buf = nil
				s.mu.Unlock()
				return 0, errInputLineTooLarge
			}
			s.buf = append(s.buf, rem...)
			rem = nil
			break
		}
		seg := rem[:idx]
		if len(s.buf)+len(seg) > s.maxLine {
			s.buf = nil
			s.mu.Unlock()
			return 0, errInputLineTooLarge
		}
		var line []byte
		if len(s.buf) > 0 {
			line = make([]byte, len(s.buf)+len(seg))
			copy(line, s.buf)
			copy(line[len(s.buf):], seg)
			s.buf = s.buf[:0]
		} else {
			line = bytes.Clone(seg)
		}
		lines = append(lines, bytes.TrimRight(line, "\r"))
		rem = rem[idx+1:]
	}
	s.mu.Unlock()

	for _, line := range lines {
		if err := s.proc.host.routeChildLine(s.proc, line, s.closedCh); err != nil {
			return len(p), err
		}
	}
	return len(p), nil
}

func (s *childStdin) Close() error {
	s.mu.Lock()
	wasClosed := s.closed
	s.closed = true
	trailing := bytes.TrimRight(s.buf, "\r")
	s.buf = nil
	s.mu.Unlock()

	s.closeOnce.Do(func() { close(s.closedCh) })
	if wasClosed {
		return nil
	}
	if len(bytes.TrimSpace(trailing)) > 0 {
		_ = s.proc.host.routeChildLine(s.proc, trailing, nil)
	}
	s.proc.host.stopChild(s.proc, wsholdergo.ExitStatus{Code: 0})
	return nil
}

type childStdout struct {
	mu       sync.Mutex
	wake     chan struct{}
	lines    [][]byte
	headOff  int
	bytes    int
	maxLines int
	maxBytes int
	eof      bool
	closed   bool
}

func newChildStdout(maxLines, maxBytes int) *childStdout {
	return &childStdout{
		wake:     make(chan struct{}),
		maxLines: maxLines,
		maxBytes: maxBytes,
	}
}

func (o *childStdout) broadcastLocked() {
	close(o.wake)
	o.wake = make(chan struct{})
}

// enqueue appends a newline-terminated NDJSON line without blocking.
// Returns false only when the child's bounded output queue overflows.
func (o *childStdout) enqueue(line []byte) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.eof || o.closed {
		return true
	}
	entryLen := len(line) + 1
	if len(o.lines) >= o.maxLines || o.bytes+entryLen > o.maxBytes {
		return false
	}
	frame := make([]byte, entryLen)
	copy(frame, line)
	frame[len(line)] = '\n'
	o.lines = append(o.lines, frame)
	o.bytes += entryLen
	o.broadcastLocked()
	return true
}

func (o *childStdout) closeWrite() {
	o.mu.Lock()
	if !o.eof {
		o.eof = true
		o.broadcastLocked()
	}
	o.mu.Unlock()
}

func (o *childStdout) Close() error {
	o.mu.Lock()
	if !o.closed {
		o.closed = true
		o.lines = nil
		o.headOff = 0
		o.bytes = 0
		o.broadcastLocked()
	}
	o.mu.Unlock()
	return nil
}

func (o *childStdout) Read(p []byte) (int, error) {
	if len(p) == 0 {
		o.mu.Lock()
		closed := o.closed
		o.mu.Unlock()
		if closed {
			return 0, io.ErrClosedPipe
		}
		return 0, nil
	}

	for {
		o.mu.Lock()
		if o.closed {
			o.mu.Unlock()
			return 0, io.ErrClosedPipe
		}
		if len(o.lines) > 0 {
			written := 0
			for written < len(p) && len(o.lines) > 0 {
				head := o.lines[0]
				n := copy(p[written:], head[o.headOff:])
				written += n
				o.headOff += n
				if o.headOff == len(head) {
					o.bytes -= len(head)
					o.lines[0] = nil
					o.lines = o.lines[1:]
					o.headOff = 0
				}
			}
			o.mu.Unlock()
			return written, nil
		}
		if o.eof {
			o.mu.Unlock()
			return 0, io.EOF
		}
		wake := o.wake
		o.mu.Unlock()
		<-wake
	}
}

type childStderr struct {
	once sync.Once
	done chan struct{}
}

func newChildStderr() *childStderr {
	return &childStderr{done: make(chan struct{})}
}

func (s *childStderr) Read([]byte) (int, error) {
	<-s.done
	return 0, io.EOF
}

func (s *childStderr) Close() error {
	s.once.Do(func() { close(s.done) })
	return nil
}
