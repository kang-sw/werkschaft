package wsholdergo

import (
	"context"
	"errors"
	"io"
	"os"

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
	kq, err := unix.Kqueue()
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(kq)
	defer unix.Close(kq)
	changes := []unix.Kevent_t{
		{Ident: uint64(fd), Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR, Fflags: unix.NOTE_FUNLOCK | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE},
		{Ident: 1, Filter: unix.EVFILT_USER, Flags: unix.EV_ADD | unix.EV_CLEAR},
	}
	if _, err = unix.Kevent(kq, changes, nil, nil); err != nil {
		return nil, err
	}
	observe.emit("coordination", "lock_watch_ready")
	joined := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(joined)
		unix.Kevent(kq, []unix.Kevent_t{{Ident: 1, Filter: unix.EVFILT_USER, Fflags: unix.NOTE_TRIGGER}}, nil, nil)
	})
	defer func() {
		if !stop() {
			<-joined
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			ok = true
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, err
		}
		if !wait {
			return nil, errLockBusy
		}
		var events [2]unix.Kevent_t
		n, err := unix.Kevent(kq, nil, events[:], nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, ev := range events[:n] {
			if ev.Flags&unix.EV_ERROR != 0 {
				return nil, unix.Errno(ev.Data)
			}
			if ev.Filter == unix.EVFILT_VNODE && ev.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_REVOKE) != 0 {
				return nil, errors.New("holder lock inode changed")
			}
		}
		// NOTE_FUNLOCK is emitted after unlock, including last-close. It is a
		// retry hint only; flock decides ownership even with many contenders.
	}
}
