package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func platformLock(ctx context.Context, path string, wait bool, observe Observer) (io.Closer, error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	// Acquire before allocating wait machinery. Inotify's per-UID instance
	// quota is shared with other processes and also reports EMFILE.
	try := func() error {
		l := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}
		return unix.FcntlFlock(uintptr(fd), unix.F_SETLK, &l)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	err = try()
	if err == nil {
		ok = true
		return f, nil
	}
	if !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EAGAIN) {
		return nil, err
	}
	if !wait {
		return nil, errLockBusy
	}
	watch, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		if errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENFILE) {
			observe.emit("coordination", "lock_watch_ready")
			err = waitLockWithoutWatch(ctx, try)
			if err == nil {
				ok = true
				return f, nil
			}
		}
		return nil, err
	}
	defer unix.Close(watch)
	_, err = unix.InotifyAddWatch(watch, fmt.Sprintf("/proc/self/fd/%d", fd), unix.IN_CLOSE|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF)
	if err != nil {
		return nil, err
	}
	wake, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		if errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENFILE) {
			observe.emit("coordination", "lock_watch_ready")
			err = waitLockWithoutWatch(ctx, try)
			if err == nil {
				ok = true
				return f, nil
			}
		}
		return nil, err
	}
	defer unix.Close(wake)
	observe.emit("coordination", "lock_watch_ready")
	joined := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(joined); unix.Write(wake, []byte{1, 0, 0, 0, 0, 0, 0, 0}) })
	defer func() {
		if !stop() {
			<-joined
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// filp_close removes POSIX locks before fsnotify_close. flock/OFD
		// locks are removed later and would lose the final close wakeup.
		l := unix.Flock_t{Type: unix.F_WRLCK, Whence: io.SeekStart}
		err = unix.FcntlFlock(uintptr(fd), unix.F_SETLK, &l)
		if err == nil {
			ok = true
			return f, nil
		}
		if !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EAGAIN) {
			return nil, err
		}
		if !wait {
			return nil, errLockBusy
		}
		for {
			fds := []unix.PollFd{{Fd: int32(watch), Events: unix.POLLIN}, {Fd: int32(wake), Events: unix.POLLIN}}
			_, err = unix.Poll(fds, -1)
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				return nil, errors.New("holder lock watch failed")
			}
			var buf [4096]byte
			n, err := unix.Read(watch, buf[:])
			if errors.Is(err, unix.EAGAIN) {
				continue
			}
			if err != nil {
				return nil, err
			}
			retry := false
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
				if ev.Mask&(unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT) != 0 {
					return nil, errors.New("holder lock watch invalidated")
				}
				retry = retry || ev.Mask&(unix.IN_CLOSE|unix.IN_Q_OVERFLOW) != 0
				off += unix.SizeofInotifyEvent + int(ev.Len)
			}
			if retry {
				break
			}
		}
	}
}

// Resource exhaustion must not prevent an existing lock from eventually
// releasing. Only this exceptional path retries kernel locking on a timer;
// it retains the already-open inode and performs no file reads or opens.
func waitLockWithoutWatch(ctx context.Context, try func() error) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := try()
		if err == nil {
			return nil
		}
		if !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EAGAIN) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
