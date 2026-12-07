package wslockview

import (
	"encoding/json"
	"sort"
)

// RemoteAttempt is an own hosted attempt on a target host. Before its first
// wake it is queued at position zero. Holder retains the worker's raw identity.
type RemoteAttempt struct {
	Domain   string          `json:"domain"`
	ExecID   string          `json:"exec_id"`
	Owner    string          `json:"owner"`
	Lane     string          `json:"lane"`
	State    string          `json:"state"`
	Position int             `json:"position"`
	Holder   json.RawMessage `json:"holder,omitempty"`
	Notice   string          `json:"notice,omitempty"`
}

// RemoteProfile groups own attempts with the latest worker lanes snapshot.
// Remote lanes never contribute to local Lanes or Counts.
type RemoteProfile struct {
	Profile  string          `json:"profile"`
	Lanes    json.RawMessage `json:"lanes,omitempty"`
	Attempts []RemoteAttempt `json:"attempts"`
}

func (p *Projector) remoteState() []RemoteProfile {
	groups := map[string]*RemoteProfile{}
	domains := make([]string, 0, len(p.own))
	for domain := range p.own {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	for _, domain := range domains {
		meta := p.own[domain]
		if meta.Profile == "" {
			continue
		}
		group := groups[meta.Profile]
		if group == nil {
			group = &RemoteProfile{Profile: meta.Profile, Attempts: []RemoteAttempt{}}
			groups[meta.Profile] = group
		}
		a := RemoteAttempt{Domain: domain, ExecID: meta.ExecID, Owner: meta.Owner, Lane: meta.Lane, State: "queued"}
		w, ok := p.wakes[domain]
		if ok && w.Profile == meta.Profile && w.Lane == meta.Lane {
			var details struct {
				State    string          `json:"state"`
				Position int             `json:"position"`
				Holder   json.RawMessage `json:"holder"`
			}
			if json.Unmarshal(w.Remote, &details) == nil {
				switch details.State {
				case "queued", "syncing", "running", "fetching":
					a.State, a.Position = details.State, details.Position
				}
				a.Holder = append(json.RawMessage(nil), details.Holder...)
			}
			a.Notice = w.Notice
		}
		group.Attempts = append(group.Attempts, a)
	}
	profiles := make([]string, 0, len(groups))
	for profile := range groups {
		profiles = append(profiles, profile)
	}
	sort.Strings(profiles)
	var result []RemoteProfile
	for _, profile := range profiles {
		g := groups[profile]
		// Select by arrival sequence, not domain sort order, when attempts overlap.
		var latest uint64
		for _, a := range g.Attempts {
			if p.wakeSeq[a.Domain] > latest {
				var details struct {
					Lanes json.RawMessage `json:"lanes"`
				}
				if json.Unmarshal(p.wakes[a.Domain].Remote, &details) == nil && len(details.Lanes) > 0 {
					latest = p.wakeSeq[a.Domain]
					g.Lanes = append(json.RawMessage(nil), details.Lanes...)
				}
			}
		}
		result = append(result, *g)
	}
	return result
}

// Notice reads a tracked remote worker's latest notice from memory.
func (p *Projector) Notice(domain string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if meta, ok := p.own[domain]; ok && meta.Profile != "" {
		return p.wakes[domain].Notice
	}
	return ""
}
