package wslockview

import (
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

// HostFreshness is the inclusive lifetime of a full queue snapshot.
const HostFreshness = 15 * time.Second

type hostObservation struct {
	at               time.Time
	running, waiting int
}

// Count jobs, including exclusive and self, once even during a phase rename.
// A holder takes precedence over a duplicate waiter regardless of lane order.
type hostTally map[string]bool

func (t hostTally) add(a wslock.Attempt) {
	if a.ID == "" || a.Liveness == wslock.Dead {
		return
	}
	switch a.Phase {
	case "held", "running":
		t[a.ID] = true
	case "waiting", "queued":
		if !t[a.ID] {
			t[a.ID] = false
		}
	}
}

func (t hostTally) observation(at time.Time) hostObservation {
	o := hostObservation{at: at}
	for _, running := range t {
		if running {
			o.running++
		} else {
			o.waiting++
		}
	}
	return o
}

// ObserveRemoteLanes accepts only full telemetry frames. Controller wakes
// can replay a single retained lane and must never enter this path.
func (p *Projector) ObserveRemoteLanes(profile, fingerprint string, lanes map[string]wslock.Snapshot, received time.Time) {
	if lanes == nil || received.IsZero() {
		return
	}
	t := make(hostTally)
	for _, lane := range lanes {
		for _, attempt := range lane.Attempts {
			t.add(attempt)
		}
	}
	o := t.observation(received)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.acceptIdentity(profile, fingerprint) || received.Before(p.remoteHosts[profile].at) {
		return
	}
	if p.remoteHosts == nil {
		p.remoteHosts = make(map[string]hostObservation)
	}
	p.remoteHosts[profile] = o
}

func (o hostObservation) fill(host *execjob.LockHost, now time.Time) {
	if o.at.IsZero() || now.Before(o.at) {
		return
	}
	if age := now.Sub(o.at); age > HostFreshness {
		host.Age = age
		return
	}
	host.Running, host.Waiting, host.Fresh = o.running, o.waiting, true
}

// CachedLockHosts uses the daemon's sorted configuration even when the
// projector could not open. A read never triggers a local or remote probe.
func (p *Projector) CachedLockHosts(profiles []string, clock func() time.Time) []execjob.LockHost {
	if len(profiles) == 0 {
		return nil
	}
	hosts := make([]execjob.LockHost, len(profiles)+1)
	hosts[0].Profile = "local"
	for i, profile := range profiles {
		hosts[i+1].Profile = profile
	}
	if p == nil {
		return hosts
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return hosts
	}
	// A concurrent refresh can publish a newer observation while this read
	// waits for the mutex. Sample once under the same lock as the totals.
	now := clock()
	if p.lastErr == nil {
		p.localHost.fill(&hosts[0], now)
	}
	for i, profile := range profiles {
		p.remoteHosts[profile].fill(&hosts[i+1], now)
	}
	return hosts
}

func localHostCounts(lanes []Lane) hostObservation {
	t := make(hostTally)
	for _, lane := range lanes {
		for _, group := range [][]Attempt{lane.Holders, lane.Waiters} {
			for i := range group {
				if group[i].Profile == "" {
					t.add(group[i].Attempt)
				}
			}
		}
	}
	return t.observation(time.Time{})
}
