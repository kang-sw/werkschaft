package wsracegroup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// maxWireToken bounds the opaque per-job grant secret on the wire.
	maxWireToken = 128
	// maxRequestBytes bounds one request line ("grant <token>\n").
	maxRequestBytes = 256
	// maxReplyBytes bounds one reply line on the client.
	maxReplyBytes = 512
	// maxServerConns bounds concurrent grant connections; excess ones are
	// closed immediately (the client treats that as a loss).
	maxServerConns = 64
	// serverIOTimeout bounds reading the request and writing the reply.
	serverIOTimeout = 10 * time.Second
)

// Server is the daemon's loopback (127.0.0.1) grant endpoint. Wire format,
// one request per connection: the client writes "grant <token>\n"; the server
// answers exactly one line: "win <winner>\n", "lost <winner>\n", or
// "error <text>\n". Anything else, or no answer, is a loss on the client.
type Server struct {
	ln      net.Listener
	resolve Resolver
	ctx     context.Context
	cancel  context.CancelFunc
	slots   chan struct{}
	wg      sync.WaitGroup

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}

	closeOnce sync.Once
	closeErr  error
}

// Listen starts a loopback grant server.
func Listen(resolve Resolver) (*Server, error) {
	if resolve == nil {
		return nil, errors.New("race_group: grant server needs a resolver")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		ln:      ln,
		resolve: resolve,
		ctx:     ctx,
		cancel:  cancel,
		slots:   make(chan struct{}, maxServerConns),
		conns:   map[net.Conn]struct{}{},
	}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

// Address is the server's "127.0.0.1:port" dial address.
func (s *Server) Address() string { return s.ln.Addr().String() }

// Close stops accepting, cancels in-flight resolvers, closes open
// connections and waits for every handler; it is idempotent.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		for conn := range s.conns {
			conn.Close()
		}
		s.mu.Unlock()
		s.cancel()
		s.closeErr = s.ln.Close()
		s.wg.Wait()
	})
	return s.closeErr
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		select {
		case s.slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		if !s.track(conn) {
			<-s.slots
			conn.Close()
			continue
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() { <-s.slots }()
			defer s.untrack(conn)
			s.handle(conn)
		}()
	}
}

func (s *Server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

func (s *Server) untrack(conn net.Conn) {
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
	conn.Close()
}

func (s *Server) handle(conn net.Conn) {
	_ = conn.SetReadDeadline(time.Now().Add(serverIOTimeout))
	line, err := bufio.NewReader(io.LimitReader(conn, maxRequestBytes)).ReadString('\n')
	if err != nil {
		s.reply(conn, "error malformed grant request\n")
		return
	}
	token, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "grant ")
	if !ok || !validWireToken(token) {
		s.reply(conn, "error malformed grant request\n")
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	// A peer close (or any further byte, a protocol violation) cancels the
	// resolver; the read ends once the handler closes conn.
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	d, err := s.resolve(ctx, token)
	switch {
	case err != nil:
		s.reply(conn, "error "+oneLine(err.Error())+"\n")
	case d.Win:
		s.reply(conn, "win "+d.Winner+"\n")
	default:
		s.reply(conn, "lost "+d.Winner+"\n")
	}
	conn.Close()
	<-peerDone
}

func (s *Server) reply(conn net.Conn, line string) {
	_ = conn.SetWriteDeadline(time.Now().Add(serverIOTimeout))
	_, _ = io.WriteString(conn, line)
}

// validWireToken accepts a non-empty opaque token of at most maxWireToken
// printable, non-space ASCII bytes.
func validWireToken(token string) bool {
	if token == "" || len(token) > maxWireToken {
		return false
	}
	for i := 0; i < len(token); i++ {
		if b := token[i]; b <= ' ' || b > '~' {
			return false
		}
	}
	return true
}

// validGrantAddress accepts only a loopback "127.0.0.1:port" address.
func validGrantAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	n, e := strconv.Atoi(port)
	return err == nil && e == nil && host == "127.0.0.1" && n > 0 && n <= 65535
}

// grantTimeoutOverride (nanoseconds) replaces GrantTimeout when positive; only
// SetGrantTimeoutForTest sets it.
var grantTimeoutOverride atomic.Int64

// SetGrantTimeoutForTest shortens RequestGrant's GrantTimeout so a test can
// reach the timeout fail-closed path without waiting the full bound. It
// returns a func restoring the previous value. Tests only.
func SetGrantTimeoutForTest(d time.Duration) (restore func()) {
	prev := grantTimeoutOverride.Swap(int64(d))
	return func() { grantTimeoutOverride.Store(prev) }
}

func grantTimeout() time.Duration {
	if d := time.Duration(grantTimeoutOverride.Load()); d > 0 {
		return d
	}
	return GrantTimeout
}

// RequestGrant asks the daemon whether this sibling may proceed. It applies
// GrantTimeout on top of ctx. Any error means the sibling must not proceed.
func RequestGrant(ctx context.Context, address, token string) (Decision, error) {
	if !validGrantAddress(address) {
		return Decision{}, fmt.Errorf("race_group: invalid grant address %q", address)
	}
	if !validWireToken(token) {
		return Decision{}, errors.New("race_group: invalid grant token")
	}
	ctx, cancel := context.WithTimeout(ctx, grantTimeout())
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", address)
	if err != nil {
		return Decision{}, fmt.Errorf("race_group: grant dial: %w", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := io.WriteString(conn, "grant "+token+"\n"); err != nil {
		return Decision{}, grantIOError(ctx, err)
	}
	line, err := bufio.NewReader(io.LimitReader(conn, maxReplyBytes)).ReadString('\n')
	if err != nil {
		return Decision{}, grantIOError(ctx, err)
	}
	verb, arg, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
	switch verb {
	case "win", "lost":
		if arg == "" || strings.ContainsAny(arg, " \r") {
			return Decision{}, fmt.Errorf("race_group: malformed grant reply %q", line)
		}
		return Decision{Win: verb == "win", Winner: arg}, nil
	case "error":
		return Decision{}, fmt.Errorf("race_group: grant refused: %s", arg)
	default:
		return Decision{}, fmt.Errorf("race_group: malformed grant reply %q", line)
	}
}

func grantIOError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("race_group: grant exchange: %w", ctxErr)
	}
	return fmt.Errorf("race_group: grant exchange: %w", err)
}
