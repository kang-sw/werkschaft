package wsagent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The caller defers release before starting any work. It only closes a
// channel, so even the test holding mu can let the writer proceed.
func releaseBarrier(t *testing.T) (<-chan struct{}, func(), func()) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	entered, resume := make(chan struct{}), make(chan struct{})
	hold := sync.OnceFunc(func() {
		close(entered)
		select {
		case <-resume:
		case <-ctx.Done():
			t.Error("release barrier expired")
		}
		cancel()
	})
	return entered, hold, sync.OnceFunc(func() { close(resume) })
}

func onReleaseCheckpoint(c *conv, hook func() error) {
	c.wmu.Lock()
	c.onPersistRecord = func(rec Record) error {
		if rec.LastTurn != nil && rec.LastTurn.Mark == 1 {
			c.onPersistRecord = nil
			return hook()
		}
		return nil
	}
	c.wmu.Unlock()
}

func blockReleaseCheckpoint(t *testing.T, c *conv) (<-chan struct{}, func()) {
	t.Helper()
	entered, hold, release := releaseBarrier(t)
	onReleaseCheckpoint(c, func() error {
		hold()
		return nil
	})
	return entered, release
}

// Observe Done without changing the request's cancellation channel.
type releaseContext struct {
	context.Context
	onWait func()
}

func (ctx releaseContext) Done() <-chan struct{} {
	ctx.onWait()
	return ctx.Context.Done()
}

type settlementWait struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (w *settlementWait) result(t *testing.T) error {
	t.Helper()
	wstestutil.WaitSignal(t, "release returned", w.done)
	return w.err
}

func startSettlementWait(t *testing.T, armed func() bool, run func(context.Context) error) *settlementWait {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	waiting := make(chan struct{})
	w := &settlementWait{cancel: cancel, done: make(chan struct{})}
	t.Cleanup(func() {
		cancel()
		w.result(t)
	})
	go func() {
		defer close(w.done)
		signal := sync.OnceFunc(func() { close(waiting) })
		w.err = run(releaseContext{ctx, func() {
			if armed == nil || armed() {
				signal()
			}
		}})
	}()
	select {
	case <-waiting:
	case <-w.done:
		t.Fatalf("release returned before settlement wait: %v", w.err)
	case <-ctx.Done():
		t.Fatal("release never reached settlement wait")
	}
	return w
}

func startChildRelease(t *testing.T, h *harness, parent string) *settlementWait {
	t.Helper()
	key := h.record(parent).WSKey
	return startSettlementWait(t, nil, func(ctx context.Context) error {
		return h.runner.CloseIdleWorktreeChildren(ctx, h.root, key)
	})
}

func releaseAttempt(t *testing.T, c *conv) *settlementAttempt {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.settling == nil || c.settling.mark != 1 || c.sends != 1 || c.settled.mark != 0 {
		t.Fatalf("attempt=%p sends=%d settled=%d", c.settling, c.sends, c.settled.mark)
	}
	return c.settling
}

func TestWorktreeReleaseSettlementPublication(t *testing.T) {
	h, parent, child, ap, p := releaseRunningFixture(t, nil)
	a, c := h.runner.conv(parent), h.runner.conv(child)
	ap.reply("interim")
	wstestutil.Wait(t, "parent holding for child", func() (bool, string) {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.holding && a.settled.n == 1 && !a.turn, "interim turn pending"
	})
	writing, publish := blockReleaseCheckpoint(t, c)
	defer publish()
	p.reply("child done")
	wstestutil.WaitSignal(t, "terminal checkpoint started", writing)
	if text := ap.nextSent(t); !strings.Contains(text, "(child) child done") {
		t.Fatalf("parent received %q", text)
	}
	if rec := h.record(child); !rec.TurnOpen || rec.LastTurn != nil {
		t.Fatalf("already persisted at mail delivery: open=%v stamp=%+v", rec.TurnOpen, rec.LastTurn)
	}
	attempt := releaseAttempt(t, c)
	c.mu.Lock()
	c.bgTasks = -1 // Unknown counts must still wait for settlement.
	c.mu.Unlock()
	wait := startChildRelease(t, h, parent)

	// checkpointChildTurn already owns wmu. Let it persist the staged record
	// while mu keeps publishTurn from making the same mark visible to release.
	func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		publish()
		wstestutil.Wait(t, "terminal record on disk", func() (bool, string) {
			rec := h.record(child)
			return !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Mark == 1, "checkpoint pending"
		})
		if c.settling != attempt || c.settled.mark != 0 || c.voided != 0 {
			t.Fatal("coverage advanced before publication")
		}
		select {
		case <-attempt.done:
			t.Fatal("disk write completed the attempt before publication")
		case <-wait.done:
			t.Fatalf("release returned before publication: %v", wait.err)
		default:
		}
	}()
	if err := wait.result(t); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "published attempt", attempt.done)
	c.mu.Lock()
	mark, active := c.settled.mark, c.settling
	c.mu.Unlock()
	if mark != attempt.mark || active != nil || attempt.err != nil || !p.isClosed() || h.record(child).ClosedAt == "" {
		t.Fatalf("release after publication: mark=%d active=%p err=%v", mark, active, attempt.err)
	}
}

func TestWorktreeReleaseSettlementCancellation(t *testing.T) {
	for _, mode := range []string{"direct", "token"} {
		t.Run(mode, func(t *testing.T) {
			// serveToken checks Done while waiting for rejoin, before idle validation.
			var quiet atomic.Bool
			h, parent, child, _, p := releaseRunningFixture(t, func(o *Options) {
				o.parkRace = func(point string, _ *conv) {
					if point == "quiet" {
						quiet.Store(true)
					}
				}
			})
			c := h.runner.conv(child)
			writing, publish := blockReleaseCheckpoint(t, c)
			defer publish()
			p.reply("done")
			wstestutil.WaitSignal(t, "checkpoint blocked", writing)
			attempt := releaseAttempt(t, c)
			var wait *settlementWait
			response := httptest.NewRecorder()
			if mode == "token" {
				req := releaseIdleRequest(t, h, h.token(0))
				wait = startSettlementWait(t, quiet.Load, func(ctx context.Context) error {
					h.runner.Handler().ServeHTTP(response, req.WithContext(ctx))
					return nil
				})
			} else {
				wait = startChildRelease(t, h, parent)
			}
			wait.cancel()
			err := wait.result(t)
			if mode == "token" {
				if response.Code == http.StatusOK || strings.TrimSpace(response.Body.String()) != context.Canceled.Error() {
					t.Fatalf("token response = %d %s", response.Code, response.Body.String())
				}
			} else if !errors.Is(err, context.Canceled) {
				t.Fatalf("release returned %v", err)
			}
			if p.isClosed() || h.record(child).ClosedAt != "" || releaseAttempt(t, c) != attempt {
				t.Fatal("cancellation disturbed the child")
			}
			publish()
			wstestutil.WaitSignal(t, "child settled independently", attempt.done)
			if attempt.err != nil || p.isClosed() {
				t.Fatalf("settlement after cancellation: %v", attempt.err)
			}
		})
	}
}

func TestWorktreeReleaseSettlementLoopExit(t *testing.T) {
	c := &conv{done: make(chan struct{})}
	attempt := &settlementAttempt{mark: 1, done: make(chan struct{})}
	wait := startSettlementWait(t, nil, func(ctx context.Context) error {
		return c.waitForSettlementAttempt(ctx, attempt)
	})
	close(c.done)
	if err := wait.result(t); !errors.Is(err, errDaemonDetached) {
		t.Fatalf("loop exit returned %v", err)
	}
	// A loop that parked after publication leaves both channels ready.
	close(attempt.done)
	if err := c.waitForSettlementAttempt(context.Background(), attempt); err != nil {
		t.Fatalf("lost completed outcome on loop exit: %v", err)
	}
}

func TestWorktreeReleaseSettlementFailure(t *testing.T) {
	for _, mode := range []string{"admission", "checkpoint"} {
		t.Run(mode, func(t *testing.T) {
			entered, hold, resume := releaseBarrier(t)
			defer resume()
			failure := errors.New("reject child " + mode)
			var retry atomic.Bool
			h, parent, child, _, p := releaseRunningFixture(t, func(o *Options) {
				o.heartbeat = time.Hour // Retry only on the explicit heartbeat below.
				if mode == "admission" {
					post := o.ChildMail
					o.ChildMail = func(id string, mail wsmailbox.Envelope, h *CollectionMailHold) error {
						if retry.Load() {
							return post(id, mail, h)
						}
						hold()
						return failure // Also reject the immediate second admission.
					}
				}
			})
			c := h.runner.conv(child)
			if mode == "checkpoint" {
				onReleaseCheckpoint(c, func() error {
					hold()
					return failure
				})
			}
			p.reply("done")
			wstestutil.WaitSignal(t, "blocked "+mode, entered)
			first := releaseAttempt(t, c)
			wait := startChildRelease(t, h, parent)
			resume()
			if err := wait.result(t); !errors.Is(err, failure) {
				t.Fatalf("release lost %s error: %v", mode, err)
			}
			wstestutil.WaitSignal(t, "failed attempt completed", first.done)
			requireUnsettledChild(t, h, child, true)
			c.mu.Lock()
			active := c.settling
			c.mu.Unlock()
			if active != nil || p.isClosed() {
				t.Fatal("failed attempt still active or child closed")
			}

			var second *settlementAttempt
			onReleaseCheckpoint(c, func() error {
				c.mu.Lock()
				second = c.settling
				c.mu.Unlock()
				return nil
			})
			retry.Store(true)
			if !c.do(c.heartbeat) || second == nil || second == first || second.done == first.done || second.mark != first.mark {
				t.Fatal("retry did not install a distinct attempt for the same mark")
			}
			wstestutil.WaitSignal(t, "retry published", second.done)
			if second.err != nil || !errors.Is(first.err, failure) {
				t.Fatalf("attempt outcomes: first=%v retry=%v", first.err, second.err)
			}
			requireChildStamp(t, h.record(child), 1, TurnDone)
		})
	}
}

func TestWorktreeReleaseFreshQueuedSend(t *testing.T) {
	for _, mode := range []string{"no_attempt", "beyond_mark"} {
		t.Run(mode, func(t *testing.T) {
			entered, hold, resume := releaseBarrier(t)
			defer resume()
			h, parent, child, _, p := releaseRunningFixture(t, func(o *Options) {
				if mode == "beyond_mark" {
					// Admission runs before the writer takes wmu, so Send can
					// advance the count while the attempt still covers mark 1.
					post := o.ChildMail
					o.ChildMail = func(id string, mail wsmailbox.Envelope, h *CollectionMailHold) error {
						hold()
						return post(id, mail, h)
					}
				}
			})
			c := h.runner.conv(child)
			p.reply("done")
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if mode == "no_attempt" {
				waitReleaseChildPublished(t, h, child)
				select {
				case c.reqs <- hold:
				case <-ctx.Done():
					t.Fatal("could not pause idle child")
				}
			}
			wstestutil.WaitSignal(t, "loop paused before new send", entered)
			if _, err := h.runner.Send(child, "fresh input"); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			attempt, sends, turn := c.settling, c.sends, c.turn
			c.mu.Unlock()
			if turn || sends != 2 || (mode == "no_attempt" && attempt != nil) ||
				(mode == "beyond_mark" && (attempt == nil || attempt.mark != 1)) {
				t.Fatalf("turn=%v sends=%d attempt=%p", turn, sends, attempt)
			}
			// Cancel on any attempt to wait, so only immediate refusal passes.
			err := h.runner.CloseIdleWorktreeChildren(releaseContext{ctx, cancel}, h.root, h.record(parent).WSKey)
			if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "is active") || !strings.Contains(err.Error(), "sends=2") {
				t.Fatalf("fresh send: release=%v context=%v", err, ctx.Err())
			}
			resume()
			if sent := p.nextSent(t); !strings.Contains(sent, "fresh input") || p.isClosed() {
				t.Fatalf("fresh input lost: %q", sent)
			}
		})
	}
}
