//go:build windows

package wsdevassets

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
)

func platformWatchRoot(root *Root, changed func()) (func(), error) {
	type watch struct {
		handle, event windows.Handle
		done          chan struct{}
		mu            sync.Mutex
		stopped       bool
	}
	var watches []*watch
	var once sync.Once
	stop := func() {
		once.Do(func() {
			for _, w := range watches {
				w.mu.Lock()
				w.stopped = true
				windows.CancelIoEx(w.handle, nil)
				windows.CloseHandle(w.handle)
				w.mu.Unlock()
			}
			for _, w := range watches {
				<-w.done
				windows.CloseHandle(w.event)
			}
		})
	}
	for _, dir := range AssetDirs {
		path, err := windows.UTF16PtrFromString(root.real + "\\" + dir)
		if err != nil {
			stop()
			return nil, err
		}
		wsstate.CountFileIO("open")
		h, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
		if err != nil {
			stop()
			return nil, err
		}
		event, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			windows.CloseHandle(h)
			stop()
			return nil, err
		}
		w := &watch{handle: h, event: event, done: make(chan struct{})}
		watches = append(watches, w)
		// Issue the first read before returning, so Swap admits a fully armed
		// watcher and cannot miss the first edit after publication.
		buf := make([]byte, 64*1024)
		overlap := &windows.Overlapped{HEvent: event}
		start := func() error {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.stopped {
				return windows.ERROR_OPERATION_ABORTED
			}
			windows.ResetEvent(event)
			wsstate.CountFileIO("watch")
			return windows.ReadDirectoryChanges(h, &buf[0], uint32(len(buf)), true, windows.FILE_NOTIFY_CHANGE_FILE_NAME|windows.FILE_NOTIFY_CHANGE_DIR_NAME|windows.FILE_NOTIFY_CHANGE_LAST_WRITE|windows.FILE_NOTIFY_CHANGE_SIZE, nil, overlap, 0)
		}
		if err := start(); err != nil && err != windows.ERROR_IO_PENDING {
			close(w.done)
			stop()
			return nil, err
		}
		go func() {
			defer close(w.done)
			for {
				var n uint32
				if err := windows.GetOverlappedResult(h, overlap, &n, true); err != nil {
					return
				}
				// Re-arm before publishing; the buffer is otherwise unused.
				if err := start(); err != nil && err != windows.ERROR_IO_PENDING {
					return
				}
				changed()
			}
		}()
	}
	return stop, nil
}
