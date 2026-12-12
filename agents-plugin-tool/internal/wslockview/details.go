package wslockview

import (
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

// Details is display metadata from the hosted launch and controller payload clock.
// No lookup here calls Hosted: Hosted itself reads this projection under its lock.
type Details struct {
	CallReason   string   `json:"call_reason,omitempty"`
	Command      string   `json:"command,omitempty"`
	Cwd          string   `json:"cwd,omitempty"`
	EnqueuedAt   int64    `json:"enqueued_at,omitempty"`
	StartedAt    int64    `json:"started_at,omitempty"`
	TimeoutSec   int      `json:"timeout_sec,omitempty"`
	SyncDirs     []string `json:"sync_dirs,omitempty"`
	FetchPaths   []string `json:"fetch_paths,omitempty"`
	JobBreakaway bool     `json:"job_breakaway,omitempty"`
	// RequestedLane/LaneFallback come from the controller wake: the attempt's
	// lane is the "default" pool it fell back to from this undeclared lane.
	RequestedLane string `json:"requested_lane,omitempty"`
	LaneFallback  bool   `json:"lane_fallback,omitempty"`
}

func (d Details) clone() Details {
	d.SyncDirs = append([]string(nil), d.SyncDirs...)
	d.FetchPaths = append([]string(nil), d.FetchPaths...)
	return d
}
func (p *Projector) details(domain string) Details {
	w := p.wakes[domain].Details.clone()
	if m, ok := p.own[domain]; ok {
		w.CallReason = m.CallReason
		if w.Command == "" {
			w.Command = m.Command
		}
		if w.Cwd == "" {
			w.Cwd = m.Cwd
		}
		if w.TimeoutSec == 0 {
			w.TimeoutSec = m.TimeoutSec
		}
		if len(w.SyncDirs) == 0 {
			w.SyncDirs = append([]string(nil), m.Sync...)
		}
		if len(w.FetchPaths) == 0 {
			w.FetchPaths = append([]string(nil), m.Fetch...)
		}
		// Hosted StartedAt is the controller launch, not the payload start.
		if w.EnqueuedAt == 0 {
			w.EnqueuedAt = m.StartedAt
		}
		if !w.JobBreakaway && m.JobBreakaway {
			w.JobBreakaway = true
		}
	}
	return w
}

var _ execjob.LockOutcomeSource = (*Projector)(nil)

// LockOutcome reads attribution without refreshing or calling Hosted.
func (p *Projector) LockOutcome(domain string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if inflight, ok := p.fenced[domain]; ok && !inflight {
		return wslock.OutcomeFenced
	}
	return ""
}

// Fencing reports display state only: an operator fence is pending, or it
// succeeded and the attempt is still projected. LockOutcome alone attributes.
func (p *Projector) Fencing(domain string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, marked := p.fenced[domain]
	return marked
}

// BeginFence publishes display state before OS/SSH work. EndFence commits
// attribution only after success.
func (p *Projector) BeginFence(domain string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.closed {
		return false
	}
	// Only a bounded number of concurrent operator actions can be retained.
	if inflight, ok := p.fenced[domain]; inflight || !ok && len(p.fenced) >= 4096 {
		return false
	}
	_, marked := p.fenced[domain]
	p.rememberHUDMeta(domain)
	p.fenced[domain] = true
	if !marked {
		p.bump()
	}
	return true
}
func (p *Projector) EndFence(domain string, success bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.publishHUD()
	if p.closed {
		return
	}
	p.rememberHUDMeta(domain)
	inflight, marked := p.fenced[domain]
	if !success {
		delete(p.fenced, domain)
	} else if _, ok := p.fenced[domain]; ok {
		p.fenced[domain] = false
	}
	p.forgetFences(p.state)
	if _, remains := p.fenced[domain]; marked && (inflight || !remains) {
		p.bump()
	}
}
func (p *Projector) forgetFences(next State) {
	present := map[string]bool{}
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
		}
	}
	for id, inflight := range p.fenced {
		if _, own := p.own[id]; !own && !present[id] && !inflight {
			p.rememberHUDMeta(id)
			delete(p.fenced, id)
		}
	}
}

// Changed invalidates the same memory-only revision for a history mutation.
// It starts no timer and never scans the lock root.
func (p *Projector) Changed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.bump()
	}
}
func (p *Projector) bump() {
	p.state.Revision++
	close(p.changed)
	p.changed = make(chan struct{})
}

// TerminalWake accepts the shipped controller spellings and the release alias.
func TerminalWake(event string) bool {
	return event == "released" || event == "canceled" || event == "release"
}

// CountFileIO measures held-root listings and protocol observer operations.
// Like wslock.CountFileIO it excludes OS process-liveness syscalls.
func (p *Projector) CountFileIO() (rootListings uint64, lanes wslock.FileIO) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.lanes {
		if c, ok := l.(interface{ CountFileIO() wslock.FileIO }); ok {
			v := c.CountFileIO()
			lanes.Opens += v.Opens
			lanes.Reads += v.Reads
			lanes.Writes += v.Writes
			lanes.Renames += v.Renames
			lanes.Unlinks += v.Unlinks
			lanes.Stats += v.Stats
			lanes.Listings += v.Listings
			lanes.Touches += v.Touches
			lanes.Closes += v.Closes
			lanes.Mkdirs += v.Mkdirs
		}
	}
	return p.rootListings, lanes
}
