package wslock

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the sampler at the last warm-up boundary to reproduce two controllers
// evaluating an old cooldown state. Publication/gate events order the test;
// elapsed wall time has no bearing on the admission decision.
func TestElasticTwoWaitersSameCooldownState(t *testing.T) {
	dir := t.TempDir()
	old := time.Unix(900, 0).UnixMilli()
	for i := 0; i < 2; i++ {
		h := startSlotRun(t, dir, AcquireOptions{Capacity: 6})
		a := h.acquired(t)
		a.AcquiredAt = old
		if err := a.publish("held"); err != nil {
			t.Fatal(err)
		}
	}
	paused, resume := make(chan struct{}), make(chan struct{})
	var resumeOnce sync.Once
	releaseSampler := func() { resumeOnce.Do(func() { close(resume) }) }
	start := func(priority string, stopAtWarm bool) (*slotRun, context.CancelFunc, *atomic.Int64) {
		t.Helper()
		r := &slotRun{supervisor: startSupervisor(t), done: make(chan struct{})}
		var clock atomic.Int64
		clock.Store(time.Unix(1000, 0).UnixMilli())
		claims := new(atomic.Int64)
		s := &elasticTestSampler{read: elasticOK}
		if stopAtWarm {
			s.read = func(now time.Time) wsostelemetry.HostSample {
				if s.calls == 3 {
					close(paused)
					<-resume
				}
				return elasticOK(now)
			}
		}
		r.lock = testLock(t, dir, Options{
			Clock:       func() time.Time { return time.UnixMilli(clock.Load()) },
			HostSampler: func() wsostelemetry.Sampler { return s },
			Event: func(e Event) {
				switch e.Kind {
				case "Blocked":
					// Warm once, then freeze time inside the holder's cooldown.
					if r.blocked.Add(1) <= 2 {
						clock.Add(500)
					}
				case "held":
					claims.Add(1)
				}
			},
		})
		ctx, cancel := context.WithCancel(testContext(t))
		opts := elasticOpts()
		opts.Priority = priority
		go func() { r.lease, r.err = r.lock.AcquireWithOptions(ctx, r.supervisor.domain, opts); close(r.done) }()
		t.Cleanup(func() {
			cancel()
			<-r.done
			_ = r.supervisor.domain.Fence(context.Background())
			if r.lease != nil {
				_ = r.lease.Release()
			}
		})
		return r, cancel, claims
	}
	normal, cancelNormal, claims := start(PriorityNormal, true)
	t.Cleanup(releaseSampler)
	wstestutil.WaitSignal(t, "normal waiter reached a warm guard with old occupancy", paused)
	// The user ticket is smaller, so it is head even though the normal waiter
	// was published first. It can pass while normal still holds its old scan.
	user, _, _ := start(PriorityUser, false)
	user.acquired(t)
	releaseSampler()
	normal.waitBlocked(t, 2)
	cancelNormal()
	wstestutil.WaitSignal(t, "cooldown loser cancelled", normal.done)
	if !errors.Is(normal.err, context.Canceled) || normal.lease != nil || claims.Load() != 1 {
		t.Fatal(normal.lease, normal.err, claims.Load())
	}
}
