package wsagent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type supervisorFuncPool func(context.Context, EphemeralRequest) (string, error)

func (p supervisorFuncPool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	return p(ctx, req)
}
func (supervisorFuncPool) SupportsHarness(string) bool { return true }

func supervisorWaitBatch(t *testing.T, batch *sync.WaitGroup) {
	t.Helper()
	done := make(chan struct{})
	go func() { batch.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "supervisor batch joined", done)
}

func supervisorReceive(t *testing.T, events <-chan EphemeralRequest) EphemeralRequest {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 10*time.Second)))
	defer timer.Stop()
	select {
	case req := <-events:
		return req
	case <-timer.C:
		t.Fatal("supervisor did not reach barrier")
		return EphemeralRequest{}
	}
}

func supervisorSetNow(env *supervisorEnv, at time.Time) {
	env.nowMu.Lock()
	env.now = at
	env.nowMu.Unlock()
}

// Each worker gets a distinct clone-scoped model binding. This exercises the
// actual tick's target resolution and grouping without adding a routing seam.
func supervisorDistinctSlots(t *testing.T, env *supervisorEnv, workers []State) {
	t.Helper()
	for i, worker := range workers {
		c := env.h.runner.conv(worker.ID)
		root := t.TempDir()
		c.do(func() { c.mu.Lock(); c.rec.Root = root; c.mu.Unlock() })
		cfg := env.h.runner.supervisorConfig(c.record())
		if _, err := wsconfig.SetAgentsTierForHarness(cfg, "small", "", fmt.Sprintf("triage-%d", i), BackendClaude, "high"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSupervisorDistinctSlotsBoundConcurrency(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	var workers []State
	var start time.Time
	for range 6 {
		var worker State
		worker, _, start = env.worker(t, extLead, "distinct-slot")
		workers = append(workers, worker)
	}
	supervisorDistinctSlots(t, env, workers)
	var stagesRead, resolutions atomic.Int32
	wiring := env.h.runner.supervisorWiring()
	stages := wiring.Stages
	wiring.Stages = func() (SupervisorStages, error) { stagesRead.Add(1); return stages() }
	roles := env.h.runner.opts.TierRoles
	env.h.runner.opts.TierRoles = func() ([]wsconfig.TierRole, error) { resolutions.Add(1); return roles() }
	entered, release := make(chan EphemeralRequest, 6), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var active, maxActive atomic.Int32
	wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		n := active.Add(1)
		for old := maxActive.Load(); n > old && !maxActive.CompareAndSwap(old, n); old = maxActive.Load() {
		}
		defer active.Add(-1)
		entered <- req
		select {
		case <-release:
			return supTriageOK, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	env.h.runner.SetSupervisor(wiring)
	at := start.Add(11 * time.Minute)
	supervisorSetNow(env, at)
	batch := env.h.runner.superviseTick(at)
	models := make(map[string]bool)
	for range supervisorMaxConcurrency {
		models[supervisorReceive(t, entered).Acquire.Model] = true
	}
	if len(models) != supervisorMaxConcurrency || active.Load() != supervisorMaxConcurrency {
		t.Fatalf("active=%d distinct=%v", active.Load(), models)
	}
	releaseOnce.Do(func() { close(release) })
	supervisorWaitBatch(t, batch)
	if maxActive.Load() != supervisorMaxConcurrency || stagesRead.Load() != 1 || resolutions.Load() != 6 {
		t.Fatalf("max=%d stages=%d resolutions=%d", maxActive.Load(), stagesRead.Load(), resolutions.Load())
	}
	for _, worker := range workers {
		if s := env.sup(worker.ID); s.inFlight || s.watch || s.lastCheck.IsZero() {
			t.Fatalf("%s: %+v", worker.ID, s)
		}
	}
}

func TestSupervisorWatchReleasesStageOneAndSerializesStageTwo(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	var workers []State
	var start time.Time
	for range 3 {
		var worker State
		worker, _, start = env.worker(t, extLead, "watch")
		workers = append(workers, worker)
	}
	triageEntered, alertEntered := make(chan EphemeralRequest, 3), make(chan EphemeralRequest, 3)
	triageRelease := make(chan struct{}, 3)
	alertRelease := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(alertRelease) }); close(triageRelease) })
	var triageActive, triageMax, alertActive, alertMax atomic.Int32
	wiring := env.h.runner.supervisorWiring()
	wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		active, high := &triageActive, &triageMax
		if req.Attribution.Role == "supervisor-stage2" {
			active, high = &alertActive, &alertMax
		}
		n := active.Add(1)
		for old := high.Load(); n > old && !high.CompareAndSwap(old, n); old = high.Load() {
		}
		defer active.Add(-1)
		if req.Attribution.Role == "supervisor-stage1" {
			triageEntered <- req
			select {
			case <-triageRelease:
				return supTriageWatch, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		alertEntered <- req
		select {
		case <-alertRelease:
			return supAlertOK, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	env.h.runner.SetSupervisor(wiring)
	at := start.Add(11 * time.Minute)
	supervisorSetNow(env, at)
	batch := env.h.runner.superviseTick(at)
	first := supervisorReceive(t, triageEntered)
	triageRelease <- struct{}{}
	alert := supervisorReceive(t, alertEntered)
	second := supervisorReceive(t, triageEntered)
	if alert.Attribution.Session != first.Attribution.Session || second.Attribution.Session == first.Attribution.Session ||
		triageActive.Load() != 1 || alertActive.Load() != 1 {
		t.Fatalf("Stage 2 did not overlap the next Stage 1: first=%+v second=%+v alert=%+v", first.Attribution, second.Attribution, alert.Attribution)
	}
	triageRelease <- struct{}{}
	// The third Stage 1 entry proves the second hand-off finished enqueueing
	// while the first Stage 2 still owns its slot.
	supervisorReceive(t, triageEntered)
	triageRelease <- struct{}{}
	releaseOnce.Do(func() { close(alertRelease) })
	supervisorWaitBatch(t, batch)
	if triageMax.Load() != 1 || alertMax.Load() != 1 || len(alertEntered) != 2 {
		t.Fatalf("per-slot maxima: triage=%d alert=%d remaining alerts=%d", triageMax.Load(), alertMax.Load(), len(alertEntered))
	}
	for _, worker := range workers {
		if s := env.sup(worker.ID); s.inFlight || s.watch {
			t.Fatalf("%s: %+v", worker.ID, s)
		}
	}
}

func TestSupervisorQueuedStageTwoCancellationDrainsEveryFlag(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	var workers []State
	var start time.Time
	// The fourth Stage 1 is held as a barrier proving the previous three
	// WATCH hand-offs have completed, including both queued Stage 2 jobs.
	for range 4 {
		var worker State
		worker, _, start = env.worker(t, extLead, "cancel-watch")
		workers = append(workers, worker)
	}
	triageEntered, alertEntered := make(chan EphemeralRequest, 4), make(chan EphemeralRequest, 4)
	triageRelease := make(chan struct{}, 4)
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(triageRelease) }) })
	wiring := env.h.runner.supervisorWiring()
	var alertCalls atomic.Int32
	wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		if req.Attribution.Role == "supervisor-stage1" {
			triageEntered <- req
			select {
			case <-triageRelease:
				return supTriageWatch, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		alertCalls.Add(1)
		alertEntered <- req
		<-ctx.Done()
		return "", ctx.Err()
	})
	env.h.runner.SetSupervisor(wiring)
	at := start.Add(11 * time.Minute)
	supervisorSetNow(env, at)
	batch := env.h.runner.superviseTick(at)
	var watched []string
	for range 3 {
		req := supervisorReceive(t, triageEntered)
		watched = append(watched, req.Attribution.Session)
		triageRelease <- struct{}{}
	}
	supervisorReceive(t, triageEntered)
	supervisorReceive(t, alertEntered)
	for _, id := range watched {
		if s := env.sup(id); !s.inFlight || !s.watch {
			t.Fatalf("handoff not retained: %s %+v", id, s)
		}
	}
	closed := make(chan struct{})
	go func() { env.h.runner.Close(); close(closed) }()
	wstestutil.WaitSignal(t, "runner close joined queued and active checks", closed)
	supervisorWaitBatch(t, batch)
	if alertCalls.Load() != 1 {
		t.Fatalf("queued Stage 2 ran on quit: calls=%d", alertCalls.Load())
	}
	for _, worker := range workers {
		if s := env.sup(worker.ID); s.inFlight || s.watch {
			t.Fatalf("leaked state: %s %+v", worker.ID, s)
		}
	}
}

func TestSupervisorActiveStageOneCancellation(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	worker, _, start := env.worker(t, extLead, "cancel-triage")
	entered := make(chan EphemeralRequest, 1)
	wiring := env.h.runner.supervisorWiring()
	wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		entered <- req
		<-ctx.Done()
		return "", ctx.Err()
	})
	env.h.runner.SetSupervisor(wiring)
	at := start.Add(11 * time.Minute)
	supervisorSetNow(env, at)
	batch := env.h.runner.superviseTick(at)
	supervisorReceive(t, entered)
	c := env.h.runner.conv(worker.ID)
	closed := make(chan struct{})
	go func() { env.h.runner.Close(); close(closed) }()
	wstestutil.WaitSignal(t, "runner close cancels active triage", closed)
	supervisorWaitBatch(t, batch)
	c.mu.Lock()
	state := c.sup
	c.mu.Unlock()
	if state.inFlight || state.watch || state.retryBackoff != supervisorRetryBackoff {
		t.Fatalf("state=%+v", state)
	}
}

// Both clock deadlines are installed while the first same-slot check owns
// the queue. A fresh clock at dequeue admits exactly one of the followers.
func TestSupervisorRefreshesGateAfterSlotWait(t *testing.T) {
	for _, deadline := range []string{"cooldown", "checkDue"} {
		t.Run(deadline, func(t *testing.T) {
			env := newSupervisorEnv(t, supEnabled, nil)
			var workers []State
			var start time.Time
			for range 2 {
				var worker State
				worker, _, start = env.worker(t, extLead, "fresh-gate")
				workers = append(workers, worker)
			}
			at := start.Add(11 * time.Minute)
			supervisorSetNow(env, at)
			entered, release := make(chan EphemeralRequest, 2), make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
			wiring := env.h.runner.supervisorWiring()
			var calls atomic.Int32
			wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
				if calls.Add(1) == 1 {
					entered <- req
					select {
					case <-release:
					case <-ctx.Done():
						return "", ctx.Err()
					}
				}
				return supTriageOK, nil
			})
			env.h.runner.SetSupervisor(wiring)
			batch := env.h.runner.superviseTick(at)
			first := supervisorReceive(t, entered)
			var follower *conv
			for _, worker := range workers {
				if worker.ID != first.Attribution.Session {
					follower = env.h.runner.conv(worker.ID)
				}
			}
			follower.mu.Lock()
			follower.sup.turn = follower.rec.TurnStartedAt
			if deadline == "cooldown" {
				follower.sup.cooldownUntil = at.Add(time.Minute)
			} else {
				follower.sup.lastCheck = at
			}
			follower.mu.Unlock()
			fresh := at.Add(supervisorCheckSpacing + time.Minute)
			supervisorSetNow(env, fresh)
			releaseOnce.Do(func() { close(release) })
			supervisorWaitBatch(t, batch)
			follower.mu.Lock()
			state := follower.sup
			follower.mu.Unlock()
			if calls.Load() != 2 || !state.lastCheck.Equal(fresh) || state.inFlight {
				t.Fatalf("stale admission: calls=%d state=%+v fresh=%v", calls.Load(), state, fresh)
			}
		})
	}
}

func TestSupervisorRefreshesGateAfterSemaphoreWait(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	var workers []State
	var start time.Time
	for range 6 {
		var worker State
		worker, _, start = env.worker(t, extLead, "sem-clock")
		workers = append(workers, worker)
	}
	supervisorDistinctSlots(t, env, workers)
	at := start.Add(11 * time.Minute)
	supervisorSetNow(env, at)
	entered, release := make(chan EphemeralRequest, 6), make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	wiring := env.h.runner.supervisorWiring()
	wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		entered <- req
		select {
		case <-release:
			return supTriageOK, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	env.h.runner.SetSupervisor(wiring)
	batch := env.h.runner.superviseTick(at)
	started := make(map[string]bool)
	for range supervisorMaxConcurrency {
		started[supervisorReceive(t, entered).Attribution.Session] = true
	}
	var waiting []*conv
	for _, worker := range workers {
		if started[worker.ID] {
			continue
		}
		c := env.h.runner.conv(worker.ID)
		c.mu.Lock()
		c.sup.turn = c.rec.TurnStartedAt
		c.sup.cooldownUntil = at.Add(time.Minute)
		c.mu.Unlock()
		waiting = append(waiting, c)
	}
	fresh := at.Add(2 * time.Minute)
	supervisorSetNow(env, fresh)
	releaseOnce.Do(func() { close(release) })
	supervisorWaitBatch(t, batch)
	for _, c := range waiting {
		c.mu.Lock()
		state := c.sup
		c.mu.Unlock()
		if !state.lastCheck.Equal(fresh) || state.inFlight {
			t.Fatalf("semaphore used stale clock: %+v", state)
		}
	}
}

func TestSupervisorStageLoadAndTargetErrorsBackOff(t *testing.T) {
	for _, failure := range []string{"stages", "target"} {
		t.Run(failure, func(t *testing.T) {
			env := newSupervisorEnv(t, supEnabled, nil)
			worker, _, start := env.worker(t, extLead, failure)
			wiring := env.h.runner.supervisorWiring()
			var loads atomic.Int32
			stages, _ := testSupervisorStages()
			if failure == "target" {
				stages.Triage.Role = ""
			}
			wiring.Stages = func() (SupervisorStages, error) {
				loads.Add(1)
				if failure == "stages" {
					return SupervisorStages{}, errors.New("missing stages")
				}
				return stages, nil
			}
			env.h.runner.SetSupervisor(wiring)
			at := start.Add(11 * time.Minute)
			env.tick(t, at)
			if state := env.sup(worker.ID); state.inFlight || state.watch || !state.retryAfter.Equal(at.Add(supervisorRetryBackoff)) {
				t.Fatalf("failure state=%+v", state)
			}
			if len(env.pool.requests()) != 0 || loads.Load() != 1 {
				t.Fatal("failure reached pool or loaded twice")
			}
			env.tick(t, at.Add(time.Second))
			if loads.Load() != 1 {
				t.Fatal("stage load ran without a due enabled candidate")
			}
		})
	}
}

func TestSupervisorConcurrentWatchEscalationsShareStageTwoSlot(t *testing.T) {
	env := newSupervisorEnv(t, supEnabled, nil)
	var start time.Time
	for i := range 3 {
		root := t.TempDir()
		for range 2 {
			worker, _, began := env.worker(t, extLead, "cross-slot-watch")
			start = began
			c := env.h.runner.conv(worker.ID)
			c.do(func() { c.mu.Lock(); c.rec.Root = root; c.mu.Unlock() })
			cfg := env.h.runner.supervisorConfig(c.record())
			if _, err := wsconfig.SetAgentsTierForHarness(cfg, "small", "", fmt.Sprintf("triage-%d", i), BackendClaude, "high"); err != nil {
				t.Fatal(err)
			}
		}
	}
	triageEntered, followerEntered, alertEntered := make(chan EphemeralRequest, 3), make(chan EphemeralRequest, 3), make(chan EphemeralRequest, 3)
	triageRelease, followerRelease, alertRelease := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var triageOnce, followerOnce, alertOnce sync.Once
	t.Cleanup(func() {
		triageOnce.Do(func() { close(triageRelease) })
		followerOnce.Do(func() { close(followerRelease) })
		alertOnce.Do(func() { close(alertRelease) })
	})
	var active, maxActive, targetResolutions atomic.Int32
	roles := env.h.runner.opts.TierRoles
	env.h.runner.opts.TierRoles = func() ([]wsconfig.TierRole, error) { targetResolutions.Add(1); return roles() }
	var mu sync.Mutex
	seen := make(map[ephemeralSlotKey]bool)
	wiring := env.h.runner.supervisorWiring()
	wiring.Pool = supervisorFuncPool(func(ctx context.Context, req EphemeralRequest) (string, error) {
		if req.Attribution.Role == "supervisor-stage1" {
			mu.Lock()
			key := slotKeyFor(req.Acquire)
			first := !seen[key]
			seen[key] = true
			mu.Unlock()
			if first {
				triageEntered <- req
				select {
				case <-triageRelease:
					return supTriageWatch, nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			followerEntered <- req
			select {
			case <-followerRelease:
				return supTriageOK, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		n := active.Add(1)
		for old := maxActive.Load(); n > old && !maxActive.CompareAndSwap(old, n); old = maxActive.Load() {
		}
		defer active.Add(-1)
		alertEntered <- req
		select {
		case <-alertRelease:
			return supAlertOK, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	env.h.runner.SetSupervisor(wiring)
	at := start.Add(11 * time.Minute)
	supervisorSetNow(env, at)
	batch := env.h.runner.superviseTick(at)
	keys := make(map[ephemeralSlotKey]bool)
	for range 3 {
		keys[slotKeyFor(supervisorReceive(t, triageEntered).Acquire)] = true
	}
	if len(keys) != 3 {
		t.Fatalf("Stage 1 keys=%v", keys)
	}
	triageOnce.Do(func() { close(triageRelease) })
	first := supervisorReceive(t, alertEntered)
	// Each same-slot follower can enter only after its predecessor enqueued
	// Stage 2. All three entries prove both pending Stage 2 jobs are queued,
	// while the first Stage 2 and three followers fill the shared semaphore.
	for range 3 {
		supervisorReceive(t, followerEntered)
	}
	if active.Load() != 1 {
		t.Fatalf("concurrent Stage 2 calls=%d", active.Load())
	}
	alertOnce.Do(func() { close(alertRelease) })
	followerOnce.Do(func() { close(followerRelease) })
	supervisorWaitBatch(t, batch)
	key := slotKeyFor(first.Acquire)
	for range 2 {
		if req := supervisorReceive(t, alertEntered); slotKeyFor(req.Acquire) != key {
			t.Fatalf("Stage 2 key changed: %+v", req.Acquire)
		}
	}
	if maxActive.Load() != 1 || targetResolutions.Load() != 9 {
		t.Fatalf("Stage 2 max=%d target resolutions=%d", maxActive.Load(), targetResolutions.Load())
	}
}

func TestSupervisorStageTwoTargetFailureAndQuitAtHandoff(t *testing.T) {
	for _, quit := range []bool{false, true} {
		t.Run(fmt.Sprintf("quit=%v", quit), func(t *testing.T) {
			env := newSupervisorEnv(t, supEnabled, nil)
			worker, _, start := env.worker(t, extLead, "handoff")
			wiring := env.h.runner.supervisorWiring()
			stages, _ := testSupervisorStages()
			if !quit {
				stages.Alert.Role = ""
			}
			wiring.Stages = func() (SupervisorStages, error) { return stages, nil }
			wiring.Pool = supervisorFuncPool(func(_ context.Context, req EphemeralRequest) (string, error) {
				if req.Attribution.Role != "supervisor-stage1" {
					t.Error("unexpected Stage 2 execution")
				}
				if quit {
					// Close asynchronously so the active check can unwind; observing
					// quit places cancellation exactly at the WATCH hand-off.
					go env.h.runner.Close()
					<-env.h.runner.quit
				}
				return supTriageWatch, nil
			})
			env.h.runner.SetSupervisor(wiring)
			c := env.h.runner.conv(worker.ID)
			at := start.Add(11 * time.Minute)
			supervisorSetNow(env, at)
			supervisorWaitBatch(t, env.h.runner.superviseTick(at))
			c.mu.Lock()
			state := c.sup
			c.mu.Unlock()
			if state.inFlight || state.watch || !state.retryAfter.IsZero() || !state.lastCheck.Equal(at) {
				t.Fatalf("handoff failure state=%+v", state)
			}
			if quit {
				env.h.runner.Close()
			}
		})
	}
}
