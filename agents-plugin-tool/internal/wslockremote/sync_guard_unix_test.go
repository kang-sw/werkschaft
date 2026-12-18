//go:build darwin || linux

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

func TestOpaqueSyncCeiling(t *testing.T) {
	for _, driver := range []string{SyncDriverRsync, SyncDriverExternal} {
		t.Run(driver, func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "tree/file", "body")
			mustSync(t, syscall.Mkfifo(filepath.Join(local, "hold"), 0600))
			// The hook waits for a descendant. Its PID is published by the
			// descendant itself before opening a FIFO with no writer.
			putSync(t, local, "silent", "#!/bin/sh\nprintf '%s\\n' \"$@\" > args\necho $$ > child.pid\nread line < hold\n")
			if driver == SyncDriverExternal {
				mustSync(t, wslock.InitializeSupervisor())
			}

			clock := newFakeClock()
			clientTimer, serverTimer := newSyncTimerClock(clock), newSyncTimerClock(clock)
			client := startGuardedSync(t, clientTimer, driver)
			server := startGuardedSync(t, serverTimer, driver)
			for _, timer := range []*syncTimerClock{clientTimer, serverTimer} {
				if got := result(t, "opaque timer", timer.armed); got != 30*time.Minute {
					t.Fatalf("opaque delay = %v", got)
				}
			}
			controller, worker := pair(t, ConnOptions{})
			worker.BindSyncGuard(server.Context)
			p := SyncPlan{LocalRoot: local, RemoteWorkdir: remote, Dirs: []string{"tree"},
				LocalRsync: filepath.Join(local, "silent"), StallTimeout: 17 * time.Second,
				Env: []string{"HOME=" + local}, Profile: Profile{Host: "host", SyncExternalCmd: "./silent & wait"},
				Transport: tarReplyRouter(t, &syncFixture{controller: controller})}
			drivers, err := SelectSyncDriver(driver, v2SyncHello(true), p.LocalRsync)
			mustSync(t, err)
			// Prepare is metadata. It must neither switch to idle detection
			// nor restart the thirty minutes from this later point.
			elapseSync(clock, 6*time.Minute)
			done := client.run(t, controller, func() error { return PushSyncDrivers(client.Context, drivers, p) })
			// If process-group cancellation regresses, release the child
			// through its private FIFO instead of signalling a recycled PID.
			t.Cleanup(func() {
				if f, err := os.OpenFile(filepath.Join(local, "hold"), os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = f.Close()
				}
			})
			if driver == SyncDriverRsync {
				req := result(t, "rsync prepare", worker.Controls())
				if req.Kind != "rsync_prepare" {
					t.Fatal(req)
				}
				mustSync(t, (Workspace{Root: remote}).ServeOpen(server.Context, worker.Channel(req.Channel), req))
			}
			var pid int
			wstestutil.Wait(t, "silent client published pid", func() (bool, string) {
				select {
				case pushErr := <-done:
					t.Fatalf("client exited early: %v", pushErr)
				default:
				}
				b, err := os.ReadFile(filepath.Join(local, "child.pid"))
				if err == nil && strings.HasSuffix(string(b), "\n") {
					pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
				}
				return err == nil && pid > 0, fmt.Sprintf("pid=%d err=%v", pid, err)
			})
			if driver == SyncDriverRsync {
				args, err := os.ReadFile(filepath.Join(local, "args"))
				mustSync(t, err)
				if !strings.Contains(string(args), "--timeout=17\n") {
					t.Errorf("rsync lost its shorter inactivity timeout: %s", args)
				}
			}
			elapseSync(clock, 23*time.Minute)
			mustSync(t, controller.send(frame{kind: FramePing}))
			mustSync(t, controller.SendControl(Control{Type: ControlNotice}))
			if m := result(t, "notice after keepalive", worker.Controls()); m.Type != ControlNotice {
				t.Fatal(m)
			}
			// An early wake at minute 29 sees exactly one minute left on
			// both sides, despite the preparation and subsequent ping.
			clock.advance(0)
			for _, timer := range []*syncTimerClock{clientTimer, serverTimer} {
				if got := result(t, "remaining opaque timer", timer.armed); got != time.Minute {
					t.Fatalf("remaining opaque delay = %v", got)
				}
			}
			clock.advance(time.Minute)
			client.expired(t, errSyncOpaque)
			server.expired(t, errSyncOpaque)
			pushErr := result(t, "cancelled driver returned", done)
			if pushErr == nil || client.stop() != errSyncOpaque || server.stop() != errSyncOpaque {
				t.Fatalf("opaque cancellation: driver=%v client=%v server=%v", pushErr, client.stop(), server.stop())
			}
			// Linux subreaps orphaned hook children. On Darwin init does so.
			wstestutil.Wait(t, "silent process gone", func() (bool, string) {
				n, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
				gone := errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
				return gone && (n == pid || errors.Is(err, syscall.ECHILD)), fmt.Sprintf("pid=%d wait=%d err=%v", pid, n, err)
			})
		})
	}
}

func TestSyncGuardSFTPPerPut(t *testing.T) {
	local := t.TempDir()
	mustSync(t, syscall.Mkfifo(filepath.Join(local, "hold"), 0600))
	putSync(t, local, "sftp", "#!/bin/sh\nread line < hold\n")
	clock := newFakeClock()
	client := startGuardedSync(t, clock, SyncDriverSftp)
	finish := guardFrom(client.Context).sftpBatch(true)
	defer finish()
	// A batch remains live past the ordinary idle limit. Freeze the
	// guard clock here and let only the production per-put deadline fire.
	elapseSync(clock, 6*time.Minute)
	p := SyncPlan{LocalRoot: local, Env: []string{"HOME=" + local}, StallTimeout: time.Millisecond}
	_, err := sftpPut(client.Context, p, filepath.Join(local, "sftp"), "file", "/stage/file")
	if !errors.Is(err, context.DeadlineExceeded) || client.Err() != nil {
		t.Fatalf("put=%v sync=%v", err, client.Err())
	}
	finish()
	mustSync(t, client.stop())
}
