// Package wslockview projects controller records into a transient display view.
package wslockview

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

// WakeMeta carries controller transition details joined to observed records by domain.
type WakeMeta struct {
	Details
	Domain       string          `json:"domain"`
	Lane         string          `json:"lane"`
	Event        string          `json:"event"`
	PID          int             `json:"pid,omitempty"`
	ETA          string          `json:"eta,omitempty"`
	Profile      string          `json:"profile,omitempty"`
	Notice       string          `json:"notice,omitempty"`
	Tier         string          `json:"tier,omitempty"`
	BaseCapacity int             `json:"base_capacity,omitempty"`
	Capacity     int             `json:"capacity,omitempty"`
	Slot         int             `json:"slot,omitempty"`
	Slots        []int           `json:"slots,omitempty"`
	Exclusive    bool            `json:"exclusive,omitempty"`
	Priority     string          `json:"priority,omitempty"`
	Remote       json.RawMessage `json:"remote,omitempty"`
}

// Attempt joins protocol metadata with hosted ownership and controller wake details.
// Owner identifies the hosted session; unmatched records are labeled unknown external.
type Attempt struct {
	BaseCapacity int `json:"base_capacity,omitempty"`
	Details
	wslock.Attempt
	Domain   string          `json:"domain"`
	SeenAt   int64           `json:"seen_at"`
	ExecID   string          `json:"exec_id,omitempty"`
	Owner    string          `json:"owner"`
	Lane     string          `json:"lane"`
	Profile  string          `json:"profile,omitempty"`
	ETA      string          `json:"eta,omitempty"`
	Notice   string          `json:"notice,omitempty"`
	External bool            `json:"external"`
	Remote   json.RawMessage `json:"remote,omitempty"`
}

// Lane contains an observed lane with holders and waiters in protocol order.
type Lane struct {
	Name     string    `json:"name"`
	Capacity int       `json:"capacity,omitempty"`
	Holders  []Attempt `json:"holders"`
	Waiters  []Attempt `json:"waiters"`
}

// State is a caller-owned snapshot of nonempty lanes and their view revision.
type State struct {
	QueueID  string          `json:"queue_id,omitempty"`
	Revision uint64          `json:"revision"`
	Lanes    []Lane          `json:"lanes"`
	Remote   []RemoteProfile `json:"remote,omitempty"`
}
type observer interface {
	Snapshot(context.Context) (wslock.Snapshot, error)
	Fence(context.Context, string) error
	ReapIfDead(context.Context, string) (bool, error)
	Close() error
}

// Projector owns a memory-only view and held root and lane observer handles.
// Track, Untrack, Wake, Refresh, State and Status trigger snapshots; no background
// work runs. Concurrent calls are serialized, and Close releases all handles.
type Projector struct {
	queueID             string
	remoteQueueIDs      map[string]string
	remoteCapacityKnown map[string]bool
	declaredLanes       map[string]map[string]wslock.DeclaredLane
	configuredProfiles  map[string]bool
	externalRemoteSeq   map[externalLane]uint64
	externalGone        []ExternalGone
	remoteCleanup       map[string]WakeMeta
	durableCleanup      map[string]execjob.HostedJobRow
	mu                  sync.Mutex
	root                string
	directory           *os.File
	rootListings        uint64
	lanes               map[string]observer
	own                 map[string]execjob.LockMeta
	reapPending         map[string]bool
	fenced              map[string]bool
	wakes               map[string]WakeMeta
	wakeSeq             map[string]uint64
	sequence            uint64
	state               State
	closed              bool
	lastErr             error
	hud                 hudLockJournal
	changed             chan struct{}
	now                 func() time.Time
	seenAt              map[attemptPhase]int64
}

var _ execjob.LockProjector = (*Projector)(nil)

// New opens the projection root; an empty root selects the OS-anchored wslock.Root.
// The caller owns the returned Projector and must close it.
func New(root string) (*Projector, error) {
	var err error
	if root == "" {
		root, err = wslock.Root()
		if err != nil {
			return nil, err
		}
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	queueID := wslock.QueueID(root)
	return &Projector{hud: hudLockJournal{changed: make(chan struct{})}, queueID: queueID, changed: make(chan struct{}), now: time.Now, seenAt: make(map[attemptPhase]int64), root: root, directory: dir, lanes: make(map[string]observer), own: make(map[string]execjob.LockMeta), fenced: make(map[string]bool), wakes: make(map[string]WakeMeta), wakeSeq: make(map[string]uint64), state: State{QueueID: queueID, Lanes: []Lane{}}}, nil
}

// Close releases the held root and lane observers. Repeated calls are harmless.
func (p *Projector) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	close(p.changed)
	p.changed = nil
	close(p.hud.changed)
	p.hud.changed = nil
	var err error
	for _, l := range p.lanes {
		err = errors.Join(err, l.Close())
	}
	return errors.Join(err, p.directory.Close())
}

// Track records hosted job and owner-session metadata, then refreshes the view.
func (p *Projector) Track(domain string, meta execjob.LockMeta) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.closed {
		return
	}
	lane, err := wslock.NormalizeLane(meta.Lane)
	if err != nil {
		p.lastErr = err
		return
	}
	meta.Lane = lane
	meta.Sync = append([]string(nil), meta.Sync...)
	meta.Fetch = append([]string(nil), meta.Fetch...)
	p.rememberHUDMeta(domain)
	p.own[domain] = meta
	p.lastErr = p.refresh()
}

// Untrack discovers lanes and calls ReapIfDead before forgetting domain metadata,
// then refreshes. ReapIfDead requires OS-proven death and domain emptiness for
// cleanup; Alive and Unknown domains are never automatically fenced.
func (p *Projector) Untrack(domain string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.closed {
		return
	}
	p.rememberHUDMeta(domain)
	if meta, ok := p.own[domain]; ok && meta.Profile != "" {
		delete(p.own, domain)
		delete(p.wakes, domain)
		delete(p.wakeSeq, domain)
		p.lastErr = p.refresh()
		return
	}
	if p.reapPending == nil {
		p.reapPending = make(map[string]bool)
	}
	var err error
	// Discover lanes first, including records from a reattached controller.
	err = p.refresh()
	for _, l := range p.lanes {
		_, e := l.ReapIfDead(context.Background(), domain)
		err = errors.Join(err, e)
	}
	// A stop can precede OS death/Job rundown. Retry only observed retired
	// domains on later refreshes, once the supervisor is proven dead.
	p.reapPending[domain] = true
	delete(p.own, domain)
	delete(p.wakes, domain)
	delete(p.wakeSeq, domain)
	p.lastErr = errors.Join(err, p.refresh())
}

// Wake copies controller details into the domain cache and refreshes the view.
// A successful snapshot drops wake metadata for domains no longer observed.
func (p *Projector) Wake(meta WakeMeta) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.closed {
		return os.ErrClosed
	}
	lane, err := wslock.NormalizeLane(meta.Lane)
	if err != nil {
		return err
	}
	meta.Lane = lane
	meta.Details = meta.Details.clone()
	if len(meta.Slots) > 0 {
		meta.Slots = append([]int(nil), meta.Slots...)
	} else {
		meta.Slots = nil
	}
	meta.Remote = append(json.RawMessage(nil), meta.Remote...)

	if meta.Profile != "" && (p.configuredProfiles == nil || p.configuredProfiles[meta.Profile]) {
		var evidence struct {
			QueueID       string                         `json:"queue_id"`
			DeclaredLanes map[string]wslock.DeclaredLane `json:"declared_lanes"`
		}
		if json.Unmarshal(meta.Remote, &evidence) == nil {
			if evidence.QueueID != "" || evidence.DeclaredLanes != nil {
				if p.remoteQueueIDs == nil {
					p.remoteQueueIDs = map[string]string{}
				}
				if p.remoteQueueIDs[meta.Profile] != evidence.QueueID {
					delete(p.declaredLanes, meta.Profile)
					delete(p.remoteCapacityKnown, meta.Profile)
				}
				if evidence.QueueID == "" {
					delete(p.remoteQueueIDs, meta.Profile)
				} else {
					p.remoteQueueIDs[meta.Profile] = evidence.QueueID
				}
			}
		}
	}

	if meta.Profile != "" && (p.configuredProfiles == nil || p.configuredProfiles[meta.Profile]) {
		var details struct {
			DeclaredLanes map[string]wslock.DeclaredLane `json:"declared_lanes"`
			CapacityKnown *bool                          `json:"capacity_known"`
		}
		if json.Unmarshal(meta.Remote, &details) == nil {
			var table map[string]wslock.DeclaredLane
			if len(details.DeclaredLanes) > 0 {
				table = map[string]wslock.DeclaredLane{}
				for name, d := range details.DeclaredLanes {
					if norm, err := wslock.NormalizeLane(name); err == nil && d.Capacity > 0 {
						// Preserve legacy numeric clamping, without treating a clamp as proof.
						if !d.KnownCapacity() {
							known := false
							d.CapacityKnown = &known
						} else if d.CapacityKnown == nil && details.CapacityKnown != nil && !*details.CapacityKnown {
							known := false
							d.CapacityKnown = &known
						}
						d.Capacity = min(d.Capacity, wslock.MaxLaneSlots)
						table[norm] = d
					}
				}
			} else if details.CapacityKnown != nil && !*details.CapacityKnown {
				// An explicit false partial wake may downgrade retained legacy evidence,
				// but never overrides a lane-specific true/false declaration.
				table = wslock.CloneDeclaredLanes(p.declaredLanes[meta.Profile])
				for name, d := range table {
					if d.CapacityKnown == nil {
						known := false
						d.CapacityKnown = &known
						table[name] = d
					}
				}
			}
			if table != nil {
				if p.declaredLanes == nil {
					p.declaredLanes = map[string]map[string]wslock.DeclaredLane{}
				}
				p.declaredLanes[meta.Profile] = table
				if p.remoteCapacityKnown == nil {
					p.remoteCapacityKnown = map[string]bool{}
				}
				p.remoteCapacityKnown[meta.Profile] = wslock.DeclaredCapacityKnown(table)
			}
		}
	}
	if meta.Profile != "" && TerminalWake(meta.Event) {
		var proof struct {
			Acknowledged bool `json:"cleanup_acknowledged"`
		}
		if json.Unmarshal(meta.Remote, &proof) == nil && proof.Acknowledged {
			if p.remoteCleanup == nil {
				p.remoteCleanup = make(map[string]WakeMeta)
			}
			// Eviction only loses proof and therefore fails closed in the census.
			if len(p.remoteCleanup) >= 4096 {
				for domain := range p.remoteCleanup {
					delete(p.remoteCleanup, domain)
					break
				}
			}
			p.remoteCleanup[meta.Domain] = meta
		}
	}
	if !reflect.DeepEqual(p.wakes[meta.Domain], meta) {
		p.sequence++
		p.wakeSeq[meta.Domain] = p.sequence
	}
	p.rememberHUDMeta(meta.Domain)
	p.wakes[meta.Domain] = meta
	p.lastErr = p.refresh()
	return p.lastErr
}

// Refresh explicitly snapshots lanes and advances the revision only when the view changes.
func (p *Projector) Refresh() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	p.lastErr = p.refresh()
	return p.lastErr
}

// State refreshes and returns a deep copy owned by the caller. On refresh failure,
// it returns the last successful view together with the error.
func (p *Projector) State() (State, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	p.lastErr = p.refresh()
	return clone(p.state), p.lastErr
}
func clone(s State) State {
	result := State{QueueID: s.QueueID, Revision: s.Revision, Lanes: make([]Lane, len(s.Lanes))}
	for i, l := range s.Lanes {
		result.Lanes[i] = Lane{Name: l.Name, Capacity: l.Capacity, Holders: append([]Attempt{}, l.Holders...), Waiters: append([]Attempt{}, l.Waiters...)}
		for j := range result.Lanes[i].Holders {
			a := &result.Lanes[i].Holders[j]
			a.Details = a.Details.clone()
			a.Slots = append([]int(nil), a.Slots...)
			a.Remote = append(json.RawMessage(nil), a.Remote...)
		}
		for j := range result.Lanes[i].Waiters {
			a := &result.Lanes[i].Waiters[j]
			a.Details = a.Details.clone()
			a.Slots = append([]int(nil), a.Slots...)
			a.Remote = append(json.RawMessage(nil), a.Remote...)
		}
	}
	if len(s.Remote) > 0 {
		result.Remote = make([]RemoteProfile, len(s.Remote))
		for i, g := range s.Remote {
			result.Remote[i] = g
			result.Remote[i].DeclaredLanes = wslock.CloneDeclaredLanes(g.DeclaredLanes)
			result.Remote[i].Lanes = append(json.RawMessage(nil), g.Lanes...)
			result.Remote[i].Attempts = append([]RemoteAttempt{}, g.Attempts...)
			for j := range result.Remote[i].Attempts {
				a := &result.Remote[i].Attempts[j]
				a.Details = a.Details.clone()
				a.Slots = append([]int(nil), a.Slots...)
				a.Holder = append(json.RawMessage(nil), a.Holder...)
			}
		}
	}
	return result
}

// Status refreshes local lanes; tracked remote domains use memory only.
// Terminal remote wakes remain queryable until the domain is untracked.
// An absent domain returns an empty state and zero position; a refresh error
// leaves the previous successful view available for this lookup.
func (p *Projector) Status(lane, domain string) (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.own[domain].Profile == "" {
		p.lastErr = p.refresh()
	}
	return p.cachedStatus(lane, domain)
}

func (p *Projector) cachedStatus(lane, domain string) (string, int) {
	lane, err := wslock.NormalizeLane(lane)
	if err != nil {
		return "", 0
	}
	if meta, ok := p.own[domain]; ok && meta.Profile != "" && meta.Lane == lane {
		w := p.wakes[domain]
		if w.Profile == meta.Profile && w.Lane == lane && TerminalWake(w.Event) {
			if w.Event == "canceled" {
				return "stopped", 0
			}
			return "done", 0
		}
	}
	for _, g := range p.state.Remote {
		for _, a := range g.Attempts {
			if a.Domain == domain && a.Lane == lane {
				return a.State, a.Position
			}
		}
	}
	for _, l := range p.state.Lanes {
		if l.Name != lane {
			continue
		}
		for _, a := range l.Holders {
			if a.Domain == domain {
				return "running", 0
			}
		}
		for _, a := range l.Waiters {
			if a.Domain == domain {
				return "queued", a.Position
			}
		}
	}
	return "", 0
}

// Counts reads cached memory without refreshing: n is lanes with non-dead holders,
// k is lanes with an Alive attempt, and q is non-dead waiters.
func (p *Projector) Counts() (n, k, q int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.counts()
}

func (p *Projector) counts() (n, k, q int) {
	for _, l := range p.state.Lanes {
		live := false
		held := false
		for _, a := range l.Holders {
			if a.Liveness != wslock.Dead {
				held = true
			}
			if a.Liveness == wslock.Alive {
				live = true
			}
		}
		for _, a := range l.Waiters {
			if a.Liveness != wslock.Dead {
				q++
			}
			if a.Liveness == wslock.Alive {
				live = true
			}
		}
		if held {
			n++
		}
		if live {
			k++
		}
	}
	return
}

// Revision reads the cached view revision without refreshing or touching files.
func (p *Projector) Revision() uint64 { p.mu.Lock(); defer p.mu.Unlock(); return p.state.Revision }

func (p *Projector) refresh() error {
	if p.closed {
		return os.ErrClosed
	}
	if _, err := p.directory.Seek(0, 0); err != nil {
		return err
	}
	p.rootListings++
	entries, err := p.directory.ReadDir(-1)
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if e.IsDir() && wslock.ValidateLane(e.Name()) == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	next := State{QueueID: p.queueID, Lanes: []Lane{}}
	seen := make(map[string]bool)
	for _, name := range names {
		l := p.lanes[name]
		if l == nil {
			l, err = wslock.New(filepath.Join(p.root, name), wslock.Options{})
			if err != nil {
				return err
			}
			p.lanes[name] = l
		}
		snap, e := l.Snapshot(context.Background())
		if e != nil {
			return e
		}
		reaped := false
		for _, raw := range snap.Attempts {
			if p.reapPending[raw.ID] && raw.Liveness == wslock.Dead {
				removed, reapErr := l.ReapIfDead(context.Background(), raw.ID)
				if reapErr != nil {
					return reapErr
				}
				reaped = reaped || removed
			}
		}
		if reaped {
			snap, e = l.Snapshot(context.Background())
			if e != nil {
				return e
			}
		}
		lane := Lane{Name: name, Capacity: max(1, snap.Capacity), Holders: []Attempt{}, Waiters: []Attempt{}}
		for _, raw := range snap.Attempts {
			seen[raw.ID] = true
			raw.Slots = append([]int(nil), raw.Slots...)
			a := Attempt{Details: p.details(raw.ID), Attempt: raw, Domain: raw.ID, Lane: name, Owner: "unknown external", External: true}
			if m, ok := p.wakes[raw.ID]; ok {
				a.BaseCapacity = m.BaseCapacity
				if m.Tier != "" {
					a.Tier = m.Tier
				}
				a.Profile = m.Profile
				a.ETA = m.ETA
				a.Notice = m.Notice
				a.Remote = append(json.RawMessage(nil), m.Remote...)
				if m.Capacity > a.Capacity {
					a.Capacity = m.Capacity
				}
				if len(a.Slots) == 0 && len(m.Slots) > 0 {
					a.Slots = append([]int(nil), m.Slots...)
					a.Slot = m.Slot
				}
				if m.Exclusive {
					a.Exclusive = true
				}
				if m.Priority == wslock.PriorityUser || a.Priority == "" && m.Priority != "" {
					a.Priority = m.Priority
				}
			}
			if m, ok := p.own[raw.ID]; ok {
				a.ExecID = m.ExecID
				a.Owner = m.Owner
				a.External = false
				if m.Profile != "" {
					a.Profile = m.Profile
				}
				if m.ETA != "" {
					a.ETA = m.ETA
				}
				if m.Notice != "" {
					a.Notice = m.Notice
				}
				if m.Exclusive {
					a.Exclusive = true
				}
				if m.Priority == wslock.PriorityUser || a.Priority == "" && m.Priority != "" {
					a.Priority = m.Priority
				}
			}
			if a.Capacity > lane.Capacity {
				lane.Capacity = a.Capacity
			}
			if raw.Phase == "held" {
				for _, sl := range a.Slots {
					if sl+1 > lane.Capacity {
						lane.Capacity = sl + 1
					}
				}
				lane.Holders = append(lane.Holders, a)
			} else if raw.Phase == "waiting" {
				lane.Waiters = append(lane.Waiters, a)
			}
		}
		if len(lane.Holders)+len(lane.Waiters) > 0 {
			next.Lanes = append(next.Lanes, lane)
		}
	}
	for domain := range p.reapPending {
		if !seen[domain] {
			delete(p.reapPending, domain)
		}
	}
	next.Remote = p.remoteState()
	p.observeExternalGone(next)
	p.forgetFences(next)
	p.observePhases(&next)
	for domain := range p.wakes {
		if meta, own := p.own[domain]; !seen[domain] && (!own || meta.Profile == "") && (p.wakes[domain].Profile == "" || p.wakes[domain].Event == "" || TerminalWake(p.wakes[domain].Event)) {
			p.rememberHUDMeta(domain)
			delete(p.wakes, domain)
			delete(p.wakeSeq, domain)
		}
	}
	if next.QueueID != p.state.QueueID || !reflect.DeepEqual(next.Lanes, p.state.Lanes) || !reflect.DeepEqual(next.Remote, p.state.Remote) {
		next.Revision = p.state.Revision + 1
		p.rememberHUDProjection(next)
		p.state = next
		close(p.changed)
		p.changed = make(chan struct{})
	}
	return nil
}

// SetConfiguredProfiles prunes retained declarations when remote configuration changes.
func (p *Projector) SetConfiguredProfiles(names []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	p.configuredProfiles = map[string]bool{}
	for _, name := range names {
		p.configuredProfiles[name] = true
	}
	dropped := false
	for name := range p.remoteQueueIDs {
		if !p.configuredProfiles[name] {
			delete(p.remoteQueueIDs, name)
			delete(p.remoteCapacityKnown, name)
			dropped = true
		}
	}
	for name := range p.declaredLanes {
		if !p.configuredProfiles[name] {
			delete(p.declaredLanes, name)
			delete(p.remoteQueueIDs, name)
			delete(p.remoteCapacityKnown, name)
			dropped = true
		}
	}
	if dropped && !p.closed {
		p.lastErr = p.refresh()
	}
}
