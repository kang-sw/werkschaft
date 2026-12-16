//go:build unix

package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/unix"
)

func TestStudioAttachmentFIFOSwap(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "shot.png")
	if err := os.WriteFile(path, studioTestPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	// Resolve and replace before the open, without scheduler timing. A watchdog
	// bounds regressions; cleanup opens a writer to release a mistakenly blocking
	// reader before joining it and removing the temporary directory.
	done := make(chan struct{})
	var readErr error
	var block contentBlock
	var size int
	t.Cleanup(func() {
		fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK, 0)
		if err == nil {
			defer unix.Close(fd)
		}
		wstestutil.WaitSignal(t, "FIFO read cleanup", done)
	})
	beforeOpen := func() {
		if err := os.Remove(path); err != nil {
			panic(err)
		}
		if err := unix.Mkfifo(path, 0600); err != nil {
			panic(err)
		}
	}
	go func() {
		defer close(done)
		block, size, _, readErr = readConfinedStudioImage(root, path, beforeOpen)
	}()
	wstestutil.WaitSignal(t, "nonblocking FIFO rejection", done)
	if readErr == nil || size != 0 || block.Data != "" {
		t.Fatalf("FIFO accepted: %d bytes, %v", size, readErr)
	}
}
