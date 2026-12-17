package wsholdergo

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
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

// segmentedReader returns one configured chunk per Read so framing boundaries
// are deterministic regardless of transport packetization.
type segmentedReader struct {
	chunks [][]byte
}

func (r *segmentedReader) Read(p []byte) (int, error) {
	for len(r.chunks) > 0 && len(r.chunks[0]) == 0 {
		r.chunks = r.chunks[1:]
	}
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	return n, nil
}

// A replacement image can forward an existing generation's readiness and
// remain alive after that generation shuts down. Its executable must not stay
// locked after a successful launchCore return.
func TestBootstrapJoinsReadinessForwarder(t *testing.T) {
	for i, tc := range []struct {
		name     string
		coalesce bool
	}{
		{name: "coalesced", coalesce: true},
		{name: "split", coalesce: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testBootstrapJoinsReadinessForwarder(t, i, tc.coalesce)
		})
	}
	t.Run("rejects_invalid_marker", func(t *testing.T) {
		base, err := json.Marshal(recordFixture(t))
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name    string
			payload []byte
		}{
			{name: "wrong_marker", payload: append(append(append([]byte{}, base...), '\n'), 2)},
			{name: "wrong_newline", payload: append(append(append([]byte{}, base...), ' '), 1)},
			{name: "truncated_marker", payload: append(append([]byte{}, base...), '\n')},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := readForwarderIdentity(&segmentedReader{chunks: [][]byte{tc.payload}}); err == nil {
					t.Fatal("readForwarderIdentity accepted invalid framing")
				}
			})
		}
	})
}

func testBootstrapJoinsReadinessForwarder(t *testing.T, variant int, coalesce bool) {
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
	_ = listener.(*net.TCPListener).SetDeadline(wstestutil.WaitDeadline(t))
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close() // Release the child before joining launch on failure.
	if err := conn.SetDeadline(wstestutil.WaitDeadline(t)); err != nil {
		t.Fatal(err)
	}
	forwarded := recordFixture(t)
	forwarded.Port += variant
	if err := json.NewEncoder(conn).Encode(forwarded); err != nil {
		t.Fatal(err)
	}
	raw := bufio.NewReader(conn)
	line, err := raw.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read forwarded child record: %v", err)
	}
	var marker [1]byte
	if _, err := io.ReadFull(raw, marker[:]); err != nil {
		t.Fatalf("read control EOF marker: %v", err)
	}
	payload := append(append([]byte{}, line...), marker[0])
	var chunks [][]byte
	if coalesce {
		chunks = [][]byte{payload}
	} else {
		chunks = [][]byte{line[:len(line)-1], line[len(line)-1:], marker[:]}
	}
	child, err := readForwarderIdentity(&segmentedReader{chunks: chunks})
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
