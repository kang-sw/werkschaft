//go:build windows

package wsdirwatch

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

func TestWindowsWatcherOwnsIOThreadWhileUnrelatedPipeReadIsPending(t *testing.T) {
	// Keep the caller's thread occupied so startup and stop cannot accidentally
	// run on the owner thread and hide a missing LockOSThread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	caller := windows.GetCurrentThreadId()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	pipeThread := make(chan uint32, 1)
	pipeDone := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(pipeDone)
		pipeThread <- windows.GetCurrentThreadId()
		var b [1]byte
		_, _ = reader.Read(b[:])
	}()
	var releaseOnce sync.Once
	releasePipe := func() {
		releaseOnce.Do(func() {
			// Release the synchronous read before closing either pipe endpoint:
			// closing it while pending can itself enter CancelIoEx.
			_, _ = writer.Write([]byte{1})
			wstestutil.WaitSignal(t, "unrelated pipe reader exits", pipeDone)
			_ = reader.Close()
			_ = writer.Close()
		})
	}
	t.Cleanup(releasePipe)
	threadID := <-pipeThread
	thread, err := windows.OpenThread(windows.THREAD_QUERY_INFORMATION, false, threadID)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(thread)
	pendingFlag := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetThreadIOPendingFlag")
	wstestutil.Wait(t, "unrelated thread is blocked in synchronous pipe I/O", func() (bool, string) {
		var pending uint32
		ok, _, callErr := pendingFlag.Call(uintptr(thread), uintptr(unsafe.Pointer(&pending)))
		return ok != 0 && pending != 0, fmt.Sprintf("success=%d pending=%d err=%v", ok, pending, callErr)
	})

	dir := wstestutil.CanonicalTempDir(t)
	rearmed := make(chan struct{})
	var rearmOnce sync.Once
	var owner uint32
	var reads, cancels, drains int
	checkOwner := func(operation string) {
		tid := windows.GetCurrentThreadId()
		if owner == 0 {
			owner = tid
		}
		if tid != owner || tid == caller || tid == threadID {
			t.Errorf("%s thread=%d; want owner=%d distinct from caller=%d and pipe=%d", operation, tid, owner, caller, threadID)
		}
	}
	hooks := defaultWindowsIOHooks()
	readChanges, cancelIO, getOverlapped := hooks.readChanges, hooks.cancelIO, hooks.getOverlapped
	hooks.readChanges = func(h windows.Handle, buf *byte, size uint32, subtree bool, mask uint32, n *uint32, ov *windows.Overlapped, routine uintptr) error {
		checkOwner("submit")
		err := readChanges(h, buf, size, subtree, mask, n, ov, routine)
		reads++
		if reads > 2 {
			rearmOnce.Do(func() { close(rearmed) })
		}
		return err
	}
	hooks.cancelIO = func(h windows.Handle, ov *windows.Overlapped) error {
		checkOwner("cancel")
		cancels++
		return cancelIO(h, ov)
	}
	hooks.getOverlapped = func(h windows.Handle, ov *windows.Overlapped, n *uint32, wait bool) error {
		checkOwner("collect")
		drains++
		return getOverlapped(h, ov, n, wait)
	}
	stop, err := startWindowsWithHooks(dir, func(string) {}, func() { t.Error("unexpected watch failure") }, hooks)
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	var stopOnce sync.Once
	requestStop := func() {
		stopOnce.Do(func() {
			go func() { stop(); close(stopped) }()
		})
	}
	t.Cleanup(func() {
		// A failed stop assertion must release the competing I/O before joining.
		// Keep the join bounded even if releasing that I/O cannot unblock stop.
		releasePipe()
		requestStop()
		wstestutil.WaitSignal(t, "watcher exits after pipe release during cleanup", stopped)
	})
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "directory read rearms on the owner thread", rearmed)
	requestStop()
	wstestutil.WaitSignal(t, "watcher stops while unrelated pipe read remains pending", stopped)
	if reads < 3 || cancels != 2 || drains < 3 {
		t.Fatalf("reads=%d cancels=%d collects=%d; want rearm and both slots cancelled/drained", reads, cancels, drains)
	}
	select {
	case <-pipeDone:
		t.Fatal("unrelated pipe read finished before watcher stop")
	default:
	}
}
