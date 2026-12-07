package wslockremote

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func result[T any](t *testing.T, label string, c <-chan T) T {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case v := <-c:
		return v
	case <-timer.C:
		t.Fatalf("waiting for %s", label)
		var zero T
		return zero
	}
}
func pair(t *testing.T, opts ConnOptions) (*Conn, *Conn) {
	t.Helper()
	a, b := net.Pipe()
	n := testNonce(t)
	left, right := NewConn(a, a, n, opts), NewConn(b, b, n, opts)
	t.Cleanup(func() {
		_ = left.Close()
		_ = right.Close()
		for _, c := range []*Conn{left, right} {
			stopped := make(chan struct{})
			go func() {
				for range c.Controls() {
				}
				close(stopped)
			}()
			wstestutil.WaitSignal(t, "reader stopped", stopped)
		}
	})
	for _, c := range []*Conn{left, right} {
		if err := c.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return left, right
}

// Cond.Wait unlocks only after the zero-credit predicate is reached. This event
// makes the backpressure assertion independent of goroutine scheduling.
type waitLocker struct {
	*sync.Mutex
	once    sync.Once
	waiting chan struct{}
}

func (l *waitLocker) Unlock() { l.once.Do(func() { close(l.waiting) }); l.Mutex.Unlock() }
func TestChannelCreditBackpressure(t *testing.T) {
	const window = 32
	a, b := pair(t, ConnOptions{Window: window})
	id := a.NextChannel()
	if id != FirstDynamicChannel || a.Channel(id) != a.Channel(id) {
		t.Fatal("channel allocation")
	}
	send, recv := a.Channel(id), b.Channel(id)
	lock := &waitLocker{Mutex: &send.mu, waiting: make(chan struct{})}
	send.changed.L = lock
	done := make(chan error, 1)
	go func() { _, err := send.Write(bytes.Repeat([]byte("x"), window+1)); done <- err }()
	wstestutil.WaitSignal(t, "writer reached credit wait", lock.waiting)
	wstestutil.Wait(t, "receiver window full", func() (bool, string) {
		recv.mu.Lock()
		defer recv.mu.Unlock()
		return len(recv.buf) == window, fmt.Sprint(len(recv.buf))
	})
	select {
	case err := <-done:
		t.Fatalf("writer escaped exhausted credit: %v", err)
	default:
	}
	var one [1]byte
	if _, err := recv.Read(one[:]); err != nil {
		t.Fatal(err)
	}
	if err := result(t, "writer released by consumed credit", done); err != nil {
		t.Fatal(err)
	}
	if err := send.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	rest, err := io.ReadAll(recv)
	if err != nil || !bytes.Equal(rest, bytes.Repeat([]byte("x"), window)) {
		t.Fatalf("%q %v", rest, err)
	}
}
func TestChannelEOFResetAndPeerClosed(t *testing.T) {
	a, b := pair(t, ConnOptions{})
	x, y := a.Channel(1), b.Channel(1)
	if err := x.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	var buf [8]byte
	if n, err := y.Read(buf[:]); n != 0 || err != io.EOF {
		t.Fatalf("EOF: %d %v", n, err)
	}
	if _, err := x.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if _, err := y.Write([]byte("reply")); err != nil {
		t.Fatal(err)
	}
	if err := y.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(x)
	if err != nil || string(got) != "reply" {
		t.Fatalf("%q %v", got, err)
	}
	bx, by := a.Channel(2), b.Channel(2)
	readDone := make(chan error, 1)
	go func() { _, err := by.Read(buf[:]); readDone <- err }()
	bx.Reset("operation canceled")
	if err := result(t, "reset reader", readDone); err == nil || !strings.Contains(err.Error(), "operation canceled") {
		t.Fatal(err)
	}
	if _, err := by.Write([]byte("x")); err == nil {
		t.Fatal("write after reset")
	}
	_ = a.Close()
	wstestutil.WaitSignal(t, "peer EOF", b.Done())
	if !errors.Is(b.Err(), ErrPeerClosed) || !errors.Is(b.Err(), io.EOF) {
		t.Fatal(b.Err())
	}
}
func TestMuxConcurrentWritesNeverInterleave(t *testing.T) {
	a, b := pair(t, ConnOptions{Window: 512})
	const writers = 12
	var wg sync.WaitGroup
	errorsCh := make(chan error, writers*2)
	reads := make(chan []byte, 1)
	go func() { data, err := io.ReadAll(b.Channel(1)); errorsCh <- err; reads <- data }()
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// One Write spans many frames. Even same-channel messages stay contiguous.
			_, err := a.Channel(1).Write(bytes.Repeat([]byte{byte(i + 1)}, MaxFramePayload+17))
			errorsCh <- err
		}(i)
	}
	joined := make(chan struct{})
	go func() { wg.Wait(); close(joined) }()
	wstestutil.WaitSignal(t, "writers", joined)
	_ = a.Channel(1).CloseWrite()
	data := result(t, "combined read", reads)
	if len(data) != writers*(MaxFramePayload+17) {
		t.Fatalf("length %d", len(data))
	}
	seen := make(map[byte]bool)
	for len(data) > 0 {
		msg := data[:MaxFramePayload+17]
		data = data[len(msg):]
		if seen[msg[0]] || !bytes.Equal(msg, bytes.Repeat(msg[:1], len(msg))) {
			t.Fatal("interleaved message")
		}
		seen[msg[0]] = true
	}
	for i := 0; i < writers+1; i++ {
		if err := result(t, "copy error", errorsCh); err != nil {
			t.Fatal(err)
		}
	}
	// Independent channel writers share only the frame serialization lock.
	done := make(chan error, writers)
	for i := 0; i < writers; i++ {
		id := a.NextChannel()
		payload := bytes.Repeat([]byte{byte(i)}, 9000)
		go func() {
			_, err := a.Channel(id).Write(payload)
			if err == nil {
				err = a.Channel(id).CloseWrite()
			}
			done <- err
		}()
		go func() {
			got, err := io.ReadAll(b.Channel(id))
			if err == nil && !bytes.Equal(got, payload) {
				err = errors.New("channel corruption")
			}
			done <- err
		}()
	}
	for i := 0; i < 2*writers; i++ {
		if err := result(t, "channel transfer", done); err != nil {
			t.Fatal(err)
		}
	}
}

type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	ticks []*fakeTicker
}
type fakeTicker struct {
	ch      chan time.Time
	stopped chan struct{}
	once    sync.Once
}

func newFakeClock() *fakeClock      { return &fakeClock{now: time.Unix(10, 0)} }
func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) NewTicker(time.Duration) Ticker {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTicker{ch: make(chan time.Time, 1), stopped: make(chan struct{})}
	c.ticks = append(c.ticks, t)
	return t
}
func (t *fakeTicker) C() <-chan time.Time { return t.ch }
func (t *fakeTicker) Stop()               { t.once.Do(func() { close(t.stopped) }) }
func (c *fakeClock) advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for _, t := range c.ticks {
		t.ch <- c.now
	}
	return c.now
}
func TestKeepaliveTimeoutEvenWhenPingWriteBlocks(t *testing.T) {
	clock := newFakeClock()
	a, b := net.Pipe()
	defer b.Close()
	c := NewConn(a, a, testNonce(t), ConnOptions{Keepalive: time.Minute, Clock: clock})
	defer c.Close()
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock.advance(15 * time.Second)
	wstestutil.Wait(t, "ping entered", func() (bool, string) { return c.pingPending.Load(), fmt.Sprint(c.pingPending.Load()) })
	clock.advance(45 * time.Second)
	wstestutil.WaitSignal(t, "silence watchdog", c.Done())
	if !errors.Is(c.Err(), ErrKeepaliveTimeout) {
		t.Fatal(c.Err())
	}
	wstestutil.Wait(t, "blocked ping released", func() (bool, string) { return !c.pingPending.Load(), fmt.Sprint(c.pingPending.Load()) })
}
func TestKeepalivePingsKeepIdlePeersAlive(t *testing.T) {
	clock := newFakeClock()
	a, b := pair(t, ConnOptions{Clock: clock, Keepalive: time.Minute})
	for i := 0; i < 8; i++ {
		now := clock.advance(15 * time.Second).UnixNano()
		wstestutil.Wait(t, "both peers exchanged pings", func() (bool, string) {
			ready := a.lastRead.Load() == now && b.lastRead.Load() == now && a.lastWrite.Load() == now && b.lastWrite.Load() == now && !a.pingPending.Load() && !b.pingPending.Load()
			return ready, fmt.Sprintf("a=%d/%d b=%d/%d", a.lastRead.Load(), a.lastWrite.Load(), b.lastRead.Load(), b.lastWrite.Load())
		})
		if a.Err() != nil || b.Err() != nil {
			t.Fatalf("%v / %v", a.Err(), b.Err())
		}
	}
}
func TestConnProtocolFailuresAndCancellation(t *testing.T) {
	for _, kind := range []string{"overspend", "excess credit", "data after EOF", "bad JSON", "post-sync mismatch", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			a, b := net.Pipe()
			defer b.Close()
			n := testNonce(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := NewConn(a, a, n, ConnOptions{Window: 8})
			defer c.Close()
			if err := c.Start(ctx); err != nil {
				t.Fatal(err)
			}
			if err := c.Start(ctx); err == nil {
				t.Fatal("started twice")
			}
			send := func(f frame) {
				t.Helper()
				if err := writeFrame(b, n, f); err != nil {
					t.Fatal(err)
				}
			}
			send(frame{kind: FramePing})
			switch kind {
			case "overspend":
				send(frame{FrameData, 1, make([]byte, 9)})
			case "excess credit":
				var p [4]byte
				binary.BigEndian.PutUint32(p[:], 1)
				send(frame{FrameCredit, 1, p[:]})
			case "data after EOF":
				send(frame{FrameEOF, 1, nil})
				send(frame{FrameData, 1, []byte("x")})
			case "bad JSON":
				send(frame{FrameControl, 0, []byte("{")})
			case "post-sync mismatch":
				var raw bytes.Buffer
				_ = writeFrame(&raw, n, frame{kind: FramePing})
				raw.Bytes()[0] = 'X'
				_, _ = b.Write(raw.Bytes())
			case "cancel":
				cancel()
			}
			wstestutil.WaitSignal(t, "connection failed", c.Done())
			if c.Err() == nil {
				t.Fatal("missing error")
			}
		})
	}
}

// Reset must always reach the peer, even when the diagnostic string needs
// truncation or carries non-UTF-8 bytes from an external process.
func TestChannelResetBoundsReason(t *testing.T) {
	for _, reason := range []string{"canceled: " + string([]byte{0xff}), strings.Repeat("é", MaxFramePayload)} {
		a, b := pair(t, ConnOptions{})
		a.Channel(1).Reset(reason)
		var buf [1]byte
		_, err := b.Channel(1).Read(buf[:])
		if err == nil || !utf8.ValidString(err.Error()) || len(err.Error()) > MaxFramePayload+len("channel reset: ") {
			t.Fatalf("invalid reset diagnostic: %v", err)
		}
		if b.Err() != nil {
			t.Fatal(b.Err())
		}
	}
}
