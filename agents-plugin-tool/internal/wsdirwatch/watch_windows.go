//go:build windows

package wsdirwatch

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
)

const (
	windowsNotifyFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME |
		windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_ATTRIBUTES |
		windows.FILE_NOTIFY_CHANGE_SIZE |
		windows.FILE_NOTIFY_CHANGE_LAST_WRITE

	windowsParentNotifyFilter = windows.FILE_NOTIFY_CHANGE_DIR_NAME
)

type windowsIOHooks struct {
	openParent    func(path *uint16) (windows.Handle, error)
	readChanges   func(handle windows.Handle, buf *byte, bufLen uint32, watchSubtree bool, notifyFilter uint32, bytesReturned *uint32, overlapped *windows.Overlapped, completionRoutine uintptr) error
	getOverlapped func(handle windows.Handle, overlapped *windows.Overlapped, qty *uint32, wait bool) error
	cancelIO      func(handle windows.Handle, overlapped *windows.Overlapped) error
	closeHandle   func(handle windows.Handle) error
}

func defaultWindowsIOHooks() windowsIOHooks {
	return windowsIOHooks{
		openParent:    defaultOpenWindowsDir,
		readChanges:   windows.ReadDirectoryChanges,
		getOverlapped: windows.GetOverlappedResult,
		// All requests are submitted and cancelled by the watcher owner thread.
		cancelIO: func(handle windows.Handle, _ *windows.Overlapped) error {
			return windows.CancelIo(handle)
		},
		closeHandle: windows.CloseHandle,
	}
}

func defaultOpenWindowsDir(path *uint16) (windows.Handle, error) {
	wsstate.CountFileIO("open")
	return windows.CreateFile(
		path,
		windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED,
		0,
	)
}

type windowsWatchSlot struct {
	h          windows.Handle
	event      windows.Handle
	buf        []byte
	overlap    *windows.Overlapped
	pending    bool
	notifyMask uint32
}

type windowsWatcher struct {
	mu      sync.Mutex
	stopped atomic.Bool

	dir    windowsWatchSlot
	parent windowsWatchSlot
	base   string

	stopEvent windows.Handle
	done      chan struct{}

	changed func(string)
	failed  func()

	io windowsIOHooks
}

func platformStart(dir string, changed func(string), failed func()) (func(), error) {
	return startWindowsWithHooks(dir, changed, failed, defaultWindowsIOHooks())
}

// platformNamespaceStart guards an ancestor directory against removal or rename
// using the same drained overlapped watcher with directory-name filtering only.
func platformNamespaceStart(dir string, invalid func()) (func(), error) {
	return startWindowsWithHooks(dir, nil, invalid, defaultWindowsIOHooks(), true)
}

func startWindowsWithHooks(dir string, changed func(string), failed func(), hooks windowsIOHooks, namespace ...bool) (func(), error) {
	type started struct {
		w   *windowsWatcher
		err error
	}
	ready := make(chan started)
	go func() {
		// CancelIoEx can wait for another thread's cancellation APC while that
		// thread is blocked in synchronous pipe I/O. Keep submission, rearming,
		// cancellation and draining on one owner thread so CancelIo only has to
		// cancel this thread's directory requests.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		w, err := newWindowsWatcher(dir, changed, failed, hooks, namespace...)
		ready <- started{w, err}
		if err == nil {
			w.run()
		}
	}()
	result := <-ready
	if result.err != nil {
		return nil, result.err
	}
	w := result.w
	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			w.signalStop()
			<-w.done
		})
	}, nil
}

// newWindowsWatcher runs on the same owner thread as run, including all
// cancellation and completion draining on partial startup failure.
func newWindowsWatcher(dir string, changed func(string), failed func(), hooks windowsIOHooks, namespace ...bool) (*windowsWatcher, error) {
	dirNotifyMask := uint32(windowsNotifyFilter)
	if len(namespace) > 0 && namespace[0] {
		dirNotifyMask = windowsParentNotifyFilter
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	wsstate.CountFileIO("open")
	h, err := windows.CreateFile(
		path,
		windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil, err
	}

	// Verify the opened handle refers to a directory without an extra path stat.
	var fi windows.ByHandleFileInformation
	wsstate.CountFileIO("stat")
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		_ = hooks.closeHandle(h)
		return nil, err
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		_ = hooks.closeHandle(h)
		return nil, fmt.Errorf("wsdirwatch: %s is not a directory", dir)
	}

	dirEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = hooks.closeHandle(h)
		return nil, err
	}
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = hooks.closeHandle(dirEvent)
		_ = hooks.closeHandle(h)
		return nil, err
	}

	w := &windowsWatcher{
		dir: windowsWatchSlot{
			h:          h,
			event:      dirEvent,
			buf:        make([]byte, 64*1024),
			overlap:    &windows.Overlapped{HEvent: dirEvent},
			notifyMask: dirNotifyMask,
		},
		parent: windowsWatchSlot{
			h:          windows.InvalidHandle,
			event:      windows.InvalidHandle,
			notifyMask: windowsParentNotifyFilter,
		},
		stopEvent: stopEvent,
		done:      make(chan struct{}),
		changed:   changed,
		failed:    failed,
		io:        hooks,
	}

	if err := w.armSlot(&w.dir); err != nil && err != windows.ERROR_IO_PENDING {
		w.drainAndClose(true)
		return nil, err
	}

	// ReadDirectoryChangesW on h does not notify when dir itself is renamed or
	// marked for deletion while h is held with FILE_SHARE_DELETE, so watch the
	// immediate parent directory for removal/rename of dir's basename.
	absDir := dir
	if resolved, absErr := filepath.Abs(dir); absErr == nil {
		absDir = resolved
	}
	parent := filepath.Dir(absDir)
	base := filepath.Base(absDir)
	if parent != absDir && base != "" && base != "." && base != ".." {
		parentPtr, pErr := windows.UTF16PtrFromString(parent)
		if pErr != nil {
			w.drainAndClose(true)
			return nil, fmt.Errorf("wsdirwatch: watch parent %s: %w", parent, pErr)
		}
		ph, pErr := w.io.openParent(parentPtr)
		if pErr != nil {
			w.drainAndClose(true)
			return nil, fmt.Errorf("wsdirwatch: open parent %s: %w", parent, pErr)
		}
		pe, eErr := windows.CreateEvent(nil, 1, 0, nil)
		if eErr != nil {
			_ = w.io.closeHandle(ph)
			w.drainAndClose(true)
			return nil, fmt.Errorf("wsdirwatch: create parent event: %w", eErr)
		}
		w.parent.h = ph
		w.parent.event = pe
		w.parent.buf = make([]byte, 64*1024)
		w.parent.overlap = &windows.Overlapped{HEvent: pe}
		w.base = base
		if armErr := w.armSlot(&w.parent); armErr != nil && armErr != windows.ERROR_IO_PENDING {
			w.drainAndClose(true)
			return nil, fmt.Errorf("wsdirwatch: arm parent %s: %w", parent, armErr)
		}
	}

	return w, nil
}

func validHandle(h windows.Handle) bool {
	return h != windows.InvalidHandle && h != 0
}

func (w *windowsWatcher) armSlot(s *windowsWatchSlot) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped.Load() || !validHandle(s.h) {
		return windows.ERROR_OPERATION_ABORTED
	}
	_ = windows.ResetEvent(s.event)
	wsstate.CountFileIO("watch")
	err := w.io.readChanges(s.h, &s.buf[0], uint32(len(s.buf)), false, s.notifyMask, nil, s.overlap, 0)
	if err == nil || err == windows.ERROR_IO_PENDING {
		s.pending = true
	} else {
		s.pending = false
	}
	return err
}

func (w *windowsWatcher) collectSlot(s *windowsWatchSlot) (uint32, error) {
	var n uint32
	err := w.io.getOverlapped(s.h, s.overlap, &n, true)
	// Pin the async kernel buffer and OVERLAPPED until completion returns.
	runtime.KeepAlive(s.buf)
	runtime.KeepAlive(s.overlap)
	w.mu.Lock()
	s.pending = false
	w.mu.Unlock()
	return n, err
}

func (w *windowsWatcher) signalStop() {
	w.mu.Lock()
	w.stopped.Store(true)
	if validHandle(w.stopEvent) {
		_ = windows.SetEvent(w.stopEvent)
	}
	// The owner wakes, cancels and drains before closing any resources.
	w.mu.Unlock()
}

func (w *windowsWatcher) closeSlotHandleLocked(s *windowsWatchSlot) {
	if validHandle(s.h) {
		_ = w.io.closeHandle(s.h)
		s.h = windows.InvalidHandle
	}
}

func (w *windowsWatcher) closeSlotEventLocked(s *windowsWatchSlot) {
	if validHandle(s.event) {
		_ = w.io.closeHandle(s.event)
		s.event = windows.InvalidHandle
	}
}

// drainAndClose cancels any submitted overlapped ReadDirectoryChanges requests
// and waits for GetOverlappedResult(wait=true) to finish before closing the
// underlying handles, events, or releasing buffers.
func (w *windowsWatcher) drainAndClose(closeEvents bool) {
	w.mu.Lock()
	if closeEvents {
		w.stopped.Store(true)
	}
	drainDir := w.dir.pending && validHandle(w.dir.h)
	drainParent := w.parent.pending && validHandle(w.parent.h)
	if drainDir {
		_ = w.io.cancelIO(w.dir.h, w.dir.overlap)
	}
	if drainParent {
		_ = w.io.cancelIO(w.parent.h, w.parent.overlap)
	}
	w.mu.Unlock()

	var n uint32
	if drainDir {
		_ = w.io.getOverlapped(w.dir.h, w.dir.overlap, &n, true)
		runtime.KeepAlive(w.dir.buf)
		runtime.KeepAlive(w.dir.overlap)
	}
	if drainParent {
		_ = w.io.getOverlapped(w.parent.h, w.parent.overlap, &n, true)
		runtime.KeepAlive(w.parent.buf)
		runtime.KeepAlive(w.parent.overlap)
	}
	runtime.KeepAlive(w)

	w.mu.Lock()
	if drainDir {
		w.dir.pending = false
	}
	if drainParent {
		w.parent.pending = false
	}
	w.closeSlotHandleLocked(&w.dir)
	w.closeSlotHandleLocked(&w.parent)
	if closeEvents {
		w.closeSlotEventLocked(&w.dir)
		w.closeSlotEventLocked(&w.parent)
		if validHandle(w.stopEvent) {
			_ = w.io.closeHandle(w.stopEvent)
			w.stopEvent = windows.InvalidHandle
		}
	}
	w.mu.Unlock()
}

func (w *windowsWatcher) failAndDrain() {
	w.drainAndClose(false)
	if w.failed != nil {
		w.failed()
	}
}

func (w *windowsWatcher) run() {
	defer func() {
		w.drainAndClose(true)
		close(w.done)
	}()

	handles := []windows.Handle{w.stopEvent, w.dir.event}
	if validHandle(w.parent.event) {
		handles = append(handles, w.parent.event)
	}

	for {
		ev, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil || ev == windows.WAIT_FAILED {
			if !w.stopped.Load() {
				w.failAndDrain()
			}
			return
		}
		switch ev {
		case windows.WAIT_OBJECT_0:
			return
		case windows.WAIT_OBJECT_0 + 1:
			n, err := w.collectSlot(&w.dir)
			if w.stopped.Load() {
				return
			}
			// ReadDirectoryChangesW reports buffer overflow by succeeding with 0 bytes.
			if err != nil || n == 0 || int(n) > len(w.dir.buf) {
				w.failAndDrain()
				return
			}
			names, ok := parseWindowsNotifyNames(w.dir.buf[:n])
			if !ok {
				w.failAndDrain()
				return
			}
			if armErr := w.armSlot(&w.dir); armErr != nil && armErr != windows.ERROR_IO_PENDING {
				if !w.stopped.Load() {
					w.failAndDrain()
				}
				return
			}
			emitChangedNames(w.changed, names)
		case windows.WAIT_OBJECT_0 + 2:
			n, err := w.collectSlot(&w.parent)
			if w.stopped.Load() {
				return
			}
			// Parent buffer overflow (n == 0) means dir removal/rename may have been dropped.
			if err != nil || n == 0 || int(n) > len(w.parent.buf) {
				w.failAndDrain()
				return
			}
			removed, ok := windowsNotifyMentionsRemoval(w.parent.buf[:n], w.base)
			if !ok || removed {
				w.failAndDrain()
				return
			}
			if armErr := w.armSlot(&w.parent); armErr != nil && armErr != windows.ERROR_IO_PENDING {
				if !w.stopped.Load() {
					w.failAndDrain()
				}
				return
			}
		default:
			if !w.stopped.Load() {
				w.failAndDrain()
			}
			return
		}
	}
}

func parseWindowsNotifyNames(buf []byte) ([]string, bool) {
	var names []string
	ok := forEachWindowsNotify(buf, func(_ uint32, name string) bool {
		names = appendUniqueName(names, name)
		return true
	})
	if !ok {
		return nil, false
	}
	return names, true
}

func windowsNotifyMentionsRemoval(buf []byte, base string) (removed bool, ok bool) {
	ok = forEachWindowsNotify(buf, func(action uint32, name string) bool {
		if (action == windows.FILE_ACTION_REMOVED || action == windows.FILE_ACTION_RENAMED_OLD_NAME) &&
			strings.EqualFold(name, base) {
			removed = true
		}
		return true
	})
	if !ok {
		return false, false
	}
	return removed, true
}

func forEachWindowsNotify(buf []byte, fn func(action uint32, name string) bool) bool {
	if len(buf) == 0 {
		return false
	}
	offset := 0
	const minHeader = int(unsafe.Offsetof(windows.FileNotifyInformation{}.FileName))
	for {
		if offset+minHeader > len(buf) {
			return false
		}
		info := (*windows.FileNotifyInformation)(unsafe.Pointer(&buf[offset]))
		nameBytes := int(info.FileNameLength)
		nameOff := offset + minHeader
		if nameBytes%2 != 0 || nameOff+nameBytes > len(buf) {
			return false
		}
		var name string
		if nameBytes > 0 {
			u16 := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[nameOff])), nameBytes/2)
			name = windows.UTF16ToString(u16)
		}
		if !fn(info.Action, name) {
			return true
		}
		if info.NextEntryOffset == 0 {
			return true
		}
		next := offset + int(info.NextEntryOffset)
		if next <= offset || next < nameOff+nameBytes || next > len(buf) {
			return false
		}
		offset = next
	}
}
