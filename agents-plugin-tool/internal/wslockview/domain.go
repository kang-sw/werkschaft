package wslockview

import (
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wslock"
)

// DomainEmpty snapshots a lane and proves a recorded domain empty without
// fencing it. Absence is empty; unreadable identities and failed OS proofs
// remain errors. A live supervisor is never killed by this read-only probe.
func (p *Projector) DomainEmpty(lane, domain string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastErr = p.refresh()
	if p.lastErr != nil {
		return false, p.lastErr
	}
	lane, err := wslock.NormalizeLane(lane)
	if err != nil {
		return false, err
	}
	for _, l := range p.state.Lanes {
		if l.Name != lane {
			continue
		}
		for _, a := range append(append([]Attempt{}, l.Holders...), l.Waiters...) {
			if a.Domain != domain {
				continue
			}
			if a.Identity.PID <= 0 || a.Identity.Domain != domain {
				return false, fmt.Errorf("wslock: domain %s identity is unknown", domain)
			}
			d, err := wslock.OpenDomain(a.Identity)
			if err != nil {
				return false, err
			}
			empty, err := d.Empty()
			return empty, errors.Join(err, d.Close())
		}
	}
	return true, nil
}
