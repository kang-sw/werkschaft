package wslockview

import (
	"encoding/json"
	"sort"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

// RemoteAttempt is a hosted or externally observed attempt on a target host.
// Before its first wake a hosted attempt is queued at position zero.
type RemoteAttempt struct {
	Details
	ETA       string          `json:"eta,omitempty"`
	Liveness  wslock.Liveness `json:"liveness"`
	Suspected bool            `json:"suspected"`
	External  bool            `json:"external"`
	SeenAt    int64           `json:"seen_at"`
	Domain    string          `json:"domain"`
	ExecID    string          `json:"exec_id"`
	Owner     string          `json:"owner"`
	Lane      string          `json:"lane"`
	State     string          `json:"state"`
	Position  int             `json:"position"`
	Holder    json.RawMessage `json:"holder,omitempty"`
	Notice    string          `json:"notice,omitempty"`
}

// RemoteProfile groups own attempts with the latest worker lanes snapshot.
// Remote lanes never contribute to local Lanes or Counts.
type RemoteProfile struct {
	Profile   string          `json:"profile"`
	Lanes     json.RawMessage `json:"lanes,omitempty"`
	Attempts  []RemoteAttempt `json:"attempts"`
	Connected bool            `json:"connected"`
}

func (p *Projector) remoteState() []RemoteProfile {
	groups := map[string]*RemoteProfile{}
	members := make(map[string]bool)
	for domain := range p.own {
		members[domain] = true
	}
	for domain, w := range p.wakes {
		if w.Profile != "" && w.Event != "" && !TerminalWake(w.Event) {
			members[domain] = true
		}
	}
	domains := make([]string, 0, len(members))
	for domain := range members {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	for _, domain := range domains {
		meta, own := p.own[domain]
		if !own {
			w := p.wakes[domain]
			meta.Profile = w.Profile
			meta.Lane = w.Lane
			meta.Owner = "unknown external"
		}
		if meta.Profile == "" {
			continue
		}
		group := groups[meta.Profile]
		if group == nil {
			group = &RemoteProfile{Profile: meta.Profile, Attempts: []RemoteAttempt{}}
			groups[meta.Profile] = group
		}
		a := RemoteAttempt{ETA: meta.ETA, Details: p.details(domain), External: !own, Domain: domain, ExecID: meta.ExecID, Owner: meta.Owner, Lane: meta.Lane, State: "queued"}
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
			if w.ETA != "" {
				a.ETA = w.ETA
			}
			if len(a.Holder) > 0 {
				a.Liveness = wslock.Alive
			}
			if own && !TerminalWake(w.Event) && len(w.Remote) > 0 {
				group.Connected = true
			}
		}
		if !TerminalWake(w.Event) {
			group.Attempts = append(group.Attempts, a)
		}
	}
	profiles := make([]string, 0, len(groups))
	for profile := range groups {
		profiles = append(profiles, profile)
	}
	sort.Strings(profiles)
	var result []RemoteProfile
	for _, profile := range profiles {
		g := groups[profile]
		// Select the latest snapshot per lane: workers on different lanes do
		// not erase one another's observed peer records.
		latest := map[string]uint64{}
		lanesRaw := map[string]json.RawMessage{}
		for _, a := range g.Attempts {
			var details struct {
				Lanes map[string]json.RawMessage `json:"lanes"`
			}
			if json.Unmarshal(p.wakes[a.Domain].Remote, &details) != nil {
				continue
			}
			for lane, raw := range details.Lanes {
				if wslock.ValidateLane(lane) == nil && p.wakeSeq[a.Domain] > latest[lane] {
					latest[lane] = p.wakeSeq[a.Domain]
					lanesRaw[lane] = raw
				}
			}
		}
		if len(lanesRaw) > 0 {
			g.Lanes, _ = json.Marshal(lanesRaw)
		}
		// A worker can report other controllers sharing its lane. Preserve their
		// identities and liveness without granting Hosted cancellation authority.
		var snapshots map[string]wslock.Snapshot
		if json.Unmarshal(g.Lanes, &snapshots) == nil {
			existing := map[string]bool{}
			for _, a := range g.Attempts {
				existing[a.Domain] = true
			}
			lanes := make([]string, 0, len(snapshots))
			for lane := range snapshots {
				lanes = append(lanes, lane)
			}
			sort.Strings(lanes)
			for _, lane := range lanes {
				if wslock.ValidateLane(lane) != nil {
					continue
				}
				for _, raw := range snapshots[lane].Attempts {
					id, err := uuid.Parse(raw.ID)
					if err != nil || id == uuid.Nil || id.String() != raw.ID || existing[raw.ID] || raw.Liveness == wslock.Dead {
						continue
					}
					if meta, own := p.own[raw.ID]; own && meta.Profile == profile {
						continue
					}
					state := "running"
					if raw.Phase == "waiting" {
						state = "queued"
					} else if raw.Phase != "held" {
						continue
					}
					holder, _ := json.Marshal(raw.Identity)
					g.Attempts = append(g.Attempts, RemoteAttempt{Domain: raw.ID, Lane: lane, Owner: "unknown external", External: true, State: state, Position: raw.Position, Holder: holder, Liveness: raw.Liveness, Suspected: raw.Suspected})
					existing[raw.ID] = true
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
