package wsagent

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSupervisorStageOneRetryBackoff(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	env.pool.script("claude-small", supervisorPoolReply{err: context.DeadlineExceeded}, supervisorPoolReply{err: errors.New("offline")}, supervisorPoolReply{text: supTriageOK}, supervisorPoolReply{err: context.DeadlineExceeded})
	worker, _, start := env.worker(t, extLead, "retry")
	at := start.Add(11 * time.Minute)
	env.tick(t, at)
	state := env.sup(worker.ID)
	if !state.lastCheck.IsZero() || state.retryBackoff != supervisorRetryBackoff || !state.retryAfter.Equal(at.Add(supervisorRetryBackoff)) {
		t.Fatalf("first failure=%+v", state)
	}
	env.tick(t, state.retryAfter.Add(-time.Millisecond))
	if len(env.pool.requests()) != 1 {
		t.Fatal("retried before backoff")
	}
	env.tick(t, state.retryAfter)
	state = env.sup(worker.ID)
	if state.retryBackoff != 2*supervisorRetryBackoff {
		t.Fatalf("second failure=%+v", state)
	}
	successAt := state.retryAfter
	env.tick(t, successAt)
	state = env.sup(worker.ID)
	if !state.retryAfter.IsZero() || state.retryBackoff != 0 || !state.lastCheck.Equal(successAt) {
		t.Fatalf("success=%+v", state)
	}
	env.tick(t, successAt.Add(supervisorCheckSpacing-time.Millisecond))
	if len(env.pool.requests()) != 3 {
		t.Fatal("healthy cooldown lost")
	}
	env.tick(t, successAt.Add(supervisorCheckSpacing))
	if state = env.sup(worker.ID); state.retryBackoff != supervisorRetryBackoff {
		t.Fatalf("backoff did not reset on success: %+v", state)
	}
}

func TestSupervisorRetryBackoffCapAndTurnReset(t *testing.T) {
	at := time.Unix(100000, 0)
	turn := at.Add(-time.Hour).UnixMilli()
	c := &conv{turn: true, rec: Record{TurnStartedAt: turn, Parent: &extLead}}
	for i := 0; i < 10; i++ {
		if _, ok := c.superviseGate(at, supEnabled.withDefaults()); !ok {
			t.Fatalf("check %d rejected", i)
		}
		c.superviseTriageFinished(turn, at, false)
		c.mu.Lock()
		c.sup.inFlight = false
		delay := c.sup.retryBackoff
		c.mu.Unlock()
		if delay > supervisorCheckSpacing || delay <= 0 {
			t.Fatalf("unbounded backoff=%v", delay)
		}
		at = at.Add(delay)
	}
	if c.sup.retryBackoff != supervisorCheckSpacing {
		t.Fatalf("backoff cap=%v", c.sup.retryBackoff)
	}
	c.rec.TurnStartedAt = at.Add(-11 * time.Minute).UnixMilli()
	if _, ok := c.superviseGate(at, supEnabled.withDefaults()); !ok {
		t.Fatal("new turn inherited retry deadline")
	}
	if c.sup.retryBackoff != 0 || !c.sup.retryAfter.IsZero() {
		t.Fatalf("new turn retry state=%+v", c.sup)
	}
	// A completion from an old turn must not change the new turn's history.
	c.superviseTriageFinished(turn, at, false)
	if c.sup.retryBackoff != 0 {
		t.Fatal("stale completion changed backoff")
	}
}

func TestSupervisorTicksSerializeChecks(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	var start time.Time
	for i := 0; i < 4; i++ {
		_, _, start = env.worker(t, extLead, "serial")
		env.pool.script("claude-small", supervisorPoolReply{text: supTriageOK})
	}
	at := start.Add(11 * time.Minute)
	env.nowMu.Lock()
	env.now = at
	env.nowMu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var enteredOnce sync.Once
	var active, maxActive atomic.Int32
	env.pool.mu.Lock()
	env.pool.onCall = func(EphemeralRequest) {
		n := active.Add(1)
		for old := maxActive.Load(); n > old && !maxActive.CompareAndSwap(old, n); old = maxActive.Load() {
		}
		enteredOnce.Do(func() { close(entered) })
		<-release
		active.Add(-1)
	}
	env.pool.mu.Unlock()
	batch := env.h.runner.superviseTick(at)
	done := make(chan struct{})
	go func() { batch.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "first serial check entered", entered)
	// A second tick reaches the dispatch boundary while the first call is held.
	// It must not enqueue a competing batch even for a newly overdue worker.
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageOK})
	env.worker(t, extLead, "next-batch")
	overlap := env.h.runner.superviseTick(at.Add(supervisorTurnThreshold + time.Second))
	overlapped := make(chan struct{})
	go func() { overlap.Wait(); close(overlapped) }()
	wstestutil.WaitSignal(t, "overlapping tick skipped", overlapped)
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "serial batch completed", done)
	if n := len(env.pool.requests()); n != 4 {
		t.Fatalf("serial calls=%d, want 4", n)
	}
	if n := maxActive.Load(); n != 1 {
		t.Fatalf("concurrent checks=%d", n)
	}
	// The worker admitted during the batch progresses on the next tick.
	env.tick(t, at.Add(supervisorTurnThreshold+time.Second))
	if n := len(env.pool.requests()); n != 5 {
		t.Fatalf("next tick calls=%d, want 5", n)
	}
}

func TestSupervisorShutdownStopsSerialBatch(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	_, _, start := env.worker(t, extLead, "first")
	env.worker(t, extLead, "second")
	env.pool.script("claude-small", supervisorPoolReply{text: supTriageOK}, supervisorPoolReply{text: supTriageOK})
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	env.pool.mu.Lock()
	env.pool.onCall = func(EphemeralRequest) { close(entered); <-release }
	env.pool.mu.Unlock()
	batch := env.h.runner.superviseTick(start.Add(11 * time.Minute))
	wstestutil.WaitSignal(t, "first stage entered", entered)
	done := make(chan struct{})
	go func() { env.h.runner.Close(); close(done) }()
	wstestutil.WaitSignal(t, "runner shutdown signaled", env.h.runner.quit)
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "runner joined serial batch", done)
	batch.Wait()
	if n := len(env.pool.requests()); n != 1 {
		t.Fatalf("shutdown started %d checks", n)
	}
}
