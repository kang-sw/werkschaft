//go:build darwin

package wsdirwatch

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

// Unlike the directory watcher, this leaf never enumerates siblings.
type darwinFileWatcher struct {
	base    string
	dirFD   int
	fileFD  int
	kq      int
	mu      sync.Mutex
	kqDead  bool
	stopped atomic.Bool
	done    chan struct{}
	changed func(string)
	failed  func()
}

func platformFileLeaf(base string) directoryStarter {
	return func(dir string, changed func(string), failed func()) (func(), error) {
		wsstate.CountFileIO("open")
		dirFD, err := unix.Open(dir, unix.O_EVTONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		wsstate.CountFileIO("open")
		kq, err := unix.Kqueue()
		if err != nil {
			_ = unix.Close(dirFD)
			return nil, err
		}
		unix.CloseOnExec(kq)
		w := &darwinFileWatcher{
			base: base, dirFD: dirFD, fileFD: -1, kq: kq,
			done: make(chan struct{}), changed: changed, failed: failed,
		}
		wsstate.CountFileIO("watch")
		_, err = unix.Kevent(kq, []unix.Kevent_t{
			{Ident: uint64(dirFD), Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR,
				Fflags: unix.NOTE_WRITE | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE},
			{Ident: 1, Filter: unix.EVFILT_USER, Flags: unix.EV_ADD | unix.EV_CLEAR},
		}, nil, nil)
		if err == nil {
			err = w.armFile()
		}
		if err != nil {
			w.closeAll()
			return nil, err
		}
		go w.run()
		var once sync.Once
		return func() {
			once.Do(func() {
				w.stopped.Store(true)
				w.mu.Lock()
				if !w.kqDead {
					_, _ = unix.Kevent(w.kq, []unix.Kevent_t{{
						Ident: 1, Filter: unix.EVFILT_USER, Fflags: unix.NOTE_TRIGGER,
					}}, nil, nil)
				}
				w.mu.Unlock()
				<-w.done
			})
		}, nil
	}
}

// Open relative to the pinned parent and never follow a replacement symlink.
// Register the replacement before closing the old fd to avoid a watch gap.
func (w *darwinFileWatcher) armFile() error {
	wsstate.CountFileIO("open")
	fd, err := unix.Openat(w.dirFD, w.base, unix.O_EVTONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) {
		w.dropFile()
		return nil
	}
	if err != nil {
		return err
	}
	wsstate.CountFileIO("watch")
	if _, err := unix.Kevent(w.kq, []unix.Kevent_t{{
		Ident: uint64(fd), Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR,
		Fflags: darwinFileFlags | unix.NOTE_LINK,
	}}, nil, nil); err != nil {
		_ = unix.Close(fd)
		return err
	}
	w.dropFile()
	w.fileFD = fd
	return nil
}

func (w *darwinFileWatcher) dropFile() {
	if w.fileFD >= 0 {
		_ = unix.Close(w.fileFD)
		w.fileFD = -1
	}
}

// Only directory events need pathname stats; ordinary file writes do not.
func (w *darwinFileWatcher) syncFile() (bool, error) {
	var current, armed unix.Stat_t
	wsstate.CountFileIO("stat")
	err := unix.Fstatat(w.dirFD, w.base, &current, unix.AT_SYMLINK_NOFOLLOW)
	absent := errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP)
	if err != nil && !absent {
		return false, err
	}
	absent = absent || current.Mode&unix.S_IFMT == unix.S_IFLNK
	if absent {
		changed := w.fileFD >= 0
		w.dropFile()
		return changed, nil
	}
	if w.fileFD >= 0 {
		wsstate.CountFileIO("stat")
		if err := unix.Fstat(w.fileFD, &armed); err != nil {
			return false, err
		}
		if armed.Dev == current.Dev && armed.Ino == current.Ino {
			return false, nil
		}
	}
	return true, w.armFile()
}

func (w *darwinFileWatcher) closeAll() {
	w.mu.Lock()
	if !w.kqDead {
		w.kqDead = true
		_ = unix.Close(w.kq)
	}
	w.mu.Unlock()
	w.dropFile()
	if w.dirFD >= 0 {
		_ = unix.Close(w.dirFD)
		w.dirFD = -1
	}
}

func (w *darwinFileWatcher) run() {
	defer func() { w.closeAll(); close(w.done) }()
	fail := func() {
		w.closeAll()
		if !w.stopped.Load() && w.failed != nil {
			w.failed()
		}
	}
	// Consume one event at a time: re-arming can close/reuse an fd, so a
	// previously fetched batch could otherwise mistake a stale event for it.
	var events [1]unix.Kevent_t
	for {
		n, err := unix.Kevent(w.kq, nil, events[:], nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if w.stopped.Load() {
			return
		}
		if err != nil {
			fail()
			return
		}
		if n == 0 {
			continue
		}
		ev := events[0]
		if ev.Filter == unix.EVFILT_USER {
			return
		}
		if ev.Flags&unix.EV_ERROR != 0 {
			fail()
			return
		}
		if ev.Filter != unix.EVFILT_VNODE {
			continue
		}
		var changed bool
		if ev.Ident == uint64(w.dirFD) {
			if ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_REVOKE) != 0 {
				fail()
				return
			}
			if ev.Fflags&unix.NOTE_WRITE != 0 {
				changed, err = w.syncFile()
			}
		} else if w.fileFD >= 0 && ev.Ident == uint64(w.fileFD) {
			changed = true
			if ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_REVOKE) != 0 {
				w.dropFile()
				err = w.armFile()
			} else if ev.Fflags&unix.NOTE_LINK != 0 {
				_, err = w.syncFile()
			}
		}
		if err != nil {
			fail()
			return
		}
		if changed && !w.stopped.Load() && w.changed != nil {
			w.changed(w.base)
		}
	}
}
