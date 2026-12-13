package wslockview

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/kang-sw/devenv/internal/wslock"
)

// Summary is the cached local lane counts plus the number of own remote attempts.
type Summary struct {
	Revision                   uint64
	Held, Live, Queued, Remote int
}

// Watch atomically reads memory and subscribes to the next revision. Closing the
// projector wakes current subscribers once; subsequent calls return a nil channel.
func (p *Projector) Watch() (Summary, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, k, q := p.counts()
	s := Summary{Revision: p.state.Revision, Held: n, Live: k, Queued: q}
	for _, g := range p.state.Remote {
		s.Remote += len(g.Attempts)
	}
	return s, p.changed
}

// CachedState returns a deep copy of the last projection without refreshing.
// A closed projector retains its last state and refresh error, or ErrClosed.
func (p *Projector) CachedState() (State, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	err := p.lastErr
	if p.closed && err == nil {
		err = os.ErrClosed
	}
	return clone(p.state), err
}

// CachedStatus answers from the last successful snapshot without touching files.
func (p *Projector) CachedStatus(lane, domain string) (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cachedStatus(lane, domain)
}

// CachedEnqueuedAt is the queue-entry clock details() would report, read from
// memory alone: the wake payload's, else the hosted launch's. Zero if unseen.
func (p *Projector) CachedEnqueuedAt(domain string) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if at := p.wakes[domain].Details.EnqueuedAt; at != 0 {
		return at
	}
	return p.own[domain].StartedAt
}

// ErrUnknownAttempt means that the selected local lane/domain is not observed.
var ErrUnknownAttempt = errors.New("unknown lock attempt")

// Fence ends only the explicitly selected local domain, then refreshes the view.
// It discovers unseen peers first, just as Lock.Fence does.
func (p *Projector) Fence(ctx context.Context, lane, domain string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	name, err := wslock.NormalizeLane(lane)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrUnknownAttempt, lane)
	}
	p.lastErr = p.refresh()
	if p.lastErr != nil {
		return p.lastErr
	}
	found := false
	for _, l := range p.state.Lanes {
		if l.Name != name {
			continue
		}
		for _, a := range append(append([]Attempt{}, l.Holders...), l.Waiters...) {
			if a.Domain == domain {
				found = true
				break
			}
		}
	}
	if !found {
		return fmt.Errorf("%w: %s/%s", ErrUnknownAttempt, name, domain)
	}
	err = p.lanes[name].Fence(ctx, domain)
	p.lastErr = p.refresh()
	return errors.Join(err, p.lastErr)
}

type attemptPhase struct{ domain, phase string }

// Seen-at is attached only after a full successful snapshot. Reusing the prior
// phase's timestamp keeps clock advancement alone from changing the revision.
func (p *Projector) observePhases(next *State) {
	seen := make(map[attemptPhase]int64)
	observe := func(attempts []Attempt) {
		for i := range attempts {
			a := &attempts[i]
			key := attemptPhase{a.Domain, a.Phase}
			at, ok := p.seenAt[key]
			if !ok {
				at = p.now().UnixMilli()
			}
			a.SeenAt = at
			seen[key] = at
		}
	}
	for i := range next.Lanes {
		observe(next.Lanes[i].Holders)
		observe(next.Lanes[i].Waiters)
	}
	for i := range next.Remote {
		for j := range next.Remote[i].Attempts {
			a := &next.Remote[i].Attempts[j]
			key := attemptPhase{a.Domain, a.State}
			at, ok := p.seenAt[key]
			if !ok {
				at = p.now().UnixMilli()
			}
			a.SeenAt = at
			seen[key] = at
		}
	}
	p.seenAt = seen
}
