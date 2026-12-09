package wslockview

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslock"
)

const externalGoneLimit = 256

// externalLane scopes relayed evidence to the host and lane it observed.
type externalLane struct{ host, lane string }

// ExternalGone is an observed holder's disappearance, without exit-code evidence.
type ExternalGone struct {
	AttemptID, HostID, Lane, Owner string
	PID                            int
	StartedAt, FinishedAt          int64
}

// DrainExternalGone transfers the bounded queue. Record history only after this
// returns: the history sink may call LockOutcome and acquire p.mu again.
func (p *Projector) DrainExternalGone() []ExternalGone {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.externalGone
	p.externalGone = nil
	return out
}

func externalHeld(s State) map[string]ExternalGone {
	out := map[string]ExternalGone{}
	for _, l := range s.Lanes {
		for _, a := range l.Holders {
			if a.External && a.Liveness != wslock.Dead {
				out[a.Domain] = ExternalGone{AttemptID: a.Domain, Lane: a.Lane, Owner: a.Owner, PID: a.Identity.PID, StartedAt: a.SeenAt}
			}
		}
	}
	for _, g := range s.Remote {
		for _, a := range g.Attempts {
			if a.External && a.State == "running" && a.Liveness != wslock.Dead {
				var identity wslock.Identity
				_ = json.Unmarshal(a.Holder, &identity)
				out[a.Domain] = ExternalGone{AttemptID: a.Domain, HostID: g.Profile, Lane: a.Lane, Owner: a.Owner, PID: identity.PID, StartedAt: a.SeenAt}
			}
		}
	}
	return out
}

func (p *Projector) observeExternalGone(next State) {
	present := map[string]bool{}
	remoteSeq := map[externalLane]uint64{}
	fresh := map[externalLane]bool{}
	for _, l := range next.Lanes {
		for _, a := range l.Holders {
			present[a.Domain] = true
		}
		for _, a := range l.Waiters {
			present[a.Domain] = true
		}
	}
	for _, g := range next.Remote {
		for _, a := range g.Attempts {
			present[a.Domain] = true
			// Only an advancing relayed lane snapshot proves absence. Dropping
			// a controller (or falling back to an older reporter) is observer loss.
			var report struct {
				Lanes map[string]json.RawMessage `json:"lanes"`
			}
			if json.Unmarshal(p.wakes[a.Domain].Remote, &report) != nil {
				continue
			}
			for lane := range report.Lanes {
				key := externalLane{g.Profile, lane}
				if seq := p.wakeSeq[a.Domain]; seq > remoteSeq[key] {
					remoteSeq[key] = seq
				}
			}
		}
		// remoteState omits dead peers; their raw presence still prevents a release.
		var lanes map[string]wslock.Snapshot
		if json.Unmarshal(g.Lanes, &lanes) == nil {
			for lane, l := range lanes {
				key := externalLane{g.Profile, lane}
				fresh[key] = remoteSeq[key] > p.externalRemoteSeq[key]
				for _, a := range l.Attempts {
					present[a.ID] = true
				}
			}
		}
	}
	for id, e := range externalHeld(p.state) {
		if _, own := p.own[id]; own || present[id] {
			continue
		}
		if e.HostID != "" && !fresh[externalLane{e.HostID, e.Lane}] {
			continue
		}
		e.FinishedAt = p.now().UnixMilli()
		if e.Owner == "" {
			e.Owner = "unknown external"
		}
		if len(p.externalGone) == externalGoneLimit {
			copy(p.externalGone, p.externalGone[1:])
			p.externalGone = p.externalGone[:externalGoneLimit-1]
		}
		p.externalGone = append(p.externalGone, e)
	}
	// Keep evidence only for currently observed lanes; no historical cache grows.
	p.externalRemoteSeq = remoteSeq
}
