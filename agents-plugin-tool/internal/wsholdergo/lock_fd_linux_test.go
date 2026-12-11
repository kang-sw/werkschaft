//go:build linux

package wsholdergo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestLockWithOneDescriptorAvailable(t *testing.T) {
	if os.Getenv("WS_HOLDER_FD_LIMIT_HELPER") == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, spare := range []int{1, 2} {
			for _, scenario := range []string{"available", "release", "cancel"} {
				cmd := exec.Command(exe, "-test.run=^TestLockWithOneDescriptorAvailable$")
				cmd.Env = append(os.Environ(), "WS_HOLDER_FD_LIMIT_HELPER="+scenario, "WS_HOLDER_MEASURE_FDS=", "WS_HOLDER_FREE_FDS="+strconv.Itoa(spare))
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				t.Logf("%s: passed with %d free FDs", scenario, spare)
			}
		}
		return
	}
	path := filepath.Join(t.TempDir(), "owner.lock")
	scenario := os.Getenv("WS_HOLDER_FD_LIMIT_HELPER")
	var release func()
	if scenario != "available" {
		release, _ = externalLock(t, path)
		defer release()
	}
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	limit.Cur = 64
	if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	var fds []int
	defer func() {
		for _, fd := range fds {
			unix.Close(fd)
		}
	}()
	for {
		fd, err := unix.Open("/dev/null", unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.EMFILE) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		fds = append(fds, fd)
	}
	spare, _ := strconv.Atoi(os.Getenv("WS_HOLDER_FREE_FDS"))
	for i := 0; i < spare; i++ {
		unix.Close(fds[len(fds)-1])
		fds = fds[:len(fds)-1]
	}
	if scenario != "available" {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ready, done := make(chan struct{}), make(chan struct{})
		var lock *heldLock
		var lockErr error
		go func() {
			lock, lockErr = acquireLock(ctx, path, true, func(op FileOperation) {
				if op.Operation == "lock_watch_ready" {
					close(ready)
				}
			})
			close(done)
		}()
		defer func() {
			cancel()
			release()
			wstestutil.WaitSignal(t, "resource exhaustion waiter cleaned up", done)
			if lock != nil {
				lock.Close()
			}
		}()
		wstestutil.WaitSignal(t, "resource exhaustion fallback entered", ready)
		if scenario == "cancel" {
			cancel()
		} else {
			release()
		}
		wstestutil.WaitSignal(t, "resource exhaustion fallback joined", done)
		if scenario == "cancel" {
			if !errors.Is(lockErr, context.Canceled) {
				t.Fatalf("cancel: %v", lockErr)
			}
		} else if lockErr != nil {
			t.Fatal(lockErr)
		}
		return
	}
	// The lock inode fits; unnecessary wait descriptors may not. Both blocking and try-lock must succeed.
	for _, wait := range []bool{false, true} {
		lock, err := platformLock(context.Background(), path, wait, nil)
		if err != nil {
			t.Fatalf("wait=%t with %d free FDs: %v (filled=%d)", wait, spare, err, len(fds))
		}
		if err := lock.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
