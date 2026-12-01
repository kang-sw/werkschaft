package wsholdergo

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync"
)

var errLockBusy = errors.New("holder coordination lock is owned")

// POSIX locks belong to the process: closing ANY descriptor for the inode
// releases its locks. Serialize before opening, not merely before locking.
var localLocks = struct {
	sync.Mutex
	entries map[string]*localLock
}{entries: make(map[string]*localLock)}

type localLock struct {
	gate chan struct{}
	refs int
}
type heldLock struct {
	io.Closer
	once  sync.Once
	leave func()
	err   error
}

func (l *heldLock) Close() error {
	l.once.Do(func() { l.err = l.Closer.Close(); l.leave() })
	return l.err
}

func acquireLock(ctx context.Context, path string, wait bool, observe Observer) (*heldLock, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// Resolve ordinary symlink aliases before the process-wide descriptor gate.
	// No coordination inode is opened during this cold path normalization.
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	path = filepath.Join(parent, filepath.Base(path))
	localLocks.Lock()
	e := localLocks.entries[path]
	if e == nil {
		e = &localLock{gate: make(chan struct{}, 1)}
		localLocks.entries[path] = e
	}
	e.refs++
	localLocks.Unlock()
	drop := func() {
		localLocks.Lock()
		defer localLocks.Unlock()
		e.refs--
		if e.refs == 0 {
			delete(localLocks.entries, path)
		}
	}
	if wait {
		select {
		case e.gate <- struct{}{}:
		case <-ctx.Done():
			drop()
			return nil, ctx.Err()
		}
	} else {
		select {
		case e.gate <- struct{}{}:
		default:
			drop()
			return nil, errLockBusy
		}
	}
	leave := func() { <-e.gate; drop() }
	if err := ctx.Err(); err != nil {
		leave()
		return nil, err
	}
	observe.emit("state", "open_lock")
	h, err := platformLock(ctx, path, wait, observe)
	if err != nil {
		leave()
		return nil, err
	}
	return &heldLock{Closer: h, leave: leave}, nil
}

// runOverlappedLock keeps cancellation joined and the request storage alive
// until final completion. Windows may grant the lock while cancellation races;
// that successful grant must be unlocked before returning cancellation.
func runOverlappedLock(ctx context.Context, begin func() (bool, error), complete func() error, cancel func(), unlock func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	pending, err := begin()
	if err != nil {
		return err
	}
	if pending {
		joined := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { defer close(joined); cancel() })
		err = complete()
		if !stop() {
			<-joined
		}
	}
	if ctx.Err() != nil {
		if err == nil {
			err = unlock()
		}
		return errors.Join(ctx.Err(), err)
	}
	return err
}
