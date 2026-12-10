package wsholdergo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A replacement image can forward an existing generation's readiness and
// remain alive after that generation shuts down. Its executable must not stay
// locked after a successful launchCore return.
func TestBootstrapJoinsReadinessForwarder(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("HOLDER_FORWARD_READY", listener.Addr().String())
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
	var ready Record
	var launchErr error
	done := make(chan struct{})
	dir := filepath.Join(t.TempDir(), "holders-go")
	go func() {
		ready, launchErr = launchCore(ctx, dir, EnsureOptions{Executable: identity})
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "forwarder launch completed", done)
	})
	_ = listener.(*net.TCPListener).SetDeadline(wstestutil.Deadline(t, DefaultStartupTimeout))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() // Release the child before joining launch on failure.
	_ = conn.SetDeadline(wstestutil.Deadline(t, DefaultStartupTimeout))
	forwarded := recordFixture(t)
	if err := json.NewEncoder(conn).Encode(forwarded); err != nil {
		t.Fatal(err)
	}
	var child Record
	if err := json.NewDecoder(conn).Decode(&child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		wstestutil.Wait(t, "forwarder process exited", func() (bool, string) {
			gone, err := processDeadOrReused(child, nil)
			return gone, fmt.Sprintf("pid=%d gone=%t err=%v", child.PID, gone, err)
		})
	})
	var controlClosed [1]byte
	if _, err := io.ReadFull(conn, controlClosed[:]); err != nil {
		t.Fatal(err)
	}
	// The child has observed control EOF and is blocked on our release, so a
	// return in this observation window proves launch failed to join its exit.
	window := time.NewTimer(time.Until(wstestutil.Deadline(t, time.Second)))
	defer window.Stop()
	select {
	case <-done:
		t.Fatalf("launch returned while readiness forwarder was still alive: %v", launchErr)
	case <-window.C:
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "forwarder joined before successful return", done)
	if launchErr != nil || ready != forwarded {
		t.Fatalf("forwarded readiness: %v; error: %v", ready, launchErr)
	}
	if gone, err := processDeadOrReused(child, nil); err != nil || !gone {
		t.Fatalf("forwarder not joined: gone=%t err=%v", gone, err)
	}
}
