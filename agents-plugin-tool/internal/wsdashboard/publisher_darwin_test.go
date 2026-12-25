package wsdashboard

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// darwinLockFree probes path through a fresh descriptor. flock(2) ownership is
// per open file description, so this contends with locks held by this process
// as well as by other processes.
func darwinLockFree(t *testing.T, path string) bool {
	t.Helper()
	lock := flock.New(path)
	defer lock.Close()
	ok, err := lock.TryLock()
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func writeDarwinFixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// assertDarwinStable checks the TCC canonical-path invariant: a regular mode
// 0755 single-link file holding sum.
func assertDarwinStable(t *testing.T, path, sum string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode() != 0o755 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		t.Fatalf("%s mode=%v nlink=%d, want regular 0755 single link", path, info.Mode(), info.Sys().(*syscall.Stat_t).Nlink)
	}
	if got := ExecutableContentHash(path); got != sum {
		t.Fatalf("%s hash=%s want %s", path, got, sum)
	}
	return info
}

func darwinRecv[T any](t *testing.T, ctx context.Context, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", what, ctx.Err())
		panic("unreachable")
	}
}

// TestDarwinPublisherLockHelper holds the publisher lock in a separate process
// until stdin closes or the process is killed.
func TestDarwinPublisherLockHelper(t *testing.T) {
	binDir := os.Getenv("WS_PUBLISHER_LOCK_HELPER")
	if binDir == "" {
		return
	}
	if _, err := AcquirePublisher(context.Background(), binDir); err != nil {
		os.Exit(32)
	}
	fmt.Fprintln(os.Stdout, "locked")
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestDarwinPublisherExclusionCancellationAndRelease(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	binDir := filepath.Join(t.TempDir(), stagedBinDir)
	lockPath := filepath.Join(binDir, publisherLockName)
	release, err := AcquirePublisher(ctx, binDir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	persistent, err := os.Lstat(lockPath)
	if err != nil || !persistent.Mode().IsRegular() || persistent.Size() != 0 {
		t.Fatalf("publisher lock file = %v, %v; want empty regular file", persistent, err)
	}
	if darwinLockFree(t, lockPath) {
		t.Fatal("second descriptor acquired a held publisher lock")
	}

	// A contender honours its own context and never owns the lock.
	contender, stop := context.WithCancel(ctx)
	cancelled := make(chan error, 1)
	go func() {
		r, err := AcquirePublisher(contender, binDir)
		if r != nil {
			r()
		}
		cancelled <- err
	}()
	stop()
	if err := darwinRecv(t, ctx, "cancelled contender", cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled contender err=%v", err)
	}

	// Release is idempotent and admits a waiting goroutine.
	acquired := make(chan func(), 1)
	go func() {
		r, err := AcquirePublisher(ctx, binDir)
		if err != nil {
			r = nil
		}
		acquired <- r
	}()
	release()
	release()
	next := darwinRecv(t, ctx, "publisher after release", acquired)
	if next == nil {
		t.Fatal("waiter failed after release")
	}
	if darwinLockFree(t, lockPath) {
		t.Fatal("waiter does not own the publisher lock")
	}

	// Close-on-exec: a child started while the lock is held keeps no ownership.
	cat := exec.CommandContext(ctx, "/bin/cat")
	input, err := cat.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cat.Process.Kill(); cat.Wait() })
	next()
	if !darwinLockFree(t, lockPath) {
		t.Fatal("spawned child inherited the publisher lock")
	}
	input.Close()
	if err := cat.Wait(); err != nil {
		t.Fatal(err)
	}

	again, err := os.Lstat(lockPath)
	if err != nil || !os.SameFile(persistent, again) || again.Size() != 0 {
		t.Fatalf("publisher lock file replaced or written: %v, %v", again, err)
	}
}

func TestDarwinPublisherCrossProcessExclusionAndDeath(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	binDir := filepath.Join(t.TempDir(), stagedBinDir)
	lockPath := filepath.Join(binDir, publisherLockName)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestDarwinPublisherLockHelper$")
	cmd.Env = append(os.Environ(), "WS_PUBLISHER_LOCK_HELPER="+binDir)
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("helper ready=%q %v", line, err)
	}
	if darwinLockFree(t, lockPath) {
		t.Fatal("publisher lock not exclusive across processes")
	}
	acquired := make(chan error, 1)
	go func() {
		r, err := AcquirePublisher(ctx, binDir)
		if r != nil {
			r()
		}
		acquired <- err
	}()
	// Death without any release call must free ownership.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if err := darwinRecv(t, ctx, "publisher after holder death", acquired); err != nil {
		t.Fatal(err)
	}
}
