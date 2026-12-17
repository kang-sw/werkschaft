package wsholdergo

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// readForwarderIdentity decodes the child's forwarded identity and then reads
// its JSON newline and one-byte control-EOF marker from the decoder's buffered
// remainder before the underlying reader, so read-ahead bytes are not lost.
func readForwarderIdentity(r io.Reader) (Record, error) {
	dec := json.NewDecoder(r)
	var child Record
	if err := dec.Decode(&child); err != nil {
		return Record{}, fmt.Errorf("decode forwarded child identity: %w", err)
	}
	rest := io.MultiReader(dec.Buffered(), r)
	var newline [1]byte
	if _, err := io.ReadFull(rest, newline[:]); err != nil {
		return Record{}, fmt.Errorf("read forwarded identity newline: %w", err)
	}
	if newline[0] != '\n' {
		return Record{}, fmt.Errorf("forwarded identity delimiter = %#x, want newline", newline[0])
	}
	var marker [1]byte
	if _, err := io.ReadFull(rest, marker[:]); err != nil {
		return Record{}, fmt.Errorf("read control EOF marker: %w", err)
	}
	if marker[0] != 1 {
		return Record{}, fmt.Errorf("control EOF marker = %#x, want 1", marker[0])
	}
	return child, nil
}

// A replacement image can forward an existing generation's readiness and
// remain alive after that generation shuts down. Its executable must not stay
// locked after a successful launchCore return.
func TestBootstrapJoinsReadinessForwarder(t *testing.T) {
	const identityJSON = `{"pid":7}`
	for _, tc := range []struct {
		name string
		read io.Reader
	}{
		{name: "coalesced", read: strings.NewReader(identityJSON + "\n\x01")},
		{name: "split", read: io.MultiReader(strings.NewReader(identityJSON), strings.NewReader("\n"), strings.NewReader("\x01"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readForwarderIdentity(tc.read)
			if err != nil {
				t.Fatal(err)
			}
			if got.PID != 7 {
				t.Fatalf("decoded identity PID = %d, want 7", got.PID)
			}
		})
	}
	t.Run("rejects_invalid_marker", func(t *testing.T) {
		for _, payload := range []string{
			identityJSON + "\n\x02",
			identityJSON + " \x01",
			identityJSON + "\n",
		} {
			if _, err := readForwarderIdentity(strings.NewReader(payload)); err == nil {
				t.Fatal("readForwarderIdentity accepted invalid framing")
			}
		}
	})
	testBootstrapJoinsReadinessForwarder(t)
}

func testBootstrapJoinsReadinessForwarder(t *testing.T) {
	t.Helper()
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
	ctx, cancel := wstestutil.WaitContext(t)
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
	if err := listener.(*net.TCPListener).SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() // Release the child before joining launch on failure.
	if err := conn.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	forwarded := recordFixture(t)
	if err := json.NewEncoder(conn).Encode(forwarded); err != nil {
		t.Fatal(err)
	}
	child, err := readForwarderIdentity(conn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		wstestutil.Wait(t, "forwarder process exited", func() (bool, string) {
			gone, err := processDeadOrReused(child, nil)
			return gone, fmt.Sprintf("pid=%d gone=%t err=%v", child.PID, gone, err)
		})
	})
	// The validated control EOF marker proves the child observed control EOF
	// and is blocked on our release byte, so launchCore must still be joining
	// its exit; an early return proves launch failed to join.
	select {
	case <-done:
		t.Fatalf("launch returned while readiness forwarder was still alive: %v", launchErr)
	default:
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
