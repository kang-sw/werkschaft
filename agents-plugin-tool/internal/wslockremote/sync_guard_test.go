package wslockremote

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Move the clock without dispatching a tick. Stop must also recognize a
// deadline crossed while the watchdog was waiting to run.
func elapseSync(clock *fakeClock, d time.Duration) {
	clock.mu.Lock()
	clock.now = clock.now.Add(d)
	clock.mu.Unlock()
}

type guardedSync struct {
	context.Context
	stop func() error
}

func startGuardedSync(t *testing.T, clock Clock, transport string) guardedSync {
	t.Helper()
	parent, _ := wstestutil.WaitContext(t)
	ctx, stop := StartSyncGuard(parent, clock, transport)
	t.Cleanup(func() { stop() })
	return guardedSync{ctx, stop}
}

func (s guardedSync) expired(t *testing.T, want error) {
	t.Helper()
	wstestutil.WaitSignal(t, "sync watchdog cancellation", s.Done())
	if cause := context.Cause(s.Context); cause != want || !errors.Is(cause, context.DeadlineExceeded) {
		t.Fatalf("watchdog cause = %v, want %v", cause, want)
	}
}

// On an assertion failure, release blocked I/O and join the operation before
// the connection fixture and temporary workspace are torn down.
func (s guardedSync) run(t *testing.T, conn *Conn, work func() error) <-chan error {
	t.Helper()
	done, out := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(done)
		out <- work()
	}()
	t.Cleanup(func() {
		_ = conn.Close()
		s.stop()
		wstestutil.WaitSignal(t, "sync operation joined", done)
	})
	return out
}

const guardWindow = 512

// Two windows between steps ensure the worker consumed data from the
// previous step before the controller can send the next one.
type pacedSyncWriter struct {
	io.Writer
	clock *fakeClock
	bytes int
}

func (w *pacedSyncWriter) Write(p []byte) (int, error) {
	if len(p) >= frameHeaderSize && p[20] == FrameData {
		w.bytes += len(p) - frameHeaderSize
		if w.bytes >= 2*guardWindow {
			w.bytes -= 2 * guardWindow
			// Coalesce ticks if a watchdog is still processing its previous one.
			w.clock.mu.Lock()
			w.clock.now = w.clock.now.Add(4 * time.Minute)
			for _, tick := range w.clock.ticks {
				select {
				case tick.ch <- w.clock.now:
				default:
				}
			}
			w.clock.mu.Unlock()
		}
	}
	return w.Writer.Write(p)
}

func TestSyncGuardTarProgress(t *testing.T) {
	for _, tc := range []struct {
		name, driver string
		kinds        []string
	}{
		{"hosted", SyncDriverTar, []string{"tar_push"}},
		{"cli fallback", SyncDriverAuto, []string{"rsync_prepare", "tar_push"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			body := strings.Repeat("a", 8<<10)
			putSync(t, local, "tree/file", body)
			controller, worker := pair(t, ConnOptions{Window: guardWindow})
			clock := newFakeClock()
			controller.writeMu.Lock()
			controller.w = &pacedSyncWriter{Writer: controller.w, clock: clock}
			controller.writeMu.Unlock()

			// An unavailable local rsync after prepare and a missing SFTP
			// client exercise both pre-mutation fallbacks without using SSH.
			p := SyncPlan{LocalRoot: local, Dirs: []string{"tree"}, RemoteWorkdir: "/workspace",
				Transport:  tarReplyRouter(t, &syncFixture{controller: controller}),
				Hello:      Control{HasRsync: true, Features: []string{FeatureSyncV2, FeatureSyncSftp}},
				LocalRsync: filepath.Join(local, "missing-rsync"), SftpProgram: "missing-sftp",
				Env: []string{"PATH=" + local}}
			drivers, err := SelectSyncDriver(tc.driver, p.Hello, p.LocalRsync)
			mustSync(t, err)
			start := clock.Now()
			client := startGuardedSync(t, clock, drivers[0].Name())
			server := startGuardedSync(t, clock, drivers[0].Name())
			pushed := client.run(t, controller, func() error { return PushSyncDrivers(client.Context, drivers, p) })
			for _, kind := range tc.kinds {
				select {
				case req := <-worker.Controls():
					if req.Kind != kind {
						t.Fatalf("open = %q, want %q", req.Kind, kind)
					}
					mustSync(t, (Workspace{Root: remote}).ServeOpen(server.Context, worker.Channel(req.Channel), req))
				case err := <-pushed:
					t.Fatalf("push ended before %s: %v", kind, err)
				case <-server.Done():
					t.Fatalf("waiting for %s: %v", kind, context.Cause(server.Context))
				}
			}
			mustSync(t, result(t, "tar push", pushed))
			checkFileBody(t, remote, "tree/file", body)
			if elapsed := clock.Now().Sub(start); elapsed <= 30*time.Minute {
				t.Fatalf("only %v of transfer activity", elapsed)
			}
			for _, s := range []guardedSync{client, server} {
				g := guardFrom(s.Context)
				g.mu.Lock()
				remaining := g.deadline.Sub(clock.Now())
				g.mu.Unlock()
				if remaining != syncIdleTimeout {
					t.Fatalf("remaining after final data = %v, want %v", remaining, syncIdleTimeout)
				}
				mustSync(t, s.stop())
			}
		})
	}
}

func TestSyncStallWhileDraining(t *testing.T) {
	controller, worker := pair(t, ConnOptions{})
	clock := newFakeClock()
	server := startGuardedSync(t, clock, SyncDriverTar)
	ch := worker.Channel(FirstDynamicChannel)
	lock := &waitLocker{Mutex: &ch.mu, waiting: make(chan struct{})}
	ch.changed.L = lock
	root := t.TempDir()
	done := server.run(t, worker, func() error {
		return (Workspace{Root: root}).ServeOpen(server.Context, ch, Control{Type: ControlOpen, Kind: "tar_push", Path: ".", Channel: ch.id})
	})
	wstestutil.WaitSignal(t, "tar worker waiting for header", lock.waiting)
	mustSync(t, writeMessage(controller.Channel(ch.id), syncMessage{Entry: &entry{Path: ".", Type: "dir"}}))
	// The controller asks to run while the worker is still draining the
	// manifest. Neither the ping, stdin nor the run request buys more time.
	wstestutil.Wait(t, "tar worker tracking manifest", func() (bool, string) {
		return ch.progress.Load() != nil, "waiting for header consumption"
	})
	elapseSync(clock, syncIdleTimeout-time.Second)
	mustSync(t, controller.send(frame{kind: FramePing}))
	_, err := controller.Channel(ChanStdin).Write([]byte("input"))
	mustSync(t, err)
	mustSync(t, controller.SendControl(Control{Type: ControlRun}))
	if m := result(t, "run after ping and unrelated traffic", worker.Controls()); m.Type != ControlRun {
		t.Fatal(m)
	}
	var input [5]byte
	_, err = io.ReadFull(worker.Channel(ChanStdin), input[:])
	mustSync(t, err)
	clock.advance(time.Second)
	server.expired(t, errSyncStalled)
	if err := result(t, "drained handler", done); err == nil {
		t.Fatal("blocked sync succeeded")
	}
	if err := server.stop(); err != errSyncStalled || worker.Err() != nil {
		t.Fatalf("stop = %v, healthy transport = %v", err, worker.Err())
	}
}

type frozenSyncWriter struct {
	*io.PipeWriter
	entered chan struct{}
}

func (w frozenSyncWriter) Write(p []byte) (int, error) {
	close(w.entered)
	return w.PipeWriter.Write(p)
}

func TestSyncGuardBreaksFrozenWrite(t *testing.T) {
	clock := newFakeClock()
	client := startGuardedSync(t, clock, SyncDriverTar)
	r, w := io.Pipe()
	defer r.Close()
	writer := frozenSyncWriter{w, make(chan struct{})}
	conn := NewConn(nil, writer, testNonce(t), ConnOptions{})
	defer conn.Close()
	done := client.run(t, conn, func() error {
		_, err := NewOpenRouter(conn).Open(client.Context, "tar_push", nil, "tree")
		return err
	})
	wstestutil.WaitSignal(t, "open entered transport write", writer.entered)
	clock.advance(syncIdleTimeout)
	client.expired(t, errSyncStalled)
	if conn.Err() != nil {
		t.Fatal("transport closed before write grace")
	}
	clock.advance(syncWriteGrace)
	wstestutil.WaitSignal(t, "frozen transport closed", conn.Done())
	if err := result(t, "unblocked open", done); err == nil {
		t.Fatal("wedged open succeeded")
	}
	if err := client.stop(); err != errSyncStalled {
		t.Fatalf("expiry lost on close: %v", err)
	}
}

// Record each requested delay and dispatch ticks explicitly. Each test
// clock has one guard, so a reset acknowledges the preceding tick.
type syncTimerClock struct {
	*fakeClock
	*fakeTicker
	armed chan time.Duration
}

func newSyncTimerClock(clock *fakeClock) *syncTimerClock {
	return &syncTimerClock{fakeClock: clock, armed: make(chan time.Duration, 4)}
}

func (c *syncTimerClock) NewTimer(d time.Duration) Timer {
	c.fakeTicker = c.NewTicker(d).(*fakeTicker)
	c.Reset(d)
	return c
}

func (c *syncTimerClock) Reset(d time.Duration) bool {
	c.armed <- d
	return false
}

func (c *syncTimerClock) Stop() bool {
	c.fakeTicker.Stop()
	return true
}

func TestSyncGuardRearmAndStop(t *testing.T) {
	clock := newSyncTimerClock(newFakeClock())
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx, stop := StartSyncGuard(parent, clock, SyncDriverTar)
	defer stop()
	if got := result(t, "initial timer", clock.armed); got != syncIdleTimeout {
		t.Fatalf("initial delay = %v", got)
	}
	conn := NewConn(nil, io.Discard, testNonce(t), ConnOptions{})
	defer conn.Close()
	ch := conn.Channel(FirstDynamicChannel)
	defer ch.trackSync(ctx)()
	elapseSync(clock.fakeClock, time.Minute)
	_, err := ch.Write([]byte("manifest"))
	mustSync(t, err)
	clock.advance(syncIdleTimeout - time.Minute)
	if got := result(t, "rearm from progress", clock.armed); got != time.Minute {
		t.Fatalf("rearm delay = %v", got)
	}
	mustSync(t, stop())
	wstestutil.WaitSignal(t, "sync timer stopped", clock.stopped)
	clock.advance(time.Hour)
	mustSync(t, stop())
	if parent.Err() != nil || ctx.Err() != context.Canceled {
		t.Fatalf("parent=%v child=%v", parent.Err(), ctx.Err())
	}
}

func TestSyncGuardStopDuringExpiry(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"delayed tick", errSyncStalled},
		{"caller stop", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newFakeClock()
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx, stop := StartSyncGuard(parent, clock, SyncDriverTar)
			defer stop()
			want := tc.want
			if want == context.Canceled {
				cancel()
			}
			elapseSync(clock, syncIdleTimeout)
			// A late completion cannot revive an expired guard, even if
			// the watchdog has not yet received its first tick.
			guardFrom(ctx).progress()
			if got := stop(); got != want || context.Cause(ctx) != want {
				t.Fatalf("stop=%v cause=%v want %v", got, context.Cause(ctx), want)
			}
		})
	}
}
