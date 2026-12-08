//go:build windows

package wsdirwatch

import (
	"fmt"
	"path/filepath"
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

var openParentHandle = defaultOpenWindowsDir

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

type windowsWatcher struct {
	mu      sync.Mutex
	stopped atomic.Bool

	h          windows.Handle
	dirEvent   windows.Handle
	dirBuf     []byte
	dirOverlap *windows.Overlapped

	parentH       windows.Handle
	parentEvent   windows.Handle
	parentBuf     []byte
	parentOverlap *windows.Overlapped
	base          string

	stopEvent windows.Handle
	done      chan struct{}

	changed func(string)
	failed  func()

	readChanges   func(handle windows.Handle, buf *byte, bufLen uint32, watchSubtree bool, notifyFilter uint32, bytesReturned *uint32, overlapped *windows.Overlapped, completionRoutine uintptr) error
	getOverlapped func(handle windows.Handle, overlapped *windows.Overlapped, qty *uint32, wait bool) error
}

func platformStart(dir string, changed func(string), failed func()) (func(), error) {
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
		_ = windows.CloseHandle(h)
		return nil, err
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("wsdirwatch: %s is not a directory", dir)
	}

	dirEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(dirEvent)
		_ = windows.CloseHandle(h)
		return nil, err
	}

	w := &windowsWatcher{
		h:             h,
		dirEvent:      dirEvent,
		dirBuf:        make([]byte, 64*1024),
		dirOverlap:    &windows.Overlapped{HEvent: dirEvent},
		parentH:       windows.InvalidHandle,
		parentEvent:   windows.InvalidHandle,
		stopEvent:     stopEvent,
		done:          make(chan struct{}),
		changed:       changed,
		failed:        failed,
		readChanges:   windows.ReadDirectoryChanges,
		getOverlapped: windows.GetOverlappedResult,
	}

	if err := w.armDir(); err != nil && err != windows.ERROR_IO_PENDING {
		w.closeAll()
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
			w.closeAll()
			return nil, fmt.Errorf("wsdirwatch: watch parent %s: %w", parent, pErr)
		}
		ph, pErr := openParentHandle(parentPtr)
		if pErr != nil {
			w.closeAll()
			return nil, fmt.Errorf("wsdirwatch: open parent %s: %w", parent, pErr)
		}
		pe, eErr := windows.CreateEvent(nil, 1, 0, nil)
		if eErr != nil {
			_ = windows.CloseHandle(ph)
			w.closeAll()
			return nil, fmt.Errorf("wsdirwatch: create parent event: %w", eErr)
		}
		w.parentH = ph
		w.parentEvent = pe
		w.parentBuf = make([]byte, 64*1024)
		w.parentOverlap = &windows.Overlapped{HEvent: pe}
		w.base = base
		if armErr := w.armParent(); armErr != nil && armErr != windows.ERROR_IO_PENDING {
			w.closeAll()
			return nil, fmt.Errorf("wsdirwatch: arm parent %s: %w", parent, armErr)
		}
	}

	go w.run()

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			w.signalStop()
			<-w.done
		})
	}
	return stop, nil
}

func (w *windowsWatcher) armDir() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped.Load() || w.h == windows.InvalidHandle {
		return windows.ERROR_OPERATION_ABORTED
	}
	_ = windows.ResetEvent(w.dirEvent)
	wsstate.CountFileIO("watch")
	return w.readChanges(w.h, &w.dirBuf[0], uint32(len(w.dirBuf)), false, windowsNotifyFilter, nil, w.dirOverlap, 0)
}

func (w *windowsWatcher) armParent() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped.Load() || w.parentH == windows.InvalidHandle {
		return windows.ERROR_OPERATION_ABORTED
	}
	_ = windows.ResetEvent(w.parentEvent)
	wsstate.CountFileIO("watch")
	return w.readChanges(w.parentH, &w.parentBuf[0], uint32(len(w.parentBuf)), false, windowsParentNotifyFilter, nil, w.parentOverlap, 0)
}

func (w *windowsWatcher) signalStop() {
	w.mu.Lock()
	w.stopped.Store(true)
	if w.stopEvent != windows.InvalidHandle && w.stopEvent != 0 {
		_ = windows.SetEvent(w.stopEvent)
	}
	if w.h != windows.InvalidHandle && w.h != 0 {
		_ = windows.CancelIoEx(w.h, nil)
	}
	if w.parentH != windows.InvalidHandle && w.parentH != 0 {
		_ = windows.CancelIoEx(w.parentH, nil)
	}
	w.mu.Unlock()
}

func (w *windowsWatcher) closeParentLocked() {
	if w.parentH != windows.InvalidHandle && w.parentH != 0 {
		_ = windows.CloseHandle(w.parentH)
		w.parentH = windows.InvalidHandle
	}
	if w.parentEvent != windows.InvalidHandle && w.parentEvent != 0 {
		_ = windows.CloseHandle(w.parentEvent)
		w.parentEvent = windows.InvalidHandle
	}
}

func (w *windowsWatcher) closeDirHandles() {
	w.mu.Lock()
	if w.h != windows.InvalidHandle && w.h != 0 {
		_ = windows.CloseHandle(w.h)
		w.h = windows.InvalidHandle
	}
	if w.parentH != windows.InvalidHandle && w.parentH != 0 {
		_ = windows.CloseHandle(w.parentH)
		w.parentH = windows.InvalidHandle
	}
	w.mu.Unlock()
}

func (w *windowsWatcher) closeAll() {
	w.mu.Lock()
	w.stopped.Store(true)
	if w.h != windows.InvalidHandle && w.h != 0 {
		_ = windows.CloseHandle(w.h)
		w.h = windows.InvalidHandle
	}
	if w.dirEvent != windows.InvalidHandle && w.dirEvent != 0 {
		_ = windows.CloseHandle(w.dirEvent)
		w.dirEvent = windows.InvalidHandle
	}
	w.closeParentLocked()
	if w.stopEvent != windows.InvalidHandle && w.stopEvent != 0 {
		_ = windows.CloseHandle(w.stopEvent)
		w.stopEvent = windows.InvalidHandle
	}
	w.mu.Unlock()
}

func (w *windowsWatcher) emitFailed() {
	if w.failed != nil {
		w.failed()
	}
}

func (w *windowsWatcher) run() {
	defer func() {
		w.closeAll()
		close(w.done)
	}()

	handles := []windows.Handle{w.stopEvent, w.dirEvent}
	if w.parentEvent != windows.InvalidHandle && w.parentEvent != 0 {
		handles = append(handles, w.parentEvent)
	}

	for {
		ev, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil || ev == windows.WAIT_FAILED {
			if !w.stopped.Load() {
				w.closeDirHandles()
				w.emitFailed()
			}
			return
		}
		switch ev {
		case windows.WAIT_OBJECT_0:
			return
		case windows.WAIT_OBJECT_0 + 1:
			var n uint32
			err := w.getOverlapped(w.h, w.dirOverlap, &n, true)
			if w.stopped.Load() {
				return
			}
			// ReadDirectoryChangesW reports buffer overflow by succeeding with 0 bytes.
			if err != nil || n == 0 || int(n) > len(w.dirBuf) {
				w.closeDirHandles()
				w.emitFailed()
				return
			}
			names, ok := parseWindowsNotifyNames(w.dirBuf[:n])
			if !ok {
				w.closeDirHandles()
				w.emitFailed()
				return
			}
			if armErr := w.armDir(); armErr != nil && armErr != windows.ERROR_IO_PENDING {
				if !w.stopped.Load() {
					w.closeDirHandles()
					w.emitFailed()
				}
				return
			}
			emitChangedNames(w.changed, names)
		case windows.WAIT_OBJECT_0 + 2:
			var n uint32
			err := w.getOverlapped(w.parentH, w.parentOverlap, &n, true)
			if w.stopped.Load() {
				return
			}
			// Parent buffer overflow (n == 0) means dir removal/rename may have been dropped.
			if err != nil || n == 0 || int(n) > len(w.parentBuf) {
				w.closeDirHandles()
				w.emitFailed()
				return
			}
			removed, ok := windowsNotifyMentionsRemoval(w.parentBuf[:n], w.base)
			if !ok || removed {
				w.closeDirHandles()
				w.emitFailed()
				return
			}
			if armErr := w.armParent(); armErr != nil && armErr != windows.ERROR_IO_PENDING {
				if !w.stopped.Load() {
					w.closeDirHandles()
					w.emitFailed()
				}
				return
			}
		default:
			if !w.stopped.Load() {
				w.closeDirHandles()
				w.emitFailed()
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
