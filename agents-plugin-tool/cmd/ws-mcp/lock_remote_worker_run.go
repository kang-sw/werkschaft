package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type remoteRun struct {
	lockRoot, queueID         string
	declaredLanes             map[string]wslock.DeclaredLane
	ctx                       context.Context
	c                         *wslockremote.Conn
	start                     wslockremote.Control
	work                      string
	effectiveSyncMode         string
	claimWorkspace            func() error
	beforeGate                func()
	cancel                    context.CancelFunc
	mu                        sync.Mutex
	phase                     string
	transferCtx               context.Context
	transferErr               error
	protocolErr               error
	postFetch                 remotePostFetchState
	prepare                   func() error
	preSyncCheck              func() error
	postSyncCheck             func() error
	guardReason, guardProcess string
	active                    sync.WaitGroup
	routerDone                chan struct{}
	run, finish               chan struct{}
	stop                      chan struct{}
	stopOnce                  sync.Once
	outcome                   string
	events                    chan struct{}
	baseCapacity              int
	tier                      string
	capacity                  int
	slot                      int
	slots                     []int
	exclusive                 bool
	priority                  string
	jobBreakaway              bool
	lane, requestedLane       string
	laneFallback              bool
}

func newRemoteRun(ctx context.Context, c *wslockremote.Conn, s wslockremote.Control, work string, cancel context.CancelFunc, lockRoot string) *remoteRun {
	r := &remoteRun{lockRoot: lockRoot, ctx: ctx, c: c, start: s, work: work, cancel: cancel, phase: "queued", transferCtx: ctx, routerDone: make(chan struct{}),
		stop: make(chan struct{}), run: make(chan struct{}, 1), finish: make(chan struct{}, 1), events: make(chan struct{}, 1)}
	go r.route()
	return r
}

func (r *remoteRun) setWork(work string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.work = work
}

func (r *remoteRun) workDir() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.work
}

func remoteReset(c *wslockremote.Conn, req wslockremote.Control, reason string) {
	if req.Channel == wslockremote.ChanControl {
		remoteError(c, "protocol", errors.New("open uses control channel"))
		return
	}
	c.Channel(req.Channel).Reset(reason)
}

func (r *remoteRun) route() {
	defer close(r.routerDone)
	for {
		select {
		case <-r.ctx.Done():
			return
		case req, ok := <-r.c.Controls():
			if !ok {
				r.cancel()
				return
			}
			switch req.Type {
			case wslockremote.ControlCancel:
				r.stopOnce.Do(func() { close(r.stop) })
			case wslockremote.ControlOpen:
				r.mu.Lock()
				allowed := r.transferCtx.Err() == nil && req.Channel >= wslockremote.FirstDynamicChannel &&
					(r.phase == "syncing" && (req.Kind == "tar_push" || req.Kind == "rsync" || req.Kind == "rsync_prepare" || req.Kind == "sftp_push") ||
						r.phase == "fetching" && req.Kind == "tar_pull")
				if req.Kind == "rsync" && !wslockremote.RemoteHasRsync(runtime.GOOS, wslockremote.LookRsync) {
					allowed = false
				}
				if allowed {
					r.active.Add(1)
					if req.Kind == "tar_pull" && remotePostFetchEnabled(r.start) {
						r.beginPostFetchLocked(req)
					}
				}
				transferCtx, work := r.transferCtx, r.work
				r.mu.Unlock()
				if !allowed {
					remoteReset(r.c, req, "open outside transfer window")
					continue
				}
				go func() {
					defer r.active.Done()
					fetched, err := (wslockremote.Workspace{Root: work, RemoteLinkRoots: wslockremote.RemoteLinkRoots(r.start.RemoteLinks), Excludes: r.start.Excludes, SymlinkPolicy: r.start.SymlinkPolicy}).ServeOpenWithResult(transferCtx, r.c.Channel(req.Channel), req)
					if req.Kind == "tar_pull" && remotePostFetchEnabled(r.start) {
						r.recordPostFetch(req, fetched, err)
					}
					if err != nil && req.Kind != "tar_pull" {
						r.mu.Lock()
						if r.transferErr == nil {
							r.transferErr = err
						}
						r.mu.Unlock()
					}
				}()
			case wslockremote.ControlRun, wslockremote.ControlFinish:
				r.mu.Lock()
				if req.Type == wslockremote.ControlRun && (r.phase == "syncing" || r.phase == "stopping") {
					// Cancel can precede Run before the controller observes r.stop.
					// A late Run must neither admit nor turn a stop into a protocol error.
					select {
					case <-r.stop:
						r.mu.Unlock()
						continue
					case <-r.transferCtx.Done():
						r.mu.Unlock()
						continue
					default:
					}
				}
				valid := req.Type == wslockremote.ControlRun && r.phase == "syncing" || req.Type == wslockremote.ControlFinish && (r.phase == "fetching" || r.phase == "held")
				if valid {
					if req.Type == wslockremote.ControlFinish && r.phase == "fetching" {
						r.postFetch.acknowledged = req.FetchSucceeded
					}
					r.phase += "-draining"
				}
				r.mu.Unlock()
				if !valid {
					r.protocolFailure(fmt.Errorf("unexpected %s", req.Type))
					r.cancel()
					return
				}
				if req.Type == wslockremote.ControlRun {
					r.run <- struct{}{}
				} else {
					r.finish <- struct{}{}
				}
			default:
				r.protocolFailure(fmt.Errorf("unexpected control %q", req.Type))
				r.cancel()
				return
			}
		}
	}
}

// lanesLocked returns resolved pool identity, or the legacy start lane before
// resolution. Workspace layout continues to use start.Lane independently.
func (r *remoteRun) lanesLocked() (lane, requested string, fallback bool) {
	lane = r.lane
	if lane == "" {
		lane, _ = wslock.NormalizeLane(r.start.Lane)
	}
	return lane, r.requestedLane, r.laneFallback
}

func (r *remoteRun) stateControl(phase string, code any, outcome string) wslockremote.Control {
	r.mu.Lock()
	declared := wslock.CloneDeclaredLanes(r.declaredLanes)
	queueID := r.queueID
	work := r.work
	effectiveSyncMode := ""
	if phase == "syncing" {
		effectiveSyncMode = r.effectiveSyncMode
	}
	lane, requestedLane, laneFallback := r.lanesLocked()
	baseCapacity, tier := r.baseCapacity, r.tier
	capacity, slot, exclusive, priority, jobBreakaway := r.capacity, r.slot, r.exclusive, r.priority, r.jobBreakaway
	slots := append([]int(nil), r.slots...)
	guardReason, guardProcess := r.guardReason, r.guardProcess
	r.mu.Unlock()
	if !exclusive {
		exclusive = r.start.Exclusive
	}
	if priority == "" {
		priority = r.start.Priority
	}
	if !jobBreakaway {
		jobBreakaway = r.start.JobBreakaway
	}
	return wslockremote.Control{
		Lane: lane, RequestedLane: requestedLane, LaneFallback: laneFallback,
		QueueID: queueID, CapacityKnown: wslock.DeclaredCapacityKnown(declared),
		DeclaredLanes:     declared,
		Type:              wslockremote.ControlState,
		State:             phase,
		WorkDir:           work,
		EffectiveSyncMode: effectiveSyncMode,
		HoldLeaseID:       r.start.Domain,
		Code:              code,
		Outcome:           outcome,
		Capacity:          capacity, BaseCapacity: baseCapacity, Tier: tier,
		Slot:         slot,
		Slots:        slots,
		Exclusive:    exclusive,
		Priority:     priority,
		JobBreakaway: jobBreakaway,
		GuardReason:  guardReason, GuardProcess: guardProcess,
	}
}

func (r *remoteRun) exitControl(code int) wslockremote.Control {
	r.mu.Lock()
	queueID := r.queueID
	declared := r.declaredLanes
	lane, requestedLane, laneFallback := r.lanesLocked()
	baseCapacity, tier := r.baseCapacity, r.tier
	capacity, slot, exclusive, priority, jobBreakaway := r.capacity, r.slot, r.exclusive, r.priority, r.jobBreakaway
	slots := append([]int(nil), r.slots...)
	guardReason, guardProcess := r.guardReason, r.guardProcess
	r.mu.Unlock()
	if !exclusive {
		exclusive = r.start.Exclusive
	}
	if priority == "" {
		priority = r.start.Priority
	}
	if !jobBreakaway {
		jobBreakaway = r.start.JobBreakaway
	}
	return wslockremote.Control{
		Lane: lane, RequestedLane: requestedLane, LaneFallback: laneFallback,
		QueueID: queueID, CapacityKnown: wslock.DeclaredCapacityKnown(declared),
		Type:     wslockremote.ControlExit,
		Code:     code,
		Outcome:  r.outcome,
		Capacity: capacity, BaseCapacity: baseCapacity, Tier: tier,
		Slot:         slot,
		Slots:        slots,
		Exclusive:    exclusive,
		Priority:     priority,
		JobBreakaway: jobBreakaway,
		GuardReason:  guardReason, GuardProcess: guardProcess,
	}
}

func (r *remoteRun) window(ctx context.Context, phase string, code any, outcome string, done <-chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	r.phase = phase
	r.transferCtx = ctx
	r.mu.Unlock()
	if err := r.c.SendControl(r.stateControl(phase, code, outcome)); err != nil {
		r.cancel()
		r.mu.Lock()
		r.phase = "stopping"
		r.mu.Unlock()
		r.active.Wait()
		return err
	}
	select {
	case <-done:
	case <-ctx.Done():
		r.mu.Lock()
		r.phase = "stopping"
		r.mu.Unlock()
	}
	// The router sealed this phase before publishing done, so Add cannot race
	// Wait. Cancellation resets in-flight streams through ServeOpen's context.
	r.active.Wait()
	r.mu.Lock()
	err := r.transferErr
	if phase == "fetching" {
		r.postFetch.joined = true
	}
	r.mu.Unlock()
	if err != nil {
		return remoteWorkerError{"layout", err}
	}
	return ctx.Err()
}

func (r *remoteRun) hooks() lockControllerHooks {
	return lockControllerHooks{
		// Only the controller emits a trailer after output and fetch are joined.
		Result:      func(outcome string, _ int) { r.outcome = outcome },
		PayloadStop: r.stop,
		Event: func(e wslock.Event) {
			select {
			case r.events <- struct{}{}:
			default:
			}
		},
		Resolved: func(res wslock.LaneResolution) error {
			r.mu.Lock()
			r.lane, r.laneFallback = res.Lane, res.Fallback
			if res.Fallback {
				r.requestedLane = res.Requested
			}
			r.mu.Unlock()
			if err := wslockremote.CheckEffectiveHoldNesting(r.start.HoldEntries, res.Lane); err != nil {
				return err
			}
			if res.Fallback {
				return r.c.SendControl(r.stateControl("queued", nil, ""))
			}
			return nil
		},
		Configured: func(capacity, baseCapacity int, jobBreakaway bool, declared map[string]wslock.DeclaredLane) {
			r.mu.Lock()
			if capacity > 0 {
				r.capacity = capacity
				r.baseCapacity = baseCapacity
			}
			r.declaredLanes = wslock.CloneDeclaredLanes(declared)
			r.jobBreakaway = jobBreakaway
			r.mu.Unlock()
		},
		Acquired: func(lease *wslock.Lease) {
			if lease == nil {
				return
			}
			r.mu.Lock()
			r.capacity = lease.Capacity
			r.tier = lease.Tier
			r.slot = lease.Slot
			r.slots = append([]int(nil), lease.Slots...)
			r.exclusive = lease.Exclusive
			r.priority = lease.Priority
			r.mu.Unlock()
		},
		Waiting:       r.waiting,
		syncTransport: r.start.Transport,
		BeforeRun: func(ctx context.Context) error {
			r.c.BindSyncGuard(ctx)
			if r.preSyncCheck != nil {
				if err := r.preSyncCheck(); err != nil {
					return err
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.claimWorkspace != nil {
				if err := r.claimWorkspace(); err != nil {
					return err
				}
			}
			if err := r.window(ctx, "syncing", nil, "", r.run); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.postSyncCheck != nil {
				if err := r.postSyncCheck(); err != nil {
					return err
				}
			}
			if r.prepare != nil {
				if err := r.prepare(); err != nil {
					return remoteWorkerError{"payload", err}
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.beforeGate != nil {
				r.beforeGate()
			}
			r.mu.Lock()
			r.phase = "running"
			r.mu.Unlock()
			return r.c.SendControl(r.stateControl("running", nil, ""))
		},
		AfterFence: func(ctx context.Context, code int, outcome string) error {
			return r.window(ctx, "fetching", code, outcome, r.finish)
		},
	}
}

const remoteWaitingDrainTimeout = 3 * time.Second

func (r *remoteRun) waiting(parent context.Context, l *wslock.Lock, clock wslockremote.Clock) func() error {
	// The existing lock open has created the root. Resolve identity once, before
	// publication; state and queue wake paths subsequently use only memory.
	queueID := wslock.QueueID(r.lockRoot)
	r.mu.Lock()
	r.queueID = queueID
	r.mu.Unlock()
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var last []byte
		for {
			select {
			case <-ctx.Done():
				return
			case <-r.events:
			}
			snap, err := l.Snapshot(ctx)
			if err != nil {
				if ctx.Err() == nil {
					remoteError(r.c, remoteLockCode(err), err)
					r.cancel()
				}
				return
			}
			position := 0
			for _, a := range snap.Attempts {
				if a.ID == r.start.Domain && a.Phase == "waiting" {
					position = a.Position
				}
			}
			if position == 0 {
				continue
			}
			r.mu.Lock()
			lane, requestedLane, laneFallback := r.lanesLocked()
			r.mu.Unlock()
			raw, err := json.Marshal(map[string]wslock.Snapshot{lane: snap})
			if err != nil {
				return
			}
			if bytes.Equal(last, raw) {
				continue
			}
			last = raw
			r.mu.Lock()
			capacity, baseCapacity := max(r.capacity, snap.Capacity), r.baseCapacity
			declared := wslock.CloneDeclaredLanes(r.declaredLanes)
			queueID := r.queueID
			jobBreakaway := r.jobBreakaway || r.start.JobBreakaway
			r.mu.Unlock()
			if err := r.c.SendControl(wslockremote.Control{QueueID: queueID, CapacityKnown: wslock.DeclaredCapacityKnown(declared), Lane: lane, RequestedLane: requestedLane, LaneFallback: laneFallback, DeclaredLanes: declared, Type: wslockremote.ControlState, State: "queued", Position: position, Capacity: capacity, BaseCapacity: baseCapacity, Exclusive: r.start.Exclusive, Priority: r.start.Priority, JobBreakaway: jobBreakaway, Lanes: raw}); err != nil {
				return
			}
		}
	}()
	return func() error {
		// Queue time is unlimited. Only a writer still draining after Acquire
		// returns can exhaust this budget, even if inbound pings continue.
		stop()
		timer := wslockremote.NewTimer(clock, remoteWaitingDrainTimeout)
		defer timer.Stop()
		select {
		case <-done:
			return nil
		case <-timer.C():
		}
		// Closing the mux can itself cancel the parent. Preserve a caller
		// stop that won first, including one still pending in the router.
		var err error
		select {
		case <-done:
			return nil
		case <-parent.Done():
		case <-r.stop:
			r.cancel()
		default:
			err = fmt.Errorf("draining queued snapshot: %w", context.DeadlineExceeded)
		}
		_ = r.c.Close()
		<-done
		return err
	}
}

func (r *remoteRun) close() {
	r.cancel()
	<-r.routerDone
	r.active.Wait()
}

func (r *remoteRun) protocolFailure(err error) {
	r.mu.Lock()
	r.protocolErr = err
	r.mu.Unlock()
	remoteError(r.c, "protocol", err)
}
func (r *remoteRun) hasProtocolFailure() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.protocolErr != nil
}

func (r *remoteRun) setGuard(reason, process string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.guardReason, r.guardProcess = reason, process
}
func (r *remoteRun) guardTerminated() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.guardReason == wslock.GuardReasonTerminated
}
