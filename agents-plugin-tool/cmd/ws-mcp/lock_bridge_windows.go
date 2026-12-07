//go:build windows

package main

import (
	"errors"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/windows"
)

// MSYS2/Cygwin rsync passes overlapped named pipes to its remote-shell child.
// os.File's synchronous stdio path returns ERROR_INVALID_PARAMETER on those
// handles. An OVERLAPPED also works on synchronous handles, so no handle-mode
// probe or pipe replacement is necessary. Each direction holds one event for
// the transfer; these borrowed stdio handles remain owned by the process.
type overlappedBridgeFile struct {
	handle         windows.Handle
	event          windows.Handle
	mu             sync.Mutex
	stateMu        sync.Mutex
	active, closed bool
}

func newOverlappedBridgeFile(handle windows.Handle) (*overlappedBridgeFile, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return nil, err
	}
	return &overlappedBridgeFile{handle: handle, event: event}, nil
}
func (f *overlappedBridgeFile) Close() error {
	f.stateMu.Lock()
	defer f.stateMu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	if f.active {
		// Never close an event still referenced by a pending OVERLAPPED.
		// Cancellation releases an async pipe reader; a synchronous stdin
		// reader, if any, remains process-owned until the bridge exits.
		_ = windows.CancelIoEx(f.handle, nil)
		return nil
	}
	return windows.CloseHandle(f.event)
}
func (f *overlappedBridgeFile) transfer(p []byte, write bool) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stateMu.Lock()
	if f.closed {
		f.stateMu.Unlock()
		return 0, io.ErrClosedPipe
	}
	f.active = true
	f.stateMu.Unlock()
	defer func() {
		f.stateMu.Lock()
		f.active = false
		if f.closed {
			_ = windows.CloseHandle(f.event)
		}
		f.stateMu.Unlock()
	}()
	if err := windows.ResetEvent(f.event); err != nil {
		return 0, err
	}
	o := windows.Overlapped{HEvent: f.event}
	var n uint32
	var err error
	if write {
		err = windows.WriteFile(f.handle, p, &n, &o)
	} else {
		err = windows.ReadFile(f.handle, p, &n, &o)
	}
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		err = windows.GetOverlappedResult(f.handle, &o, &n, true)
	}
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_HANDLE_EOF) {
		if write {
			err = io.ErrClosedPipe
		} else {
			err = io.EOF
		}
	}
	if !write && n == 0 && err == nil {
		err = io.EOF
	}
	return int(n), err
}
func (f *overlappedBridgeFile) Read(p []byte) (int, error)  { return f.transfer(p, false) }
func (f *overlappedBridgeFile) Write(p []byte) (int, error) { return f.transfer(p, true) }

func lockBridgeStreams(stdin io.Reader, stdout io.Writer) (io.Reader, io.Writer, func(), error) {
	var owned []*overlappedBridgeFile
	cleanup := func() {
		for _, f := range owned {
			_ = f.Close()
		}
	}
	if f, ok := stdin.(*os.File); ok {
		wrapped, err := newOverlappedBridgeFile(windows.Handle(f.Fd()))
		if err != nil {
			return nil, nil, cleanup, err
		}
		owned = append(owned, wrapped)
		stdin = wrapped
	}
	if f, ok := stdout.(*os.File); ok {
		wrapped, err := newOverlappedBridgeFile(windows.Handle(f.Fd()))
		if err != nil {
			cleanup()
			return nil, nil, func() {}, err
		}
		owned = append(owned, wrapped)
		stdout = wrapped
	}
	return stdin, stdout, cleanup, nil
}
