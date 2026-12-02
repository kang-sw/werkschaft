package wsholdergo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHolderLockProcess(t *testing.T) {
	path := os.Getenv("HOLDER_LOCK_HELPER_PATH")
	if path == "" {
		return
	}
	lock, err := acquireLock(context.Background(), path, true, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stdout, "owned")
	_, _ = io.Copy(io.Discard, os.Stdin)
	lock.Close()
	os.Exit(0)
}
func externalLock(t *testing.T, path string) (release func(), done <-chan struct{}) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(integrationContext(t), exe, "-test.run=^TestHolderLockProcess$")
	cmd.Env = append(os.Environ(), "HOLDER_LOCK_HELPER_PATH="+path)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	var waitErr error
	var once sync.Once
	finish := func() { once.Do(func() { in.Close() }) }
	t.Cleanup(func() {
		finish()
		if t.Failed() {
			_ = cmd.Process.Kill()
		}
		wstestutil.WaitSignal(t, "external lock owner reaped", ended)
		if waitErr != nil && !t.Failed() {
			t.Error(waitErr)
		}
	})
	ready := make(chan struct{})
	var line string
	go func() {
		line, _ = bufio.NewReader(out).ReadString('\n')
		close(ready)
		waitErr = cmd.Wait()
		close(ended)
	}()
	wstestutil.WaitSignal(t, "external lock owned", ready)
	if line != "owned\n" {
		t.Fatalf("lock helper: %q", line)
	}
	return finish, ended
}
func TestCoordinationLockNativeWakeAndCancel(t *testing.T) {
	for _, cancelWait := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelWait), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "core.owner.lock")
			release, _ := externalLock(t, path)
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			registered := make(chan struct{})
			var once sync.Once
			observe := func(op FileOperation) {
				if op.Operation == "lock_watch_ready" {
					once.Do(func() { close(registered) })
				}
			}
			ended := make(chan struct{})
			var lock *heldLock
			var err error
			go func() { lock, err = acquireLock(ctx, path, true, observe); close(ended) }()
			t.Cleanup(func() {
				cancel()
				release()
				wstestutil.WaitSignal(t, "native lock waiter joined", ended)
				if lock != nil {
					lock.Close()
				}
			})
			wstestutil.WaitSignal(t, "OS wait registration before owner release", registered)
			if cancelWait {
				cancel()
			} else {
				release()
			}
			wstestutil.WaitSignal(t, "native lock wake", ended)
			if cancelWait {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel=%v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestCoordinationLockLocalGateBeforeOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "generation.start.lock")
	var opens atomic.Int32
	observe := func(op FileOperation) {
		if op.Operation == "open_lock" {
			opens.Add(1)
		}
	}
	lock, err := acquireLock(testContext(t), path, true, observe)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = acquireLock(ctx, path, true, observe); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	if _, err = acquireLock(testContext(t), path, false, observe); !errors.Is(err, errLockBusy) {
		t.Fatalf("try=%v", err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err = os.Symlink(dir, alias); err == nil {
		if _, err = acquireLock(testContext(t), filepath.Join(alias, "generation.start.lock"), false, observe); !errors.Is(err, errLockBusy) {
			t.Fatalf("alias=%v", err)
		}
	}
	if opens.Load() != 1 {
		t.Fatalf("same-process contender opened owned inode: %d", opens.Load())
	}
	lock.Close()
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("coordination inode removed: %v", err)
	}
}

func TestOverlappedLockTransaction(t *testing.T) {
	for _, scenario := range []string{"immediate", "pending", "cancel_aborted", "cancel_granted", "start_error", "complete_error", "pre_cancel"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			if scenario == "pre_cancel" {
				cancel()
			}
			var begins, completes, cancels, unlocks atomic.Int32
			entered := make(chan struct{})
			canceled := make(chan struct{})
			injected := errors.New("injected")
			end := make(chan struct{})
			var err error
			go func() {
				err = runOverlappedLock(ctx, func() (bool, error) {
					begins.Add(1)
					if scenario == "start_error" {
						return false, injected
					}
					return scenario != "immediate", nil
				}, func() error {
					completes.Add(1)
					close(entered)
					if scenario == "cancel_aborted" || scenario == "cancel_granted" {
						<-canceled
					}
					if scenario == "cancel_aborted" || scenario == "complete_error" {
						return injected
					}
					return nil
				}, func() { cancels.Add(1); close(canceled) }, func() error { unlocks.Add(1); return nil })
				close(end)
			}()
			if scenario == "cancel_aborted" || scenario == "cancel_granted" {
				wstestutil.WaitSignal(t, "pending request before cancellation", entered)
				cancel()
			}
			wstestutil.WaitSignal(t, "overlapped transaction reconciled", end)
			if scenario == "cancel_granted" && unlocks.Load() != 1 {
				t.Fatal("grant after cancel was not unlocked")
			}
			if scenario == "cancel_aborted" && unlocks.Load() != 0 {
				t.Fatal("unlocked a request that never acquired")
			}
			if scenario == "cancel_granted" || scenario == "cancel_aborted" || scenario == "pre_cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel=%v", err)
				}
			}
			if scenario == "pre_cancel" && begins.Load() != 0 {
				t.Fatal("began canceled request")
			}
			if (scenario == "pending" || scenario == "immediate") && err != nil {
				t.Fatal(err)
			}
			if (scenario == "start_error" || scenario == "complete_error") && !errors.Is(err, injected) {
				t.Fatalf("error=%v", err)
			}
			if cancels.Load() > 1 || completes.Load() > 1 {
				t.Fatal("request completed/canceled twice")
			}
		})
	}
}
func TestPrivateBootstrapTransactionUnwind(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var childCloses, allCloses, starts int
		injected := errors.New("breakaway denied")
		err := startBootstrapTransaction(func() error {
			starts++
			if fail {
				return injected
			}
			return nil
		}, func() { childCloses++ }, func() { allCloses++ })
		if starts != 1 || childCloses != 1 || (fail && allCloses != 1) || (!fail && allCloses != 0) {
			t.Fatalf("unwind starts=%d child=%d all=%d", starts, childCloses, allCloses)
		}
		if fail && !errors.Is(err, injected) {
			t.Fatal(err)
		}
	}
}

func TestWindowsDirectServiceOwnershipCheck(t *testing.T) {
	for _, scenario := range []string{"no-job", "containing-job", "query-error", "detach-error"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			injected := errors.New("native ownership failure")
			safe, err := checkWindowsServiceOwnership(func() (bool, error) {
				if scenario == "query-error" {
					return false, injected
				}
				return scenario == "containing-job", nil
			}, func() error {
				calls++
				if scenario == "detach-error" {
					return injected
				}
				return nil
			})
			wantErr := scenario == "query-error" || scenario == "detach-error"
			wantCalls := 1
			if scenario == "query-error" {
				wantCalls = 0
			}
			if safe != (scenario == "no-job") || (err != nil) != wantErr || calls != wantCalls {
				t.Fatalf("restartSafe=%v err=%v detach calls=%d", safe, err, calls)
			}
			if wantErr {
				var typed *Error
				if !errors.As(err, &typed) || typed.Code != "startup_ownership" || !strings.Contains(err.Error(), injected.Error()) {
					t.Fatalf("ownership failure lost: %v", err)
				}
			}
		})
	}
}
