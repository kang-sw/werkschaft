package wssplash

import (
	"io"
	"sync"
	"time"
)

const (
	sinkQueueCap = 32

	// DefaultReadyDrainTimeout bounds how long a healthy startup lets the
	// background writer finish flushing StageReady before falling back to an
	// immediate close on a stalled pipe.
	DefaultReadyDrainTimeout = 2 * time.Second
)

var closedSinkChan = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// Sink asynchronously streams startup stage events over a pipe without blocking
// daemon startup. All methods are nil-safe, O(1), non-blocking, and fail-open.
type Sink struct {
	mu          sync.Mutex
	w           io.WriteCloser
	wClosed     bool
	onClose     func()
	onCloseDone bool
	queue       []Event
	closed      bool
	broken      bool
	readyQueued bool
	finishArmed bool
	notify      chan struct{}
	done        chan struct{}
}

// NewSink creates an asynchronous stage event sink over w. Returns nil when w is nil.
func NewSink(w io.WriteCloser) *Sink {
	return NewSinkWithClose(w, nil)
}

// NewSinkWithClose creates an asynchronous stage event sink over w and runs
// onClose at most once when the writer closes. Returns nil when w is nil.
func NewSinkWithClose(w io.WriteCloser, onClose func()) *Sink {
	if w == nil {
		return nil
	}
	s := &Sink{
		w:       w,
		onClose: onClose,
		queue:   make([]Event, 0, 8),
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	go s.run()
	return s
}

func newAsyncSink(starter func() (startedProcess, error), onClose func()) *Sink {
	if starter == nil {
		return nil
	}
	s := &Sink{
		onClose: onClose,
		queue:   make([]Event, 0, 8),
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	go s.runAsync(starter)
	return s
}

// Report enqueues a canonical startup stage for asynchronous delivery.
// Unknown stages are ignored. Report is strictly O(1) and never blocks even if
// the underlying writer stalls or helper process creation is still in flight.
func (s *Sink) Report(stage string) {
	if s == nil {
		return
	}
	ev, ok := EventForStage(stage)
	if !ok {
		return
	}

	s.mu.Lock()
	if s.closed || s.broken || s.readyQueued {
		s.mu.Unlock()
		return
	}
	if len(s.queue) >= sinkQueueCap {
		// Drop the oldest non-ready event so StageReady is never evicted and
		// memory stays bounded at sinkQueueCap.
		dropIdx := -1
		for i := range s.queue {
			if s.queue[i].Stage != StageReady {
				dropIdx = i
				break
			}
		}
		if dropIdx < 0 {
			s.mu.Unlock()
			return
		}
		copy(s.queue[dropIdx:], s.queue[dropIdx+1:])
		s.queue[len(s.queue)-1] = ev
	} else {
		s.queue = append(s.queue, ev)
	}
	if ev.Stage == StageReady {
		s.readyQueued = true
	}
	s.mu.Unlock()

	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// Finish lets the background writer deliver any queued stages (including
// StageReady, after which the writer auto-closes) while arming a bounded
// fallback that calls Close if the writer stalls past timeout. Finish returns
// immediately and is nil-safe and idempotent.
func (s *Sink) Finish(timeout time.Duration) {
	s.finishWithTimer(timeout, defaultNewTimer)
}

func (s *Sink) finishWithTimer(timeout time.Duration, newTimer TimerFactory) {
	if s == nil {
		return
	}
	if timeout <= 0 {
		s.Close()
		return
	}
	s.mu.Lock()
	if s.closed || s.broken || s.finishArmed {
		s.mu.Unlock()
		return
	}
	s.finishArmed = true
	s.mu.Unlock()

	select {
	case <-s.done:
		return
	default:
	}
	if newTimer == nil {
		newTimer = defaultNewTimer
	}
	timer := newTimer(timeout)
	go func() {
		defer timer.Stop()
		select {
		case <-s.done:
			return
		case <-timer.C():
			s.Close()
		}
	}()
}

// Close closes the sink and underlying writer immediately without blocking on a
// stalled writer goroutine or in-flight helper launch. Close is idempotent and
// nil-safe.
func (s *Sink) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.queue = nil
	s.mu.Unlock()

	select {
	case s.notify <- struct{}{}:
	default:
	}
	s.closeWriter()
}

// Done returns a channel closed once the background writer goroutine exits.
// A nil Sink returns an already-closed channel.
func (s *Sink) Done() <-chan struct{} {
	if s == nil {
		return closedSinkChan
	}
	return s.done
}

func (s *Sink) closeWriter() {
	var w io.WriteCloser
	var onClose func()
	s.mu.Lock()
	if s.w != nil && !s.wClosed {
		w = s.w
		s.wClosed = true
	}
	if !s.onCloseDone && s.onClose != nil {
		onClose = s.onClose
		s.onCloseDone = true
	}
	s.mu.Unlock()

	if w != nil {
		_ = w.Close()
	}
	if onClose != nil {
		onClose()
	}
}

func (s *Sink) runAsync(starter func() (startedProcess, error)) {
	defer func() {
		s.closeWriter()
		close(s.done)
	}()

	s.mu.Lock()
	skip := s.closed || s.broken || s.readyQueued
	if skip {
		s.closed = true
		s.queue = nil
	}
	s.mu.Unlock()
	if skip {
		return
	}

	proc, err := starter()
	if err != nil || proc.stdin == nil {
		if proc.stdin != nil {
			_ = proc.stdin.Close()
		}
		if proc.kill != nil {
			_ = proc.kill()
		}
		if proc.wait != nil {
			_ = proc.wait()
		}
		s.mu.Lock()
		s.broken = true
		s.queue = nil
		s.mu.Unlock()
		return
	}

	s.mu.Lock()
	abortedOrDone := s.closed || s.broken || s.readyQueued
	if !abortedOrDone {
		s.w = proc.stdin
	} else {
		s.closed = true
		s.queue = nil
	}
	s.mu.Unlock()

	if abortedOrDone {
		_ = proc.stdin.Close()
		if proc.kill != nil {
			_ = proc.kill()
		}
		if proc.wait != nil {
			_ = proc.wait()
		}
		return
	}

	if proc.wait != nil {
		go func() {
			_ = proc.wait()
		}()
	}
	s.runLoop()
}

func (s *Sink) run() {
	defer func() {
		s.closeWriter()
		close(s.done)
	}()
	s.runLoop()
}

func (s *Sink) runLoop() {
	for {
		ev, w, ok := s.nextEvent()
		if !ok || w == nil {
			return
		}
		if err := EncodeEvent(w, ev); err != nil {
			s.mu.Lock()
			s.broken = true
			s.queue = nil
			s.mu.Unlock()
			return
		}
		if ev.Stage == StageReady {
			s.mu.Lock()
			s.closed = true
			s.queue = nil
			s.mu.Unlock()
			return
		}
	}
}

func (s *Sink) nextEvent() (Event, io.WriteCloser, bool) {
	for {
		s.mu.Lock()
		if s.closed || s.broken {
			s.mu.Unlock()
			return Event{}, nil, false
		}
		if len(s.queue) > 0 {
			ev := s.queue[0]
			copy(s.queue, s.queue[1:])
			s.queue[len(s.queue)-1] = Event{}
			s.queue = s.queue[:len(s.queue)-1]
			w := s.w
			s.mu.Unlock()
			return ev, w, true
		}
		s.mu.Unlock()

		<-s.notify
	}
}
