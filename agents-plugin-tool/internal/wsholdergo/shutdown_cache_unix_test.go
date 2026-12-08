//go:build !windows

package wsholdergo

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
)

// Use the same signal and bootstrap lifetime as the holder entrypoint, with a
// native subprocess so a stuck Serve cannot leak a goroutine into the test.
func TestSIGTERMShutdownAfterCacheRemoval(t *testing.T) {
	if kind := os.Getenv("HOLDER_REMOVED_CACHE_HELPER"); kind != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err := ServeHolder(ctx, ServeOptions{
			Kind: kind, CacheDir: os.Getenv("HOLDER_REMOVED_CACHE_ROOT"),
			Bootstrap: &Bootstrap{Control: os.Stdin, Ready: os.Stdout},
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, kind := range []string{"core", "pty"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(testContext(t), exe, "-test.run=^TestSIGTERMShutdownAfterCacheRemoval$")
			cmd.Env = append(os.Environ(), "HOLDER_REMOVED_CACHE_HELPER="+kind, "HOLDER_REMOVED_CACHE_ROOT="+root)
			control, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			ready, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			joined := false
			defer func() {
				control.Close()
				if !joined {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			var record Record
			if err := decodeTestBootstrap(t, ready, &record); err != nil {
				t.Fatal(err)
			}
			control.Close()
			// Authentication proves publication finished and Serve is accepting.
			client, err := Attach(testContext(t), record)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			joined = true
			if err != nil {
				t.Fatalf("holder did not retire after SIGTERM: %v", err)
			}
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatalf("shutdown recreated cache: %v", err)
			}
		})
	}
}
