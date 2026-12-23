//go:build windows

package wsdevassets

import (
	"encoding/binary"
	"path/filepath"
	"sync"
	"unicode/utf16"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
)

func platformWatchRoot(root *Root, changed func()) (watcherStop, error) {
	type watch struct {
		handle, event windows.Handle
		done          chan struct{}
		mu            sync.Mutex
		stopped       bool
	}
	var watches []*watch
	var once sync.Once
	terminal := make(chan struct{})
	// Initiation only launches async cleanup and returns promptly, even if
	// CancelIoEx is slow; terminal closes after every worker's
	// GetOverlappedResult was consumed and its handles were closed.
	stop := watcherStop(func() <-chan struct{} {
		once.Do(func() {
			go func() {
				defer close(terminal)
				for _, w := range watches {
					w.mu.Lock()
					w.stopped = true
					windows.CancelIoEx(w.handle, nil)
					w.mu.Unlock()
				}
				for _, w := range watches {
					<-w.done
					// Keep the directory handle and OVERLAPPED event alive until
					// cancellation completion has been consumed by the worker.
					windows.CloseHandle(w.handle)
					windows.CloseHandle(w.event)
				}
			}()
		})
		return terminal
	})
	for _, dir := range AssetDirs {
		watchDir := filepath.Join(root.real, dir)
		path, err := windows.UTF16PtrFromString(watchDir)
		if err != nil {
			stop()
			return stop, err
		}
		wsstate.CountFileIO("open")
		h, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
		if err != nil {
			stop()
			return stop, err
		}
		event, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			windows.CloseHandle(h)
			stop()
			return stop, err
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
			return stop, err
		}
		go func() {
			defer close(w.done)
			for {
				var n uint32
				if err := windows.GetOverlappedResult(h, overlap, &n, true); err != nil {
					return
				}
				// Inspect before re-arming: the next overlapped request reuses
				// this buffer. Overflow or malformed records must invalidate.
				dirty := true
				if n <= uint32(len(buf)) {
					dirty = windowsAssetNotificationChanged(watchDir, buf[:n])
				}
				// Re-arm before publishing so later file edits remain covered.
				if err := start(); err != nil && err != windows.ERROR_IO_PENDING {
					return
				}
				if dirty {
					changed()
				}
			}
		}()
	}
	return stop, nil
}

// Directory last-write timestamps can finish after copy handles close. Drop
// only MODIFIED records naming a directory that still exists; every file,
// rename, removal, lookup failure or uncertain buffer invalidates the cache.
func windowsAssetNotificationChanged(dir string, buf []byte) bool {
	for {
		const header = 12
		if len(buf) < header {
			return true
		}
		next := int(binary.LittleEndian.Uint32(buf[:4]))
		action := binary.LittleEndian.Uint32(buf[4:8])
		nameBytes := int(binary.LittleEndian.Uint32(buf[8:12]))
		if nameBytes == 0 || nameBytes%2 != 0 || nameBytes > len(buf)-header {
			return true
		}
		if action != windows.FILE_ACTION_MODIFIED {
			return true
		}
		nameUTF16 := make([]uint16, nameBytes/2)
		for i := range nameUTF16 {
			nameUTF16[i] = binary.LittleEndian.Uint16(buf[header+i*2:])
		}
		name := string(utf16.Decode(nameUTF16))
		if !filepath.IsLocal(name) {
			return true
		}
		info, err := wsstate.Lstat(filepath.Join(dir, name))
		if err != nil || !info.IsDir() {
			return true
		}
		if next == 0 {
			return false
		}
		if next < header+nameBytes || next > len(buf) {
			return true
		}
		buf = buf[next:]
	}
}
