package wslockview

import (
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/execjob"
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

// DomainEmptyProfile never uses local absence as proof for a remote host.
// Only a terminal worker ControlExit relayed by its controller acknowledges
// fence/release. Retained hosted rows pin durable proof across restart; absent
// proof in both sources stays unknown.
func (p *Projector) DomainEmptyProfile(profile, lane, domain string) (bool, error) {
	if profile == "" {
		return p.DomainEmpty(lane, domain)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if row, ok := p.durableCleanup[domain]; ok {
		if row.RemoteCleanupProven() && row.LockProfile == profile && row.LockLane == lane {
			return true, nil
		}
		// A retained hosted row owns its proof. An early acknowledgement in
		// the transient wake cache cannot bypass its pending terminal Put.
		return false, fmt.Errorf("remote profile %q cleanup is not durably recorded", profile)
	}
	if proof, ok := p.remoteCleanup[domain]; ok && proof.Profile == profile && proof.Lane == lane {
		return true, nil
	}
	return false, fmt.Errorf("remote profile %q cleanup has not been acknowledged", profile)
}

// SetRemoteCleanupProofs replaces authority from all retained remote hosted rows.
// Unproven rows suppress transient proof until their terminal write succeeds.
// No filesystem access or bounded wake-cache eviction participates in this proof.
func (p *Projector) SetRemoteCleanupProofs(rows []execjob.HostedJobRow) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.durableCleanup = make(map[string]execjob.HostedJobRow, len(rows))
	for _, row := range rows {
		if row.LockProfile != "" && row.LockDomain != "" {
			p.durableCleanup[row.LockDomain] = execjob.HostedJobRow{LockDomain: row.LockDomain, LockProfile: row.LockProfile, LockLane: row.LockLane, State: row.State, RemoteCleanupState: row.RemoteCleanupState}
		}
	}
}
