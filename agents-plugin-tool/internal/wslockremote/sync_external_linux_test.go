package wslockremote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExternalSyncChild(t *testing.T) {
	if os.Getenv("WS_EXTERNAL_CHILD") != "1" {
		return
	}
	// Retain inherited output until the owner fences this child.
	for {
		syscall.Pause()
	}
}

func TestExternalSyncFencesDescendants(t *testing.T) {
	if err := wslock.InitializeSupervisor(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_EXTERNAL_CHILD", "1")
	for _, mode := range []string{"cancel", "deadline", "complete"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hook := fmt.Sprintf("%q -test.run=^TestExternalSyncChild$ & echo $! > child.pid", os.Args[0])
			p := SyncPlan{LocalRoot: root, Profile: Profile{SyncExternalCmd: hook}}
			if mode != "complete" {
				p.Profile.SyncExternalCmd += "; wait"
			}
			if mode == "deadline" {
				// The deadline must end a deliberately blocked child; it is not a
				// latency measurement or a sleep used to establish ordering.
				p.Deadline = wstestutil.Deadline(t, 5*time.Second)
			}
			done := make(chan error, 1)
			go func() { done <- (externalSyncDriver{}).Push(ctx, p) }()
			var pid int
			wstestutil.Wait(t, "hook published child pid", func() (bool, string) {
				b, err := os.ReadFile(filepath.Join(root, "child.pid"))
				if err == nil {
					pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
				}
				return err == nil && pid > 0, fmt.Sprintf("pid=%d err=%v", pid, err)
			})
			t.Cleanup(func() {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				_, _ = syscall.Wait4(pid, nil, 0, nil)
			})
			if mode == "cancel" {
				cancel()
			}
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 10*time.Second)))
			defer timer.Stop()
			select {
			case err := <-done:
				if mode != "complete" && err == nil {
					t.Fatal("cancelled hook succeeded")
				}
			case <-timer.C:
				t.Fatal("hook did not return after cancellation/completion")
			}
			// This test process subreaps orphaned hook children. Join the killed
			// child before asserting kill(pid, 0), which also sees zombies.
			wstestutil.Wait(t, "hook child reaped", func() (bool, string) {
				n, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
				return n == pid || errors.Is(err, syscall.ECHILD), fmt.Sprintf("wait=%d err=%v", n, err)
			})
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("child %d survived: %v", pid, err)
			}
		})
	}
}
