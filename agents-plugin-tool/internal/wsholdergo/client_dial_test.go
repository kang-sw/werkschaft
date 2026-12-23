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
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// dialSignalConn wraps a synthetic net.Pipe endpoint and signals causal entry
// points so tests can cancel deterministically instead of relying on timing.
type dialSignalConn struct {
	net.Conn
	readErr      error
	readEntered  chan struct{}
	writeEntered chan struct{}
	// afterRead, when non-nil, runs after a data-bearing Read returns and
	// before the bytes reach Dial, so a test can expire the context at the
	// exact moment valid DATA arrives but before Dial validates it.
	afterRead func()
	readOnce  sync.Once
	writeOnce sync.Once
}

func (c *dialSignalConn) Read(p []byte) (int, error) {
	if c.readEntered != nil {
		c.readOnce.Do(func() { close(c.readEntered) })
	}
	if c.readErr != nil {
		return 0, c.readErr
	}
	n, err := c.Conn.Read(p)
	if n > 0 && c.afterRead != nil {
		c.afterRead()
	}
	return n, err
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

	// The hello write completes causally before the client can enter the
	// auth write (the writeEntered barrier below); the server deliberately
	// never reads the auth frame, so the client auth write blocks on the
	// synchronous pipe until cancellation interrupts it.
	go func() { _ = writeFull(serverPipe, dialHelloFrameBytes(e)) }()

	done, outcome := dialAsync(ctx, e, conn)
	wstestutil.WaitSignal(t, "dial entered auth write", writeEntered)
	cancel()
	res := awaitDial(t, done, outcome)
	if res.client != nil {
		t.Fatalf("Dial returned client %v, want nil", res.client)
	}
	assertDialCanceledWithTimeout(t, res.err)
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
	go func() {
		if err := writeFull(serverPipe, dialHelloFrameBytes(e)); err != nil {
			return
		}
		var req request
		// Reading the auth frame is the causal barrier proving the client
		// write completed and the client proceeds to wait for the reply,
		// which this server deliberately never sends. Closing authRead is
		// the goroutine's last action, so no separate done signal is needed.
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

// dialFakeDeadlineContext is a synthetic context that reports
// context.DeadlineExceeded only after expire is called, so a test can
// expire it at a causal barrier instead of relying on a real timer.
type dialFakeDeadlineContext struct {
	done chan struct{}
	mu   sync.Mutex
	err  error
}

func newDialFakeDeadlineContext() *dialFakeDeadlineContext {
	return &dialFakeDeadlineContext{done: make(chan struct{})}
}

func (c *dialFakeDeadlineContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *dialFakeDeadlineContext) Done() <-chan struct{}       { return c.done }
func (c *dialFakeDeadlineContext) Value(any) any               { return nil }

func (c *dialFakeDeadlineContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *dialFakeDeadlineContext) expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = context.DeadlineExceeded
		close(c.done)
	}
}

// runDialProtocolRefusal drives one Dial against a synthetic server that
// sends h as the hello frame and, when auth is non-nil, reads the auth
// request and replies with auth. expire runs inside the client's Read of
// the expireOnDataRead-th data-bearing frame (1 = hello, 2 = auth reply),
// before Dial validates those bytes, so the context expiry is causally
// concurrent with the protocol refusal Dial is about to produce.
func runDialProtocolRefusal(t *testing.T, ctx context.Context, e Endpoint, expireOnDataRead int, expire func(), h hello, auth *reply) dialOutcome {
	t.Helper()
	clientPipe, serverPipe := net.Pipe()
	defer serverPipe.Close()
	defer clientPipe.Close()

	dataReads := 0 // only touched by Dial's single reader goroutine via Read
	conn := &dialSignalConn{Conn: clientPipe, afterRead: func() {
		dataReads++
		if dataReads == expireOnDataRead {
			expire()
		}
	}}
	go func() {
		helloBytes, _ := encodeFrame(h)
		if err := writeFull(serverPipe, helloBytes); err != nil {
			return
		}
		if auth == nil {
			return
		}
		var req request
		_ = readFrame(bufio.NewReader(serverPipe), &req)
		authBytes, _ := encodeFrame(*auth)
		_ = writeFull(serverPipe, authBytes)
	}()

	done, outcome := dialAsync(ctx, e, conn)
	res := awaitDial(t, done, outcome)
	if res.client != nil {
		t.Fatalf("Dial returned client %v, want nil", res.client)
	}
	return res
}

func TestDialProtocolRefusalConcurrentCancelPreservesCauseAndTypedError(t *testing.T) {
	e := dialTestEndpoint()
	validHello := hello{Hello: "ws-holder-go", ProtocolVersion: ProtocolVersion, Kind: e.Kind, ID: e.ID, BinaryHash: e.BinaryHash}

	assertWire := func(t *testing.T, err error, code string) *Error {
		t.Helper()
		var wire *Error
		if !errors.As(err, &wire) || wire.Code != code {
			t.Fatalf("Dial error %v does not preserve typed *Error with code %q (got %v)", err, code, wire)
		}
		return wire
	}

	t.Run("identity refusal concurrent cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h := validHello
		h.ID = strings.Repeat("f", 32)
		res := runDialProtocolRefusal(t, ctx, e, 1, cancel, h, nil)
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("Dial error %v does not wrap context.Canceled", res.err)
		}
		assertWire(t, res.err, "identity")
	})

	t.Run("binary replacement concurrent cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h := validHello
		h.BinaryHash = strings.Repeat("f", 64)
		res := runDialProtocolRefusal(t, ctx, e, 1, cancel, h, nil)
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("Dial error %v does not wrap context.Canceled", res.err)
		}
		var replaced *ErrBinaryReplaced
		if !errors.As(res.err, &replaced) {
			t.Fatalf("Dial error %v does not preserve typed *ErrBinaryReplaced", res.err)
		}
		if replaced.ObservedHash != h.BinaryHash {
			t.Fatalf("Dial error %v preserved wrong binary replacement: %+v", res.err, replaced)
		}
	})

	t.Run("auth refusal concurrent cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		auth := reply{RequestID: 1, OK: false, Error: refusal("authentication", "synthetic auth refusal")}
		res := runDialProtocolRefusal(t, ctx, e, 2, cancel, validHello, &auth)
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("Dial error %v does not wrap context.Canceled", res.err)
		}
		assertWire(t, res.err, "authentication")
	})

	t.Run("identity refusal concurrent deadline expiry", func(t *testing.T) {
		fake := newDialFakeDeadlineContext()
		h := validHello
		h.ID = strings.Repeat("f", 32)
		res := runDialProtocolRefusal(t, fake, e, 1, fake.expire, h, nil)
		if !errors.Is(res.err, context.DeadlineExceeded) {
			t.Fatalf("Dial error %v does not wrap context.DeadlineExceeded", res.err)
		}
		if errors.Is(res.err, context.Canceled) {
			t.Fatalf("Dial error %v unexpectedly wraps context.Canceled", res.err)
		}
		assertWire(t, res.err, "identity")
	})

	t.Run("identity refusal with live context unchanged", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h := validHello
		h.ID = strings.Repeat("f", 32)
		res := runDialProtocolRefusal(t, ctx, e, 1, func() {}, h, nil)
		wire := assertWire(t, res.err, "identity")
		if res.err != any(wire) {
			t.Fatalf("Dial error %v changed although the context is live, want exactly the typed refusal %v", res.err, wire)
		}
	})
}

func TestDialValidationErrorNotJoinedWithExpiredContext(t *testing.T) {
	fake := newDialFakeDeadlineContext()
	fake.expire()
	dialed := false
	client, err := Dial(fake, Endpoint{}, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("must not dial")
	}})
	if client != nil {
		t.Fatalf("Dial returned client %v, want nil", client)
	}
	if dialed {
		t.Fatal("Dial invoked DialContext for an invalid endpoint")
	}
	var wire *Error
	if !errors.As(err, &wire) || wire.Code != "identity" {
		t.Fatalf("Dial error %v does not preserve typed validation *Error (got %v)", err, wire)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Dial validation error %v was joined with the pre-dial context cause", err)
	}
}
