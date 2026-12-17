package wslock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Run the hook synchronously when a wait selects its cancellation channel.
type gateWaitContext struct {
	context.Context
	onWait func()
}

func (c *gateWaitContext) Done() <-chan struct{} {
	if hook := c.onWait; hook != nil {
		hook()
	}
	return c.Context.Done()
}

type gateClock struct {
	current        *churnDeadlineContext
	armed, stopped int
	onWait         func()
}

func installGateClock(t *testing.T, l *Lock, caller context.Context) *gateClock {
	t.Helper()
	clock := &gateClock{}
	l.options.gateContext = func(parent context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
		if parent != caller || parent.Err() != nil || budget != 10*time.Second || clock.armed != clock.stopped {
			t.Errorf("gate parent matches=%v err=%v budget=%s arms=%d stops=%d",
				parent == caller, parent.Err(), budget, clock.armed, clock.stopped)
		}
		child, cancel := context.WithCancel(parent)
		clock.current = &churnDeadlineContext{Context: child, cancel: cancel}
		clock.armed++
		return &gateWaitContext{Context: clock.current, onWait: clock.onWait}, func() {
			clock.stopped++
			cancel()
		}
	}
	return clock
}

func TestGateDeadlineExpiry(t *testing.T) {
	for _, stage := range []string{"held", "rescan", "retry-pause", "claimed"} {
		t.Run(stage, func(t *testing.T) {
			f := newElasticFixture(t)
			l := f.l
			l.options.QueuedCancel = true
			l.options.Poll = time.Millisecond
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			clock := installGateClock(t, l, ctx)
			d := newFake(l)
			var held, blocked, acquired, dequeued bool
			var beforeRescan uint64
			l.options.Event = func(e Event) {
				if e.Attempt != d.identity.Domain {
					return
				}
				switch e.Kind {
				case "held":
					held = true
					if stage == "held" {
						clock.current.expire()
					}
				case "Blocked":
					if blocked {
						cancel()
					}
					blocked = true
				case "Acquired":
					acquired = true
					if stage == "claimed" {
						clock.current.expire()
					}
				case "QueueCancelled":
					dequeued = true
					cancel()
				case "Published:done":
					if stage == "rescan" && l.CountFileIO().Listings != beforeRescan {
						t.Error("enumerated the directory after the gate expired")
					}
				}
			}
			switch stage {
			case "rescan":
				l.options.beforeExtraGate = func() {
					beforeRescan = l.CountFileIO().Listings
					clock.current.expire()
				}
			case "retry-pause":
				// A later ticket collides on the extra scan. The first pause
				// retries the held claim. Expire inside the blocked retry.
				l.options.beforeExtraGate = func() {
					f.peer(normalTicketBase+1, 0, 0, "held")
				}
				clock.onWait = func() {
					if blocked {
						clock.current.expire()
					}
				}
			}
			a, err := l.Acquire(ctx, d)
			if a != nil {
				_ = a.Abandon()
				t.Fatal("handed off an expired gate")
			}
			if !held || acquired != (stage == "claimed") || dequeued || !d.empty ||
				!errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil ||
				clock.armed != 1 || clock.stopped != 1 || !clock.current.expired {
				t.Fatalf("held=%v acquired=%v dequeued=%v empty=%v err=%v caller=%v clock=%+v",
					held, acquired, dequeued, d.empty, err, ctx.Err(), clock)
			}
			if files, err := os.ReadDir(filepath.Join(l.dir, ".tmp")); err != nil || len(files) != 0 {
				t.Fatalf("queue markers after drain=%v err=%v", files, err)
			}
		})
	}
}

func TestGateContextWithdrawalAndElasticReuse(t *testing.T) {
	for _, scan := range []string{"primary", "extra"} {
		t.Run(scan, func(t *testing.T) {
			f := newElasticFixture(t)
			opts := elasticOpts()
			opts.Elastic.SampleWindow = time.Minute
			f.l.options.Poll = time.Millisecond
			f.peer(1, 0, 0, "held")
			f.peer(2, 1, 0, "held")
			ctx := testContext(t)
			clock := installGateClock(t, f.l, ctx)
			var first *churnDeadlineContext
			var withdrawn, queued bool
			var attempt string
			conflict := func() {
				// A fresh disjoint claim forces a cooldown withdrawal.
				f.peer(3, 3, f.now.UnixMilli(), "held")
			}
			if scan == "extra" {
				f.l.options.beforeExtraGate = func() {
					if clock.armed == 1 {
						conflict()
					}
				}
			}
			f.l.options.Event = func(e Event) {
				if e.Kind == "waiting" && attempt == "" {
					attempt = e.Attempt
				}
				if e.Attempt != attempt {
					return
				}
				switch e.Kind {
				case "waiting":
					if clock.armed != clock.stopped {
						t.Error("gate still armed on return to queue")
					}
					withdrawn = first != nil
				case "Blocked":
					if first == nil {
						if clock.armed != 0 {
							t.Error("gate armed during initial queue wait")
						}
						f.now = f.now.Add(elasticSampleInterval)
					} else if withdrawn {
						// Outwait a full gate budget before the next claim.
						queued = true
						if first.Err() != context.Canceled || clock.armed != 1 {
							t.Errorf("waiting with gate err=%v arms=%d", first.Err(), clock.armed)
						}
						f.now = f.now.Add(opts.Elastic.Cooldown)
					}
				case "held":
					fields := f.fields(e.Attempt, "held")
					if string(fields["tier"]) != `"elastic"` || string(fields["slots"]) != "[2]" {
						t.Errorf("unexpected claim %s", fields)
					}
					if first == nil {
						first = clock.current
						if scan == "primary" {
							conflict()
						}
						return
					}
					if !queued || clock.current == first || clock.current.Err() != nil {
						t.Error("expected a fresh gate after waiting")
					}
					clock.current.expire()
				}
			}
			a, err := f.acquire(ctx, opts)
			if a != nil || !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil ||
				!queued || clock.armed != 2 || clock.stopped != 2 {
				t.Fatalf("lease=%v err=%v queued=%v clock=%+v", a, err, queued, clock)
			}
			entries, err := f.l.list()
			if err != nil || len(entries) != 3 {
				t.Fatalf("expected only the three peers after drain, entries=%v err=%v", entries, err)
			}

			f.l.options.Event = func(e Event) {
				if e.Kind == "Blocked" {
					f.now = f.now.Add(elasticSampleInterval)
				}
			}
			f.sampler = &elasticTestSampler{read: elasticOK}
			next, err := f.acquire(ctx, opts)
			if err != nil || next.Slot != 2 || next.Tier != TierElastic {
				t.Fatalf("next contender lease=%v err=%v", next, err)
			}
			if clock.armed != 3 || clock.stopped != 3 || clock.current.Err() != context.Canceled || ctx.Err() != nil {
				t.Fatalf("after handoff clock=%+v gate=%v caller=%v", clock, clock.current.Err(), ctx.Err())
			}
		})
	}
}

func TestGateContextStopAndConsumedToken(t *testing.T) {
	for _, cause := range []string{"stop", "expiry", "dequeue"} {
		t.Run(cause, func(t *testing.T) {
			root := t.TempDir()
			l := testLock(t, filepath.Join(root, "heavy"), Options{QueuedCancel: true})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			caller := &gateWaitContext{Context: ctx}
			clock := installGateClock(t, l, caller)
			d := &ownerGateDomain{Domain: newFake(l)}
			var atClaim, dequeued, waited bool
			var waiting int
			l.options.beforeExtraGate = func() {
				// The last probe runs after the final scan and context check.
				d.beforeScan = func() {
					atClaim = true
					switch cause {
					case "stop":
						cancel()
					case "expiry":
						clock.current.expire()
					case "dequeue":
						id := d.Identity().Domain
						if err := CancelQueued(root, "heavy", id); err != nil {
							t.Error(err)
						}
						probe := &Lease{lock: l, entry: entry{id: id}}
						if err := probe.claimQueueGate(ctx); !errors.Is(err, errQueueCancelled) || errors.Is(err, context.Canceled) {
							t.Errorf("consumed token error=%v", err)
						}
					}
				}
			}
			l.options.Event = func(e Event) {
				switch e.Kind {
				case "waiting":
					waiting++
				case "QueueCancelled":
					dequeued = true
					if clock.stopped != 1 || ctx.Err() != nil {
						t.Errorf("stop intent wait with clock=%+v caller=%v", clock, ctx.Err())
					}
					caller.onWait = func() {
						waited = true
						cancel()
					}
				}
			}
			a, err := l.Acquire(caller, d)
			if a != nil {
				_ = a.Abandon()
				t.Fatal("acquired after cancellation")
			}
			wantWait := cause == "dequeue"
			wantWaiting := 1
			if wantWait {
				wantWaiting++
			}
			if !atClaim || dequeued != wantWait || waited != wantWait || waiting != wantWaiting || clock.stopped != 1 {
				t.Fatalf("claim=%v dequeued=%v waited=%v waiting=%d err=%v clock=%+v", atClaim, dequeued, waited, waiting, err, clock)
			}
			if cause == "expiry" {
				if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
					t.Fatalf("gate expiry=%v caller=%v", err, ctx.Err())
				}
			} else if !churnCanceledCleanly(err) {
				t.Fatalf("expected clean cancellation, got %v", err)
			}
		})
	}
}

type gateProofDomain struct {
	*fakeDomain
	t                  *testing.T
	fenceErr, proofErr error
	fenceCtx, proofCtx context.Context
}

func (d *gateProofDomain) checkDrain(ctx context.Context) {
	d.t.Helper()
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > acquireDrainTimeout || ctx.Err() != nil {
		d.t.Errorf("expected live bounded drain, deadline=%v err=%v", deadline, ctx.Err())
	}
}

func (d *gateProofDomain) Fence(ctx context.Context) error {
	d.checkDrain(ctx)
	d.fenceCtx = ctx
	if d.fenceErr != nil {
		return d.fenceErr
	}
	return d.fakeDomain.Fence(ctx)
}

func (d *gateProofDomain) emptyContext(ctx context.Context) (bool, error) {
	d.checkDrain(ctx)
	d.proofCtx = ctx
	return d.empty && d.proofErr == nil, d.proofErr
}

func TestGateExpiryDrain(t *testing.T) {
	for _, stage := range []string{"success", "fence-error", "proof-error"} {
		t.Run(stage, func(t *testing.T) {
			ctx := testContext(t)
			l := testLock(t, t.TempDir(), Options{QueuedCancel: true})
			d := &gateProofDomain{fakeDomain: newFake(l), t: t}
			switch stage {
			case "fence-error":
				d.fenceErr = ErrAccessDenied
			case "proof-error":
				d.proofErr = &ProofChurnError{Attempts: 3}
			}
			clock := installGateClock(t, l, ctx)
			l.options.Event = func(e Event) {
				if e.Kind == "held" {
					clock.current.expire()
				}
			}
			before := l.CountFileIO()
			a, err := l.Acquire(ctx, d)
			if a != nil {
				_ = a.Abandon()
				t.Fatal("acquired after deadline")
			}
			after := l.CountFileIO()
			if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil ||
				d.fenceCtx == nil || d.fenceCtx.Err() != context.Canceled ||
				(d.proofCtx == nil) != (d.fenceErr != nil) ||
				(d.proofCtx != nil && (d.proofCtx == d.fenceCtx || d.proofCtx.Err() != context.Canceled)) {
				t.Fatalf("acquire=%v caller=%v fence=%v proof=%v", err, ctx.Err(), d.fenceCtx, d.proofCtx)
			}
			if after.Opens-before.Opens != after.Closes-before.Closes {
				t.Fatalf("leaked record handle, before=%+v after=%+v", before, after)
			}
			entries, listErr := l.list()
			if listErr != nil {
				t.Fatal(listErr)
			}
			if stage == "success" {
				if len(entries) != 0 || errors.Is(err, ErrDomainNotEmpty) {
					t.Fatalf("after successful proof entries=%v err=%v", entries, err)
				}
				return
			}
			cause := d.fenceErr
			if cause == nil {
				cause = d.proofErr
			}
			if !errors.Is(err, ErrDomainNotEmpty) || !errors.Is(err, cause) {
				t.Fatalf("lost failed drain cause: %v", err)
			}
			if len(entries) != 1 || entries[0].id != d.identity.Domain || entries[0].phase != "held" {
				t.Fatalf("unproven domain lost its held record: %v", entries)
			}
			if _, err := os.Stat(queueGatePath(l.dir, d.identity.Domain, "ready")); err != nil {
				t.Fatalf("lost retained queue marker: %v", err)
			}
		})
	}
}

// A failed Acquire returns no lease. Exercise the same withdrawal directly
// to inspect the heartbeat join and the held file after abandonment.
func TestGateExpiryJoinsHeartbeat(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	d := &gateProofDomain{fakeDomain: newFake(l), t: t, proofErr: ErrAccessDenied}
	a := publishOwnerPeer(t, l, d, normalTicketBase, "", "held")
	a.stop, a.stopped = make(chan struct{}), make(chan struct{})
	go a.heartbeat()
	defer a.stopHeartbeat()
	held := a.file
	if err := a.withdrawAcquisition(); !errors.Is(err, ErrDomainNotEmpty) {
		t.Fatalf("withdrawal error=%v", err)
	}
	select {
	case <-a.stopped:
	default:
		t.Fatal("withdrawal returned before heartbeat stopped")
	}
	if fd := held.Fd(); fd != ^uintptr(0) || a.file != nil || !a.abandoned {
		t.Fatalf("abandoned=%v file=%v original handle=%v", a.abandoned, a.file, fd)
	}
	if _, err := os.Stat(filepath.Join(l.dir, a.entry.name)); err != nil {
		t.Fatalf("held record after abandonment: %v", err)
	}
}

func TestGateExpiryDuringPeerCleanup(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	ctx := testContext(t)
	clock := installGateClock(t, l, ctx)
	var peer *churnWaitDomain
	l.options.Event = func(e Event) {
		if e.Kind == "held" {
			// Lose the gate after proving a dead peer empty but before
			// taking its queue gate. A later reaper must still find it.
			peer = churnWaitPeer(t, l, "", "held", 1, func() error { return nil })
			peer.emptyProof = func() (bool, error) {
				clock.current.expire()
				return true, nil
			}
		}
	}
	a, err := l.Acquire(ctx, newFake(l))
	if a != nil {
		_ = a.Abandon()
		t.Fatal("admitted after expiry while reaping peer")
	}
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || peer == nil || peer.calls != 1 {
		t.Fatalf("acquire=%v caller=%v peer=%+v", err, ctx.Err(), peer)
	}
	entries, err := l.list()
	if err != nil || len(entries) != 1 || entries[0].id != peer.identity.Domain {
		t.Fatalf("interrupted cleanup entries=%v err=%v", entries, err)
	}
}
