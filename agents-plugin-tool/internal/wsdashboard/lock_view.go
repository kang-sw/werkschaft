package wsdashboard

import (
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// Keep protocol structs off the browser wire: Attempt embeds untagged fields,
// and protocol Liveness is numeric rather than the browser's stable strings.
type lockAttemptView struct {
	Domain     string `json:"domain"`
	Lane       string `json:"lane"`
	Phase      string `json:"phase"`
	Position   int    `json:"position"`
	Ticket     uint64 `json:"ticket"`
	PID        int    `json:"pid"`
	Liveness   string `json:"liveness"`
	Suspected  bool   `json:"suspected"`
	Owner      string `json:"owner"`
	OwnerLabel string `json:"owner_label,omitempty"`
	External   bool   `json:"external"`
	ExecID     string `json:"exec_id"`
	Profile    string `json:"profile"`
	ETA        string `json:"eta"`
	Notice     string `json:"notice"`
	SeenAt     int64  `json:"seen_at"`
}

type lockLaneView struct {
	Name    string            `json:"name"`
	Holders []lockAttemptView `json:"holders"`
	Waiters []lockAttemptView `json:"waiters"`
}
type remoteLockAttemptView struct {
	Domain   string          `json:"domain"`
	ExecID   string          `json:"exec_id"`
	Owner    string          `json:"owner"`
	Lane     string          `json:"lane"`
	State    string          `json:"state"`
	Position int             `json:"position"`
	Holder   json.RawMessage `json:"holder,omitempty"`
	Notice   string          `json:"notice"`
}
type remoteLockView struct {
	Profile  string                  `json:"profile"`
	Lanes    json.RawMessage         `json:"lanes,omitempty"`
	Attempts []remoteLockAttemptView `json:"attempts"`
}
type lockCountsView struct {
	Held   int `json:"held"`
	Live   int `json:"live"`
	Queued int `json:"queued"`
	Remote int `json:"remote"`
}
type locksView struct {
	Revision uint64           `json:"rev"`
	CanFence bool             `json:"can_fence"`
	Counts   lockCountsView   `json:"counts"`
	Lanes    []lockLaneView   `json:"lanes"`
	Remote   []remoteLockView `json:"remote"`
	Error    string           `json:"error,omitempty"`
}

func (d *Daemon) locksView(s wslockview.State, err error) locksView {
	v := locksView{Revision: s.Revision, CanFence: true, Lanes: []lockLaneView{}, Remote: []remoteLockView{}}
	if err != nil {
		v.Error = err.Error()
	}
	attempt := func(a wslockview.Attempt) lockAttemptView {
		live := "unknown"
		switch a.Liveness {
		case wslock.Alive:
			live = "alive"
		case wslock.Dead:
			live = "dead"
		}
		v := lockAttemptView{
			Domain: a.Domain, Lane: a.Lane, Phase: a.Phase, Position: a.Position,
			Ticket: a.Ticket, PID: a.Identity.PID, Liveness: live, Suspected: a.Suspected,
			Owner: a.Owner, External: a.External, ExecID: a.ExecID, Profile: a.Profile,
			ETA: a.ETA, Notice: a.Notice, SeenAt: a.SeenAt,
		}
		if d.index != nil && !a.External {
			if owner, ok := d.index.Session(a.Owner); ok {
				v.OwnerLabel = owner.Label
			}
		}
		return v
	}
	for _, l := range s.Lanes {
		lane := lockLaneView{Name: l.Name, Holders: []lockAttemptView{}, Waiters: []lockAttemptView{}}
		held, live := false, false
		for _, a := range l.Holders {
			lane.Holders = append(lane.Holders, attempt(a))
			held = held || a.Liveness != wslock.Dead
			live = live || a.Liveness == wslock.Alive
		}
		for _, a := range l.Waiters {
			lane.Waiters = append(lane.Waiters, attempt(a))
			if a.Liveness != wslock.Dead {
				v.Counts.Queued++
			}
			live = live || a.Liveness == wslock.Alive
		}
		if held {
			v.Counts.Held++
		}
		if live {
			v.Counts.Live++
		}
		v.Lanes = append(v.Lanes, lane)
	}
	for _, g := range s.Remote {
		group := remoteLockView{Profile: g.Profile, Lanes: g.Lanes, Attempts: []remoteLockAttemptView{}}
		for _, a := range g.Attempts {
			group.Attempts = append(group.Attempts, remoteLockAttemptView{a.Domain, a.ExecID, a.Owner, a.Lane, a.State, a.Position, a.Holder, a.Notice})
		}
		v.Remote = append(v.Remote, group)
		v.Counts.Remote += len(g.Attempts)
	}
	return v
}
