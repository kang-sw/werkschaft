package wsdashboard

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// Timeline contract for the lock modal. All four lists are non-null. Slot is
// the host-local slots[].key (the lane in Wave 1), never a numeric capacity.
// Timestamps are Unix milliseconds; zero means not observed/reported yet.
// session_address exists only for active items and is derived from the RAM index.
type lockTimelineItem struct {
	AttemptID      string   `json:"attempt_id"`
	HostID         string   `json:"host_id"`
	Slot           string   `json:"slot"`
	Lane           string   `json:"lane"`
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
	Key  string `json:"key"`
	Lane string `json:"lane"`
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
	lanes := map[string]map[string]bool{}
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
		lanes[id] = map[string]bool{}
		return h
	}
	host("local")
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
		lanes[h.ID][lane] = true
		a := lockTimelineItem{AttemptID: domain, HostID: id, Slot: lane, Lane: lane, State: state,
			Command: details.Command, Cwd: details.Cwd, ShortLabel: lockShortLabel(details.Command),
			ExecID: execID, Owner: owner, Profile: profile, SeenAt: seenAt, External: external, Liveness: "unknown",
			StartedAt: details.StartedAt, EnqueuedAt: details.EnqueuedAt, TimeoutSec: details.TimeoutSec,
			SyncDirs: append([]string{}, details.SyncDirs...), FetchPaths: append([]string{}, details.FetchPaths...)}
		if state == "queued" && a.EnqueuedAt == 0 {
			a.EnqueuedAt = seenAt
		}
		if projector != nil && projector.LockOutcome(domain) == wslock.OutcomeFenced {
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
		lanes["local"][l.Name] = true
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
			for lane := range snapshots {
				if wslock.ValidateLane(lane) == nil {
					lanes[h.ID][lane] = true
				}
			}
		}
		for _, raw := range g.Attempts {
			a := item(raw.Domain, raw.Lane, g.Profile, raw.Owner, raw.ExecID, raw.State, raw.Details, raw.SeenAt, raw.External)
			a.QueuePosition = raw.Position
			a.ETA = raw.ETA
			a.Suspected = raw.Suspected
			a.Notice = raw.Notice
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
	if history := d.lockHistory.Load(); history != nil {
		for _, e := range history.Snapshot().Entries {
			h := host(e.HostID)
			lanes[h.ID][e.Lane] = true
			profile := e.HostID
			if profile == "local" {
				profile = ""
			}
			a := lockTimelineItem{AttemptID: e.AttemptID, HostID: h.ID, Slot: e.Lane, Lane: e.Lane, State: e.Outcome,
				ShortLabel: e.ShortLabel, Command: e.Command, Cwd: e.Cwd, ExecID: e.ExecID, Owner: e.Owner, Profile: profile,
				LockHistoryFields: &LockHistoryFields{Outcome: e.Outcome, ExitCode: e.ExitCode, Signal: e.Signal, FinishedAt: e.FinishedAt, FetchStatus: e.FetchStatus, Reason: e.Reason}, StartedAt: e.StartedAt, EnqueuedAt: e.EnqueuedAt,
				SeenAt: e.FinishedAt, TimeoutSec: e.TimeoutSec,
				SyncDirs: append([]string{}, e.SyncDirs...), FetchPaths: append([]string{}, e.FetchPaths...)}
			if e.StartedAt > 0 {
				a.DurationMS = max(0, e.FinishedAt-e.StartedAt)
			}
			v.History = append(v.History, a)
		}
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
		names := make([]string, 0, len(lanes[id]))
		for name := range lanes[id] {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			h.Slots = append(h.Slots, lockSlotView{Key: name, Lane: name})
		}
		v.Hosts = append(v.Hosts, *h)
	}
	return v
}
