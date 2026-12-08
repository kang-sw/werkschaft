//go:build darwin

package wsdirwatch

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

const (
	darwinDirFlags  = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_ATTRIB | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE
	darwinFileFlags = unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_ATTRIB | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE

	defaultMaxDarwinFileHandles = 128
)

var maxDarwinFileHandles = defaultMaxDarwinFileHandles

type darwinWatcher struct {
	dir     string
	dirFD   int
	kq      int
	mu      sync.Mutex
	kqDead  bool
	stopped atomic.Bool
	done    chan struct{}

	nameToFD map[string]int
	fdToName map[int]string

	changed func(string)
	failed  func()
}

func platformStart(dir string, changed func(string), failed func()) (func(), error) {
	return startDarwinDirectory(dir, changed, failed, false)
}

func platformNamespaceStart(dir string, invalid func()) (func(), error) {
	return startDarwinDirectory(dir, nil, invalid, true)
}

func startDarwinDirectory(dir string, changed func(string), failed func(), namespace bool) (func(), error) {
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

	wsstate.CountFileIO("watch")
	flags := uint32(darwinDirFlags)
	if namespace {
		flags = unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE
	}
	initial := []unix.Kevent_t{
		{
			Ident:  uint64(dirFD),
			Filter: unix.EVFILT_VNODE,
			Flags:  unix.EV_ADD | unix.EV_CLEAR,
			Fflags: flags,
		},
		{
			Ident:  1,
			Filter: unix.EVFILT_USER,
			Flags:  unix.EV_ADD | unix.EV_CLEAR,
		},
	}
	if _, err := unix.Kevent(kq, initial, nil, nil); err != nil {
		_ = unix.Close(kq)
		_ = unix.Close(dirFD)
		return nil, err
	}

	w := &darwinWatcher{
		dir:      dir,
		dirFD:    dirFD,
		kq:       kq,
		done:     make(chan struct{}),
		nameToFD: make(map[string]int),
		fdToName: make(map[int]string),
		changed:  changed,
		failed:   failed,
	}

	if !namespace {
		if err := w.syncFiles(); err != nil {
			w.closeAll()
			return nil, err
		}
	}

	go w.run()

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			w.stopped.Store(true)
			w.mu.Lock()
			if !w.kqDead {
				_, _ = unix.Kevent(w.kq, []unix.Kevent_t{{
					Ident:  1,
					Filter: unix.EVFILT_USER,
					Fflags: unix.NOTE_TRIGGER,
				}}, nil, nil)
			}
			w.mu.Unlock()
			<-w.done
		})
	}
	return stop, nil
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

	for name, fd := range w.nameToFD {
		if _, ok := present[name]; !ok {
			delete(w.nameToFD, name)
			delete(w.fdToName, fd)
			_ = unix.Close(fd)
		}
	}

	for _, name := range fileNames {
		fullPath := filepath.Join(w.dir, name)
		oldFD, exists := w.nameToFD[name]
		if exists {
			var oldSt, curSt unix.Stat_t
			wsstate.CountFileIO("stat")
			if err := unix.Fstat(oldFD, &oldSt); err != nil {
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
		wsstate.CountFileIO("watch")
		if _, err := unix.Kevent(w.kq, []unix.Kevent_t{{
			Ident:  uint64(fd),
			Filter: unix.EVFILT_VNODE,
			Flags:  unix.EV_ADD | unix.EV_CLEAR,
			Fflags: darwinFileFlags,
		}}, nil, nil); err != nil {
			_ = unix.Close(fd)
			return err
		}

		// Replace oldFD only after the new vnode is armed so atomic renames
		// (or hardlinked files) never leave a stale inode or unwatched gap.
		if exists {
			delete(w.fdToName, oldFD)
			_ = unix.Close(oldFD)
		}
		w.nameToFD[name] = fd
		w.fdToName[fd] = name
	}
	return nil
}

func (w *darwinWatcher) closeAll() {
	w.mu.Lock()
	if !w.kqDead {
		w.kqDead = true
		_ = unix.Close(w.kq)
	}
	w.mu.Unlock()

	if w.dirFD >= 0 {
		_ = unix.Close(w.dirFD)
		w.dirFD = -1
	}
	for name, fd := range w.nameToFD {
		delete(w.nameToFD, name)
		delete(w.fdToName, fd)
		_ = unix.Close(fd)
	}
}

func (w *darwinWatcher) emitFailed() {
	if w.failed != nil {
		w.failed()
	}
}

func (w *darwinWatcher) run() {
	defer func() {
		w.closeAll()
		close(w.done)
	}()

	var events [64]unix.Kevent_t
	for {
		n, err := unix.Kevent(w.kq, nil, events[:], nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			if !w.stopped.Load() {
				w.closeAll()
				w.emitFailed()
			}
			return
		}
		if w.stopped.Load() {
			return
		}

		var (
			names      []string
			dirChanged bool
			needResync bool
			hasFailure bool
		)
		for _, ev := range events[:n] {
			if ev.Filter == unix.EVFILT_USER {
				return
			}
			if ev.Filter != unix.EVFILT_VNODE {
				continue
			}
			if ev.Ident == uint64(w.dirFD) {
				if ev.Flags&unix.EV_ERROR != 0 || ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_REVOKE) != 0 {
					hasFailure = true
					break
				}
				if ev.Fflags&(unix.NOTE_WRITE|unix.NOTE_EXTEND|unix.NOTE_ATTRIB) != 0 {
					dirChanged = true
				}
				continue
			}
			fd := int(ev.Ident)
			if name, ok := w.fdToName[fd]; ok {
				names = appendUniqueName(names, name)
				if ev.Flags&unix.EV_ERROR != 0 || ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_REVOKE) != 0 {
					delete(w.fdToName, fd)
					delete(w.nameToFD, name)
					_ = unix.Close(fd)
					needResync = true
				}
			}
		}

		if hasFailure {
			w.closeAll()
			w.emitFailed()
			return
		}
		if dirChanged || needResync {
			if err := w.syncFiles(); err != nil {
				w.closeAll()
				w.emitFailed()
				return
			}
			if dirChanged {
				// Directory-level kqueue events do not carry the added/removed child name.
				names = appendUniqueName(names, "")
			}
		}
		emitChangedNames(w.changed, names)
	}
}
