//go:build darwin

package wsdirwatch

import (
	"errors"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

// Unlike the directory watcher, this leaf never enumerates siblings. All its
// operations run on the mux loop, pinning the shared parent during relative I/O.
type darwinFileWatcher struct {
	base    string
	sub     *darwinSubscription
	file    *darwinHandle
	symlink bool
	link    unix.Stat_t
}

func platformFileLeaf(base string) directoryStarter {
	return func(dir string, changed func(string), failed func()) (func(), error) {
		s, err := sharedDarwinSubscribe(dir, unix.NOTE_WRITE|darwinNamespaceFlags, changed, failed, func(s *darwinSubscription) error {
			w := &darwinFileWatcher{base: base, sub: s}
			s.event, s.cleanup = w.event, w.dropFile
			return w.armFile()
		})
		if err != nil {
			return nil, err
		}
		return s.stop, nil
	}
}

// Open relative to the pinned parent and never follow a replacement symlink.
// Register the replacement before closing the old fd to avoid a watch gap.
func (w *darwinFileWatcher) armFile() error {
	wsstate.CountFileIO("open")
	fd, err := unix.Openat(w.sub.dir.handle.fd, w.base, unix.O_EVTONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) {
		w.dropFile()
		w.symlink = errors.Is(err, unix.ELOOP)
		return nil
	}
	if err != nil {
		return err
	}
	h, err := w.sub.q.armPrivate(fd, darwinFileFlags|unix.NOTE_LINK, w.sub, w.base)
	if err != nil {
		return err
	}
	w.dropFile()
	w.file = h
	w.symlink = false
	return nil
}

func (w *darwinFileWatcher) dropFile() {
	w.sub.q.closeHandle(w.file)
	w.file = nil
}

// Only directory events need pathname stats; ordinary file writes do not.
func (w *darwinFileWatcher) syncFile() (bool, error) {
	var current, armed unix.Stat_t
	wsstate.CountFileIO("stat")
	err := unix.Fstatat(w.sub.dir.handle.fd, w.base, &current, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) {
		changed := w.file != nil || w.symlink
		w.dropFile()
		w.symlink = false
		return changed, nil
	}
	if err != nil {
		return false, err
	}
	if current.Mode&unix.S_IFMT == unix.S_IFLNK {
		// Missing -> symlink is a namespace change too. Treating both as
		// absence would let callers cache a missing config/component forever.
		changed := w.file != nil || !w.symlink || current.Dev != w.link.Dev || current.Ino != w.link.Ino
		w.dropFile()
		w.symlink, w.link = true, current
		return changed, nil
	}
	if w.file != nil {
		wsstate.CountFileIO("stat")
		if err := unix.Fstat(w.file.fd, &armed); err != nil {
			return false, err
		}
		if armed.Dev == current.Dev && armed.Ino == current.Ino {
			return false, nil
		}
	}
	return true, w.armFile()
}

func (w *darwinFileWatcher) event(h *darwinHandle, ev unix.Kevent_t) error {
	if ev.Flags&unix.EV_ERROR != 0 {
		return errors.New("wsdirwatch: file vnode event failed")
	}
	var changed bool
	var err error
	if h == w.sub.dir.handle {
		if ev.Fflags&unix.NOTE_WRITE != 0 {
			changed, err = w.syncFile()
		}
	} else if h == w.file {
		changed = true
		if ev.Fflags&darwinNamespaceFlags != 0 {
			w.dropFile()
			err = w.armFile()
		} else if ev.Fflags&unix.NOTE_LINK != 0 {
			_, err = w.syncFile()
		}
	}
	if err != nil {
		return err
	}
	if changed {
		w.sub.emit(w.base)
	}
	return nil
}
