package wsracegroup

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func listen(t *testing.T, resolve Resolver) *Server {
	t.Helper()
	s, err := Listen(resolve)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if !validGrantAddress(s.Address()) {
		t.Fatalf("Address() = %q; want 127.0.0.1:port", s.Address())
	}
	return s
}

func TestRaceGroupServerWinLostRoundTrip(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	s := listen(t, func(_ context.Context, token string) (Decision, error) {
		mu.Lock()
		seen = append(seen, token)
		mu.Unlock()
		if token == "tok-win" {
			return Decision{Win: true, Winner: "job-1"}, nil
		}
		return Decision{Winner: "job-1"}, nil
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	d, err := RequestGrant(ctx, s.Address(), "tok-win")
	if err != nil || !d.Win || d.Winner != "job-1" {
		t.Fatalf("win RequestGrant = %+v, %v", d, err)
	}
	d, err = RequestGrant(ctx, s.Address(), "tok-lost")
	if err != nil || d.Win || d.Winner != "job-1" {
		t.Fatalf("lost RequestGrant = %+v, %v", d, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(seen, ",") != "tok-win,tok-lost" {
		t.Fatalf("resolver tokens = %v", seen)
	}
}

func TestRaceGroupServerCoordinatorResolver(t *testing.T) {
	c := NewCoordinator(Options{Clock: &fakeClock{}})
	admit(t, c, keyA, "a", 2)
	s := listen(t, func(ctx context.Context, token string) (Decision, error) {
		return c.Grant(ctx, strings.TrimPrefix(token, "secret-"))
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if d, err := RequestGrant(ctx, s.Address(), "secret-a"); err != nil || !d.Win || d.Winner != "a" {
		t.Fatalf("RequestGrant(a) = %+v, %v", d, err)
	}
	_, err := RequestGrant(ctx, s.Address(), "secret-ghost")
	if err == nil || !strings.Contains(err.Error(), "no state for this sibling") {
		t.Fatalf("RequestGrant(unknown) = %v; want fail-closed error", err)
	}
}

func TestRaceGroupServerResolverError(t *testing.T) {
	s := listen(t, func(context.Context, string) (Decision, error) {
		return Decision{}, errors.New("boom\nsecond line")
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	_, err := RequestGrant(ctx, s.Address(), "tok")
	if err == nil || !strings.Contains(err.Error(), "boom second line") {
		t.Fatalf("RequestGrant = %v; want resolver error", err)
	}
}

func TestRaceGroupServerClosedDialFails(t *testing.T) {
	s := listen(t, func(context.Context, string) (Decision, error) {
		return Decision{Win: true, Winner: "x"}, nil
	})
	addr := s.Address()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if d, err := RequestGrant(ctx, addr, "tok"); err == nil {
		t.Fatalf("RequestGrant after Close = %+v; want error", d)
	}
}

// fakeGrantServer answers every request line with reply (closing the
// connection without a reply when reply is empty).
func fakeGrantServer(t *testing.T, reply string) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadString('\n')
			_, _ = io.WriteString(conn, reply)
			conn.Close()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		wstestutil.WaitSignal(t, "fake grant server exit", done)
	})
	return ln.Addr().String()
}

// silentGrantServer accepts grant connections and never replies; each
// accepted connection is announced on the returned channel and held open
// until cleanup.
func silentGrantServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{}, 1)
	var mu sync.Mutex
	var conns []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
			select {
			case accepted <- struct{}{}:
			default:
			}
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		wstestutil.WaitSignal(t, "silent grant server exit", done)
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return ln.Addr().String(), accepted
}

// TestRaceGroupRequestGrantTimeoutFailsClosed: a server that accepts the
// request but never answers ends the exchange at RequestGrant's own bound
// with an error (decision (8089): fail closed, never a win) while the
// caller's ctx is still live.
func TestRaceGroupRequestGrantTimeoutFailsClosed(t *testing.T) {
	addr, accepted := silentGrantServer(t)
	// Intentional timeout path: the shortened bound stands in for
	// GrantTimeout (within the 2s short-timeout cap).
	t.Cleanup(SetGrantTimeoutForTest(100 * time.Millisecond))
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	d, err := RequestGrant(ctx, addr, "tok")
	if err == nil || d.Win || !strings.Contains(err.Error(), "race_group: grant exchange: ") ||
		!(errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded)) {
		t.Fatalf("RequestGrant = %+v, %v; want a grant-exchange deadline error", d, err)
	}
	if ctx.Err() != nil {
		t.Fatalf("caller ctx ended (%v): the timeout must be RequestGrant's own", ctx.Err())
	}
	wstestutil.WaitSignal(t, "grant request accepted", accepted)
}

func TestRaceGroupRequestGrantMalformedReply(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for _, reply := range []string{"", "maybe x\n", "win\n", "lost \n", "win a b\n", "win x"} {
		addr := fakeGrantServer(t, reply)
		if d, err := RequestGrant(ctx, addr, "tok"); err == nil {
			t.Fatalf("reply %q: RequestGrant = %+v; want error", reply, d)
		}
	}
}

func TestRaceGroupRequestGrantInvalidInput(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for _, addr := range []string{"", "localhost:80", "127.0.0.1:0", "127.0.0.1:70000", "[::1]:80", "10.0.0.1:80"} {
		if _, err := RequestGrant(ctx, addr, "tok"); err == nil || !strings.Contains(err.Error(), "invalid grant address") {
			t.Fatalf("RequestGrant(%q) = %v", addr, err)
		}
	}
	for _, tok := range []string{"", "a b", "a\nb", strings.Repeat("t", 129)} {
		if _, err := RequestGrant(ctx, "127.0.0.1:1", tok); err == nil || !strings.Contains(err.Error(), "invalid grant token") {
			t.Fatalf("RequestGrant(token %q) = %v", tok, err)
		}
	}
}

func TestRaceGroupServerMalformedRequest(t *testing.T) {
	s := listen(t, func(context.Context, string) (Decision, error) {
		t.Error("resolver called for a malformed request")
		return Decision{}, nil
	})
	// Every request is fully consumable by the server, so its close never
	// resets the connection ahead of the reply.
	for _, req := range []string{"hello\n", "grant \n", "grant a b\n", "grant tok", strings.Repeat("x", 200)} {
		conn, err := net.Dial("tcp4", s.Address())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, req)
		_ = conn.(*net.TCPConn).CloseWrite()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		conn.Close()
		if line != "error malformed grant request\n" {
			t.Fatalf("request %q: reply %q", req, line)
		}
	}
}

func TestRaceGroupServerCloseUnblocksResolver(t *testing.T) {
	entered := make(chan struct{})
	resolverErr := make(chan error, 1)
	s := listen(t, func(ctx context.Context, _ string) (Decision, error) {
		close(entered)
		<-ctx.Done()
		resolverErr <- ctx.Err()
		return Decision{}, ctx.Err()
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	client := make(chan error, 1)
	go func() {
		_, err := RequestGrant(ctx, s.Address(), "tok")
		client <- err
	}()
	wstestutil.WaitSignal(t, "resolver entered", entered)
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := recv(t, "resolver cancellation", resolverErr); !errors.Is(err, context.Canceled) {
		t.Fatalf("resolver ctx err = %v", err)
	}
	if err := recv(t, "client result", client); err == nil {
		t.Fatal("RequestGrant succeeded across Close")
	}
}

func TestRaceGroupServerPeerCloseCancelsResolver(t *testing.T) {
	entered := make(chan struct{})
	resolverErr := make(chan error, 1)
	s := listen(t, func(ctx context.Context, _ string) (Decision, error) {
		close(entered)
		<-ctx.Done()
		resolverErr <- ctx.Err()
		return Decision{}, ctx.Err()
	})
	conn, err := net.Dial("tcp4", s.Address())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, "grant tok\n")
	wstestutil.WaitSignal(t, "resolver entered", entered)
	conn.Close()
	if err := recv(t, "resolver cancellation", resolverErr); !errors.Is(err, context.Canceled) {
		t.Fatalf("resolver ctx err = %v", err)
	}
}
