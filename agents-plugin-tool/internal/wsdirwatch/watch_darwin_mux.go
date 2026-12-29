//go:build darwin

package wsdirwatch

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

const darwinNamespaceFlags = unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE

// This mutex protects only admission, commands and queue lifetime. All vnode
// state, relative opens/stats, descriptor closes and callbacks belong to run.
// In particular, no callback runs under this mutex: callers may stop while
// holding their own cache locks.
var darwinMux struct {
	sync.Mutex
	active *darwinEventQueue
}

type darwinCommand struct {
	apply func() error
	done  chan error
}

type darwinEventQueue struct {
	kq       int
	done     chan struct{}
	commands []*darwinCommand
	refs     int // includes admissions in progress; protected by darwinMux
	draining bool
	closed   bool
	broken   error

	// Event-loop-owned state. A handle object is also its generation token.
	paths   map[string]*darwinWatchPath
	handles map[int]*darwinHandle
}

type darwinHandle struct {
	fd   int
	live bool
	dir  *darwinWatchPath
	sub  *darwinSubscription
	name string
}

type darwinWatchPath struct {
	path        string
	handle      *darwinHandle
	mask        uint32
	retired     bool
	subscribers map[*darwinSubscription]struct{}
}

type darwinSubscription struct {
	q       *darwinEventQueue
	dir     *darwinWatchPath
	flags   uint32
	changed func(string)
	failed  func()
	event   func(*darwinHandle, unix.Kevent_t) error
	cleanup func()
	invalid bool // event-loop-owned
	stopped atomic.Bool
	once    sync.Once
}

func acquireDarwinQueue() (*darwinEventQueue, error) {
	for {
		darwinMux.Lock()
		q := darwinMux.active
		if q != nil && q.draining {
			darwinMux.Unlock()
			<-q.done
			continue
		}
		if q != nil && q.broken != nil {
			err := q.broken
			darwinMux.Unlock()
			return nil, err
		}
		if q == nil {
			wsstate.CountFileIO("open")
			kq, err := unix.Kqueue()
			if err != nil {
				darwinMux.Unlock()
				return nil, err
			}
			unix.CloseOnExec(kq)
			if _, err = unix.Kevent(kq, []unix.Kevent_t{{
				Ident: 1, Filter: unix.EVFILT_USER, Flags: unix.EV_ADD | unix.EV_CLEAR,
			}}, nil, nil); err != nil {
				_ = unix.Close(kq)
				darwinMux.Unlock()
				return nil, err
			}
			q = &darwinEventQueue{kq: kq, done: make(chan struct{}),
				paths: make(map[string]*darwinWatchPath), handles: make(map[int]*darwinHandle)}
			darwinMux.active = q
			go q.run()
		}
		q.refs++
		darwinMux.Unlock()
		return q, nil
	}
}

// Called with darwinMux held, so shutdown cannot close/reuse kq during trigger.
func (q *darwinEventQueue) wakeLocked() {
	if q.closed || q.broken != nil {
		return
	}
	for {
		_, err := unix.Kevent(q.kq, []unix.Kevent_t{{
			Ident: 1, Filter: unix.EVFILT_USER, Fflags: unix.NOTE_TRIGGER,
		}}, nil, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			q.broken = err
		}
		return
	}
}

// call is also a barrier for tests inspecting event-loop-owned state. It must
// never be called from an event-loop callback (the same rule as public stop).
func (q *darwinEventQueue) call(apply func() error) error {
	c := &darwinCommand{apply: apply, done: make(chan error, 1)}
	darwinMux.Lock()
	if !q.closed && q.broken == nil {
		q.commands = append(q.commands, c)
		q.wakeLocked()
	}
	darwinMux.Unlock()
	select {
	case err := <-c.done:
		return err
	case <-q.done:
		darwinMux.Lock()
		err := q.broken
		darwinMux.Unlock()
		if err == nil {
			err = errors.New("wsdirwatch: shared kqueue closed")
		}
		return err
	}
}

func (q *darwinEventQueue) release() {
	darwinMux.Lock()
	q.refs--
	last := q.refs == 0
	if last {
		// Seal admission before waiting: a new subscriber cannot extend the
		// lifetime of the queue that this last stop promises to join.
		q.draining = true
		q.wakeLocked()
	}
	darwinMux.Unlock()
	if last {
		<-q.done
	}
}

func sharedDarwinSubscribe(path string, flags uint32, changed func(string), failed func(), setup func(*darwinSubscription) error) (*darwinSubscription, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	q, err := acquireDarwinQueue()
	if err != nil {
		return nil, err
	}
	s := &darwinSubscription{q: q, flags: flags, changed: changed, failed: failed}
	err = q.call(func() error {
		p := q.paths[filepath.Clean(abs)]
		if p == nil {
			wsstate.CountFileIO("open")
			fd, err := unix.Open(abs, unix.O_EVTONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			p = &darwinWatchPath{path: filepath.Clean(abs), subscribers: make(map[*darwinSubscription]struct{})}
			p.handle = &darwinHandle{fd: fd, live: true, dir: p}
			q.paths[p.path], q.handles[fd] = p, p.handle
		}
		s.dir = p
		p.subscribers[s] = struct{}{}
		if err := q.setMask(p, p.mask|flags); err != nil {
			q.detach(s)
			return err
		}
		if setup != nil {
			if err := setup(s); err != nil {
				q.detach(s)
				return err
			}
		}
		return nil
	})
	if err != nil {
		// On a queue failure, join its cleanup before releasing the reservation.
		s.stop()
		return nil, err
	}
	return s, nil
}

func (s *darwinSubscription) stop() {
	s.once.Do(func() {
		s.stopped.Store(true)
		if err := s.q.call(func() error { s.q.detach(s); return nil }); err != nil {
			<-s.q.done
		}
		s.q.release()
	})
}

func (s *darwinSubscription) emit(name string) {
	if !s.invalid && !s.stopped.Load() && s.changed != nil {
		s.changed(name)
	}
}

func (s *darwinSubscription) invalidate() {
	if s.invalid {
		return
	}
	s.invalid = true
	if s.cleanup != nil {
		s.cleanup()
	}
	if !s.stopped.Load() && s.failed != nil {
		s.failed()
	}
}

func (q *darwinEventQueue) setMask(p *darwinWatchPath, mask uint32) error {
	if p.mask == mask {
		return nil
	}
	wsstate.CountFileIO("watch")
	// Update the existing knote in place, never EV_DELETE/EV_ADD. EV_ADD
	// changes the interest mask without discarding accumulated vnode fflags.
	_, err := unix.Kevent(q.kq, []unix.Kevent_t{{Ident: uint64(p.handle.fd),
		Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR, Fflags: mask}}, nil, nil)
	if err == nil {
		p.mask = mask
	}
	return err
}

func (q *darwinEventQueue) detach(s *darwinSubscription) {
	if s.cleanup != nil {
		s.cleanup()
	}
	p := s.dir
	if p == nil {
		return
	}
	delete(p.subscribers, s)
	if p.retired {
		return // A replacement path may already belong to a fresh generation.
	}
	if len(p.subscribers) == 0 {
		if q.paths[p.path] == p {
			delete(q.paths, p.path)
		}
		p.retired = true
		q.closeHandle(p.handle)
		return
	}
	var mask uint32
	for sub := range p.subscribers {
		mask |= sub.flags
	}
	if err := q.setMask(p, mask); err != nil {
		q.breakQueue(err)
	}
}

func (q *darwinEventQueue) armPrivate(fd int, flags uint32, s *darwinSubscription, name string) (*darwinHandle, error) {
	wsstate.CountFileIO("watch")
	_, err := unix.Kevent(q.kq, []unix.Kevent_t{{Ident: uint64(fd),
		Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR, Fflags: flags}}, nil, nil)
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	h := &darwinHandle{fd: fd, live: true, sub: s, name: name}
	q.handles[fd] = h
	return h, nil
}

func (q *darwinEventQueue) closeHandle(h *darwinHandle) {
	if h != nil && h.live {
		h.live = false
		delete(q.handles, h.fd)
		_ = unix.Close(h.fd) // close also removes the knote and its pending events
		h.fd = -1
	}
}

func (q *darwinEventQueue) invalidateTree(path string) {
	prefix := path
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	var retired []*darwinWatchPath
	for name, p := range q.paths {
		if name == path || strings.HasPrefix(name, prefix) {
			delete(q.paths, name)
			p.retired = true
			retired = append(retired, p)
		}
	}
	// Retire the entire tree before delivering any invalidation. Relative
	// Openat/Fstatat operations run on this loop too, so none can still be
	// borrowing these directory descriptors when they are closed here.
	for _, p := range retired {
		q.closeHandle(p.handle)
		for s := range p.subscribers {
			s.invalidate()
		}
	}
}

func (q *darwinEventQueue) dispatchBatch(events []unix.Kevent_t) {
	type delivery struct {
		h  *darwinHandle
		ev unix.Kevent_t
	}
	batch := make([]delivery, 0, len(events))
	for _, ev := range events {
		if ev.Filter == unix.EVFILT_VNODE {
			if h := q.handles[int(ev.Ident)]; h != nil {
				batch = append(batch, delivery{h, ev})
			}
		}
	}
	// Resolve every fd before any callback can close/rearm one. Check namespace
	// events first, so a child cannot rearm through an already detached parent.
	for _, d := range batch {
		if p := d.h.dir; p != nil && !p.retired &&
			(d.ev.Flags&unix.EV_ERROR != 0 || d.ev.Fflags&darwinNamespaceFlags != 0) {
			q.invalidateTree(p.path)
		}
	}
	for _, d := range batch {
		if !d.h.live {
			continue
		}
		deliver := func(s *darwinSubscription) {
			if !s.invalid && !s.stopped.Load() && s.event != nil {
				if err := s.event(d.h, d.ev); err != nil {
					s.invalidate()
				}
			}
		}
		if p := d.h.dir; p != nil {
			for s := range p.subscribers {
				if d.ev.Fflags&s.flags != 0 {
					deliver(s)
				}
			}
		} else {
			deliver(d.h.sub)
		}
	}
}

func (q *darwinEventQueue) breakQueue(err error) {
	darwinMux.Lock()
	if q.broken == nil {
		q.broken = err
	}
	darwinMux.Unlock()
}

func (q *darwinEventQueue) drain() error {
	var events [64]unix.Kevent_t
	zero := unix.Timespec{}
	for {
		n, err := unix.Kevent(q.kq, nil, events[:], &zero)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		q.dispatchBatch(events[:n])
		// One fetched batch is the reuse barrier. Waiting for an empty kernel
		// queue would starve stop/admission under continuous unrelated writes.
		// Unfetched events remain attached to their knotes across mask updates;
		// namespace flags are always retained and invalidate late joiners too.
		return nil
	}
}

func (q *darwinEventQueue) run() {
	defer func() {
		for _, p := range q.paths {
			for s := range p.subscribers {
				s.invalidate()
			}
		}
		for _, h := range q.handles {
			q.closeHandle(h)
		}
		darwinMux.Lock()
		_ = unix.Close(q.kq)
		q.closed = true
		q.commands = nil
		if darwinMux.active == q {
			darwinMux.active = nil
		}
		close(q.done)
		darwinMux.Unlock()
	}()
	var events [64]unix.Kevent_t
	for {
		// NOTE_TRIGGER normally wakes immediately. A bounded kernel wait is
		// the failure backstop if triggering itself fails: never close a kqueue
		// beneath a concurrent kevent or leave command/stop waiters stranded.
		// This performs no filesystem polling or steady-state stats.
		timeout := unix.Timespec{Sec: 1}
		n, err := unix.Kevent(q.kq, nil, events[:], &timeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			q.breakQueue(err)
		} else {
			q.dispatchBatch(events[:n])
		}
		for {
			darwinMux.Lock()
			if q.broken != nil || q.draining {
				darwinMux.Unlock()
				return
			}
			var c *darwinCommand
			if len(q.commands) > 0 {
				c = q.commands[0]
				q.commands[0] = nil
				q.commands = q.commands[1:]
			}
			darwinMux.Unlock()
			if c == nil {
				break
			}
			// Consume pending namespace events before an admission or mask change.
			// Re-EV_ADD then preserves any flags arriving after this drain, and
			// the post-command drain invalidates late joiners on the old handle.
			if err := q.drain(); err != nil {
				q.breakQueue(err)
				return
			}
			err := c.apply()
			if drainErr := q.drain(); drainErr != nil {
				q.breakQueue(drainErr)
				return
			}
			c.done <- err
		}
	}
}
