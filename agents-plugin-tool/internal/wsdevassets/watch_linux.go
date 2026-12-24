//go:build linux

package wsdevassets

import (
	"os"
	"sync"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

func platformWatchRoot(root *Root, changed func()) (watcherStop, error) {
	wsstate.CountFileIO("open")
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "live-source-inotify")
	add := func(path string) error {
		wsstate.CountFileIO("watch")
		_, err := unix.InotifyAddWatch(fd, path, unix.IN_MODIFY|unix.IN_CLOSE_WRITE|unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|unix.IN_MOVED_TO|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF)
		return err
	}
	if err := watchDirectories(root, add); err != nil {
		file.Close()
		return nil, err
	}
	done := make(chan struct{})
	terminal := make(chan struct{})
	var once sync.Once
	stop := watcherStop(func() <-chan struct{} {
		once.Do(func() {
			go func() {
				defer close(terminal)
				file.Close()
				<-done
			}()
		})
		return terminal
	})
	go func() {
		defer close(done)
		var buf [64 * 1024]byte
		for {
			n, err := file.Read(buf[:])
			if err != nil {
				return
			}
			// A new directory (including an atomic replacement) needs watches
			// installed before publishing, so its later edits remain visible.
			for offset := 0; offset+unix.SizeofInotifyEvent <= n; {
				e := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
				if e.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO|unix.IN_Q_OVERFLOW) != 0 {
					_ = watchDirectories(root, add)
				}
				offset += unix.SizeofInotifyEvent + int(e.Len)
			}
			changed()
		}
	}()
	return stop, nil
}
