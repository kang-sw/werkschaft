package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
)

// fakeConn scripts one side of a Dial handshake over a net.Pipe.
type fakeConn struct {
	net.Conn
	frames     [][]byte
	readErr    error
	blockWrite bool
	expire     func()
	expireAt   int
	reads      int
}

func (f *fakeConn) Read(p []byte) (int, error) {
	f.reads++
	if f.reads == f.expireAt && f.expire != nil {
		f.expire()
	}
	if f.readErr != nil {
		return 0, f.readErr
	}
	if f.reads > len(f.frames) {
		return f.Conn.Read(p)
	}
	return copy(p, f.frames[f.reads-1]), nil
}
func (f *fakeConn) Write(p []byte) (int, error) {
	if f.blockWrite {
		if f.expire != nil {
			f.expire()
		}
		return f.Conn.Write(p)
	}
	return len(p), nil
}

type errCtx struct {
	context.Context
	err error
}

func (c *errCtx) Err() error  { return c.err }
func frameBytes(v any) []byte { b, _ := encodeFrame(v); return b }
func newFakeConn(t *testing.T, frames ...[]byte) *fakeConn {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	return &fakeConn{Conn: client, frames: frames}
}
func assertCode(t *testing.T, err error, code string) *Error {
	t.Helper()
	var wire *Error
	if !errors.As(err, &wire) || wire.Code != code {
		t.Fatalf("Dial error %v does not preserve *Error code %q (got %v)", err, code, wire)
	}
	return wire
}

func TestDialContextCauseJoining(t *testing.T) {
	e := endpoint()
	e.Address = "127.0.0.1:1" // injected dials ignore it; no real network
	goodHello := hello{Hello: "ws-holder-go", ProtocolVersion: ProtocolVersion, Kind: e.Kind, ID: e.ID, BinaryHash: e.BinaryHash}
	sentinel, wrapped := errors.New("synthetic failure"), fmt.Errorf("synthetic dial: %w", context.Canceled)
	badID, badHash := goodHello, goodHello
	badID.ID, badHash.BinaryHash = strings.Repeat("f", 32), strings.Repeat("f", 64)
	authRefusal := reply{RequestID: 1, Error: refusal("authentication", "synthetic auth refusal")}
	for _, tc := range []struct {
		name       string
		frames     [][]byte
		cancelAt   int
		blockWrite bool
	}{
		{"cancel during hello read", nil, 1, false},
		{"cancel during auth write", [][]byte{frameBytes(goodHello)}, 0, true},
		{"cancel during auth reply", [][]byte{frameBytes(goodHello)}, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fc := newFakeConn(t, tc.frames...)
			fc.blockWrite, fc.expire, fc.expireAt = tc.blockWrite, cancel, tc.cancelAt
			client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) { return fc, nil }})
			if client != nil {
				t.Fatalf("Dial returned client %v, want nil", client)
			}
			var netErr net.Error
			if err == context.Canceled || !errors.Is(err, context.Canceled) ||
				!((errors.As(err, &netErr) && netErr.Timeout()) || errors.Is(err, os.ErrDeadlineExceeded)) {
				t.Fatalf("Dial error %v does not join context.Canceled with the underlying I/O timeout", err)
			}
		})
	}
	for _, tc := range []struct {
		name            string
		cancel, readErr bool
		dialErr, exact  error
	}{
		{"dial failure canceled", true, false, sentinel, nil},
		{"dial failure unchanged", false, false, sentinel, sentinel},
		{"hello read failure unchanged", false, true, nil, sentinel},
		{"already wrapped not duplicated", true, false, wrapped, wrapped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fc := newFakeConn(t)
			if tc.readErr {
				fc.readErr = sentinel
			}
			client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
				if tc.cancel {
					cancel()
				}
				return fc, tc.dialErr
			}})
			if client != nil {
				t.Fatalf("Dial returned client %v, want nil", client)
			}
			if tc.exact != nil {
				if err != tc.exact {
					t.Fatalf("Dial error %v changed, want exactly %v", err, tc.exact)
				}
			} else if !errors.Is(err, context.Canceled) || !errors.Is(err, sentinel) {
				t.Fatalf("Dial error %v wraps neither context.Canceled nor %v", err, sentinel)
			}
		})
	}
	t.Run("validation bypasses expired context", func(t *testing.T) {
		ctx := &errCtx{Context: context.Background(), err: context.DeadlineExceeded}
		dialed := false
		client, err := Dial(ctx, Endpoint{}, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) {
			dialed = true
			return nil, errors.New("must not dial")
		}})
		if client != nil || dialed {
			t.Fatalf("Dial client=%v dialed=%v, want nil/false", client, dialed)
		}
		assertCode(t, err, "identity")
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("validation error %v joined with the context cause", err)
		}
	})
	for _, tc := range []struct {
		name        string
		frames      [][]byte
		code        string
		cause       error
		at          int
		exact, repl bool
	}{
		{"identity canceled", [][]byte{frameBytes(badID)}, "identity", context.Canceled, 1, false, false},
		{"binary replaced canceled", [][]byte{frameBytes(badHash)}, "", context.Canceled, 1, false, true},
		{"auth refusal canceled", [][]byte{frameBytes(goodHello), frameBytes(authRefusal)}, "authentication", context.Canceled, 2, false, false},
		{"identity deadline", [][]byte{frameBytes(badID)}, "identity", context.DeadlineExceeded, 1, false, false},
		{"identity unchanged", [][]byte{frameBytes(badID)}, "identity", nil, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expire := cancel
			if tc.cause == context.DeadlineExceeded {
				ec := &errCtx{Context: context.Background()}
				ctx, expire = ec, func() { ec.err = context.DeadlineExceeded }
			}
			fc := newFakeConn(t, tc.frames...)
			fc.expire, fc.expireAt = expire, tc.at
			client, err := Dial(ctx, e, ClientOptions{DialContext: func(context.Context, string, string) (net.Conn, error) { return fc, nil }})
			if client != nil {
				t.Fatalf("Dial returned client %v, want nil", client)
			}
			if tc.exact {
				if wire := assertCode(t, err, tc.code); err != any(wire) {
					t.Fatalf("Dial error %v changed with live context, want exactly %v", err, wire)
				}
				return
			}
			if !errors.Is(err, tc.cause) || (tc.cause == context.DeadlineExceeded && errors.Is(err, context.Canceled)) {
				t.Fatalf("Dial error %v does not wrap only %v", err, tc.cause)
			}
			if tc.repl {
				var replaced *ErrBinaryReplaced
				if !errors.As(err, &replaced) || replaced.ObservedHash != badHash.BinaryHash {
					t.Fatalf("Dial error %v does not preserve *ErrBinaryReplaced(%q)", err, badHash.BinaryHash)
				}
			} else {
				assertCode(t, err, tc.code)
			}
		})
	}
}
