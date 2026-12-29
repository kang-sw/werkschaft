//go:build darwin

package wsdirwatch

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

const (
	darwinDirFlags  = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_ATTRIB | darwinNamespaceFlags
	darwinFileFlags = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_ATTRIB | darwinNamespaceFlags

	defaultMaxDarwinFileHandles = 128
)

var maxDarwinFileHandles = defaultMaxDarwinFileHandles

// Only the mux event loop accesses a watcher's mutable state. Start retains its
// bounded sibling enumeration; each enumerated entry has a private vnode fd.
type darwinWatcher struct {
	dir        string
	sub        *darwinSubscription
	nameToFile map[string]*darwinHandle
}

func platformStart(dir string, changed func(string), failed func()) (func(), error) {
	s, err := sharedDarwinSubscribe(dir, darwinDirFlags, changed, failed, func(s *darwinSubscription) error {
		w := &darwinWatcher{dir: s.dir.path, sub: s, nameToFile: make(map[string]*darwinHandle)}
		s.event, s.cleanup = w.event, w.closeAll
		return w.syncFiles()
	})
	if err != nil {
		return nil, err
	}
	return s.stop, nil
}

func platformNamespaceStart(dir string, invalid func()) (func(), error) {
	s, err := sharedDarwinSubscribe(dir, darwinNamespaceFlags, nil, invalid, nil)
	if err != nil {
		return nil, err
	}
	return s.stop, nil
}

func (w *darwinWatcher) syncFiles() error {
	return w.syncFilesAttempt(0)
}

func (w *darwinWatcher) syncFilesAttempt(attempt int) error {
	entries, err := wsstate.ReadDir(w.dir)
	if err != nil {
		return err
	}
	var fileNames []string
	present := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		present[name] = struct{}{}
		fileNames = append(fileNames, name)
	}
	if len(fileNames) > maxDarwinFileHandles {
		return fmt.Errorf("wsdirwatch: %s has %d files exceeding max %d watched handles: %w", w.dir, len(fileNames), maxDarwinFileHandles, errors.ErrUnsupported)
	}

	for name, h := range w.nameToFile {
		if _, ok := present[name]; !ok {
			delete(w.nameToFile, name)
			w.sub.q.closeHandle(h)
		}
	}

	for _, name := range fileNames {
		fullPath := filepath.Join(w.dir, name)
		old := w.nameToFile[name]
		if old != nil {
			var oldSt, curSt unix.Stat_t
			wsstate.CountFileIO("stat")
			if err := unix.Fstat(old.fd, &oldSt); err != nil {
				return err
			}
			wsstate.CountFileIO("stat")
			if err := unix.Stat(fullPath, &curSt); err != nil {
				if errors.Is(err, unix.ENOENT) && attempt == 0 {
					return w.syncFilesAttempt(1)
				}
				return err
			}
			if oldSt.Dev == curSt.Dev && oldSt.Ino == curSt.Ino {
				continue
			}
		}

		wsstate.CountFileIO("open")
		fd, err := unix.Open(fullPath, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			if errors.Is(err, unix.ENOENT) && attempt == 0 {
				return w.syncFilesAttempt(1)
			}
			return err
		}
		h, err := w.sub.q.armPrivate(fd, darwinFileFlags, w.sub, name)
		if err != nil {
			return err
		}
		// Arm the replacement before closing the old inode. Fetched events
		// refer to handle objects, so closing here cannot misroute the batch.
		w.sub.q.closeHandle(old)
		w.nameToFile[name] = h
	}
	return nil
}

func (w *darwinWatcher) closeAll() {
	for name, h := range w.nameToFile {
		delete(w.nameToFile, name)
		w.sub.q.closeHandle(h)
	}
}

func (w *darwinWatcher) event(h *darwinHandle, ev unix.Kevent_t) error {
	if ev.Flags&unix.EV_ERROR != 0 {
		return errors.New("wsdirwatch: directory vnode event failed")
	}
	if h == w.sub.dir.handle {
		if ev.Fflags&(unix.NOTE_WRITE|unix.NOTE_EXTEND|unix.NOTE_ATTRIB) != 0 {
			if err := w.syncFiles(); err != nil {
				return err
			}
			// Directory-level kqueue events have no added/removed child name.
			w.sub.emit("")
		}
		return nil
	}
	if ev.Fflags&darwinNamespaceFlags != 0 {
		delete(w.nameToFile, h.name)
		w.sub.q.closeHandle(h)
		if err := w.syncFiles(); err != nil {
			return err
		}
	}
	w.sub.emit(h.name)
	return nil
}
