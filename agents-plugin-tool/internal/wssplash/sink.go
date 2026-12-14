package wssplash

import (
	"io"
	"sync"
)

const sinkQueueCap = 32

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
	onClose     func()
	queue       []Event
	closed      bool
	broken      bool
	readyQueued bool
	notify      chan struct{}
	done        chan struct{}
	closeOnce   sync.Once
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

// Report enqueues a canonical startup stage for asynchronous delivery.
// Unknown stages are ignored. Report is strictly O(1) and never blocks even if
// the underlying writer stalls.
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

// Close closes the sink and underlying writer immediately without blocking on a
// stalled writer goroutine. Close is idempotent and nil-safe.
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
	s.closeOnce.Do(func() {
		if s.w != nil {
			_ = s.w.Close()
		}
		if s.onClose != nil {
			s.onClose()
		}
	})
}

func (s *Sink) run() {
	defer func() {
		s.closeWriter()
		close(s.done)
	}()
	for {
		ev, ok := s.nextEvent()
		if !ok {
			return
		}
		if err := EncodeEvent(s.w, ev); err != nil {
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

func (s *Sink) nextEvent() (Event, bool) {
	for {
		s.mu.Lock()
		if s.closed || s.broken {
			s.mu.Unlock()
			return Event{}, false
		}
		if len(s.queue) > 0 {
			ev := s.queue[0]
			copy(s.queue, s.queue[1:])
			s.queue[len(s.queue)-1] = Event{}
			s.queue = s.queue[:len(s.queue)-1]
			s.mu.Unlock()
			return ev, true
		}
		s.mu.Unlock()

		<-s.notify
	}
}
