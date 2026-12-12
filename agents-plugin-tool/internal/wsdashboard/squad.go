package wsdashboard

import (
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// The Squad Leader: per worktree, the topmost active, top-level, ordinary
// lead in the rail's effective order. The daemon owns one projection of it,
// shared by the rail badge (RailRow.SquadLeader) and the hosted runner's
// ambient <ws:squad> context (SquadFor). The projection reads memory only —
// index sessions, runner records, the rail layout, and the rail lister's
// cached worktree lists — and is rebuilt lazily on the first read after a
// dirty mark or after the earliest stored liveness deadline passes, never
// by a timer.

// SquadAttr is one extension attribute of a session's <ws:squad> element,
// rendered after the base attributes and covered by the delivered digest.
type SquadAttr struct {
	Name  string
	Value string
}

// SquadView is one eligible session's squad context: which worktree it
// belongs to and who leads it. WorktreeKey identifies the worktree (its
// canonical admission path key, or a plain folder's) for change detection
// and is never rendered; Worktree is the display name (the path's base).
// LeaderID and LeaderLabel name the elected leader, which is the recipient
// itself when it leads. Attrs and Addendum are the extension seams: extra
// attributes and extra body lines, both part of the delivered digest.
type SquadView struct {
	WorktreeKey string
	Worktree    string
	LeaderID    string
	LeaderLabel string
	Attrs       []SquadAttr
	Addendum    []string
}

// squadState is the daemon's squad projection: the current snapshot, the
// dirty mark that invalidates it, and the change hook.
type squadState struct {
	// hook is the change hook (SetSquadChanged), called without blocking
	// and with no lock held.
	hook atomic.Pointer[func()]
	// dirty marks the snapshot stale; the next read rebuilds it.
	dirty atomic.Bool
	// mu serializes rebuilds; reads of a clean snapshot take no lock.
	mu sync.Mutex
	// snap is the current snapshot; nil before the first build.
	snap atomic.Pointer[squadSnapshot]
}

// squadSnapshot is one built projection: each eligible session's view, by
// reply id, and the earliest instant a non-hosted member's liveness lapses
// (zero when none), after which the next read rebuilds.
type squadSnapshot struct {
	views    map[string]SquadView
	deadline int64 // unix nanoseconds; 0 = none
}

// SquadFor answers the squad context of one session: ok is false when the
// session is not eligible (not an active, top-level, ordinary lead) or its
// worktree identity is unresolved. It reads memory only.
func (d *Daemon) SquadFor(replyID string) (SquadView, bool) {
	if d == nil || replyID == "" {
		return SquadView{}, false
	}
	snap := d.squadSnapshot()
	if snap == nil {
		return SquadView{}, false
	}
	v, ok := snap.views[replyID]
	return v, ok
}

// SetSquadChanged installs the hook called, without blocking and with no
// lock held, when any session's squad context may have changed. The hook
// must only schedule work (the runner debounces it); nil removes it.
func (d *Daemon) SetSquadChanged(fn func()) {
	if d == nil {
		return
	}
	if fn == nil {
		d.squad.hook.Store(nil)
		return
	}
	d.squad.hook.Store(&fn)
}

// squadDirty marks the projection stale and announces a possible change.
// Callers: an index change of any session (sessionChanged), a committed
// rail layout change, a visibility change, and a worktree list read.
func (d *Daemon) squadDirty() {
	if d == nil {
		return
	}
	d.squad.dirty.Store(true)
	if fn := d.squad.hook.Load(); fn != nil {
		(*fn)()
	}
}

// squadIdentity consumes registration evidence and passive memo entries only.
func squadIdentity(reg Registration) (string, bool) {
	if reg.GitCommonDir != "" {
		c := filepath.Clean(reg.GitCommonDir)
		if filepath.Base(c) == ".git" {
			return filepath.Dir(c), true
		}
		return "", true
	}
	if v, ok := railFallbacks.Load(reg.Project); ok {
		return v.(string), true
	}
	return "", false
}

func (d *Daemon) squadEligible(s Session, scope layoutScope, resolved bool, now time.Time) bool {
	reg := s.Registration
	if !resolved || s.Hidden || reg.Unlisted || reg.Agent || reg.ParentReplyID != "" ||
		d.isMiniSession(reg.ReplyID) || (d.cardBound != nil && d.cardBound(reg.ReplyID)) || scope.child(reg.ReplyID) {
		return false
	}
	if rec, ok := d.agentRecord(reg.ReplyID); ok {
		if !rec.Lead || rec.Parent != nil || rec.CompanionRole != "" {
			return false
		}
		reg = registrationClosedAt(reg, rec.ClosedAt)
	}
	switch DeriveSessionLifecycle(reg, s.Hidden, now) {
	case SessionActiveOn, SessionAsleep, SessionStopped:
		return true
	}
	return false
}

func (d *Daemon) squadSnapshot() *squadSnapshot {
	now := time.Now()
	if d.index != nil && d.index.opts.Now != nil {
		now = d.index.opts.Now()
	}
	valid := func(s *squadSnapshot) bool {
		return s != nil && !d.squad.dirty.Load() && (s.deadline == 0 || now.UnixNano() < s.deadline)
	}
	if s := d.squad.snap.Load(); valid(s) {
		return s
	}
	d.squad.mu.Lock()
	if s := d.squad.snap.Load(); valid(s) {
		d.squad.mu.Unlock()
		return s
	}
	// Clear before building so concurrent publication re-dirties this build.
	d.squad.dirty.Store(false)
	snap, wanted, unresolved := d.buildSquad(now)
	d.squad.snap.Store(snap)
	d.squad.mu.Unlock()
	// Callbacks may invoke the hook: no projection lock may be held here.
	if d.rail != nil {
		d.rail.squadLists(wanted, unresolved)
	}
	return snap
}

func (d *Daemon) buildSquad(now time.Time) (*squadSnapshot, map[string][]Registration, []Registration) {
	snap := &squadSnapshot{views: map[string]SquadView{}}
	wanted := map[string][]Registration{}
	var unresolved []Registration
	if d.index == nil {
		return snap, wanted, nil
	}
	repos := map[string]railRepo{}
	if d.rail != nil {
		d.rail.mu.Lock()
		for k, v := range d.rail.repos {
			repos[k] = v
		}
		d.rail.mu.Unlock()
	}
	var inputs []railInput
	known := map[string]bool{}
	sessions := d.index.Sessions()

	for _, s := range sessions {
		if s.Unlisted || d.isMiniSession(s.ReplyID) {
			continue
		}
		root, ok := squadIdentity(s.Registration)
		known[s.ReplyID] = ok
		// Keep only potential hot members' repository lists alive. Ended
		// history supplies layout facts, never background discovery work.
		if d.squadEligible(s, layoutScope{}, true, now) {
			if !ok {
				unresolved = append(unresolved, s.Registration)
			}
			if root != "" {
				wanted[root] = append(wanted[root], s.Registration)
			}
		}
		inputs = append(inputs, railInput{Session: s, Repo: root})
	}
	grouped := groupRailMembership(inputs, repos, d.workspaces.workspaces())
	// A newly observed unlisted worktree requests one background refresh even
	// when its repository already has a completed (older) worktree list.
	for _, ms := range grouped.byWS {
		for _, m := range ms {
			if known[m.in.Session.ReplyID] && m.in.Repo != "" && !m.resolved &&
				d.squadEligible(m.in.Session, layoutScope{}, true, now) {
				unresolved = append(unresolved, m.in.Session.Registration)
			}
		}
	}

	// Canonical workspace spelling follows the rail's index order; Pos follows
	// its live-row sort, independent of heartbeats or retained historical pages.
	for _, ms := range grouped.byWS {
		sort.SliceStable(ms, func(i, j int) bool {
			a, b := ms[i].in.Session, ms[j].in.Session
			if a.RegisteredAt != b.RegisteredAt {
				return a.RegisteredAt < b.RegisteredAt
			}
			return a.ReplyID < b.ReplyID
		})
	}
	facts := railFacts{rows: map[string]railFact{}, groups: map[string][]string{}}
	members := map[string]railMembership{}
	// Live rows precede ended rows, as in railFactsOf.
	for _, live := range []bool{true, false} {
		for ws, ms := range grouped.byWS {
			for _, m := range ms {
				s := m.in.Session
				reg := s.Registration
				if rec, ok := d.agentRecord(s.ReplyID); ok {
					reg = registrationClosedAt(reg, rec.ClosedAt)
				}
				lc := DeriveSessionLifecycle(reg, s.Hidden, now)
				active := lc == SessionActiveOn || lc == SessionAsleep || lc == SessionStopped
				if active != live {
					continue
				}
				group := ws + "\x00" + m.path
				facts.rows[s.ReplyID] = railFact{WS: ws, Group: group, Live: active, Pos: len(facts.groups[group])}
				facts.groups[group] = append(facts.groups[group], s.ReplyID)
				members[s.ReplyID] = m
			}
		}
	}
	doc := &railLayoutDoc{}
	if d.layout != nil {
		d.layout.mu.Lock()
		if d.layout.doc != nil {
			doc = d.layout.doc
		}
		d.layout.mu.Unlock()
	}
	for group, ids := range facts.groups {
		if len(ids) == 0 {
			continue
		}
		scope := doc.scope(facts.rows[ids[0]].WS, facts, false)
		eligible := map[string]bool{}
		for _, id := range ids {
			m := members[id]
			if d.squadEligible(m.in.Session, scope, known[id] && m.resolved, now) {
				eligible[id] = true
				if !m.in.Session.Hosted {
					if at, err := time.Parse(time.RFC3339Nano, m.in.Session.HeartbeatAt); err == nil {
						// Live is inclusive; expire immediately beyond its boundary.
						deadline := at.Add(LiveWindow).UnixNano() + 1
						if snap.deadline == 0 || deadline < snap.deadline {
							snap.deadline = deadline
						}
					}
				}
			}
		}
		leader := ""
		for _, id := range scope.effectiveSeq(group) {
			if facts.rows[id].Live && eligible[id] {
				leader = id
				break
			}
		}
		if leader == "" {
			continue
		}
		m := members[leader]
		v := SquadView{WorktreeKey: admissionPathKey(m.path), Worktree: filepath.Base(m.path), LeaderID: leader, LeaderLabel: m.in.Session.Label}
		for id := range eligible {
			snap.views[id] = v
		}
	}
	return snap, wanted, unresolved
}
