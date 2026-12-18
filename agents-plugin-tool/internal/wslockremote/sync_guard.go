package wslockremote

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const (
	syncIdleTimeout   = 5 * time.Minute
	syncOpaqueTimeout = 30 * time.Minute
	syncWriteGrace    = 3 * time.Second
)

var (
	errSyncOpaque  = fmt.Errorf("opaque sync exceeded %s: %w", syncOpaqueTimeout, context.DeadlineExceeded)
	errSyncStalled = fmt.Errorf("sync stalled for %s: %w", syncIdleTimeout, context.DeadlineExceeded)
)

type syncGuardKey struct{}

type syncGuard struct {
	clock   Clock
	wake    chan struct{}
	stopped chan struct{}
	done    chan struct{}

	mu       sync.Mutex
	deadline time.Time
	opaque   bool
	external bool
	puts     int
	conn     *Conn // one owned mux per sync window
}

// StartSyncGuard scopes a stall deadline to BeforeRun or PushSyncDrivers.
// Use the negotiated start transport (empty for an ordinary hook). The caller
// must stop after draining the stage, even on success. Stop cancels only this
// child, joins the watchdog and reports expiry even if completion raced a tick.
func StartSyncGuard(parent context.Context, clock Clock, transport string) (context.Context, func() error) {
	if clock == nil {
		clock = realClock{}
	}
	g := &syncGuard{
		clock: clock, wake: make(chan struct{}, 1), stopped: make(chan struct{}), done: make(chan struct{}),
		external: transport == SyncDriverExternal,
		opaque:   transport == SyncDriverExternal || transport == SyncDriverRsync,
	}
	budget := syncIdleTimeout
	if g.opaque {
		budget = syncOpaqueTimeout
	}
	g.deadline = clock.Now().Add(budget)
	ctx, cancel := context.WithCancelCause(context.WithValue(parent, syncGuardKey{}, g))
	// Register synchronously so a caller can advance its clock immediately.
	var timer Timer
	var ticker Ticker
	if tc, ok := clock.(TimerClock); ok {
		timer = tc.NewTimer(budget)
	} else {
		ticker = clock.NewTicker(time.Second)
	}
	go g.watch(ctx, cancel, timer, ticker)
	return ctx, sync.OnceValue(func() error {
		g.mu.Lock()
		// Closing a wedged transport may have canceled the parent
		// after the guard expired. Preserve the first cancellation.
		err := context.Cause(ctx)
		if err != errSyncOpaque && err != errSyncStalled {
			err = parent.Err()
			if err == nil {
				err = g.expiry(g.clock.Now())
			}
		}
		close(g.stopped)
		g.mu.Unlock()
		cancel(err)
		<-g.done
		return err
	})
}

func guardFrom(ctx context.Context) *syncGuard {
	g, _ := ctx.Value(syncGuardKey{}).(*syncGuard)
	return g
}

// Called under mu. Keep time.Time's monotonic component for every comparison.
func (g *syncGuard) expiry(now time.Time) error {
	if now.Before(g.deadline) {
		return nil
	}
	if g.opaque || g.puts > 0 {
		return errSyncOpaque
	}
	return errSyncStalled
}

func (g *syncGuard) watch(ctx context.Context, cancel context.CancelCauseFunc, timer Timer, ticker Ticker) {
	defer close(g.done)
	var tick <-chan time.Time
	if timer != nil {
		defer timer.Stop()
		tick = timer.C()
	} else {
		defer ticker.Stop()
		tick = ticker.C()
	}
	var err error
watch:
	for {
		select {
		case <-g.stopped:
			return
		case <-ctx.Done():
			break watch
		case <-tick:
		case <-g.wake:
		}
		g.mu.Lock()
		now := g.clock.Now()
		err = g.expiry(now)
		if err == nil && timer != nil {
			timer.Reset(g.deadline.Sub(now))
		}
		g.mu.Unlock()
		if err != nil {
			break
		}
	}
	// Arm the grace timer before publishing expiry.
	select {
	case <-g.stopped:
		return
	default:
	}
	grace := g.clock.Now().Add(syncWriteGrace)
	if timer != nil {
		timer.Reset(syncWriteGrace)
	}
	cancel(err)
	// Cancellation wakes local channel waits first. A reset, credit, EOF, or
	// control write can itself be stuck behind a frozen pipe, even as inbound
	// pings keep arriving. Only break the transport if a write is still pending.
	for {
		select {
		case <-g.stopped:
			return
		case <-tick:
		}
		if timer != nil {
			timer.Reset(syncWriteGrace)
		}
		now := g.clock.Now()
		if now.Before(grace) {
			continue
		}
		grace = now.Add(syncWriteGrace)
		g.mu.Lock()
		conn := g.conn
		g.mu.Unlock()
		if conn == nil {
			continue
		}
		if !conn.writeMu.TryLock() {
			_ = conn.Close()
			return
		}
		conn.writeMu.Unlock()
	}
}

// Track the transfer stream only after setup. The channel may already have
// buffered data when Open returns, so count consumption and successful frame
// writes, never arbitrary inbound frames, credit, or control traffic.
func (ch *Channel) trackSync(ctx context.Context) func() {
	g := guardFrom(ctx)
	if g == nil {
		return func() {}
	}
	ch.progress.Store(g)
	return func() { ch.progress.CompareAndSwap(g, nil) }
}

// Join a cancellation reset before releasing the watchdog. Reset wakes local
// readers and writers before it tries to notify the peer.
func (ch *Channel) abortSync(ctx context.Context) func() {
	if guardFrom(ctx) == nil {
		return abortOnCancel(ctx, ch)
	}
	ch.conn.BindSyncGuard(ctx)
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		ch.Reset(ctx.Err().Error())
	})
	return func() {
		if !stop() {
			<-done
		}
	}
}

// BindSyncGuard lets the stage watchdog interrupt a frozen write on the
// owned transport. Workers bind before BeforeRun sends its first notice or
// state. Transfer handlers bind automatically. Binding never signals progress.
func (c *Conn) BindSyncGuard(ctx context.Context) {
	if g := guardFrom(ctx); g != nil {
		g.mu.Lock()
		g.conn = c
		g.mu.Unlock()
	}
}

func (g *syncGuard) open(kind string) {
	switch kind {
	case "tar_push", "rsync", "sftp_push":
		g.observable()
	}
}

// The wire calls both direct and mux rsync "rsync". Only an actual stream
// or a fallback to tar/SFTP makes progress visible. Opening another channel
// can shorten the initial ceiling, never move it later.
func (g *syncGuard) observable() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.opaque && !g.external {
		g.opaque = false
		g.shorten(g.clock.Now().Add(syncIdleTimeout))
	}
}

func (g *syncGuard) shorten(deadline time.Time) {
	if deadline.Before(g.deadline) {
		g.deadline = deadline
		select {
		case g.wake <- struct{}{}:
		default:
		}
	}
}

// SFTP sends up to 16 files or one archive outside the mux. The worker
// sees no individual put completions. Bound that batch as one silent phase
// on both ends, in addition to the controller's shorter per-put timeouts.
func (g *syncGuard) sftpBatch(upload bool) func() {
	if !upload || g == nil {
		return func() {}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock.Now()
	if g.opaque || !now.Before(g.deadline) {
		return func() {}
	}
	if g.puts == 0 {
		g.deadline = now.Add(syncOpaqueTimeout)
	}
	g.puts++
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.puts--
		if g.puts == 0 {
			g.shorten(g.clock.Now().Add(syncIdleTimeout))
		}
	})
}

// A late byte cannot revive an expired guard. The owner rechecks the latest
// deadline on its original tick, avoiding timer resets on the data path.
func (g *syncGuard) progress() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if now := g.clock.Now(); !g.opaque && g.puts == 0 && now.Before(g.deadline) {
		g.deadline = now.Add(syncIdleTimeout)
	}
}
