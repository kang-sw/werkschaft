//go:build linux

package wsdirwatch

import (
	"bytes"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

const (
	linuxWatchMask = unix.IN_ONLYDIR |
		unix.IN_MODIFY |
		unix.IN_CLOSE_WRITE |
		unix.IN_ATTRIB |
		unix.IN_CREATE |
		unix.IN_DELETE |
		unix.IN_MOVED_FROM |
		unix.IN_MOVED_TO |
		unix.IN_DELETE_SELF |
		unix.IN_MOVE_SELF

	linuxChangeMask = unix.IN_MODIFY |
		unix.IN_CLOSE_WRITE |
		unix.IN_ATTRIB |
		unix.IN_CREATE |
		unix.IN_DELETE |
		unix.IN_MOVED_FROM |
		unix.IN_MOVED_TO

	linuxFailMask = unix.IN_Q_OVERFLOW |
		unix.IN_UNMOUNT |
		unix.IN_DELETE_SELF |
		unix.IN_MOVE_SELF |
		unix.IN_IGNORED
)

type linuxWatcher struct {
	reader    io.ReadCloser
	closeOnce sync.Once
	stopped   atomic.Bool
	done      chan struct{}
	changed   func(string)
	failed    func()
}

func platformStart(dir string, changed func(string), failed func()) (func(), error) {
	return startLinuxDirectory(dir, linuxWatchMask, changed, failed)
}

func platformNamespaceStart(dir string, invalid func()) (func(), error) {
	return startLinuxDirectory(dir, unix.IN_ONLYDIR|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF, nil, invalid)
}

func startLinuxDirectory(dir string, mask uint32, changed func(string), failed func()) (func(), error) {
	wsstate.CountFileIO("open")
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "wsdirwatch-inotify")
	wsstate.CountFileIO("watch")
	if _, err := unix.InotifyAddWatch(fd, dir, mask); err != nil {
		_ = file.Close()
		return nil, err
	}
	return startLinuxWatcher(file, changed, failed), nil
}

func startLinuxWatcher(reader io.ReadCloser, changed func(string), failed func()) func() {
	w := &linuxWatcher{
		reader:  reader,
		done:    make(chan struct{}),
		changed: changed,
		failed:  failed,
	}
	go w.run()

	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			w.stopped.Store(true)
			w.closeReader()
			<-w.done
		})
	}
}

func (w *linuxWatcher) closeReader() {
	w.closeOnce.Do(func() {
		_ = w.reader.Close()
	})
}

func (w *linuxWatcher) emitFailed() {
	if w.failed != nil {
		w.failed()
	}
}

func (w *linuxWatcher) run() {
	defer func() {
		w.closeReader()
		close(w.done)
	}()

	var buf [64 * 1024]byte
	for {
		n, err := w.reader.Read(buf[:])
		if err != nil {
			if !w.stopped.Load() {
				w.closeReader()
				w.emitFailed()
			}
			return
		}
		if w.stopped.Load() {
			return
		}
		names, fail := parseInotifyEvents(buf[:n])
		if fail {
			w.closeReader()
			w.emitFailed()
			return
		}
		emitChangedNames(w.changed, names)
	}
}

func parseInotifyEvents(buf []byte) ([]string, bool) {
	var names []string
	offset := 0
	for offset+unix.SizeofInotifyEvent <= len(buf) {
		e := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
		step := unix.SizeofInotifyEvent + int(e.Len)
		if step < unix.SizeofInotifyEvent || offset+step > len(buf) {
			return nil, true
		}
		if e.Mask&linuxFailMask != 0 {
			return nil, true
		}
		if e.Mask&linuxChangeMask != 0 {
			var name string
			if e.Len > 0 {
				raw := buf[offset+unix.SizeofInotifyEvent : offset+step]
				if nul := bytes.IndexByte(raw, 0); nul >= 0 {
					raw = raw[:nul]
				}
				name = string(raw)
			}
			names = appendUniqueName(names, name)
		}
		offset += step
	}
	if offset != len(buf) {
		return nil, true
	}
	return names, false
}

// One subscription owns one instance, regardless of namespace depth. Ancestor
// guards need distinct watch descriptors, not separate event queues and FDs.
// Their masks contain only terminal events, so only the leaf emits names.
func platformStartWithNamespace(dir string, changed func(string), failed func()) (func(), error) {
	wsstate.CountFileIO("open")
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "wsdirwatch-namespace-inotify")
	var stopReader func()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			if stopReader != nil {
				stopReader()
			} else {
				_ = file.Close()
			}
		})
	}
	add := func(path string, mask uint32) error {
		wsstate.CountFileIO("watch")
		_, err := unix.InotifyAddWatch(fd, path, mask)
		return err
	}
	namespace := func(path string, invalid func()) (func(), error) {
		if err := add(path, unix.IN_ONLYDIR|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF); err != nil {
			return nil, err
		}
		return stop, nil
	}
	leaf := func(path string, notify func(string), invalid func()) (func(), error) {
		if err := add(path, linuxWatchMask); err != nil {
			return nil, err
		}
		stopReader = startLinuxWatcher(file, notify, invalid)
		return stop, nil
	}
	result, err := startWithNamespace(dir, changed, failed, namespace, leaf)
	if err != nil {
		stop()
	}
	return result, err
}
