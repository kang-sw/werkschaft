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
	lanes       map[string]int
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
	if path, err := resolvePath(); err == nil && path != "" {
		load := c.loadProfile
		if load == nil {
			load = wslock.LoadProfile
		}
		profile, _ = load(path)
	}
	defaultCfg, _ := profile.EffectiveLane("default")
	lanes := map[string]int{"default": max(1, defaultCfg.MaxConcurrent)}
	for name := range profile.Lanes {
		if norm, err := wslock.NormalizeLane(name); err == nil {
			cfg, _ := profile.EffectiveLane(norm)
			lanes[norm] = max(1, cfg.MaxConcurrent)
		}
	}
	c.lanes = lanes
	c.valid = true
	c.expires = now.Add(localLockProfileTTL)
	return lanes
}

// Timeline contract for the lock modal. All four lists are non-null. Slot is
// the host-local slots[].key (the lane when capacity == 1, or "lane#N" when
// capacity > 1), never a numeric capacity; slot_index holds the numeric slot.
// Timestamps are Unix milliseconds; zero means not observed/reported yet.
// session_address exists only for active items and is derived from the RAM index.
// session_path is additive and RAM-derived for every list (see lockSessionPath).
type lockTimelineItem struct {
	AttemptID      string   `json:"attempt_id"`
	HostID         string   `json:"host_id"`
	Slot           string   `json:"slot"`
	Lane           string   `json:"lane"`
	SlotIndex      *int     `json:"slot_index,omitempty"`
	Slots          []int    `json:"slots,omitempty"`
	Capacity       int      `json:"capacity,omitempty"`
	Exclusive      bool     `json:"exclusive,omitempty"`
	Priority       string   `json:"priority,omitempty"`
	JobBreakaway   bool     `json:"job_breakaway,omitempty"`
	State          string   `json:"state"`
	ShortLabel     string   `json:"short_label"`
	Command        string   `json:"command"`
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
type lockSlotView struct {
	Key       string `json:"key"`
	Lane      string `json:"lane"`
	SlotIndex *int   `json:"slot_index,omitempty"`
	Capacity  int    `json:"capacity,omitempty"`
}
type lockHostView struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Domain string         `json:"domain"`
	Status string         `json:"status"`
	Slots  []lockSlotView `json:"slots"`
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
	// The revision is sampled before history, so a concurrent commit can only
	// yield newer data with an older token (a wake refetches it), never the reverse.
	v := locksView{Revision: s.Revision, CanFence: true, Hosts: []lockHostView{}, Active: []lockTimelineItem{}, Queued: []lockTimelineItem{}, History: []lockTimelineItem{}}
	if err != nil {
		v.Error = err.Error()
	}
	hosts := map[string]*lockHostView{}
	laneCap := map[string]map[string]int{}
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
			h.Status = "online"
		}
		hosts[id] = h
		laneCap[id] = map[string]int{}
		return h
	}
	noteLane := func(hostID, lane string, cap int) {
		if lane == "" {
			return
		}
		h := host(hostID)
		if cap < 1 {
			cap = 1
		}
		if cap > wslock.MaxLaneSlots {
			cap = wslock.MaxLaneSlots
		}
		if cap > laneCap[h.ID][lane] {
			laneCap[h.ID][lane] = cap
		}
	}
	noteSlots := func(hostID, lane string, slots []int, slot int) {
		for _, sl := range slots {
			if sl >= 0 {
				noteLane(hostID, lane, sl+1)
			}
		}
		if slot > 0 {
			noteLane(hostID, lane, slot+1)
		}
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
	host("local")
	configuredLocal := d.configuredLocalLanes()
	for lane, cap := range configuredLocal {
		noteLane("local", lane, cap)
	}
	if names := d.lockProfiles.Load(); names != nil {
		for _, name := range *names {
			host(name)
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
		h := host(id)
		noteLane(h.ID, lane, 1)
		a := lockTimelineItem{AttemptID: domain, HostID: id, Slot: lane, Lane: lane, State: state,
			Command: details.Command, Cwd: details.Cwd, ShortLabel: lockShortLabel(details.Command),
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
	liveLocal := map[string]bool{}
	noteLiveLocal := func(lane string) {
		if lane == "" {
			return
		}
		liveLocal[lane] = true
		if norm, normErr := wslock.NormalizeLane(lane); normErr == nil {
			liveLocal[norm] = true
		}
	}
	for _, l := range s.Lanes {
		host("local")
		noteLane("local", l.Name, l.Capacity)
		noteLiveLocal(l.Name)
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
			a.Capacity = raw.Capacity
			a.Exclusive = raw.Exclusive
			a.Priority = raw.Priority
			noteLane("local", raw.Lane, raw.Capacity)
			noteLiveLocal(raw.Lane)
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
				noteSlots("local", raw.Lane, a.Slots, raw.Slot)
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
		if g.Connected {
			h.Status = "connected"
		}
		// The worker's latest lane snapshot can include lanes without an own job.
		var snapshots map[string]json.RawMessage
		if json.Unmarshal(g.Lanes, &snapshots) == nil {
			for lane, rawSnap := range snapshots {
				if wslock.ValidateLane(lane) == nil {
					var snap struct {
						Capacity int `json:"capacity"`
					}
					_ = json.Unmarshal(rawSnap, &snap)
					noteLane(h.ID, lane, snap.Capacity)
				}
			}
		}
		for _, raw := range g.Attempts {
			a := item(raw.Domain, raw.Lane, g.Profile, raw.Owner, raw.ExecID, raw.State, raw.Details, raw.SeenAt, raw.External)
			a.QueuePosition = raw.Position
			a.ETA = raw.ETA
			a.Suspected = raw.Suspected
			a.Notice = raw.Notice
			a.Capacity = raw.Capacity
			a.Exclusive = raw.Exclusive
			a.Priority = raw.Priority
			noteLane(h.ID, raw.Lane, raw.Capacity)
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
				noteSlots(h.ID, raw.Lane, a.Slots, raw.Slot)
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
	allowLocalLane := func(lane string) bool {
		if lane == "" {
			return false
		}
		if liveLocal[lane] || configuredLocal[lane] > 0 {
			return true
		}
		norm, normErr := wslock.NormalizeLane(lane)
		return normErr == nil && (liveLocal[norm] || configuredLocal[norm] > 0)
	}
	if history := d.lockHistory.Load(); history != nil {
		for _, e := range history.Snapshot().Entries {
			h := host(e.HostID)
			if h.ID != "local" || allowLocalLane(e.Lane) {
				noteLane(h.ID, e.Lane, e.Capacity)
				if e.SlotIndex != nil {
					noteLane(h.ID, e.Lane, *e.SlotIndex+1)
				}
				noteSlots(h.ID, e.Lane, e.Slots, 0)
			}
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
				SlotIndex: slotIdx, Slots: slots, Capacity: e.Capacity, Exclusive: e.Exclusive, Priority: e.Priority, JobBreakaway: e.JobBreakaway,
				External: e.External, PID: e.PID, ShortLabel: e.ShortLabel, Command: e.Command, Cwd: e.Cwd, ExecID: e.ExecID, Owner: e.Owner, Profile: profile,
				LockHistoryFields: &LockHistoryFields{Outcome: e.Outcome, ExitCode: e.ExitCode, Signal: e.Signal, FinishedAt: e.FinishedAt, FetchStatus: e.FetchStatus, Reason: e.Reason}, StartedAt: e.StartedAt, EnqueuedAt: e.EnqueuedAt,
				SeenAt: e.FinishedAt, TimeoutSec: e.TimeoutSec,
				SyncDirs: append([]string{}, e.SyncDirs...), FetchPaths: append([]string{}, e.FetchPaths...)}
			a.SessionPath = sessionPath(e.Owner)
			if e.StartedAt > 0 {
				a.DurationMS = max(0, e.FinishedAt-e.StartedAt)
			}
			v.History = append(v.History, a)
		}
	}
	activeCount := map[string]map[string]int{}
	for _, a := range v.Active {
		if activeCount[a.HostID] == nil {
			activeCount[a.HostID] = map[string]int{}
		}
		activeCount[a.HostID][a.Lane]++
		noteLane(a.HostID, a.Lane, activeCount[a.HostID][a.Lane])
	}
	slotRange := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out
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
	assigned := make([]bool, len(v.Active))
	for i := range v.Active {
		a := &v.Active[i]
		cap := laneCap[a.HostID][a.Lane]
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
				a.Slots = slotRange(cap)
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
	for i := range v.Active {
		if assigned[i] {
			continue
		}
		a := &v.Active[i]
		cap := laneCap[a.HostID][a.Lane]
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
	for i := range v.Queued {
		q := &v.Queued[i]
		q.Capacity = max(1, laneCap[q.HostID][q.Lane])
		q.Slot = q.Lane
		q.SlotIndex = nil
	}
	for i := range v.History {
		h := &v.History[i]
		cap := max(1, laneCap[h.HostID][h.Lane])
		h.Capacity = cap
		if cap <= 1 {
			h.Slot = h.Lane
			h.SlotIndex = nil
			continue
		}
		idx := 0
		if h.Exclusive {
			idx = 0
			if len(h.Slots) == 0 {
				h.Slots = slotRange(cap)
			}
		} else if h.SlotIndex != nil && *h.SlotIndex >= 0 && *h.SlotIndex < cap {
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
		names := make([]string, 0, len(laneCap[id]))
		for name := range laneCap[id] {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			cap := max(1, laneCap[id][name])
			if cap <= 1 {
				h.Slots = append(h.Slots, lockSlotView{Key: name, Lane: name, Capacity: 1})
				continue
			}
			for i := 0; i < cap; i++ {
				idx := i
				h.Slots = append(h.Slots, lockSlotView{Key: fmt.Sprintf("%s#%d", name, i), Lane: name, SlotIndex: &idx, Capacity: cap})
			}
		}
		v.Hosts = append(v.Hosts, *h)
	}
	return v
}
