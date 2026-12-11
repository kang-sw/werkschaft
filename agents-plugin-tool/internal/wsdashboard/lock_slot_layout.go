package wsdashboard

import (
	"encoding/json"
	"fmt"
	"maps"
	"sync"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// Only capacity metadata survives a history revision. This bounded cache has
// no commands, paths or session hierarchies, and never touches the filesystem.
type lockHistoryLaneCache struct {
	mu         sync.Mutex
	store      *wslockhistory.Store
	revision   uint64
	capacities map[string]map[string]int
}

func (d *Daemon) lockHistoryLaneCapacities() map[string]map[string]int {
	h := d.lockHistoryStore()
	c := &d.lockHistoryLanes
	c.mu.Lock()
	defer c.mu.Unlock()
	if h == nil {
		c.store, c.capacities = nil, nil
		return nil
	}
	if c.store == h && c.revision == h.Revision() {
		return c.capacities
	}
	// Snapshot owns its slices. Reduce it once per revision, outside the
	// metrics mutex; repeated modal requests read only the reduced metadata.
	return c.reduce(h, h.Snapshot())
}

// reduce is called under mu; full timeline reads share their existing snapshot
// rather than cloning history a second time to refresh capacity metadata.
func (c *lockHistoryLaneCache) reduce(h *wslockhistory.Store, snapshot wslockhistory.Snapshot) map[string]map[string]int {
	if c.store == h && c.revision == snapshot.Revision {
		return c.capacities
	}
	layout := newLockSlotLayout()
	for _, e := range snapshot.Entries {
		layout.noteLane(e.HostID, e.Lane, e.Capacity)
		if e.SlotIndex != nil {
			layout.noteLane(e.HostID, e.Lane, *e.SlotIndex+1)
		}
		layout.noteSlots(e.HostID, e.Lane, e.Slots, 0)
	}
	// A concurrent timeline may hold an older snapshot. Its own layout uses
	// that revision without rolling the shared cache back.
	if c.store != h || c.revision <= snapshot.Revision {
		c.store, c.revision, c.capacities = h, snapshot.Revision, layout.capacities
	}
	return layout.capacities
}

func (d *Daemon) lockHistorySnapshot() (wslockhistory.Snapshot, map[string]map[string]int) {
	h := d.lockHistoryStore()
	if h == nil {
		return wslockhistory.Snapshot{}, nil
	}
	snapshot := h.Snapshot()
	c := &d.lockHistoryLanes
	c.mu.Lock()
	defer c.mu.Unlock()
	return snapshot, c.reduce(h, snapshot)
}

// Metrics uses the last known configuration even after its refresh deadline.
// Only GET /api/locks may refresh the profile file; active protocol metadata
// supplies capacities before the first configuration read.
func (d *Daemon) cachedLocalLockLanes() map[string]int {
	c := &d.localLockLanes
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lanes == nil {
		return map[string]int{"default": 1}
	}
	return c.lanes
}

type lockSlotLayout struct {
	localCurrent  map[string]int
	remoteCurrent map[string]map[string]int
	declared      map[string]map[string]wslock.DeclaredLane
	bases         map[string]map[string]int
	capacities    map[string]map[string]int
}

func newLockSlotLayout() *lockSlotLayout {
	return &lockSlotLayout{bases: map[string]map[string]int{}, capacities: map[string]map[string]int{},
		declared: map[string]map[string]wslock.DeclaredLane{}, remoteCurrent: map[string]map[string]int{}}
}
func (l *lockSlotLayout) noteLane(host, lane string, capacity int) {
	if lane == "" {
		return
	}
	if host == "" {
		host = lockMetricsLocalHost
	}
	if l.capacities[host] == nil {
		l.capacities[host] = map[string]int{}
	}
	capacity = min(wslock.MaxLaneSlots, max(1, capacity))
	l.capacities[host][lane] = max(l.capacities[host][lane], capacity)
}
func (l *lockSlotLayout) noteSlots(host, lane string, slots []int, slot int) {
	for _, idx := range slots {
		if idx >= 0 {
			l.noteLane(host, lane, idx+1)
		}
	}
	if slot > 0 {
		l.noteLane(host, lane, slot+1)
	}
}
func lockSlotRange(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// activeLockSlotLayout projects only identities and placement metadata. Both
// routes use it, avoiding timeline history construction and session walks on
// the metrics path while retaining history-expanded lane capacities.
func activeLockSlotLayout(s wslockview.State, configured map[string]int, history map[string]map[string]int) (*lockSlotLayout, []lockTimelineItem) {
	layout := newLockSlotLayout()
	for lane, capacity := range configured {
		layout.noteLane(lockMetricsLocalHost, lane, capacity)
	}
	active := []lockTimelineItem{}
	maxActiveIdx := map[string]map[string]int{}
	item := func(host, id, lane, state string, capacity, slot int, slots []int, exclusive, breakaway bool) lockTimelineItem {
		a := lockTimelineItem{HostID: host, AttemptID: id, Lane: lane, Slot: lane, State: state,
			Capacity: capacity, Exclusive: exclusive, JobBreakaway: breakaway}
		layout.noteLane(host, lane, capacity)
		if state != "queued" {
			if len(slots) > 0 {
				a.Slots = append([]int(nil), slots...)
				idx := slot
				if idx == 0 {
					idx = slots[0]
				}
				a.SlotIndex = &idx
			} else if slot > 0 {
				idx := slot
				a.SlotIndex, a.Slots = &idx, []int{idx}
			}
			layout.noteSlots(host, lane, a.Slots, slot)
		}
		return a
	}
	for _, lane := range s.Lanes {
		layout.noteLane(lockMetricsLocalHost, lane.Name, lane.Capacity)
		for _, raw := range lane.Holders {
			layout.noteBase(lockMetricsLocalHost, raw.Lane, raw.BaseCapacity)
			a := item(lockMetricsLocalHost, raw.Domain, raw.Lane, "running", raw.Capacity, raw.Slot, raw.Slots, raw.Exclusive, raw.JobBreakaway)
			a.Tier = raw.Tier
			if raw.Liveness != wslock.Dead {
				active = append(active, a)
			}
		}
		for _, raw := range lane.Waiters {
			layout.noteLane(lockMetricsLocalHost, raw.Lane, raw.Capacity)
		}
	}
	for _, remote := range s.Remote {
		host := remote.Profile
		if host == "" {
			host = lockMetricsLocalHost
		}
		if host != lockMetricsLocalHost && len(remote.DeclaredLanes) > 0 {
			layout.declared[host] = maps.Clone(remote.DeclaredLanes)
			for lane, d := range remote.DeclaredLanes {
				layout.noteLane(host, lane, d.Capacity)
			}
		}
		var snapshots map[string]json.RawMessage
		if json.Unmarshal(remote.Lanes, &snapshots) == nil {
			for lane, raw := range snapshots {
				if wslock.ValidateLane(lane) == nil {
					var snapshot struct {
						Capacity     int `json:"capacity"`
						BaseCapacity int `json:"base_capacity,omitempty"`
					}
					_ = json.Unmarshal(raw, &snapshot)
					layout.noteLane(host, lane, snapshot.Capacity)
					layout.noteBase(host, lane, snapshot.BaseCapacity)
				}
			}
		}
		for _, raw := range remote.Attempts {
			if layout.bases[host][raw.Lane] == 0 {
				layout.noteBase(host, raw.Lane, raw.BaseCapacity)
			}
			a := item(host, raw.Domain, raw.Lane, raw.State, raw.Capacity, raw.Slot, raw.Slots, raw.Exclusive, raw.JobBreakaway)
			a.Tier = raw.Tier
			if raw.State != "queued" {
				active = append(active, a)
				// Only the placement index extends declared active rows. An
				// exclusive attempt may retain Slots from an older, wider pool.
				if a.SlotIndex != nil {
					if maxActiveIdx[host] == nil {
						maxActiveIdx[host] = map[string]int{}
					}
					maxActiveIdx[host][a.Lane] = max(maxActiveIdx[host][a.Lane], *a.SlotIndex+1)
				}
			}
		}
	}
	// Capture current local sources before retained history expands the layout.
	// assignLockSlots also expands for concurrently active holders lacking indices.
	activeCount := map[string]int{}
	for _, a := range active {
		if a.HostID == lockMetricsLocalHost {
			activeCount[a.Lane]++
			layout.noteLane(a.HostID, a.Lane, activeCount[a.Lane])
		}
	}
	layout.localCurrent = map[string]int{}
	for lane, capacity := range layout.capacities[lockMetricsLocalHost] {
		layout.localCurrent[lane] = capacity
	}
	// Remote retirement also uses live sources only. Keep this separate from
	// localCurrent so older workers retain their history-expanded behavior.
	remoteCount := map[string]map[string]int{}
	for _, a := range active {
		if len(layout.declared[a.HostID]) == 0 {
			continue
		}
		if remoteCount[a.HostID] == nil {
			remoteCount[a.HostID] = map[string]int{}
		}
		remoteCount[a.HostID][a.Lane]++
		layout.noteLane(a.HostID, a.Lane, remoteCount[a.HostID][a.Lane])
	}
	for host := range layout.declared {
		layout.remoteCurrent[host] = maps.Clone(layout.capacities[host])
	}
	for host, lanes := range history {
		for lane, capacity := range lanes {
			layout.noteLane(host, lane, capacity)
		}
	}
	// Override after every max-wins source, including history, so stale
	// capacities cannot resurrect declared rows. Concurrent holders may still
	// expand the layout in assignLockSlots.
	for host := range layout.declared {
		for lane := range layout.capacities[host] {
			if d, ok := layout.declaredLane(host, lane); ok {
				layout.capacities[host][lane] = min(wslock.MaxLaneSlots, max(1, d.Capacity, maxActiveIdx[host][lane]))
			}
		}
	}
	assignLockSlots(active, layout)
	return layout, active
}

func assignLockSlots(active []lockTimelineItem, layout *lockSlotLayout) {
	activeCount := map[string]map[string]int{}
	for _, a := range active {
		if activeCount[a.HostID] == nil {
			activeCount[a.HostID] = map[string]int{}
		}
		activeCount[a.HostID][a.Lane]++
		layout.noteLane(a.HostID, a.Lane, activeCount[a.HostID][a.Lane])
	}
	usedSlots := map[string]map[string]map[int]bool{}
	markUsed := func(hostID, lane string, idx int) {
		if usedSlots[hostID] == nil {
			usedSlots[hostID] = map[string]map[int]bool{}
		}
		if usedSlots[hostID][lane] == nil {
			usedSlots[hostID][lane] = map[int]bool{}
		}
		usedSlots[hostID][lane][idx] = true
	}
	isUsed := func(hostID, lane string, idx int) bool {
		return usedSlots[hostID] != nil && usedSlots[hostID][lane] != nil && usedSlots[hostID][lane][idx]
	}
	// Pass 1: honor explicit protocol slot assignments on multi-slot lanes.
	assigned := make([]bool, len(active))
	for i := range active {
		a := &active[i]
		cap := layout.capacities[a.HostID][a.Lane]
		if cap <= 1 {
			a.Slot = a.Lane
			a.SlotIndex = nil
			a.Capacity = 1
			assigned[i] = true
			continue
		}
		a.Capacity = cap
		if a.Exclusive {
			idx := 0
			a.SlotIndex = &idx
			a.Slot = fmt.Sprintf("%s#%d", a.Lane, 0)
			if len(a.Slots) == 0 {
				a.Slots = lockSlotRange(cap)
			}
			for _, sl := range a.Slots {
				markUsed(a.HostID, a.Lane, sl)
			}
			assigned[i] = true
			continue
		}
		if a.SlotIndex != nil && *a.SlotIndex >= 0 && *a.SlotIndex < cap && !isUsed(a.HostID, a.Lane, *a.SlotIndex) {
			idx := *a.SlotIndex
			a.Slot = fmt.Sprintf("%s#%d", a.Lane, idx)
			if len(a.Slots) == 0 {
				a.Slots = []int{idx}
			}
			markUsed(a.HostID, a.Lane, idx)
			assigned[i] = true
		}
	}
	// Pass 2: place any remaining concurrent holders on distinct free tracks.
	for i := range active {
		if assigned[i] {
			continue
		}
		a := &active[i]
		cap := layout.capacities[a.HostID][a.Lane]
		idx := 0
		for cand := 0; cand < cap; cand++ {
			if !isUsed(a.HostID, a.Lane, cand) {
				idx = cand
				break
			}
		}
		a.SlotIndex = &idx
		a.Slot = fmt.Sprintf("%s#%d", a.Lane, idx)
		if len(a.Slots) == 0 {
			a.Slots = []int{idx}
		}
		markUsed(a.HostID, a.Lane, idx)
	}
}

func (l *lockSlotLayout) noteBase(host, lane string, base int) {
	if base <= 0 {
		return
	}
	if host == "" {
		host = lockMetricsLocalHost
	}
	if l.bases[host] == nil {
		l.bases[host] = map[string]int{}
	}
	l.bases[host][lane] = base
}

func (l *lockSlotLayout) declaredLane(host, lane string) (wslock.DeclaredLane, bool) {
	if d, ok := l.declared[host][lane]; ok {
		return d, true
	}
	if norm, err := wslock.NormalizeLane(lane); err == nil {
		d, ok := l.declared[host][norm]
		return d, ok
	}
	return wslock.DeclaredLane{}, false
}

// Declared lanes keep every active row current; undeclared lanes retire only
// beyond live capacity. Hosts without a table keep the legacy max-wins layout.
func (l *lockSlotLayout) remoteBaseline(host, lane string) (int, bool) {
	if len(l.declared[host]) == 0 {
		return 0, false
	}
	if _, ok := l.declaredLane(host, lane); ok {
		return l.capacities[host][lane], true
	}
	capacity := l.remoteCurrent[host][lane]
	if norm, err := wslock.NormalizeLane(lane); err == nil {
		capacity = max(capacity, l.remoteCurrent[host][norm])
	}
	return capacity, true
}

// A retained spelling may predate lane normalization.
func (l *lockSlotLayout) localBaseline(lane string) int {
	capacity := l.localCurrent[lane]
	if norm, err := wslock.NormalizeLane(lane); err == nil {
		capacity = max(capacity, l.localCurrent[norm])
	}
	return capacity
}
