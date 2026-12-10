package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var errFileWatchCap = errors.New("file watch capacity reached")

type fileWatchTimer interface{ Stop() bool }
type fileWatchClock interface {
	AfterFunc(time.Duration, func()) fileWatchTimer
}
type realFileWatchClock struct{}

func (realFileWatchClock) AfterFunc(d time.Duration, f func()) fileWatchTimer {
	return time.AfterFunc(d, f)
}

type fileWatchPending struct{ timer fileWatchTimer }
type fileWatchSubscription struct {
	change chan struct{}
	end    chan string
}
type fileWatchEntry struct {
	path string
	// ready publishes a single startup result to all subscribers of this reservation.
	ready                 chan struct{}
	startErr              error
	generation            atomic.Uint64
	subscribers           map[*fileWatchSubscription]bool
	changed, failed, done chan struct{}
	stop                  func()
	debounce, grace       *fileWatchPending
}

// fileWatchHub holds only active subscriptions, with no polling or idle timers.
// Native callbacks only signal buffered channels; all stats and shutdown run
// elsewhere so stop can safely join the native watcher.
type fileWatchHub struct {
	mu              sync.Mutex
	entries         map[string]*fileWatchEntry
	maxPaths        int
	debounce, grace time.Duration
	start           func(string, func(), func()) (func(), error)
	lstat           func(string) (os.FileInfo, error)
	clock           fileWatchClock
}

func newFileWatchHub() *fileWatchHub {
	return &fileWatchHub{
		entries: make(map[string]*fileWatchEntry), maxPaths: fileWatchMaxPaths,
		debounce: fileWatchDebounce, grace: fileWatchGrace,
		start: wsdirwatch.StartFile, lstat: os.Lstat, clock: realFileWatchClock{},
	}
}

func (d *Daemon) fileWatchHub() *fileWatchHub {
	d.fileWatchOnce.Do(func() {
		if d.fileWatches == nil {
			d.fileWatches = newFileWatchHub()
		}
	})
	return d.fileWatches
}

func fileWatchSignal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (h *fileWatchHub) subscribe(path string) (*fileWatchSubscription, func(), error) {
	sub := &fileWatchSubscription{change: make(chan struct{}, 1), end: make(chan string, 1)}
	h.mu.Lock()
	e := h.entries[path]
	if e == nil {
		if len(h.entries) >= h.maxPaths {
			h.mu.Unlock()
			return nil, nil, errFileWatchCap
		}
		e = &fileWatchEntry{
			path: path, subscribers: make(map[*fileWatchSubscription]bool),
			ready: make(chan struct{}), changed: make(chan struct{}, 1), failed: make(chan struct{}, 1), done: make(chan struct{}),
		}
		h.entries[path] = e
		e.subscribers[sub] = true
		h.mu.Unlock()
		stop, err := h.start(path, func() { e.generation.Add(1); fileWatchSignal(e.changed) }, func() { e.generation.Add(1); fileWatchSignal(e.failed) })
		h.mu.Lock()
		e.startErr = err
		close(e.ready)
		if err != nil {
			delete(h.entries, path)
			h.mu.Unlock()
			return nil, nil, err
		}
		var stopOnce sync.Once
		e.stop = func() { stopOnce.Do(stop) }
		go h.run(e)
	} else {
		e.subscribers[sub] = true
		h.mu.Unlock()
		<-e.ready
		h.mu.Lock()
		if e.startErr != nil {
			h.mu.Unlock()
			return nil, nil, e.startErr
		}
	}
	h.mu.Unlock()
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			h.mu.Lock()
			delete(e.subscribers, sub)
			last := len(e.subscribers) == 0
			if last {
				h.removeLocked(e)
			}
			h.mu.Unlock()
			if last {
				e.stop()
			}
		})
	}
	return sub, release, nil
}

func (h *fileWatchHub) run(e *fileWatchEntry) {
	defer e.stop()
	for {
		select {
		case <-e.done:
			return
		case <-e.changed:
			h.mu.Lock()
			if h.entries[e.path] == e && e.debounce == nil {
				pending := &fileWatchPending{}
				e.debounce = pending
				pending.timer = h.clock.AfterFunc(h.debounce, func() { h.burst(e, pending) })
			}
			h.mu.Unlock()
		case <-e.failed:
			h.mu.Lock()
			if h.entries[e.path] == e {
				generation := e.generation.Load()
				h.mu.Unlock()
				_, err := h.stat(filepath.Dir(e.path))
				h.mu.Lock()
				if h.entries[e.path] != e {
					h.mu.Unlock()
					return
				}
				if e.generation.Load() != generation {
					h.mu.Unlock()
					fileWatchSignal(e.failed)
					continue
				}
				reason := fileWatchEndFailed
				if os.IsNotExist(err) {
					reason = fileWatchEndDeleted
				}
				h.endLocked(e, reason)
			}
			h.mu.Unlock()
			return
		}
	}
}

// stat counts precisely the one event-driven existence probe at each boundary.
func (h *fileWatchHub) stat(path string) (os.FileInfo, error) {
	wsstate.CountFileIO("stat")
	return h.lstat(path)
}

func (h *fileWatchHub) burst(e *fileWatchEntry, pending *fileWatchPending) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries[e.path] != e || e.debounce != pending {
		return
	}
	generation := e.generation.Load()
	h.mu.Unlock()
	_, err := h.stat(e.path)
	h.mu.Lock()
	if h.entries[e.path] != e || e.debounce != pending {
		return
	}
	if e.generation.Load() != generation {
		pending.timer = h.clock.AfterFunc(h.debounce, func() { h.burst(e, pending) })
		return
	}
	e.debounce = nil
	switch {
	case err == nil:
		h.cancel(&e.grace)
		h.changeLocked(e)
	case os.IsNotExist(err):
		if e.grace == nil {
			grace := &fileWatchPending{}
			e.grace = grace
			grace.timer = h.clock.AfterFunc(h.grace, func() { h.expire(e, grace) })
		}
	default:
		h.endLocked(e, fileWatchEndFailed)
	}
}

func (h *fileWatchHub) expire(e *fileWatchEntry, pending *fileWatchPending) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.entries[e.path] != e || e.grace != pending {
		return
	}
	generation := e.generation.Load()
	h.mu.Unlock()
	_, err := h.stat(e.path)
	h.mu.Lock()
	if h.entries[e.path] != e || e.grace != pending {
		return
	}
	if e.generation.Load() != generation {
		pending.timer = h.clock.AfterFunc(h.debounce, func() { h.expire(e, pending) })
		return
	}
	e.grace = nil
	switch {
	case err == nil:
		// A recreate may already have queued another debounce. This observation
		// reconciles it once, without a duplicate change from that pending timer.
		h.cancel(&e.debounce)
		h.changeLocked(e)
	case os.IsNotExist(err):
		h.endLocked(e, fileWatchEndDeleted)
	default:
		h.endLocked(e, fileWatchEndFailed)
	}
}

func (h *fileWatchHub) changeLocked(e *fileWatchEntry) {
	for sub := range e.subscribers {
		fileWatchSignal(sub.change)
	}
}
func (h *fileWatchHub) endLocked(e *fileWatchEntry, reason string) {
	h.removeLocked(e)
	for sub := range e.subscribers {
		sub.end <- reason
	}
}
func (h *fileWatchHub) cancel(p **fileWatchPending) {
	if *p != nil {
		(*p).timer.Stop()
		*p = nil
	}
}
func (h *fileWatchHub) removeLocked(e *fileWatchEntry) {
	if h.entries[e.path] != e {
		return
	}
	delete(h.entries, e.path)
	h.cancel(&e.debounce)
	h.cancel(&e.grace)
	close(e.done)
}
