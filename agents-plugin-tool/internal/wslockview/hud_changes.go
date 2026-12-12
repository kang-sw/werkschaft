package wslockview

import (
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
)

// The count cap permits two 4096-domain bursts; the byte cap holds 7710 changes
// with 36-byte UUID domains. Accounting includes 32 bytes per entry (the revision
// and string header, rounded up), plus owned domain bytes. Oversized domains
// invalidate cursors without being retained. This journal never owns job rows,
// wake payloads, or cleanup proofs.
const (
	hudLockMaxChanges = 8192
	hudLockMaxBytes   = 512 << 10
	hudLockEntryBytes = 32
)

type hudLockChange struct {
	revision uint64
	domain   string
}

type hudLockJournal struct {
	revision, floor uint64
	entries         []hudLockChange
	head, count     int
	bytes           int
	changed         chan struct{}
	metaBefore      map[string]hudLockMeta
	statusChanges   map[hudLockKey]hudLockStatusChange
}

type hudLockMeta struct {
	enqueued             int64
	notice, terminalLane string
	terminalState        string
	fencing, attributed  bool
}

type hudLockKey struct{ lane, domain string }
type hudLockStatus struct {
	state    string
	position int
}
type hudLockStatusChange struct{ before, after hudLockStatus }

var _ execjob.HUDLockSource = (*Projector)(nil)

// HUDLockChanges atomically reads the retained change window and subscribes
// to the next HUD change. Reading neither drains entries nor refreshes lanes.
func (p *Projector) HUDLockChanges(after uint64) (revision uint64, domains []string, overflow bool, changed <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	j := &p.hud
	if after < j.floor || after > j.revision {
		return j.revision, nil, true, j.changed
	}
	if after == j.revision {
		return j.revision, nil, false, j.changed
	}
	seen := make(map[string]bool)
	for i := j.count - 1; i >= 0; i-- {
		e := j.entries[(j.head+i)%hudLockMaxChanges]
		if e.revision <= after {
			break
		}
		if !seen[e.domain] {
			seen[e.domain] = true
			domains = append(domains, e.domain)
		}
	}
	sort.Strings(domains)
	return j.revision, domains, false, j.changed
}

// HUDLockRevision reads only the HUD revision, independently of Watch counts.
func (p *Projector) HUDLockRevision() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hud.revision
}

func (p *Projector) hudMeta(domain string) hudLockMeta {
	w, own := p.wakes[domain], p.own[domain]
	m := hudLockMeta{enqueued: w.EnqueuedAt}
	if m.enqueued == 0 {
		m.enqueued = own.StartedAt
	}
	if own.Profile != "" {
		m.notice = w.Notice
		if w.Profile == own.Profile && w.Lane == own.Lane && TerminalWake(w.Event) {
			m.terminalLane, m.terminalState = own.Lane, "done"
			if w.Event == "canceled" {
				m.terminalState = "stopped"
			}
		}
	}
	inflight, marked := p.fenced[domain]
	m.fencing, m.attributed = marked, marked && !inflight
	return m
}

// Remember only directly mutated domains. In particular, hot wakes never copy
// durableCleanup, fenced, or retained Hosted job sets. Publish runs once before
// the enclosing public method releases p.mu, even when its snapshot fails.
func (p *Projector) rememberHUDMeta(domain string) {
	if p.hud.metaBefore == nil {
		p.hud.metaBefore = make(map[string]hudLockMeta)
	}
	if _, ok := p.hud.metaBefore[domain]; !ok {
		p.hud.metaBefore[domain] = p.hudMeta(domain)
	}
}

// Reduce only the already projected attempts, never retained job history.
// First match wins, matching cachedStatus's remote/local and holder ordering.
func hudStatuses(s State) map[hudLockKey]hudLockStatus {
	statuses := make(map[hudLockKey]hudLockStatus)
	put := func(lane, domain, state string, position int) {
		key := hudLockKey{lane, domain}
		if _, ok := statuses[key]; !ok {
			statuses[key] = hudLockStatus{state, position}
		}
	}
	for _, g := range s.Remote {
		for _, a := range g.Attempts {
			put(a.Lane, a.Domain, a.State, a.Position)
		}
	}
	for _, l := range s.Lanes {
		for _, a := range l.Holders {
			put(l.Name, a.Domain, "running", 0)
		}
		for _, a := range l.Waiters {
			put(l.Name, a.Domain, "queued", a.Position)
		}
	}
	return statuses
}

func (p *Projector) rememberHUDProjection(next State) {
	before, after := hudStatuses(p.state), hudStatuses(next)
	remember := func(key hudLockKey, old, current hudLockStatus) {
		if old == current {
			return
		}
		if p.hud.statusChanges == nil {
			p.hud.statusChanges = make(map[hudLockKey]hudLockStatusChange)
		}
		change, ok := p.hud.statusChanges[key]
		if !ok {
			change.before = old
		}
		change.after = current
		p.hud.statusChanges[key] = change
	}
	for key, old := range before {
		remember(key, old, after[key])
	}
	for key, current := range after {
		if _, ok := before[key]; !ok {
			remember(key, hudLockStatus{}, current)
		}
	}
}

func (p *Projector) publishHUD() {
	if len(p.hud.metaBefore) == 0 && len(p.hud.statusChanges) == 0 {
		return
	}
	changed := make(map[string]bool)
	for domain, before := range p.hud.metaBefore {
		if before != p.hudMeta(domain) {
			changed[domain] = true
		}
	}
	for key, change := range p.hud.statusChanges {
		if change.before != change.after {
			changed[key.domain] = true
		}
	}
	p.hud.metaBefore, p.hud.statusChanges = nil, nil
	if len(changed) == 0 || p.closed {
		return
	}
	for domain := range changed {
		p.appendHUDChange(domain)
	}
	close(p.hud.changed)
	p.hud.changed = make(chan struct{})
}

func (p *Projector) appendHUDChange(domain string) {
	j := &p.hud
	j.revision++
	size := hudLockEntryBytes + len(domain)
	for j.count > 0 && (j.count == hudLockMaxChanges || j.bytes+size > hudLockMaxBytes) {
		e := &j.entries[j.head]
		j.floor = e.revision
		j.bytes -= hudLockEntryBytes + len(e.domain)
		*e = hudLockChange{}
		j.head = (j.head + 1) % hudLockMaxChanges
		j.count--
	}
	if size > hudLockMaxBytes {
		j.floor = j.revision
		return
	}
	if j.entries == nil {
		j.entries = make([]hudLockChange, hudLockMaxChanges)
	}
	j.entries[(j.head+j.count)%hudLockMaxChanges] = hudLockChange{j.revision, strings.Clone(domain)}
	j.count++
	j.bytes += size
}
