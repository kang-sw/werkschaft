package codexshard

import (
	"bytes"
	"errors"
	"io"
	"sync"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

const (
	maxChildLine   = 4 << 20
	maxOutputLines = 1024
	maxOutputBytes = (16 << 20) + 1
	maxOutputFrame = maxHostLine + maxIDBytes + 1 // restored ID and newline
)

// The router transfers immutable, newline-terminated frames. Both queues
// count whole frames and release their references on consumption.
type frames struct {
	lines [][]byte
	size  int
}

func (q *frames) push(line []byte, lines, size int) bool {
	if len(q.lines) >= lines || len(line) > size-q.size {
		return false
	}
	q.lines = append(q.lines, line)
	q.size += len(line)
	return true
}

func (q *frames) pop() []byte {
	line := q.lines[0]
	q.lines[0] = nil
	q.lines = q.lines[1:]
	q.size -= len(line)
	return line
}

// One exceptional reply can coexist with the ordinary backlog. Both count
// toward the line limit, and partial reads keep the whole frame charged.
type outputFrames struct {
	frames
	largeBytes int
}

func (q *outputFrames) push(line []byte) bool {
	if len(line) <= maxOutputBytes {
		return q.frames.push(line, maxOutputLines, maxOutputBytes+q.largeBytes)
	}
	if q.largeBytes != 0 || !q.frames.push(line, maxOutputLines, q.size+maxOutputFrame) {
		return false
	}
	q.largeBytes = len(line)
	return true
}

func (q *outputFrames) pop() {
	if len(q.frames.pop()) > maxOutputBytes {
		q.largeBytes = 0
	}
}

// The host lock protects all virtual state except concurrent Write ordering.
// Wait observes the final exit through done, independently of stdout draining.
type process struct {
	h       *host
	id      string
	stdin   childInput
	stdout  childOutput
	stderr  io.ReadCloser
	partial []byte
	output  outputFrames
	offset  int
	ready   *sync.Cond
	exit    wsholdergo.ExitStatus
	done    chan struct{}
}

func newProcess(h *host, id string) *process {
	p := &process{
		h: h, id: id, done: make(chan struct{}), ready: sync.NewCond(&h.mu),
		stderr: io.NopCloser(bytes.NewReader(nil)),
	}
	p.stdin.p, p.stdout.p = p, p
	return p
}

func (p *process) PID() int              { return p.h.pid }
func (p *process) Stdin() io.WriteCloser { return &p.stdin }
func (p *process) Stdout() io.ReadCloser { return &p.stdout }
func (p *process) Stderr() io.ReadCloser { return p.stderr }

func (p *process) Wait() wsholdergo.ExitStatus {
	<-p.done
	return p.exit
}

func (p *process) SignalTree(signal string) error {
	switch signal {
	case "INT", "TERM", "HUP", "KILL", "QUIT":
	default:
		return errors.New("codexshard: unsupported signal")
	}
	p.h.mu.Lock()
	p.stopLocked(wsholdergo.ExitStatus{Code: -1, Signal: signal})
	p.h.mu.Unlock()
	return nil
}

func (p *process) Close() error {
	p.h.mu.Lock()
	p.stopLocked(wsholdergo.ExitStatus{})
	p.h.mu.Unlock()
	return p.stdout.Close()
}

func (p *process) activeLocked() bool {
	return !p.h.stopped && p.h.children[p.id] == p
}

func (p *process) stopLocked(exit wsholdergo.ExitStatus) {
	if !p.activeLocked() {
		return
	}
	p.h.dispatchLocked(p.h.router.stop(p.id))
	if !p.h.stopped {
		p.finishLocked(exit)
	}
}

func (p *process) finishLocked(exit wsholdergo.ExitStatus) {
	delete(p.h.children, p.id)
	p.partial = nil
	p.exit = exit
	close(p.done)
	p.ready.Broadcast()
	p.h.space.Broadcast()
}

type childInput struct {
	p       *process
	writeMu sync.Mutex
}

func (in *childInput) Write(data []byte) (int, error) {
	in.writeMu.Lock()
	defer in.writeMu.Unlock()
	p := in.p
	h := p.h
	written := 0
	for {
		part, rest, complete := bytes.Cut(data, []byte{'\n'})
		h.mu.Lock()
		if !p.activeLocked() {
			h.mu.Unlock()
			return written, io.ErrClosedPipe
		}
		if len(part) > maxChildLine-len(p.partial) {
			p.stopLocked(wsholdergo.ExitStatus{Code: -1, Reason: "input_overflow"})
			h.mu.Unlock()
			return written, errCapacity
		}
		if !complete {
			p.partial = append(p.partial, part...)
			h.mu.Unlock()
			return written + len(part), nil
		}
		line := part
		if p.partial != nil {
			line = append(p.partial, part...)
			p.partial = nil
		}
		err := p.sendLocked(line, true)
		h.mu.Unlock()
		if err != nil {
			return written, err
		}
		written += len(part) + 1
		if len(rest) == 0 {
			return written, nil
		}
		data = rest
	}
}

func (p *process) sendLocked(line []byte, wait bool) error {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return nil
	}
	// Reserve for the remapped ID before mutating the router. Waiting after
	// routing would let Stop overtake an open or replay a request on retry.
	h := p.h
	for len(h.input.lines) >= maxInputLines || h.input.size+len(line)+maxIDBytes+1 > maxInputBytes {
		if !wait {
			p.stopLocked(wsholdergo.ExitStatus{Code: -1, Reason: "input_overflow"})
			return errCapacity
		}
		h.space.Wait()
		if !p.activeLocked() {
			return io.ErrClosedPipe
		}
	}
	routes, err := h.router.fromChild(p.id, line)
	if err != nil {
		p.stopLocked(wsholdergo.ExitStatus{Code: -1, Reason: "child_protocol_error"})
		return err
	}
	h.dispatchLocked(routes)
	if !p.activeLocked() {
		return io.ErrClosedPipe
	}
	return nil
}

// Close also interrupts an in-flight backpressured Write. A final frame
// without LF may be sent only if it fits without waiting on the shared pipe.
func (in *childInput) Close() error {
	p := in.p
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	if !p.activeLocked() {
		return nil
	}
	if err := p.sendLocked(p.partial, false); err != nil {
		return err
	}
	p.stopLocked(wsholdergo.ExitStatus{})
	return nil
}

type childOutput struct {
	p      *process
	closed bool
}

func (out *childOutput) Read(dst []byte) (int, error) {
	p := out.p
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	for !out.closed && len(p.output.lines) == 0 && len(dst) != 0 {
		if p.h.children[p.id] != p {
			return 0, io.EOF
		}
		p.ready.Wait()
	}
	if out.closed {
		return 0, io.ErrClosedPipe
	}
	if len(dst) == 0 {
		return 0, nil
	}
	line := p.output.lines[0]
	n := copy(dst, line[p.offset:])
	p.offset += n
	if p.offset == len(line) {
		p.output.pop()
		p.offset = 0
	}
	return n, nil
}

func (out *childOutput) Close() error {
	p := out.p
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	out.closed = true
	p.output = outputFrames{}
	p.ready.Broadcast()
	p.stopLocked(wsholdergo.ExitStatus{Code: -1, Reason: "stdout_closed"})
	return nil
}
