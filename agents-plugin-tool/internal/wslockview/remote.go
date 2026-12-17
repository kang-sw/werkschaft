package wslockview

import (
	"crypto/sha256"
	"encoding/json"
	"sort"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

// remoteSnapshotKey scopes one reporter's lane bytes to its current profile and
// queue identity. The queue identity combines the profile's verified queue and
// the queue reported by the worker.
type remoteSnapshotKey struct {
	reporter string
	profile  string
	queue    string
	lane     string
}

// remoteSnapshotEvidence retains only a digest and the wake sequence at which
// a reporter's lane bytes first appeared, never a duplicate snapshot.
type remoteSnapshotEvidence struct {
	digest [sha256.Size]byte
	seq    uint64
}

func remoteSnapshotEvidenceKey(profile, profileQueue, reporter, reporterQueue, lane string) remoteSnapshotKey {
	return remoteSnapshotKey{reporter: reporter, profile: profile, queue: profileQueue + "\x00" + reporterQueue, lane: lane}
}

// slotEvidence reports a positive slot, a nonempty slot list or a tier. A slot
// zero alone stays distinct from a list containing zero.
func slotEvidence(slot int, slots []int, tier string) bool {
	return slot > 0 || len(slots) > 0 || tier != ""
}

// RemoteAttempt is a hosted or externally observed attempt on a target host.
// Before its first wake a hosted attempt is queued at position zero.
type RemoteAttempt struct {
	Details
	ETA          string          `json:"eta,omitempty"`
	Liveness     wslock.Liveness `json:"liveness"`
	Suspected    bool            `json:"suspected"`
	External     bool            `json:"external"`
	SeenAt       int64           `json:"seen_at"`
	Domain       string          `json:"domain"`
	ExecID       string          `json:"exec_id"`
	Owner        string          `json:"owner"`
	Lane         string          `json:"lane"`
	State        string          `json:"state"`
	Position     int             `json:"position"`
	Tier         string          `json:"tier,omitempty"`
	BaseCapacity int             `json:"base_capacity,omitempty"`
	Capacity     int             `json:"capacity,omitempty"`
	Slot         int             `json:"slot,omitempty"`
	Slots        []int           `json:"slots,omitempty"`
	Exclusive    bool            `json:"exclusive,omitempty"`
	Priority     string          `json:"priority,omitempty"`
	Holder       json.RawMessage `json:"holder,omitempty"`
	Notice       string          `json:"notice,omitempty"`

	// The display default is indistinguishable from a real zero-position
	// waiter on the wire. Record provenance while merging the latest snapshot.
	observedWaiting bool
}

// RemoteProfile groups own attempts with the latest worker lanes snapshot.
// Remote lanes never contribute to local Lanes or Counts.
// DeclaredLanes is the host's latest relayed sys_lock_profile.json lane table
// (nil until a wake carrying declared_lanes arrives in this daemon process). A
// profile with a retained table is emitted even with zero attempts.
type RemoteProfile struct {
	QueueVerifiedLive bool                           `json:"queue_verified_live,omitempty"`
	QueueID           string                         `json:"queue_id,omitempty"`
	CapacityKnown     bool                           `json:"capacity_known,omitempty"`
	Profile           string                         `json:"profile"`
	Lanes             json.RawMessage                `json:"lanes,omitempty"`
	Attempts          []RemoteAttempt                `json:"attempts"`
	Connected         bool                           `json:"connected"`
	DeclaredLanes     map[string]wslock.DeclaredLane `json:"declared_lanes,omitempty"`
}

func (p *Projector) remoteState() []RemoteProfile {
	groups := map[string]*RemoteProfile{}
	for profile, table := range p.declaredLanes {
		groups[profile] = &RemoteProfile{Profile: profile, QueueID: p.remoteQueueIDs[profile], CapacityKnown: p.remoteCapacityKnown[profile], DeclaredLanes: wslock.CloneDeclaredLanes(table), Attempts: []RemoteAttempt{}}
	}

	for profile, queueID := range p.remoteQueueIDs {
		if groups[profile] == nil {
			groups[profile] = &RemoteProfile{Profile: profile, QueueID: queueID, Attempts: []RemoteAttempt{}}
		}
	}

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
			group = &RemoteProfile{Profile: meta.Profile, QueueID: p.remoteQueueIDs[meta.Profile], CapacityKnown: p.remoteCapacityKnown[meta.Profile], Attempts: []RemoteAttempt{}}
			groups[meta.Profile] = group
		}
		a := RemoteAttempt{ETA: meta.ETA, Details: p.details(domain), External: !own, Domain: domain, ExecID: meta.ExecID, Owner: meta.Owner, Lane: meta.Lane, State: "queued", Exclusive: meta.Exclusive, Priority: meta.Priority}
		w, ok := p.wakes[domain]
		if ok && w.matchesLane(meta.Profile, meta.Lane) {
			a.Lane = w.Lane
			a.observedWaiting = w.Event == "queued"
			var details struct {
				Tier         string          `json:"tier,omitempty"`
				BaseCapacity int             `json:"base_capacity,omitempty"`
				State        string          `json:"state"`
				Position     int             `json:"position"`
				Holder       json.RawMessage `json:"holder"`
				Capacity     int             `json:"capacity"`
				Slot         int             `json:"slot"`
				Slots        []int           `json:"slots"`
				Exclusive    bool            `json:"exclusive"`
				Priority     string          `json:"priority"`
				JobBreakaway bool            `json:"job_breakaway"`
			}
			if json.Unmarshal(w.Remote, &details) == nil {
				switch details.State {
				case "queued", "syncing", "running", "fetching":
					a.State, a.Position = details.State, details.Position
					a.observedWaiting = details.State == "queued"
				case "held", "acquired":
					a.State, a.observedWaiting = "running", false
				}
				a.Tier = details.Tier
				a.BaseCapacity = details.BaseCapacity
				a.Holder = append(json.RawMessage(nil), details.Holder...)
				if details.Capacity > a.Capacity {
					a.Capacity = details.Capacity
				}
				if len(details.Slots) > 0 {
					a.Slots = append([]int(nil), details.Slots...)
					a.Slot = details.Slot
					if a.Slot == 0 {
						a.Slot = details.Slots[0]
					}
				} else if details.Slot > 0 {
					a.Slot = details.Slot
				}
				if details.Exclusive {
					a.Exclusive = true
				}
				if details.Priority == wslock.PriorityUser || a.Priority == "" && details.Priority != "" {
					a.Priority = details.Priority
				}
				if details.JobBreakaway {
					a.JobBreakaway = true
				}
			}
			if w.Tier != "" {
				a.Tier = w.Tier
			}
			if w.BaseCapacity > 0 {
				a.BaseCapacity = w.BaseCapacity
			}
			if w.Capacity > a.Capacity {
				a.Capacity = w.Capacity
			}
			if len(a.Slots) == 0 && len(w.Slots) > 0 {
				a.Slots = append([]int(nil), w.Slots...)
				a.Slot = w.Slot
				if a.Slot == 0 {
					a.Slot = w.Slots[0]
				}
			} else if a.Slot == 0 && w.Slot > 0 {
				a.Slot = w.Slot
			}
			if w.Exclusive {
				a.Exclusive = true
			}
			if w.Priority == wslock.PriorityUser || a.Priority == "" && w.Priority != "" {
				a.Priority = w.Priority
			}
			a.Notice = w.Notice
			if w.ETA != "" {
				a.ETA = w.ETA
			}
			if len(a.Holder) > 0 {
				a.Liveness = wslock.Alive
			}
			if a.State == "queued" {
				if state := w.admittedOrTerminal(); state != "" {
					a.State, a.Position, a.observedWaiting = state, 0, false
				} else if slotEvidence(a.Slot, a.Slots, a.Tier) {
					// Older relays may only carry the lease in the worker JSON.
					a.State, a.Position, a.observedWaiting = "running", 0, false
				}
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
	var snapshotSeq map[externalLane]uint64
	nextSnapshots := map[remoteSnapshotKey]remoteSnapshotEvidence{}
	laneSeq := map[externalLane]uint64{}
	for _, profile := range profiles {
		g := groups[profile]
		g.QueueVerifiedLive = g.QueueID != "" && p.remoteIdentityLive[profile]
		// Select the latest snapshot per lane: workers on different lanes do
		// not erase one another's observed peer records.
		latest := map[string]uint64{}
		lanesRaw := map[string]json.RawMessage{}
		for _, a := range g.Attempts {
			var details struct {
				Tier         string                     `json:"tier,omitempty"`
				BaseCapacity int                        `json:"base_capacity,omitempty"`
				QueueID      string                     `json:"queue_id,omitempty"`
				Lanes        map[string]json.RawMessage `json:"lanes"`
			}
			w := p.wakes[a.Domain]
			if w.Profile != profile || w.Lane != a.Lane || json.Unmarshal(w.Remote, &details) != nil {
				continue
			}
			for lane, raw := range details.Lanes {
				if wslock.ValidateLane(lane) != nil {
					continue
				}
				key := remoteSnapshotEvidenceKey(profile, p.remoteQueueIDs[profile], a.Domain, details.QueueID, lane)
				evidence, ok := p.remoteSnapshots[key]
				if digest := sha256.Sum256(raw); !ok || evidence.digest != digest {
					// Changed lane bytes take the reporter's current wake
					// sequence; retained identical bytes keep their older age.
					evidence = remoteSnapshotEvidence{digest: digest, seq: p.wakeSeq[a.Domain]}
				}
				nextSnapshots[key] = evidence
				if evidence.seq > latest[lane] {
					latest[lane] = evidence.seq
					// The newest lane snapshot and its event share configuration.
					if lane == a.Lane && a.BaseCapacity > 0 {
						var fields map[string]json.RawMessage
						if json.Unmarshal(raw, &fields) == nil && fields != nil {
							fields["base_capacity"], _ = json.Marshal(a.BaseCapacity)
							raw, _ = json.Marshal(fields)
						}
					}
					lanesRaw[lane] = raw
				}
			}
		}
		// Losing the newest reporter can expose an older cached snapshot.
		// Remember only the newest sequence for lanes with current attempts.
		// An older queued wake also needs confirmation in the newer snapshot.
		for i := range g.Attempts {
			a := &g.Attempts[i]
			key := externalLane{profile, a.Lane}
			seq := max(latest[a.Lane], p.queueSnapshotSeq[key])
			if seq == 0 {
				continue
			}
			if snapshotSeq == nil {
				snapshotSeq = make(map[externalLane]uint64)
			}
			snapshotSeq[key] = seq
			if p.wakeSeq[a.Domain] < seq {
				a.observedWaiting = false
			}
		}
		if len(lanesRaw) > 0 {
			g.Lanes, _ = json.Marshal(lanesRaw)
		}
		// A worker can report other controllers sharing its lane. Preserve their
		// identities and liveness without granting Hosted cancellation authority.
		var snapshots map[string]wslock.Snapshot
		if json.Unmarshal(g.Lanes, &snapshots) == nil {
			existing := map[string]int{}
			for i, a := range g.Attempts {
				existing[a.Domain] = i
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
				snap := snapshots[lane]
				current := latest[lane] >= snapshotSeq[externalLane{profile, lane}]
				for _, raw := range snap.Attempts {
					id, err := uuid.Parse(raw.ID)
					if err != nil || id == uuid.Nil || id.String() != raw.ID {
						continue
					}
					cap := max(raw.Capacity, snap.Capacity)
					if idx, ok := existing[raw.ID]; ok {
						a := &g.Attempts[idx]
						if a.Lane != lane {
							continue
						}
						if raw.Liveness == wslock.Dead {
							a.Liveness = wslock.Dead
							continue
						}
						if raw.Tier != "" {
							a.Tier = raw.Tier
						}
						if a.State == "queued" {
							if raw.Phase == "held" || slotEvidence(raw.Slot, raw.Slots, raw.Tier) {
								a.State, a.Position, a.observedWaiting = "running", 0, false
							} else if raw.Phase == "waiting" && current && latest[lane] >= p.wakeSeq[a.Domain] {
								a.Position, a.observedWaiting = raw.Position, true
							}
						}
						if cap > a.Capacity {
							a.Capacity = cap
						}
						if len(a.Slots) == 0 && len(raw.Slots) > 0 {
							a.Slots = append([]int(nil), raw.Slots...)
							a.Slot = raw.Slot
							if a.Slot == 0 {
								a.Slot = raw.Slots[0]
							}
						} else if len(a.Slots) == 0 && a.Slot == 0 && raw.Slot > 0 {
							a.Slot = raw.Slot
						}
						if raw.Exclusive {
							a.Exclusive = true
						}
						if raw.Priority == wslock.PriorityUser || a.Priority == "" && raw.Priority != "" {
							a.Priority = raw.Priority
						}
						continue
					}
					if meta, own := p.own[raw.ID]; raw.Liveness == wslock.Dead || own && meta.Profile == profile {
						continue
					}
					state := "running"
					if raw.Phase == "waiting" {
						state = "queued"
					} else if raw.Phase != "held" {
						continue
					}
					holder, _ := json.Marshal(raw.Identity)
					g.Attempts = append(g.Attempts, RemoteAttempt{
						Domain: raw.ID, Lane: lane, Owner: "unknown external", External: true,
						State: state, Position: raw.Position, Holder: holder, Liveness: raw.Liveness, Suspected: raw.Suspected,
						observedWaiting: current && state == "queued",
						Tier:            raw.Tier, Capacity: cap, Slot: raw.Slot, Slots: append([]int(nil), raw.Slots...), Exclusive: raw.Exclusive, Priority: raw.Priority,
					})
					existing[raw.ID] = len(g.Attempts) - 1
				}
			}
		}
		for lane, seq := range latest {
			laneSeq[externalLane{profile, lane}] = seq
		}
		result = append(result, *g)
	}
	p.queueSnapshotSeq = snapshotSeq
	p.remoteSnapshots = nextSnapshots
	p.remoteLaneSeq = laneSeq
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
