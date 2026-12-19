package pishard

import (
	"bytes"
	"errors"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

const (
	maxQueuedBytes = 2 * maxLine
	maxInputs      = 64
	maxOutputs     = 4096
)

type virtualProcess struct {
	host           *Host
	id             string
	pid            int
	stdin          childInput
	stdout, stderr childOutput
	done           chan struct{}
	exit           wsholdergo.ExitStatus

	// Under host.mu. At most one ready-list entry per child.
	input            []inputFrame
	inputBytes       int
	opened           bool
	sent             bool
	closing          wsholdergo.Timer
	overdue          bool
	closeExpiredDone chan struct{}
	canceled         chan struct{}
	space            chan struct{}
}

func newProcess(h *Host, id string) *virtualProcess {
	p := &virtualProcess{host: h, id: id, pid: h.proc.PID(), done: make(chan struct{}), closeExpiredDone: make(chan struct{}), canceled: make(chan struct{}), space: make(chan struct{}, 1)}
	p.stdin.proc = p
	p.stdout.ready = sync.NewCond(&p.stdout.mu)
	p.stderr.ready = sync.NewCond(&p.stderr.mu)
	return p
}

func (p *virtualProcess) PID() int              { return p.pid }
func (p *virtualProcess) Stdin() io.WriteCloser { return &p.stdin }
func (p *virtualProcess) Stdout() io.ReadCloser { return &p.stdout }
func (p *virtualProcess) Stderr() io.ReadCloser { return &p.stderr }
func (p *virtualProcess) Wait() wsholdergo.ExitStatus {
	<-p.done
	return p.exit
}

func (p *virtualProcess) SignalTree(sig string) error {
	switch sig {
	case "INT", "TERM", "KILL", "HUP", "QUIT":
		p.stop(wsholdergo.ExitStatus{Code: -1, Signal: sig})
		return nil
	default:
		return errors.New("pishard: unsupported signal")
	}
}

func (p *virtualProcess) Close() error {
	p.stop(wsholdergo.ExitStatus{})
	p.stdin.writeMu.Lock()
	p.stdin.partial = nil
	p.stdin.writeMu.Unlock()
	select {
	case <-p.done:
		_ = p.stdout.Close()
		_ = p.stderr.Close()
		return nil
	default:
		return errors.New("pishard: session cleanup pending")
	}
}

// StopShardSession waits for actual disposal or the existing close deadline.
// Unlike Close, it never joins a blocked stdin writer before observing expiry.
// Expiry stays latched even if disposal races the waiter or a later call.
func (p *virtualProcess) StopShardSession() error {
	p.stop(wsholdergo.ExitStatus{})
	select {
	case <-p.done:
	case <-p.closeExpiredDone:
	}
	p.host.mu.Lock()
	expired := p.overdue
	p.host.mu.Unlock()
	if expired {
		return wsholder.ErrShardCloseExpired
	}
	return nil
}

func (p *virtualProcess) stop(exit wsholdergo.ExitStatus) {
	h := p.host
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.children[p.id] != p {
		return
	}
	if h.closed {
		select {
		case h.retryKill <- struct{}{}:
		default:
		}
		return
	}
	p.stopLocked(exit)
}

// Keep the reservation active until the SDK has disposed the session.
// Otherwise a replacement can race the still-running tools or hit the SDK's
// eight-child limit even though the holder just freed a slot.
func (p *virtualProcess) stopLocked(exit wsholdergo.ExitStatus) {
	if p.closing != nil {
		return
	}
	if !p.sent {
		// The physical writer has not taken the open. Cancel it locally.
		p.finishLocked(exit)
		return
	}
	close(p.canceled)
	p.exit = exit
	queued := len(p.input) != 0
	p.input = []inputFrame{{Child: p.id, Stream: "close"}}
	p.inputBytes = 0
	if !queued {
		p.host.scheduleLocked(p)
	}
	// Stay within the holder's two-second forced-stop budget. Missing
	// confirmation fences admission without killing healthy siblings.
	if after := p.host.CloseAfterFunc; after != nil {
		p.closing = after(time.Second, p.closeExpired)
	} else {
		p.closing = time.AfterFunc(time.Second, p.closeExpired)
	}
}

func (p *virtualProcess) closeExpired() {
	h := p.host
	defer h.recoverTenant()
	lock := tenantLock{mu: &h.mu}
	defer lock.release()
	lock.Lock()
	if h.closed || h.children[p.id] != p || p.overdue {
		lock.Unlock()
		return
	}
	// Keep the child and any undelivered close until the SDK confirms
	// disposal or native Wait returns. A healthy sibling may still use I/O.
	p.overdue = true
	close(p.closeExpiredDone)
	h.overdue++
	h.fenced = true
	h.stopIfOverdueLocked()
	lock.Unlock()
	h.notifyDrain(true)
}

// Keep a tombstone until this bounded-lifetime host retires. Late frames
// from an asynchronously closing session can never reach another child.
func (p *virtualProcess) finishLocked(exit wsholdergo.ExitStatus) {
	h := p.host
	h.children[p.id] = nil
	h.live--
	if p.overdue {
		h.overdue--
	}
	h.stopIfOverdueLocked()
	if p.closing != nil {
		p.closing.Stop()
		if exit.Reason == "" && (p.exit.Code != 0 || exit.Code == 0) {
			exit = p.exit
		}
	} else {
		close(p.canceled)
	}
	p.input = nil
	p.inputBytes = 0
	p.exit = exit
	p.stdout.finish()
	p.stderr.finish()
	if !p.sent && h.fenced {
		// Cancel queued opens immediately, even inside a drain callback.
		// Only publication of the local exit must wait for drain.
		select {
		case <-h.drained:
		default:
			h.localExits = append(h.localExits, p.done)
			return
		}
	}
	close(p.done)
}

type childInput struct {
	proc    *virtualProcess
	writeMu sync.Mutex
	partial []byte
}

func (s *childInput) Close() error {
	s.proc.stop(wsholdergo.ExitStatus{})
	return nil
}

func (s *childInput) Write(data []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n := 0
	for len(data) > 0 {
		select {
		case <-s.proc.canceled:
			return n, io.ErrClosedPipe
		case <-s.proc.host.stopping:
			return n, io.ErrClosedPipe
		default:
		}
		end := bytes.IndexByte(data, '\n')
		size := end
		if end < 0 {
			size = len(data)
		}
		if size+len(s.partial) > maxLine+1 {
			return n, s.invalid()
		}
		if end < 0 {
			s.partial = append(s.partial, data...)
			if len(s.partial) > maxLine && s.partial[len(s.partial)-1] != '\r' {
				return n, s.invalid()
			}
			return n + len(data), nil
		}
		line := data[:end]
		if s.partial != nil {
			line = append(s.partial, line...)
			s.partial = nil
		}
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if len(line) > maxLine || !utf8.Valid(line) || bytes.IndexByte(line, '\r') >= 0 {
			return n, s.invalid()
		}
		if err := s.proc.enqueue(string(line)); err != nil {
			return n, err
		}
		n += end + 1
		data = data[end+1:]
	}
	return n, nil
}

func (s *childInput) invalid() error {
	s.partial = nil
	s.proc.stop(wsholdergo.ExitStatus{Code: -1, Reason: "invalid_input"})
	return errInvalidInput
}

func (p *virtualProcess) enqueue(line string) error {
	h := p.host
	for {
		h.mu.Lock()
		if h.closed || p.closing != nil || h.children[p.id] != p {
			h.mu.Unlock()
			return io.ErrClosedPipe
		}
		if len(p.input) < maxInputs && p.inputBytes+len(line) <= maxQueuedBytes {
			stream := "stdin"
			if !p.opened {
				stream = "open"
				p.opened = true
			}
			p.input = append(p.input, inputFrame{Child: p.id, Stream: stream, Line: &line})
			p.inputBytes += len(line)
			if len(p.input) == 1 {
				h.scheduleLocked(p)
			}
			h.mu.Unlock()
			return nil
		}
		h.mu.Unlock()
		select {
		case <-p.space:
		case <-p.canceled:
			return io.ErrClosedPipe
		case <-h.stopping:
			return io.ErrClosedPipe
		}
	}
}

// The physical reader never waits on a virtual reader. EOF preserves queued
// output for the holder's post-Wait drain, while Close releases it immediately.
type childOutput struct {
	mu            sync.Mutex
	ready         *sync.Cond
	lines         []string
	bytes, offset int
	eof, closed   bool
}

func (o *childOutput) push(line string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return true
	}
	if len(o.lines) >= maxOutputs || o.bytes+len(line) > maxQueuedBytes+2 {
		return false
	}
	if len(o.lines) == 0 {
		o.ready.Broadcast()
	}
	o.lines = append(o.lines, line)
	o.bytes += len(line)
	return true
}

func (o *childOutput) Read(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for len(o.lines) == 0 && !o.eof && !o.closed && len(data) > 0 {
		o.ready.Wait()
	}
	if o.closed {
		return 0, io.ErrClosedPipe
	}
	if len(data) == 0 {
		return 0, nil
	}
	if len(o.lines) == 0 {
		return 0, io.EOF
	}
	n := copy(data, o.lines[0][o.offset:])
	o.offset += n
	if o.offset == len(o.lines[0]) {
		o.offset = 0
		o.bytes -= len(o.lines[0])
		o.lines[0] = ""
		o.lines = o.lines[1:]
	}
	return n, nil
}

func (o *childOutput) finish() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ready.Broadcast()
	o.eof = true
}

func (o *childOutput) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ready.Broadcast()
	o.lines = nil
	o.closed = true
	return nil
}
