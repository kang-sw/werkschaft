package wslockview

import "github.com/kang-sw/devenv/internal/wslock"

// TaskDomains returns membership evidence for every cached local attempt.
// Attempt matches HostedJobRow.LockDomain. Like Usage, it never refreshes the
// view, and it releases the projector lock before reading any domain.
func (p *Projector) TaskDomains() []wslock.TaskDomain {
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
	return wslock.TaskDomains(locks)
}
