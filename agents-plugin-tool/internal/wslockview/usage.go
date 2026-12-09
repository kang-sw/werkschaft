package wslockview

import "github.com/kang-sw/devenv/internal/wslock"

// Usage samples cached local lane observers without refreshing the view,
// enumerating lane directories, or taking a Snapshot. Concurrent refresh/Close
// may remove peers; wslock.ReadUsage protects their domain handle lifetimes.
func (p *Projector) Usage() []wslock.UsageReading {
	p.mu.Lock()
	var locks []*wslock.Lock
	if !p.closed {
		for _, observer := range p.lanes {
			if l, ok := observer.(*wslock.Lock); ok {
				locks = append(locks, l)
			}
		}
	}
	p.mu.Unlock()
	return wslock.ReadUsage(locks)
}
