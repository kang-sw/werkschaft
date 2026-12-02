package wsholdergo

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBootstrapCancellationKillsUnpublishedNonconformingImage(t *testing.T) {
	for _, readiness := range []string{"closed", "open"} {
		t.Run(readiness, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			t.Setenv("HOLDER_STARTUP_STALL", listener.Addr().String())
			t.Setenv("HOLDER_STARTUP_STALL_READY", readiness)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			identity, err := HashExecutable(exe, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(integrationContext(t))
			defer cancel()
			var launchErr error
			done := make(chan struct{})
			dir := t.TempDir()
			go func() {
				_, launchErr = launchCore(ctx, dir, EnsureOptions{Executable: identity})
				close(done)
			}()
			// The helper announces itself over a separate connection before cancellation.
			if tcp, ok := listener.(*net.TCPListener); ok {
				_ = tcp.SetDeadline(wstestutil.Deadline(t, DefaultStartupTimeout))
			}
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(wstestutil.Deadline(t, DefaultStartupTimeout))
			if _, err = bufio.NewReader(conn).ReadString('\n'); err != nil {
				t.Fatal(err)
			}
			cancel()
			wstestutil.WaitSignal(t, "non-conforming bootstrap killed and joined", done)
			if !errors.Is(launchErr, context.Canceled) {
				t.Fatalf("launch error: %v", launchErr)
			}
		})
	}
}

func TestBootstrapPreservesPublishedAndUnreadableGeneration(t *testing.T) {
	dir := t.TempDir()
	record := recordFixture(t)
	options := EnsureOptions{Executable: ExecutableIdentity{Hash: record.BinaryHash}}
	if !unpublishedCore(dir, options) {
		t.Fatal("missing record treated as published")
	}
	if err := publishRecord(dir, record, nil); err != nil {
		t.Fatal(err)
	}
	if unpublishedCore(dir, options) {
		t.Fatal("valid published record eligible for kill")
	}
	if err := os.WriteFile(filepath.Join(dir, record.Generation()+".json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if unpublishedCore(dir, options) {
		t.Fatal("unreadable generation eligible for kill")
	}
}
