package wsdashboard

import (
	"fmt"
	"runtime"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// initialActive uses raw parked liveness, never the owned heartbeat overlay.
func (x *Index) initialActive(reg Registration) bool {
	reg = x.withClosedAt(reg)
	if reg.EndedAt != "" {
		return false
	}
	owned := x.opts.OwnedLive != nil && x.opts.OwnedLive(reg.ReplyID)
	parked := x.opts.OwnedParked != nil && x.opts.OwnedParked(reg.ReplyID)
	return owned && !parked || reg.Live(x.opts.Now())
}

// deferListed runs under the row lane. The listing establishes membership and
// identity; only full store evidence is postponed. Listener sequences fence a
// registration changed since that listing started.
func (x *Index) deferListed(reg Registration, stamp wsstate.DirStamp, sweep *RefreshSweep, phase wsstate.StartupPhase) bool {
	id := reg.ReplyID
	seq := sweep.sequences.sequence(id)
	if x.registrationSequence(id) != seq {
		return false
	}
	if x.opts.ReconcileRegistration != nil {
		reg = x.opts.ReconcileRegistration(reg)
	}
	if x.registrationSequence(id) != seq || x.initialActive(reg) {
		return false
	}
	if x.projectRemoved(reg.Project) {
		changed := x.applyReadStamped(id, nil, true, AllLiveStores, nil, wsstate.DirStamp{}, seq)
		if changed && x.opts.OnChange != nil {
			x.opts.OnChange(id)
		}
		return true
	}
	// Historical hosted leads have no resident conversation from which to read
	// visibility. Resolve only this admission/presentation sidecar before ready.
	hidden := false
	if reg.Hosted {
		phase.Count("hidden_reads", 1)
		var err error
		hidden, err = ReadSessionHidden(x.opts.Dir, id)
		if err != nil {
			hidden = true
			fmt.Fprintf(x.opts.Log, "dashboard: read visibility %s: %v\n", id, err)
		}
	}
	label := ""
	if x.opts.LabelLookup != nil {
		label = x.opts.LabelLookup(id)
	}
	now := x.opts.Now()
	var nowStamp string
	eff, ownedLive := x.effectiveWithStamp(reg, now, &nowStamp)
	live := ownedLive && rfc3339Year(now) || eff.Live(now)
	next := Session{Registration: eff, Live: live, Hidden: hidden, Label: label, Lifecycle: deriveSessionLifecycleWithLive(eff, hidden, live), Rev: 1}
	x.mu.Lock()
	if x.registrationSequenceLocked(id) != seq {
		x.mu.Unlock()
		return false
	}
	old := x.sessions[id]
	if old != nil {
		next.Rev = old.session.Rev + 1
	}
	x.putEntryLocked(id, &indexEntry{raw: reg.clone(), session: next, retry: true, pendingHydration: true, observedStamp: stamp, persistPending: true})
	delete(x.readErrors, id)
	if state, ok := x.registrations[id]; ok {
		state.removed, state.changed = nil, false
		x.registrations[id] = state
	}
	x.mu.Unlock()
	x.persistIndex(id, true, wsstate.DirStamp{}, seq)
	sweep.deferred = append(sweep.deferred, id)
	phase.Count("deferred", 1)
	if x.opts.OnChange != nil {
		x.opts.OnChange(id)
	}
	return true
}

// startHydration admits a single finite worker to the same join barrier as
// asynchronous rereads. Close cancels the remaining queue, then joins its row.
func (x *Index) startHydration(ids []string) {
	if len(ids) == 0 {
		return
	}
	x.lanesMu.Lock()
	defer x.lanesMu.Unlock()
	if x.closing || x.closed || x.hydrationActive {
		return
	}
	x.hydrationActive = true
	x.inflight++
	go func() {
		defer func() {
			x.lanesMu.Lock()
			x.hydrationActive = false
			x.hydrationPriority = nil
			select {
			case <-x.hydrationWake:
			default:
			}
			x.inflight--
			x.idle.Broadcast()
			x.lanesMu.Unlock()
		}()
		now := x.hydrationNow
		if now == nil {
			now = time.Now
		}
		var gap time.Duration
		var sweep *RefreshSweep
		var sweepStarted time.Time
		var sweepRows int
		for len(ids) > 0 {
			// Priority/explicit reads may already have completed queued rows.
			for len(ids) > 0 && !x.hydrationPending(ids[0]) {
				ids[0] = ""
				ids = ids[1:]
			}
			if len(ids) == 0 || !x.waitHydrationGap(gap) {
				return
			}
			id := ids[0]
			x.lanesMu.Lock()
			// Consume the coalesced wake with its priority snapshot. A promotion
			// after this lock is released supplies a fresh wake for the next gap.
			select {
			case <-x.hydrationWake:
			default:
			}
			for priority := range x.hydrationPriority {
				id = priority
				delete(x.hydrationPriority, priority)
				break
			}
			x.lanesMu.Unlock()
			if id == ids[0] {
				ids[0] = ""
				ids = ids[1:]
			}
			if x.hydrationStep != nil && !x.hydrationStep(id, x.flushC) {
				return
			}
			started := now()
			// Bound memoization by rows and elapsed time; independent drains
			// always start fresh, and long paced drains periodically revalidate.
			if sweep == nil || sweepRows >= 64 || started.Sub(sweepStarted) >= 30*time.Second {
				sweep, sweepStarted, sweepRows = &RefreshSweep{}, started, 0
			}
			x.hydratePendingWithSweep(id, sweep)
			sweepRows++
			if x.hydrationPaced {
				gap = hydrationGap(now().Sub(started))
			}
			runtime.Gosched()
		}
	}()
}

// Spend about one quarter of a cold drain on reads and their completion hooks.
// The floor limits very cheap rows; the cap bounds a slow row's trailing pause.
func hydrationGap(elapsed time.Duration) time.Duration {
	if elapsed >= time.Second/3 {
		return time.Second
	}
	return max(10*time.Millisecond, 3*elapsed)
}

func (x *Index) waitHydrationGap(gap time.Duration) bool {
	select {
	case <-x.flushC:
		return false
	case <-x.hydrationStop:
		return false
	default:
	}
	if gap <= 0 {
		return true
	}
	x.lanesMu.Lock()
	priority := len(x.hydrationPriority) != 0
	x.lanesMu.Unlock()
	if priority {
		return true
	}
	var tick <-chan time.Time
	var stop func()
	if x.hydrationTimer != nil {
		tick, stop = x.hydrationTimer(gap)
	} else {
		timer := time.NewTimer(gap)
		tick, stop = timer.C, func() { timer.Stop() }
	}
	defer stop()
	select {
	case <-x.flushC:
		return false
	case <-x.hydrationStop:
		return false
	case <-x.hydrationWake:
		return true
	case <-tick:
		return true
	}
}

// prioritizeHydration promotes a lookup without adding disk reads or another
// worker to hot internal paths. Repeated lookups coalesce by reply-id.
func (x *Index) prioritizeHydration(id string) {
	// Discovery hooks inspect every row before readiness. They are not demand
	// and must not exempt the entire cold population from background pacing.
	if !x.loaded.Load() {
		return
	}
	x.lanesMu.Lock()
	defer x.lanesMu.Unlock()
	if x.closing || x.closed || !x.hydrationActive {
		return
	}
	if x.hydrationPriority == nil {
		x.hydrationPriority = map[string]bool{}
	}
	x.hydrationPriority[id] = true
	select {
	case x.hydrationWake <- struct{}{}:
	default:
	}
}

// hydratePending is synchronous only at explicit detail access, or on the
// hydration worker. Another path may have completed the read while we waited
// for the row lane; never repeat it in that case.
func (x *Index) hydratePending(id string) error {
	return x.hydratePendingWithSweep(id, nil)
}

func (x *Index) hydratePendingWithSweep(id string, sweep *RefreshSweep) error {
	return x.withPendingLane(id, func() error {
		if x.hydrationPending(id) {
			x.readLaneLocked(id, true, AllLiveStores, sweep)
		}
		if x.hydrationPending(id) {
			return fmt.Errorf("session %s hydration pending retry", id)
		}
		return x.readError(id)
	})
}

// The callback must recheck pending state after joining any earlier read.
func (x *Index) withPendingLane(id string, read func() error) error {
	if !x.hydrationPending(id) {
		return nil
	}
	x.lanesMu.Lock()
	l := x.hold(id)
	x.lanesMu.Unlock()
	defer func() { x.lanesMu.Lock(); x.unhold(id, l); x.lanesMu.Unlock() }()
	l.mu.Lock()
	defer l.mu.Unlock()
	return read()
}

func (x *Index) hydrationPending(id string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.sessions[id] != nil && x.sessions[id].pendingHydration
}
