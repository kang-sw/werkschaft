package wsdashboard

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
)

const localLockProfileTTL = 5 * time.Second

// localLockLaneCache caches the normalized set of configured local lane names
// and effective capacities from sys_lock_profile.json so hot GET /api/locks
// polls avoid repeated file opens/stats while still reflecting profile edits.
type localLockLaneCache struct {
	mu          sync.Mutex
	valid       bool
	expires     time.Time
	bases       map[string]int
	lanes       map[string]int
	known       map[string]bool
	now         func() time.Time
	profilePath func() (string, error)
	loadProfile func(path string) (wslock.Profile, string)
}

func (c *localLockLaneCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (d *Daemon) configuredLocalLanes() map[string]int {
	c := &d.localLockLanes
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	if c.valid && now.Before(c.expires) {
		return c.lanes
	}
	resolvePath := c.profilePath
	if resolvePath == nil {
		resolvePath = wslock.ProfilePath
	}
	var profile wslock.Profile
	var notice string
	if path, err := resolvePath(); err == nil && path != "" {
		load := c.loadProfile
		if load == nil {
			load = wslock.LoadProfile
		}
		profile, notice = load(path)
	}
	c.bases = map[string]int{}
	c.known = map[string]bool{}
	lanes := map[string]int{}
	for name, declared := range profile.DeclaredLanes() {
		lanes[name] = max(1, declared.Capacity)
		c.known[name] = notice == "" && profile.ValidatedLaneCapacity(name)
		if declared.BaseCapacity > 0 {
			c.bases[name] = declared.BaseCapacity
		}
	}
	c.lanes = lanes
	c.valid = true
	c.expires = now.Add(localLockProfileTTL)
	return lanes
}

// Timeline contract for the lock modal. All four lists are non-null. Slot is
// the host-local slots[].key (the lane when capacity == 1, or "lane#N" when
// capacity > 1). Out-of-range retired history uses "lane#N" even at capacity 1.
// Slot is never a numeric capacity; slot_index holds the numeric slot.
// Timestamps are Unix milliseconds; zero means not observed/reported yet.
// session_address exists only for active items and is derived from the RAM index.
// session_path is additive and RAM-derived for every list (see lockSessionPath).
// requested_lane/lane_fallback are additive (omitempty): lane is the effective
// "default" pool an undeclared CLI lane fell back to, requested_lane the lane
// the caller asked for; slot keys always follow lane.
type lockTimelineItem struct {
	AttemptID      string   `json:"attempt_id"`
	HostID         string   `json:"host_id"`
	Slot           string   `json:"slot"`
	Lane           string   `json:"lane"`
	RequestedLane  string   `json:"requested_lane,omitempty"`
	LaneFallback   bool     `json:"lane_fallback,omitempty"`
	SlotIndex      *int     `json:"slot_index,omitempty"`
	Slots          []int    `json:"slots,omitempty"`
	Tier           string   `json:"tier,omitempty"`
	Capacity       int      `json:"capacity,omitempty"`
	Exclusive      bool     `json:"exclusive,omitempty"`
	Priority       string   `json:"priority,omitempty"`
	JobBreakaway   bool     `json:"job_breakaway,omitempty"`
	State          string   `json:"state"`
	ShortLabel     string   `json:"short_label"`
	Command        string   `json:"command"`
	CallReason     string   `json:"call_reason,omitempty"`
	Cwd            string   `json:"cwd"`
	SessionAddress string   `json:"session_address,omitempty"`
	PID            int      `json:"pid"`
	Liveness       string   `json:"liveness"`
	Suspected      bool     `json:"suspected"`
	External       bool     `json:"external"`
	ExecID         string   `json:"exec_id"`
	Owner          string   `json:"owner"`
	Profile        string   `json:"profile"`
	StartedAt      int64    `json:"started_at"`
	EnqueuedAt     int64    `json:"enqueued_at"`
	SeenAt         int64    `json:"seen_at"`
	TimeoutSec     int      `json:"timeout_sec"`
	QueuePosition  int      `json:"queue_position"`
	ETA            string   `json:"eta"`
	Notice         string   `json:"notice"`
	SyncDirs       []string `json:"sync_dirs"`
	FetchPaths     []string `json:"fetch_paths"`
	Cancelable     bool     `json:"cancelable"`
	CanFence       bool     `json:"can_fence"`

	// SessionPath is the owner's rail hierarchy on active, queued, and history
	// items alike; absent for external holders and unresolvable owners.
	SessionPath *lockSessionPath `json:"session_path,omitempty"`
	*LockHistoryFields
}

// LockHistoryFields supplies nullable result fields on history only.
// Outcomes use wslock pass|fail|timeout|fenced|stopped|cancelled.
type LockHistoryFields struct {
	Outcome     string              `json:"outcome"`
	ExitCode    *int                `json:"exit_code"`
	Signal      string              `json:"signal"`
	FinishedAt  int64               `json:"finished_at"`
	DurationMS  int64               `json:"duration_ms"`
	FetchStatus *wslock.FetchStatus `json:"fetch_status"`
	Reason      string              `json:"reason,omitempty"`
}

// lockSlotView.Retired (additive, omitempty) marks history-only rows against
// the host's current baseline, or every row of a retired host. Local rows use
// configured and live capacity. On a remote host with DeclaredLanes, declared
// lanes keep every active row current; undeclared lanes retire beyond live
// capacity. Remote hosts without a declared table keep all lane rows current.
// Non-exclusive history beyond a declared lane's active capacity gets a sparse
// retired row: SlotIndex >= Capacity identifies it, with no BaseCapacity.
// Other rows keep history-expanded Capacity and metrics-compatible slot keys;
// the browser's lane-head capacity label counts non-retired rows.
type lockSlotView struct {
	CapacityKnown bool   `json:"capacity_known,omitempty"`
	Key           string `json:"key"`
	Lane          string `json:"lane"`
	SlotIndex     *int   `json:"slot_index,omitempty"`
	BaseCapacity  int    `json:"base_capacity,omitempty"`
	Capacity      int    `json:"capacity,omitempty"`
	Retired       bool   `json:"retired,omitempty"`
}

// lockHostView.Retired (additive, omitempty) marks a remote host derived only
// from history: the configured profile list is known (non-nil), omits it, and
// the host has no active or queued attempt. Every slot row of a retired host is
// retired too. Local never retires.
type lockHostView struct {
	QueueVerifiedLive bool           `json:"queue_verified_live,omitempty"`
	QueueID           string         `json:"queue_id,omitempty"`
	CapacityKnown     bool           `json:"capacity_known,omitempty"`
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Domain            string         `json:"domain"`
	Status            string         `json:"status"`
	Retired           bool           `json:"retired,omitempty"`
	Slots             []lockSlotView `json:"slots"`
}
type lockSummaryView struct {
	Active       int  `json:"active"`
	RemoteActive int  `json:"remote_active"`
	Queued       int  `json:"queued"`
	HasSuspect   bool `json:"has_suspect"`
	HasFencing   bool `json:"has_fencing"`
}
type locksView struct {
	Revision uint64             `json:"rev"`
	CanFence bool               `json:"can_fence"`
	Error    string             `json:"error,omitempty"`
	Summary  lockSummaryView    `json:"summary"`
	Hosts    []lockHostView     `json:"hosts"`
	Active   []lockTimelineItem `json:"active"`
	Queued   []lockTimelineItem `json:"queued"`
	History  []lockTimelineItem `json:"history"`
}

func lockShortLabel(command string) string {
	line, _, _ := strings.Cut(command, "\n")
	chars := []rune(line)
	if len(chars) > 80 {
		line = string(chars[:80])
	}
	return line
}
func (d *Daemon) lockSessionAddress(owner string) string {
	if d.index == nil {
		return ""
	}
	d.index.mu.Lock()
	entry := d.index.sessions[owner]
	var s Session
	if entry != nil {
		s = entry.session
	}
	d.index.mu.Unlock()
	if entry == nil || s.Project == "" || s.Branch == "" {
		return ""
	}
	address := filepath.Base(strings.ReplaceAll(s.Project, "\\", "/")) + "/" + s.Branch
	if s.Label != "" {
		address += "/" + s.Label
	}
	if s.ParentReplyID != "" {
		address += "(subagent)"
	}
	return address
}
func (d *Daemon) locksView(s wslockview.State, err error) locksView {
	return d.locksViewWithHistory(s, err, true)
}

func (d *Daemon) locksViewWithHistory(s wslockview.State, err error, includeHistory bool) locksView {
	// The revision is sampled before history, so a concurrent commit can only
	// yield newer data with an older token (a wake refetches it), never the reverse.
	v := locksView{Revision: s.Revision, CanFence: true, Hosts: []lockHostView{}, Active: []lockTimelineItem{}, Queued: []lockTimelineItem{}, History: []lockTimelineItem{}}
	if err != nil {
		v.Error = err.Error()
	}
	hosts := map[string]*lockHostView{}
	var history wslockhistory.Snapshot
	var historyCapacities map[string]map[string]int
	if includeHistory {
		history, historyCapacities = d.lockHistorySnapshot()
	}
	layout, _ := activeLockSlotLayout(s, d.configuredLocalLanes(), historyCapacities)
	laneCap := layout.capacities
	// Historical base metadata is a fallback; live snapshots and local config win.
	bases := map[string]map[string]int{}
	for _, e := range history.Entries {
		if e.BaseCapacity > 0 {
			if bases[e.HostID] == nil {
				bases[e.HostID] = map[string]int{}
			}
			bases[e.HostID][e.Lane] = e.BaseCapacity
		}
	}
	for host, lanes := range layout.bases {
		if bases[host] == nil {
			bases[host] = map[string]int{}
		}
		for lane, base := range lanes {
			bases[host][lane] = base
		}
	}
	// The latest declaration owns elastic metadata, including removing an old
	// base when a lane becomes static.
	for host := range layout.declared {
		if bases[host] == nil {
			bases[host] = map[string]int{}
		}
		for lane := range laneCap[host] {
			if d, ok := layout.declaredLane(host, lane); ok {
				if d.BaseCapacity > 0 {
					bases[host][lane] = d.BaseCapacity
				} else {
					delete(bases[host], lane)
				}
			}
		}
	}
	d.localLockLanes.mu.Lock()
	bases["local"] = d.localLockLanes.bases
	localKnown := d.localLockLanes.known
	d.localLockLanes.mu.Unlock()
	host := func(id string) *lockHostView {
		if id == "" {
			id = "local"
		}
		if h := hosts[id]; h != nil {
			return h
		}
		h := &lockHostView{ID: id, Name: id, Domain: "remote", Status: "idle", Slots: []lockSlotView{}}
		if id == "local" {
			h.Name = "Local"
			h.Domain = "local"
			h.QueueVerifiedLive = true
			h.Status = "online"
		}
		hosts[id] = h
		if laneCap[id] == nil {
			laneCap[id] = map[string]int{}
		}
		return h
	}
	// One hierarchy walk per owner and request; it reads RAM only.
	sessionPaths := map[string]*lockSessionPath{}
	sessionPath := func(owner string) *lockSessionPath {
		p, ok := sessionPaths[owner]
		if !ok {
			p = d.lockSessionHierarchy(owner)
			sessionPaths[owner] = p
		}
		return p
	}
	host("local").QueueID = s.QueueID
	profileNames := d.lockProfiles.Load()
	currentHosts := map[string]bool{}
	if names := profileNames; names != nil {
		for _, name := range *names {
			host(name)
			currentHosts[name] = true
		}
	}
	var projector *wslockview.Projector
	if svc := d.LockService(); svc != nil {
		projector = svc.LockProjection()
	}
	item := func(domain, lane, profile, owner, execID, state string, details wslockview.Details, seenAt int64, external bool) lockTimelineItem {
		id := profile
		if id == "" {
			id = "local"
		}
		host(id)
		a := lockTimelineItem{AttemptID: domain, HostID: id, Slot: lane, Lane: lane, State: state,
			RequestedLane: details.RequestedLane, LaneFallback: details.LaneFallback,
			Command: details.Command, CallReason: details.CallReason, Cwd: details.Cwd, ShortLabel: lockShortLabel(details.Command),
			ExecID: execID, Owner: owner, Profile: profile, SeenAt: seenAt, External: external, Liveness: "unknown",
			StartedAt: details.StartedAt, EnqueuedAt: details.EnqueuedAt, TimeoutSec: details.TimeoutSec,
			JobBreakaway: details.JobBreakaway,
			SyncDirs:     append([]string{}, details.SyncDirs...), FetchPaths: append([]string{}, details.FetchPaths...)}
		if !external {
			a.SessionPath = sessionPath(owner)
		}
		if state == "queued" && a.EnqueuedAt == 0 {
			a.EnqueuedAt = seenAt
		}
		if projector != nil && projector.Fencing(domain) {
			a.State = "fencing"
			v.Summary.HasFencing = true
		}
		if state == "queued" {
			a.Cancelable = lockCancelCode(s, lockAction{Domain: domain, Lane: lane, Profile: profile}) == ""
		}
		if state != "queued" {
			a.SessionAddress = d.lockSessionAddress(owner)
			a.CanFence = true
		}
		return a
	}
	appendItem := func(a lockTimelineItem, queued bool) {
		v.Summary.HasSuspect = v.Summary.HasSuspect || a.Suspected
		if queued {
			v.Queued = append(v.Queued, a)
			v.Summary.Queued++
		} else {
			v.Active = append(v.Active, a)
			v.Summary.Active++
			if a.HostID != "local" {
				v.Summary.RemoteActive++
			}
		}
	}
	for _, l := range s.Lanes {
		host("local")
		local := func(raw wslockview.Attempt, queued bool) {
			state := "running"
			if queued {
				state = "queued"
			}
			a := item(raw.Domain, raw.Lane, "", raw.Owner, raw.ExecID, state, raw.Details, raw.SeenAt, raw.External)
			a.PID = raw.Identity.PID
			a.Suspected = raw.Suspected
			a.QueuePosition = raw.Position
			a.ETA = raw.ETA
			a.Notice = raw.Notice
			a.Tier = raw.Tier
			a.Capacity = raw.Capacity
			a.Exclusive = raw.Exclusive
			a.Priority = raw.Priority
			if !queued {
				if len(raw.Slots) > 0 {
					a.Slots = append([]int(nil), raw.Slots...)
					idx := raw.Slot
					if idx == 0 {
						idx = raw.Slots[0]
					}
					a.SlotIndex = &idx
				} else if raw.Slot > 0 {
					idx := raw.Slot
					a.SlotIndex = &idx
					a.Slots = []int{idx}
				}
			}
			switch raw.Liveness {
			case wslock.Alive:
				a.Liveness = "alive"
			case wslock.Dead:
				a.Liveness = "dead"
			}
			a.CanFence = a.CanFence && raw.Liveness != wslock.Dead
			if !queued && a.StartedAt == 0 {
				a.StartedAt = raw.SeenAt
			}
			if raw.Liveness != wslock.Dead {
				appendItem(a, queued)
			}
		}
		for _, a := range l.Holders {
			local(a, false)
		}
		for _, a := range l.Waiters {
			local(a, true)
		}
	}
	for _, g := range s.Remote {
		h := host(g.Profile)
		h.QueueID = g.QueueID
		h.QueueVerifiedLive = g.QueueVerifiedLive
		if len(g.Attempts) > 0 {
			currentHosts[h.ID] = true
		}
		if g.Connected {
			h.Status = "connected"
		}
		for _, raw := range g.Attempts {
			a := item(raw.Domain, raw.Lane, g.Profile, raw.Owner, raw.ExecID, raw.State, raw.Details, raw.SeenAt, raw.External)
			a.QueuePosition = raw.Position
			a.ETA = raw.ETA
			a.Suspected = raw.Suspected
			a.Notice = raw.Notice
			a.Tier = raw.Tier
			a.Capacity = raw.Capacity
			a.Exclusive = raw.Exclusive
			a.Priority = raw.Priority
			if raw.State != "queued" {
				if len(raw.Slots) > 0 {
					a.Slots = append([]int(nil), raw.Slots...)
					idx := raw.Slot
					if idx == 0 {
						idx = raw.Slots[0]
					}
					a.SlotIndex = &idx
				} else if raw.Slot > 0 {
					idx := raw.Slot
					a.SlotIndex = &idx
					a.Slots = []int{idx}
				}
			}
			var holder struct {
				PID int `json:"pid"`
			}
			if json.Unmarshal(raw.Holder, &holder) == nil {
				a.PID = holder.PID
			}
			if raw.Liveness == wslock.Alive {
				a.Liveness = "alive"
			}
			if raw.State != "queued" && a.StartedAt == 0 {
				a.StartedAt = raw.SeenAt
			}
			appendItem(a, raw.State == "queued")
		}
	}
	for _, e := range history.Entries {
		h := host(e.HostID)
		profile := e.HostID
		if profile == "local" {
			profile = ""
		}
		var slotIdx *int
		if e.SlotIndex != nil {
			idx := *e.SlotIndex
			slotIdx = &idx
		}
		var slots []int
		if len(e.Slots) > 0 {
			slots = append([]int(nil), e.Slots...)
		}
		a := lockTimelineItem{AttemptID: e.AttemptID, HostID: h.ID, Slot: e.Lane, Lane: e.Lane, State: e.Outcome,
			RequestedLane: e.RequestedLane, LaneFallback: e.LaneFallback,
			SlotIndex: slotIdx, Slots: slots, Tier: e.Tier, Capacity: e.Capacity, Exclusive: e.Exclusive, Priority: e.Priority, JobBreakaway: e.JobBreakaway,
			External: e.External, PID: e.PID, ShortLabel: e.ShortLabel, Command: e.Command, CallReason: e.CallReason, Cwd: e.Cwd, ExecID: e.ExecID, Owner: e.Owner, Profile: profile,
			LockHistoryFields: &LockHistoryFields{Outcome: e.Outcome, ExitCode: e.ExitCode, Signal: e.Signal, FinishedAt: e.FinishedAt, FetchStatus: e.FetchStatus, Reason: e.Reason}, StartedAt: e.StartedAt, EnqueuedAt: e.EnqueuedAt,
			SeenAt: e.FinishedAt, TimeoutSec: e.TimeoutSec,
			SyncDirs: append([]string{}, e.SyncDirs...), FetchPaths: append([]string{}, e.FetchPaths...)}
		a.SessionPath = sessionPath(e.Owner)
		if e.StartedAt > 0 {
			a.DurationMS = max(0, e.FinishedAt-e.StartedAt)
		}
		v.History = append(v.History, a)
	}
	assignLockSlots(v.Active, layout)
	for i := range v.Queued {
		q := &v.Queued[i]
		q.Capacity = max(1, laneCap[q.HostID][q.Lane])
		q.Slot = q.Lane
		q.SlotIndex = nil
	}
	outOfRange := map[string]map[string]map[int]bool{}
	for i := range v.History {
		h := &v.History[i]
		cap := max(1, laneCap[h.HostID][h.Lane])
		h.Capacity = cap
		// Older writers stored a synthetic zero for cancelled waiters. Hide
		// that assignment and queue-only terminal attempts in the view without
		// changing the retained record.
		if h.StartedAt == 0 && len(h.Slots) == 0 &&
			(h.EnqueuedAt > 0 && h.SlotIndex == nil ||
				h.Outcome == wslock.OutcomeCancelled && (h.SlotIndex == nil || *h.SlotIndex == 0)) {
			h.Slot = h.Lane
			h.SlotIndex = nil
			continue
		}
		rec := -1
		if h.SlotIndex != nil && *h.SlotIndex >= 0 {
			rec = *h.SlotIndex
		} else if len(h.Slots) > 0 && h.Slots[0] >= 0 {
			rec = h.Slots[0]
		}
		if !h.Exclusive && rec >= cap {
			// Preserve the recorded track, even for single-slot lanes. Only
			// non-exclusive history creates rows beyond the active layout.
			h.SlotIndex = &rec
			h.Slot = fmt.Sprintf("%s#%d", h.Lane, rec)
			if outOfRange[h.HostID] == nil {
				outOfRange[h.HostID] = map[string]map[int]bool{}
			}
			if outOfRange[h.HostID][h.Lane] == nil {
				outOfRange[h.HostID][h.Lane] = map[int]bool{}
			}
			outOfRange[h.HostID][h.Lane][rec] = true
			continue
		}
		if cap <= 1 {
			// Keep recorded acquisition evidence when the single-slot index is hidden.
			if h.EnqueuedAt > 0 && h.StartedAt == 0 && h.SlotIndex != nil && len(h.Slots) == 0 {
				h.Slots = []int{*h.SlotIndex}
			}
			h.Slot = h.Lane
			h.SlotIndex = nil
			continue
		}
		idx := 0
		if h.Exclusive && len(h.Slots) == 0 {
			h.Slots = lockSlotRange(cap)
		}
		if h.SlotIndex != nil && *h.SlotIndex >= 0 && *h.SlotIndex < cap {
			idx = *h.SlotIndex
		} else if len(h.Slots) > 0 && h.Slots[0] >= 0 && h.Slots[0] < cap {
			idx = h.Slots[0]
		}
		h.SlotIndex = &idx
		h.Slot = fmt.Sprintf("%s#%d", h.Lane, idx)
	}
	ids := make([]string, 0, len(hosts))
	for id := range hosts {
		if id != "local" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	ids = append([]string{"local"}, ids...)
	for _, id := range ids {
		h := hosts[id]
		h.Retired = id != lockMetricsLocalHost && profileNames != nil && !currentHosts[id]
		names := make([]string, 0, len(laneCap[id]))
		for name := range laneCap[id] {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			cap := max(1, laneCap[id][name])
			baseline, applies := layout.remoteBaseline(id, name)
			if id == lockMetricsLocalHost {
				baseline, applies = layout.localBaseline(name), true
			}
			if cap <= 1 {
				h.Slots = append(h.Slots, lockSlotView{Key: name, Lane: name, Capacity: 1, Retired: h.Retired || applies && baseline == 0})
			} else {
				for i := 0; i < cap; i++ {
					idx := i
					h.Slots = append(h.Slots, lockSlotView{Key: fmt.Sprintf("%s#%d", name, i), Lane: name, SlotIndex: &idx, Capacity: cap, BaseCapacity: bases[id][name], Retired: h.Retired || applies && i >= baseline})
				}
			}
			indices := make([]int, 0, len(outOfRange[id][name]))
			for idx := range outOfRange[id][name] {
				indices = append(indices, idx)
			}
			sort.Ints(indices)
			for _, idx := range indices {
				idx := idx
				h.Slots = append(h.Slots, lockSlotView{Key: fmt.Sprintf("%s#%d", name, idx), Lane: name, SlotIndex: &idx, Capacity: cap, Retired: true})
			}
		}
		// Numeric layout and routing remain the legacy contract. Verification is
		// separate so the browser never mistakes a min-1 fallback for idle capacity.
		h.CapacityKnown = !h.Retired && len(h.Slots) > 0
		for i := range h.Slots {
			row := &h.Slots[i]
			if id == lockMetricsLocalHost {
				row.CapacityKnown = localKnown[row.Lane]
			} else if declared, ok := layout.declaredLane(id, row.Lane); ok {
				row.CapacityKnown = declared.KnownCapacity()
			}
			if !row.Retired && !row.CapacityKnown {
				h.CapacityKnown = false
			}
		}
		v.Hosts = append(v.Hosts, *h)
	}
	return v
}
