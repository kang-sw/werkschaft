package wsholdergo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// dialSignalConn wraps a synthetic net.Pipe endpoint and signals causal entry
// points so tests can cancel deterministically instead of relying on timing.
type dialSignalConn struct {
	net.Conn
	readErr      error
	readEntered  chan struct{}
	writeEntered chan struct{}
	readOnce     sync.Once
	writeOnce    sync.Once
}

func (c *dialSignalConn) Read(p []byte) (int, error) {
	if c.readEntered != nil {
		c.readOnce.Do(func() { close(c.readEntered) })
	}
	if c.readErr != nil {
		return 0, c.readErr
	}
	return c.Conn.Read(p)
}

func (c *dialSignalConn) Write(p []byte) (int, error) {
	if c.writeEntered != nil {
		c.writeOnce.Do(func() { close(c.writeEntered) })
	}
	return c.Conn.Write(p)
}

type dialOutcome struct {
	client *Client
	err    error
}

func dialTestEndpoint() Endpoint {
	e := endpoint()
	// The injected DialContext ignores the address; validation only requires a
	// well-formed loopback endpoint, and no real connection is ever attempted.
	e.Address = "127.0.0.1:1"
	return e
}

func dialAsync(ctx context.Context, e Endpoint, conn net.Conn) (<-chan struct{}, <-chan dialOutcome) {
	done := make(chan struct{})
	outcome := make(chan dialOutcome, 1)
	go func() {
		client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return conn, nil
		}})
		outcome <- dialOutcome{client: client, err: err}
		close(done)
	}()
	return done, outcome
}

func awaitDial(t *testing.T, done <-chan struct{}, outcome <-chan dialOutcome) dialOutcome {
	t.Helper()
	wstestutil.WaitSignal(t, "dial returned", done)
	return <-outcome
}

// assertDialCanceledWithTimeout requires both the context cause and the
// underlying I/O timeout produced when Dial's cancellation deadline interrupts
// the handshake on a net.Pipe.
func assertDialCanceledWithTimeout(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("Dial succeeded, want joined context and I/O errors")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Dial error %v does not wrap context.Canceled", err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		// Underlying synthetic I/O timeout preserved.
	} else if errors.Is(err, os.ErrDeadlineExceeded) {
		// Equivalent underlying deadline expiry.
	} else {
		t.Fatalf("Dial error %v does not preserve the underlying I/O timeout", err)
	}
	if err == context.Canceled {
		t.Fatalf("Dial error is only context.Canceled; underlying I/O error was replaced: %v", err)
	}
	if !strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Fatalf("Dial error %q does not mention %q", err, context.Canceled)
	}
}

func TestDialContextCanceledDuringHelloPreservesBothErrors(t *testing.T) {
	e := dialTestEndpoint()
	clientPipe, serverPipe := net.Pipe()
	defer serverPipe.Close()
	defer clientPipe.Close()

	readEntered := make(chan struct{})
	conn := &dialSignalConn{Conn: clientPipe, readEntered: readEntered}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done, outcome := dialAsync(ctx, e, conn)
	wstestutil.WaitSignal(t, "dial entered hello read", readEntered)
	cancel()
	res := awaitDial(t, done, outcome)
	if res.client != nil {
		t.Fatalf("Dial returned client %v, want nil", res.client)
	}
	assertDialCanceledWithTimeout(t, res.err)
}

func TestDialContextCanceledDuringAuthWritePreservesBothErrors(t *testing.T) {
	e := dialTestEndpoint()
	clientPipe, serverPipe := net.Pipe()
	defer serverPipe.Close()
	defer clientPipe.Close()

	writeEntered := make(chan struct{})
	conn := &dialSignalConn{Conn: clientPipe, writeEntered: writeEntered}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	helloWritten := make(chan struct{})
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer close(helloWritten)
		_ = writeFull(serverPipe, dialHelloFrameBytes(e))
		// Deliberately never read the auth frame: the client's writeFull
		// blocks on the synchronous pipe until cancellation interrupts it.
	}()

	done, outcome := dialAsync(ctx, e, conn)
	wstestutil.WaitSignal(t, "dial entered auth write", writeEntered)
	cancel()
	res := awaitDial(t, done, outcome)
	if res.client != nil {
		t.Fatalf("Dial returned client %v, want nil", res.client)
	}
	assertDialCanceledWithTimeout(t, res.err)
	wstestutil.WaitSignal(t, "hello writer finished", helloWritten)
	wstestutil.WaitSignal(t, "hello writer goroutine finished", serverDone)
}

func dialHelloFrameBytes(e Endpoint) []byte {
	b, _ := encodeFrame(hello{Hello: "ws-holder-go", ProtocolVersion: ProtocolVersion, Kind: e.Kind, ID: e.ID, BinaryHash: e.BinaryHash})
	return b
}

func TestDialContextCanceledDuringAuthReplyPreservesBothErrors(t *testing.T) {
	e := dialTestEndpoint()
	clientPipe, serverPipe := net.Pipe()
	defer serverPipe.Close()
	defer clientPipe.Close()

	conn := &dialSignalConn{Conn: clientPipe}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	authRead := make(chan struct{})
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		if err := writeFull(serverPipe, dialHelloFrameBytes(e)); err != nil {
			return
		}
		var req request
		// Reading the auth frame is the causal barrier proving the client
		// write completed and the client proceeds to wait for the reply,
		// which this server deliberately never sends.
		_ = readFrame(bufio.NewReader(serverPipe), &req)
		close(authRead)
	}()

	done, outcome := dialAsync(ctx, e, conn)
	wstestutil.WaitSignal(t, "server read auth request", authRead)
	cancel()
	res := awaitDial(t, done, outcome)
	if res.client != nil {
		t.Fatalf("Dial returned client %v, want nil", res.client)
	}
	assertDialCanceledWithTimeout(t, res.err)
	wstestutil.WaitSignal(t, "auth server goroutine finished", serverDone)
}

func TestDialContextCanceledOnDialFailurePreservesBothErrors(t *testing.T) {
	e := dialTestEndpoint()
	sentinel := errors.New("synthetic dial failure")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
		cancel()
		return nil, sentinel
	}})
	if client != nil {
		t.Fatalf("Dial returned client %v, want nil", client)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Dial error %v does not wrap context.Canceled", err)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("Dial error %v does not wrap underlying dial error %v", err, sentinel)
	}
}

func TestDialHandshakeErrorUnchangedWithoutCancellation(t *testing.T) {
	e := dialTestEndpoint()

	t.Run("dial failure", func(t *testing.T) {
		sentinel := errors.New("synthetic dial failure")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, sentinel
		}})
		if client != nil {
			t.Fatalf("Dial returned client %v, want nil", client)
		}
		if err != sentinel {
			t.Fatalf("Dial error %v changed without cancellation, want exactly %v", err, sentinel)
		}
	})

	t.Run("hello read failure", func(t *testing.T) {
		sentinel := errors.New("synthetic hello read failure")
		clientPipe, serverPipe := net.Pipe()
		defer serverPipe.Close()
		defer clientPipe.Close()
		conn := &dialSignalConn{Conn: clientPipe, readErr: sentinel}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return conn, nil
		}})
		if client != nil {
			t.Fatalf("Dial returned client %v, want nil", client)
		}
		if err != sentinel {
			t.Fatalf("Dial error %v changed without cancellation, want exactly %v", err, sentinel)
		}
		if errors.Is(err, context.Canceled) {
			t.Fatalf("Dial error %v unexpectedly wraps context.Canceled", err)
		}
	})
}

func TestDialHandshakeErrorAlreadyWrappedContextNotDuplicated(t *testing.T) {
	e := dialTestEndpoint()
	wrapped := fmt.Errorf("synthetic dial: %w", context.Canceled)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
		cancel()
		return nil, wrapped
	}})
	if client != nil {
		t.Fatalf("Dial returned client %v, want nil", client)
	}
	if err != wrapped {
		t.Fatalf("Dial error %v changed although it already wraps context.Canceled, want exactly %v", err, wrapped)
	}
}
