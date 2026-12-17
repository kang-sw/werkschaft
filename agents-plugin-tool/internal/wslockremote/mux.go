package wslockremote

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ChanControl         uint32 = 0
	ChanStdout          uint32 = 1
	ChanStderr          uint32 = 2
	ChanStdin           uint32 = 3
	FirstDynamicChannel uint32 = 16
)

var ErrKeepaliveTimeout = errors.New("remote keepalive timeout")
var ErrPeerClosed = errors.New("remote peer closed")

// Clock allows deterministic watchdog tests. NewTicker must use the same
// time base as Now. A ticker need not emit every elapsed tick.
type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

// Timer abstracts time.Timer for deterministic controller deadline tests.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
	Reset(time.Duration) bool
}

// TimerClock optionally extends Clock with deterministic one-shot timers.
type TimerClock interface {
	Clock
	NewTimer(time.Duration) Timer
}

type realClock struct{}
type realTicker struct{ *time.Ticker }
type realTimer struct{ *time.Timer }

func (realClock) Now() time.Time                   { return time.Now() }
func (realClock) NewTicker(d time.Duration) Ticker { return realTicker{time.NewTicker(d)} }
func (t realTicker) C() <-chan time.Time           { return t.Ticker.C }
func (realClock) NewTimer(d time.Duration) Timer   { return realTimer{time.NewTimer(d)} }
func (t realTimer) C() <-chan time.Time            { return t.Timer.C }

// NewTimer creates a timer using c when it implements TimerClock, else real time.
func NewTimer(c Clock, d time.Duration) Timer {
	if tc, ok := c.(TimerClock); ok {
		return tc.NewTimer(d)
	}
	return realClock{}.NewTimer(d)
}

type ConnOptions struct {
	Keepalive time.Duration
	Window    int
	Clock     Clock
}

// Conn multiplexes one owned transport. Start starts asynchronous sync and the
// receive/watchdog loops; Done reports termination (including sync failure).
// Close closes r/w when they implement io.Closer, to interrupt blocked I/O.
// Callers supplying non-closable I/O must arrange its cancellation themselves.
type Conn struct {
	r                io.Reader
	w                io.Writer
	nonce            Nonce
	opts             ConnOptions
	reader           *frameReader
	mu               sync.Mutex
	channels         map[uint32]*Channel
	next             uint32
	started          bool
	err              error
	done             chan struct{}
	controls         chan Control
	writeMu          sync.Mutex
	lastRead         atomic.Int64
	lastWrite        atomic.Int64
	pingPending      atomic.Bool
	keepaliveChanges chan time.Duration
}

func NewConn(r io.Reader, w io.Writer, nonce Nonce, opts ConnOptions) *Conn {
	if opts.Keepalive <= 0 {
		opts.Keepalive = 60 * time.Second
	}
	if opts.Window <= 0 {
		opts.Window = DefaultWindow
	}
	if opts.Clock == nil {
		opts.Clock = realClock{}
	}
	return &Conn{r: r, w: w, nonce: nonce, opts: opts, reader: newFrameReader(r, nonce), channels: make(map[uint32]*Channel), next: FirstDynamicChannel, done: make(chan struct{}), controls: make(chan Control, 64), keepaliveChanges: make(chan time.Duration, 1)}
}
func (c *Conn) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("connection already started")
	}
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.started = true
	now := c.opts.Clock.Now().UnixNano()
	c.lastRead.Store(now)
	c.lastWrite.Store(now)
	c.mu.Unlock()
	ticker := c.opts.Clock.NewTicker(max(c.opts.Keepalive/4, time.Nanosecond))
	go c.readLoop()
	go c.watch(ctx, ticker)
	return nil
}
func (c *Conn) Done() <-chan struct{} { return c.done }
func (c *Conn) Err() error            { c.mu.Lock(); defer c.mu.Unlock(); return c.err }
func (c *Conn) Noise() []byte         { return c.reader.Noise() }
func (c *Conn) Close() error          { c.fail(netClosed); return nil }

var netClosed = errors.New("remote connection closed")

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	close(c.done)
	for _, ch := range c.channels {
		ch.mu.Lock()
		ch.changed.Broadcast()
		ch.mu.Unlock()
	}
	c.mu.Unlock()
	if v, ok := c.r.(io.Closer); ok {
		_ = v.Close()
	}
	if v, ok := c.w.(io.Closer); ok {
		_ = v.Close()
	}
}
func (c *Conn) send(f frame) error {
	if err := f.validate(); err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-c.done:
		return c.Err()
	default:
	}
	err := writeFrame(c.w, c.nonce, f)
	if err != nil {
		c.fail(fmt.Errorf("frame write: %w", err))
		return err
	}
	c.lastWrite.Store(c.opts.Clock.Now().UnixNano())
	return nil
}
func (c *Conn) SendControl(v Control) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.send(frame{kind: FrameControl, payload: b})
}
func (c *Conn) Controls() <-chan Control { return c.controls }
func (c *Conn) Channel(id uint32) *Channel {
	if id == ChanControl {
		panic("channel 0 is reserved for controls")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.channelLocked(id)
}
func (c *Conn) channelLocked(id uint32) *Channel {
	if ch := c.channels[id]; ch != nil {
		return ch
	}
	ch := &Channel{conn: c, id: id, credit: c.opts.Window, allowance: c.opts.Window, maxCredit: c.opts.Window, maxAllowance: c.opts.Window}
	ch.changed = sync.NewCond(&ch.mu)
	c.channels[id] = ch
	return ch
}

// NextChannel is called only on the controller. Zero means exhausted.
func (c *Conn) NextChannel() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.next
	if id == 0 {
		return 0
	}
	c.next++
	return id
}
func (c *Conn) readLoop() {
	defer close(c.controls)
	for {
		f, err := c.reader.read()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				err = fmt.Errorf("%w: %w", ErrPeerClosed, err)
			}
			c.fail(err)
			return
		}
		c.lastRead.Store(c.opts.Clock.Now().UnixNano())
		switch f.kind {
		case FramePing:
			continue
		case FrameControl:
			var v Control
			if err := json.Unmarshal(f.payload, &v); err != nil {
				c.fail(fmt.Errorf("control JSON: %w", err))
				return
			}
			select {
			case c.controls <- v:
			case <-c.done:
				return
			default:
				c.fail(errors.New("control queue overflow"))
				return
			}
		default:
			c.mu.Lock()
			if c.channels[f.channel] == nil && len(c.channels) >= 4096 {
				c.mu.Unlock()
				c.fail(errors.New("channel limit exceeded"))
				return
			}
			ch := c.channelLocked(f.channel)
			c.mu.Unlock()
			if err := ch.receive(f); err != nil {
				c.fail(err)
				return
			}
		}
	}
}

// SetKeepalive applies a start message's silence budget on the watchdog owner.
// Call only from the connection's single control router.
func (c *Conn) SetKeepalive(d time.Duration) error {
	if d <= 0 {
		return errors.New("keepalive must be positive")
	}
	select {
	case c.keepaliveChanges <- d:
		return nil
	case <-c.done:
		return c.Err()
	}
}

func (c *Conn) watch(ctx context.Context, ticker Ticker) {
	defer func() { ticker.Stop() }()
	keepalive := c.opts.Keepalive
	for {
		select {
		case <-c.done:
			return
		case <-ctx.Done():
			c.fail(ctx.Err())
			return
		case d := <-c.keepaliveChanges:
			keepalive = d
			ticker.Stop()
			ticker = c.opts.Clock.NewTicker(max(d/4, time.Nanosecond))
		case <-ticker.C():
			now := c.opts.Clock.Now()
			if now.Sub(time.Unix(0, c.lastRead.Load())) >= keepalive {
				c.fail(ErrKeepaliveTimeout)
				return
			}
			if now.Sub(time.Unix(0, c.lastWrite.Load())) >= keepalive/4 && c.pingPending.CompareAndSwap(false, true) {
				// A blocked transport write must not block the silence watchdog.
				go func() { defer c.pingPending.Store(false); _ = c.send(frame{kind: FramePing}) }()
			}
		}
	}
}

type Channel struct {
	conn                    *Conn
	id                      uint32
	mu                      sync.Mutex
	changed                 *sync.Cond
	writeMu                 sync.Mutex
	buf                     []byte
	credit, allowance       int
	maxCredit, maxAllowance int
	eof, writeClosed        bool
	reset                   error
	progress                atomic.Pointer[syncGuard]
}

// For each direction, sender credit + bytes in flight + receiver buffered
// equals the negotiated window. Read returns exactly consumed bytes as credit,
// so caps are never exceeded and RAM per channel is bounded by MaxBulkWindow.
func clampBulkWindow(offer int) int {
	if offer <= 0 {
		return 0
	}
	return min(max(offer, DefaultWindow), MaxBulkWindow)
}

// reserveRecvWindow reserves allowance before the peer raises its send window.
func (ch *Channel) reserveRecvWindow(w int) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	w = min(w, MaxBulkWindow)
	if w <= ch.maxAllowance {
		return
	}
	ch.allowance += w - ch.maxAllowance
	ch.maxAllowance = w
	ch.changed.Broadcast()
}

// raiseSendCap permits a subsequent peer credit grant without minting credit.
func (ch *Channel) raiseSendCap(w int) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	w = min(w, MaxBulkWindow)
	if w <= ch.maxCredit {
		return
	}
	ch.maxCredit = w
	ch.changed.Broadcast()
}

func (ch *Channel) grantRecvWindow(w int) error {
	ch.mu.Lock()
	w = min(w, MaxBulkWindow)
	if w <= ch.maxAllowance {
		ch.mu.Unlock()
		return nil
	}
	delta := w - ch.maxAllowance
	ch.allowance += delta
	ch.maxAllowance = w
	ch.changed.Broadcast()
	ch.mu.Unlock()
	// Publish allowance before the grant can let the peer send more data.
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(delta))
	return ch.conn.send(frame{kind: FrameCredit, channel: ch.id, payload: b[:]})
}

// raiseSendWindow is valid only after the peer has reserved this window.
func (ch *Channel) raiseSendWindow(w int) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	w = min(w, MaxBulkWindow)
	if w <= ch.maxCredit {
		return
	}
	ch.credit += w - ch.maxCredit
	ch.maxCredit = w
	ch.changed.Broadcast()
}

func (ch *Channel) receive(f frame) error {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	defer ch.changed.Broadcast()
	// In-flight frames can cross a local reset; discard them.
	if ch.reset != nil {
		return nil
	}
	switch f.kind {
	case FrameData:
		if ch.eof || len(f.payload) > ch.allowance {
			return errors.New("channel data after EOF or beyond credit")
		}
		ch.allowance -= len(f.payload)
		ch.buf = append(ch.buf, f.payload...)
	case FrameCredit:
		n := uint64(binary.BigEndian.Uint32(f.payload))
		if n > uint64(ch.maxCredit-ch.credit) {
			return errors.New("channel excess credit")
		}
		ch.credit += int(n)
	case FrameEOF:
		ch.eof = true
	case FrameReset:
		ch.reset = fmt.Errorf("channel reset: %s", string(f.payload))
		ch.buf = nil
	}
	return nil
}
func (ch *Channel) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	ch.mu.Lock()
	for len(ch.buf) == 0 && ch.reset == nil && !ch.eof {
		select {
		case <-ch.conn.done:
			ch.mu.Unlock()
			return 0, ch.conn.Err()
		default:
		}
		ch.changed.Wait()
	}
	if ch.reset != nil {
		err := ch.reset
		ch.mu.Unlock()
		return 0, err
	}
	if len(ch.buf) == 0 {
		ch.mu.Unlock()
		return 0, io.EOF
	}
	n := copy(p, ch.buf)
	ch.buf = ch.buf[n:]
	if len(ch.buf) == 0 {
		ch.buf = nil
	}
	ch.allowance += n
	ch.mu.Unlock()
	ch.progress.Load().progress()
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(n))
	err := ch.conn.send(frame{kind: FrameCredit, channel: ch.id, payload: b[:]})
	return n, err
}
func (ch *Channel) Write(p []byte) (int, error) {
	ch.writeMu.Lock()
	defer ch.writeMu.Unlock()
	written := 0
	for len(p) > 0 {
		ch.mu.Lock()
		for ch.credit == 0 && ch.reset == nil && !ch.writeClosed {
			select {
			case <-ch.conn.done:
				ch.mu.Unlock()
				return written, ch.conn.Err()
			default:
			}
			ch.changed.Wait()
		}
		if ch.reset != nil {
			err := ch.reset
			ch.mu.Unlock()
			return written, err
		}
		if ch.writeClosed {
			ch.mu.Unlock()
			return written, io.ErrClosedPipe
		}
		n := min(len(p), ch.credit, MaxFramePayload)
		ch.credit -= n
		ch.mu.Unlock()
		if err := ch.conn.send(frame{kind: FrameData, channel: ch.id, payload: p[:n]}); err != nil {
			return written, err
		}
		ch.progress.Load().progress()
		written += n
		p = p[n:]
	}
	return written, nil
}
func (ch *Channel) CloseWrite() error {
	ch.writeMu.Lock()
	defer ch.writeMu.Unlock()
	ch.mu.Lock()
	if ch.writeClosed {
		ch.mu.Unlock()
		return nil
	}
	ch.writeClosed = true
	ch.changed.Broadcast()
	ch.mu.Unlock()
	return ch.conn.send(frame{kind: FrameEOF, channel: ch.id})
}
func (ch *Channel) Reset(reason string) {
	// Reset has no error result: bound and repair diagnostics so an oversized
	// or non-UTF-8 reason cannot silently prevent the peer from being aborted.
	reason = strings.ToValidUTF8(reason[:min(len(reason), MaxFramePayload)], "")

	ch.mu.Lock()
	if ch.reset != nil {
		ch.mu.Unlock()
		return
	}
	ch.reset = fmt.Errorf("channel reset: %s", reason)
	ch.buf = nil
	ch.changed.Broadcast()
	ch.mu.Unlock()
	_ = ch.conn.send(frame{kind: FrameReset, channel: ch.id, payload: []byte(reason)})
}
func (ch *Channel) Close() error { ch.Reset("closed"); return nil }
