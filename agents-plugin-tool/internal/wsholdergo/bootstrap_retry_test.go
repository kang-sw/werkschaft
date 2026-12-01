package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// ERROR_ACCESS_DENIED is Win32 errno 5 on every host in these portable tests.
const windowsAccessDenied = syscall.Errno(5)

func isTestWindowsAccessDenied(err error) bool { return errors.Is(err, windowsAccessDenied) }

func TestWindowsServiceBreakawayRetry(t *testing.T) {
	other := errors.New("invalid binary")
	fallback := errors.New("fallback failed")
	for _, tc := range []struct {
		name          string
		first, second error
		flags         []uint32
		want          error
	}{
		{"breakaway", nil, nil, []uint32{0x09000200}, nil},
		{"denied", fmt.Errorf("CreateProcess: %w", windowsAccessDenied), nil, []uint32{0x09000200, 0x08000200}, nil},
		{"non-access-denied", other, nil, []uint32{0x09000200}, other},
		{"other-permission", os.ErrPermission, nil, []uint32{0x09000200}, os.ErrPermission},
		{"fallback-fails", windowsAccessDenied, fallback, []uint32{0x09000200, 0x08000200}, fallback},
		{"fallback-denied", windowsAccessDenied, windowsAccessDenied, []uint32{0x09000200, 0x08000200}, windowsAccessDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var commands []*exec.Cmd
			var flags []uint32
			cmd, err := startWindowsServiceWith(func() *exec.Cmd {
				c := exec.Command("holder")
				commands = append(commands, c)
				return c
			}, func(c *exec.Cmd, f uint32) error {
				flags = append(flags, f)
				if c != commands[len(commands)-1] {
					t.Fatal("start did not receive fresh factory command")
				}
				if len(flags) == 1 {
					return tc.first
				}
				if c == commands[0] {
					t.Fatal("fallback reused consumed command")
				}
				return tc.second
			}, isTestWindowsAccessDenied)
			if !errors.Is(err, tc.want) || !reflect.DeepEqual(flags, tc.flags) || len(commands) != len(flags) {
				t.Fatalf("flags=%#v commands=%d err=%v", flags, len(commands), err)
			}
			if err == nil && cmd != commands[len(commands)-1] || err != nil && cmd != nil {
				t.Fatal("returned command does not match successful attempt")
			}
		})
	}
}

func TestWindowsServiceRetryPipeHelper(t *testing.T) {
	if os.Getenv("HOLDER_RETRY_PIPE_HELPER") != "1" {
		return
	}
	if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

// Exercise actual os/exec failed-Start cleanup, then send bootstrap data through
// the same caller-owned pipes on the fresh command. The injected errno models
// Windows' denial after native launch setup even when this test runs on Unix.
func TestWindowsServiceRetryKeepsBootstrapPipes(t *testing.T) {
	for _, failFallback := range []bool{false, true} {
		t.Run(fmt.Sprint(failFallback), func(t *testing.T) {
			readyR, readyW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			controlR, controlW, err := os.Pipe()
			if err != nil {
				readyR.Close()
				readyW.Close()
				t.Fatal(err)
			}
			var childCloses, parentCloses int
			closeChild := sync.OnceFunc(func() {
				childCloses++
				readyW.Close()
				controlR.Close()
			})
			closeAll := sync.OnceFunc(func() {
				closeChild()
				parentCloses++
				readyR.Close()
				controlW.Close()
			})
			t.Cleanup(closeAll)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			missingDir := filepath.Join(t.TempDir(), "absent")
			attempts := 0
			var commands []*exec.Cmd
			var cmd *exec.Cmd
			fallbackErr := errors.New("fallback launch failed")
			err = startBootstrapTransaction(func() error {
				var launchErr error
				cmd, launchErr = startWindowsServiceWith(func() *exec.Cmd {
					c := exec.CommandContext(ctx, exe, "-test.run=^TestWindowsServiceRetryPipeHelper$")
					c.Env = append(os.Environ(), "HOLDER_RETRY_PIPE_HELPER=1")
					c.Stdin, c.Stdout, c.Stderr = controlR, readyW, io.Discard
					commands = append(commands, c)
					return c
				}, func(c *exec.Cmd, _ uint32) error {
					attempts++
					for _, f := range []*os.File{readyR, readyW, controlR, controlW} {
						if _, err := f.Stat(); err != nil {
							t.Fatalf("bootstrap handle invalid before attempt %d: %v", attempts, err)
						}
					}
					if attempts == 1 || failFallback {
						c.Dir = missingDir
						if err := c.Start(); err == nil {
							c.Process.Kill()
							c.Wait()
							t.Fatal("invalid working directory unexpectedly started")
						}
						if attempts == 1 {
							return fmt.Errorf("CreateProcess: %w", windowsAccessDenied)
						}
						return fallbackErr
					}
					return c.Start()
				}, isTestWindowsAccessDenied)
				return launchErr
			}, closeChild, closeAll)
			if attempts != 2 || len(commands) != 2 || commands[0] == commands[1] || childCloses != 1 {
				t.Fatalf("attempts=%d commands=%d child closes=%d", attempts, len(commands), childCloses)
			}
			if failFallback {
				if !errors.Is(err, fallbackErr) || cmd != nil || parentCloses != 1 {
					t.Fatalf("failed fallback unwind: cmd=%v err=%v parent closes=%d", cmd, err, parentCloses)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				ended := make(chan struct{})
				var waitErr error
				go func() { waitErr = cmd.Wait(); close(ended) }()
				t.Cleanup(func() {
					cancel()
					closeAll()
					wstestutil.WaitSignal(t, "fallback child reaped", ended)
				})
				if _, err := controlW.Write([]byte("private bootstrap")); err != nil {
					t.Fatal(err)
				}
				controlW.Close()
				readDone := make(chan struct{})
				var data []byte
				var readErr error
				go func() { data, readErr = io.ReadAll(readyR); close(readDone) }()
				t.Cleanup(func() {
					closeAll()
					wstestutil.WaitSignal(t, "bootstrap reader joined", readDone)
				})
				wstestutil.WaitSignal(t, "fallback bootstrap delivered", readDone)
				wstestutil.WaitSignal(t, "fallback child exited", ended)
				if string(data) != "private bootstrap" || readErr != nil || waitErr != nil {
					t.Fatalf("data=%q read=%v wait=%v", data, readErr, waitErr)
				}
				closeAll()
			}
			for _, f := range []*os.File{readyR, readyW, controlR, controlW} {
				// A second Close must report Go's closed state on both platforms.
				// Windows Stat bypasses that state and returns ERROR_INVALID_HANDLE.
				if err := f.Close(); !errors.Is(err, os.ErrClosed) {
					t.Fatalf("bootstrap handle leaked: %v", err)
				}
			}
			closeAll()
			if childCloses != 1 || parentCloses != 1 {
				t.Fatalf("duplicate closure: child=%d parent=%d", childCloses, parentCloses)
			}
		})
	}
}
