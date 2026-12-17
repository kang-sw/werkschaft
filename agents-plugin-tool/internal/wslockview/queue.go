package wslockview

import (
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

var _ execjob.LockQueueSource = (*Projector)(nil)

// The controller alone resolves fallback. A matching domain in another pool
// (even the default pool) cannot establish that the requested lane fell back.
func (w WakeMeta) matchesLane(profile, requested string) bool {
	if w.Profile != profile {
		return false
	}
	if w.Lane == requested {
		return true
	}
	if !w.LaneFallback || w.Lane != wslock.DefaultLane || w.RequestedLane == "" {
		return false
	}
	lane, err := wslock.NormalizeLane(w.RequestedLane)
	return err == nil && lane == requested
}

// A tracked row can survive a conflicting wake or reappear as a peer in
// another controller's snapshot. Neither changes its queue identity.
func (p *Projector) queueMember(profile, lane, domain string) bool {
	w, woke := p.wakes[domain]
	if woke && (w.Profile != profile || w.Lane != lane || TerminalWake(w.Event)) {
		return false
	}
	meta, own := p.own[domain]
	return !own || meta.Profile == profile && (meta.Lane == lane || woke && w.matchesLane(profile, meta.Lane))
}

// A wake can get ahead of a snapshot, including when the refresh failed.
// The controller PID alone is present even while waiting.
func (w WakeMeta) admittedOrTerminal() string {
	switch w.Event {
	case "canceled":
		return "stopped"
	case "released", "release":
		return "done"
	case "syncing", "running", "fetching":
		return w.Event
	case "acquired", "held":
		return "running"
	}
	if w.StartedAt > 0 || w.Slot > 0 || len(w.Slots) > 0 || w.Tier != "" {
		return "running"
	}
	return ""
}

// CachedLockQueue reads only the current projection. Keep the lane, clock,
// ordering and proof under one lock so they describe the same attempt.
func (p *Projector) CachedLockQueue(profile, lane, domain string) (out execjob.LockQueueObservation) {
	p.mu.Lock()
	defer p.mu.Unlock()

	lane, err := wslock.NormalizeLane(lane)
	if err != nil || domain == "" {
		return out
	}
	meta, tracked := p.own[domain]
	if tracked && (meta.Profile != profile || meta.Lane != lane) {
		return out
	}
	out.EnqueuedAt = meta.StartedAt
	if w, ok := p.wakes[domain]; ok {
		if !w.matchesLane(profile, lane) {
			return out
		}
		lane = w.Lane
		if w.EnqueuedAt > 0 {
			out.EnqueuedAt = w.EnqueuedAt
		}
		out.State = w.admittedOrTerminal()
		if TerminalWake(w.Event) {
			return out
		}
	}
	if p.closed || p.lastErr != nil {
		return out
	}

	var q queueTally
	if profile == "" {
		for i := range p.state.Lanes {
			l := &p.state.Lanes[i]
			if l.Name != lane {
				continue
			}
			for j := range l.Holders {
				a := &l.Holders[j]
				if a.Profile == "" && a.Liveness != wslock.Dead && p.queueMember(profile, lane, a.Domain) {
					q.add(domain, a.Domain, "running", a.Exclusive, 0, 0)
				}
			}
			for j := range l.Waiters {
				a := &l.Waiters[j]
				if a.Profile == "" && a.Liveness != wslock.Dead && p.queueMember(profile, lane, a.Domain) {
					// Local order is authoritative even without a display position.
					q.add(domain, a.Domain, "queued", a.Exclusive, a.Position, j+1)
				}
			}
			break
		}
	} else {
		for _, g := range p.state.Remote {
			if g.Profile != profile {
				continue
			}
			for i := range g.Attempts {
				a := &g.Attempts[i]
				if a.Lane != lane || a.Liveness == wslock.Dead || !p.queueMember(profile, lane, a.Domain) {
					continue
				}
				// A tracked peer is visible even before its first wake. Only
				// self needs proof to turn a display default into a waiter.
				if a.Domain == domain && a.State == "queued" && !a.observedWaiting {
					if out.State == "" {
						out.State = "queued"
					}
					continue
				}
				q.add(domain, a.Domain, a.State, a.Exclusive, a.Position, a.Position)
			}
			break
		}
	}
	if q.state != "" && (q.state != "queued" || out.State == "") {
		out.State, out.Position = q.state, q.position
	}
	_, fenced := p.fenced[domain]
	out.ObservedWaiting = q.state == "queued" && out.State == "queued" && !fenced
	out.Counts = q.counts()
	return out
}

// Keep one entry per visible job. Holders precede local waiters, so a
// duplicate waiting record cannot put an admitted domain back in the queue.
type queueTally struct {
	state           string
	position, order int
	seen            map[string]bool
	active, queued  int
	exclusives      []int
}

func (q *queueTally) add(self, domain, state string, exclusive bool, position, order int) {
	if domain == "" || q.seen[domain] {
		return
	}
	if q.seen == nil {
		q.seen = make(map[string]bool)
	}
	q.seen[domain] = true
	if domain == self {
		q.state, q.position, q.order = state, position, order
		return
	}
	switch state {
	case "syncing", "running", "fetching":
		if !exclusive {
			q.active++
		}
	case "queued":
		if exclusive {
			q.exclusives = append(q.exclusives, order)
		} else {
			q.queued++
		}
	}
}

func (q *queueTally) counts() (c execjob.LockQueueCounts) {
	if len(q.seen) == 0 {
		return c
	}
	active, queued := q.active, q.queued
	c.NonExclusiveActive, c.NonExclusiveQueued = &active, &queued
	if q.state != "queued" || q.order <= 0 {
		return c
	}
	ahead := 0
	for _, order := range q.exclusives {
		if order <= 0 || order == q.order {
			return c
		}
		if order < q.order {
			ahead++
		}
	}
	c.ExclusiveAhead = &ahead
	return c
}
