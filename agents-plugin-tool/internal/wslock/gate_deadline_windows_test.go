//go:build windows

package wslock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestGateDeadlineWindowsRetry(t *testing.T) {
	for _, op := range []string{"open", "rename"} {
		t.Run(op, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "token")
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				t.Fatal(err)
			}
			// Deny sharing until the operation returns. A retry cannot
			// succeed, so reaching the backoff is a causal expiry point.
			h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
				0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(h)
			child, cancel := context.WithCancel(testContext(t))
			defer cancel()
			deadline := &churnDeadlineContext{Context: child, cancel: cancel}
			ctx := &gateWaitContext{Context: deadline, onWait: deadline.expire}
			switch op {
			case "open":
				err = withQueueGateOS(ctx, path, func() error {
					t.Error("entered the gate while another handle held it")
					return nil
				})
			case "rename":
				err = renameQueueFile(ctx, path, filepath.Join(dir, "claimed"))
			}
			if !deadline.expired || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("retry expired=%v err=%v", deadline.expired, err)
			}
			called := false
			err = retryTransientWindowsGate(ctx, func() error {
				called = true
				return nil
			})
			if called || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("retry after deadline called=%v err=%v", called, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "claimed")); !os.IsNotExist(err) {
				t.Fatalf("unexpected claimed token, stat=%v", err)
			}
		})
	}
}
