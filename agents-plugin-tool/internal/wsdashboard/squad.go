package wsdashboard

import (
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsflowmode"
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
	hook          atomic.Pointer[func()]
	fingerprintMu sync.Mutex
	fingerprints  map[string]squadSessionStamp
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
	// Election work counters exclude the linear membership/facts pass.
	electionCandidates, electionOrderEntries int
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

func sessionActiveWorkflowMode(meta AgentSessionMeta) string {
	if meta.WorkflowModeActive != "" {
		return meta.WorkflowModeActive
	}
	if meta.WorkflowModeApplied != "" {
		return meta.WorkflowModeApplied
	}
	return meta.WorkflowModeEffective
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
	if meta, ok := d.agentSessionMeta(reg.ReplyID); ok && sessionActiveWorkflowMode(meta) == string(wsflowmode.ModeVanilla) {
		return false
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

	// Retained history supplies parent/lifecycle facts only.
	facts := railFacts{rows: map[string]railFact{}, groups: map[string][]string{}}
	members := map[string]railMembership{}
	for ws, ms := range grouped.byWS {
		var live []railMembership
		for _, m := range ms {
			s := m.in.Session
			reg := s.Registration
			if rec, ok := d.agentRecord(s.ReplyID); ok {
				reg = registrationClosedAt(reg, rec.ClosedAt)
			}
			lc := DeriveSessionLifecycle(reg, s.Hidden, now)
			active := lc == SessionActiveOn || lc == SessionAsleep || lc == SessionStopped
			group := ws + "\x00" + m.path
			facts.rows[s.ReplyID] = railFact{WS: ws, Group: group, Live: active}
			if active {
				live = append(live, m)
			}
		}
		sort.SliceStable(live, func(i, j int) bool {
			a, b := live[i].in.Session, live[j].in.Session
			if a.RegisteredAt != b.RegisteredAt {
				return a.RegisteredAt < b.RegisteredAt
			}
			return a.ReplyID < b.ReplyID
		})
		for _, m := range live {
			id := m.in.Session.ReplyID
			f := facts.rows[id]
			f.Pos = len(facts.groups[f.Group])
			facts.rows[id] = f
			facts.groups[f.Group] = append(facts.groups[f.Group], id)
			members[id] = m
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
	orders := map[string]squadOrder{}
	for _, ids := range facts.groups {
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
		if len(eligible) == 0 {
			continue
		}
		order, ok := orders[scope.ws]
		if !ok {
			order = newSquadOrder(scope)
			orders[scope.ws] = order
			if scope.w != nil {
				snap.electionOrderEntries += len(scope.w.Order)
			}
		}
		snap.electionCandidates += len(eligible)
		leader := order.leader(scope, eligible)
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

// squadOrder indexes the immutable layout once per workspace. Rail rendering
// keeps layoutScope.rank unchanged; this is its election-only equivalent.
type squadOrder struct {
	ranks map[string]int
	stars map[string]bool
}

func newSquadOrder(s layoutScope) squadOrder {
	o := squadOrder{ranks: map[string]int{}, stars: map[string]bool{}}
	if s.w != nil {
		for i, id := range s.w.Order {
			if _, exists := o.ranks[id]; !exists {
				o.ranks[id] = i
			}
		}
		for _, id := range s.w.Stars {
			o.stars[id] = true
		}
	}
	return o
}
func (o squadOrder) rank(s layoutScope, id string) int {
	if s.w == nil {
		return -1
	}
	own, ok := o.ranks[id]
	if !ok {
		own = -1
	}
	p := s.parent(id)
	if p != "" && !s.f.rows[p].Live && own < 0 {
		if s.f.rows[p].Group != s.f.rows[id].Group {
			return -2
		}
		if rank, ok := o.ranks[p]; ok {
			return rank
		}
		return -1
	}
	if own < 0 && s.f.rows[id].Live && p == "" {
		return len(s.w.Order)
	}
	return own
}
func (o squadOrder) leader(s layoutScope, eligible map[string]bool) string {
	best := ""
	bestRank := 0
	for id := range eligible {
		rank := o.rank(s, id)
		if best == "" || (o.stars[id] && !o.stars[best]) ||
			(o.stars[id] == o.stars[best] && (rank < bestRank ||
				(rank == bestRank && s.f.rows[id].Pos < s.f.rows[best].Pos))) {
			best, bestRank = id, rank
		}
	}
	return best
}

// Fingerprints contain projection inputs only, never activity timestamps or
// HeartbeatAt. Live captures heartbeat resurrection; expiry uses the snapshot's
// stored deadline. The map has one entry per observed index session.
type squadSessionStamp struct {
	value    squadFingerprint
	deadline int64
}

type squadFingerprint struct {
	Unlisted, Agent, Hidden, Hosted, HostStopped, Live                                 bool
	ParentReplyID, Project, GitCommonDir, RegisteredAt, EndedAt, HostExitReason, Label string
	Lifecycle                                                                          SessionLifecycle
	Record, Lead, Parent, Mini, Card                                                   bool
	CompanionRole, ClosedAt, WorkflowModeActive                                        string
}

func (d *Daemon) squadSessionChanged(id string) {
	d.squad.fingerprintMu.Lock()
	var f squadFingerprint
	var exists bool
	var deadline int64
	now := time.Now()
	if d.index != nil && d.index.opts.Now != nil {
		now = d.index.opts.Now()
	}
	if d.index != nil {
		s, ok := d.index.PeekSession(id)
		exists = ok
		if ok {
			if !s.Hosted {
				if at, err := time.Parse(time.RFC3339Nano, s.HeartbeatAt); err == nil {
					deadline = at.Add(LiveWindow).UnixNano() + 1
				}
			}
			r := s.Registration
			f = squadFingerprint{
				Unlisted: r.Unlisted, Agent: r.Agent, Hidden: s.Hidden, Hosted: r.Hosted,
				HostStopped: r.HostStopped, Live: r.Hosted || r.Live(now), ParentReplyID: r.ParentReplyID,
				Project: r.Project, GitCommonDir: r.GitCommonDir, RegisteredAt: r.RegisteredAt,
				EndedAt: r.EndedAt, HostExitReason: r.HostExitReason, Label: s.Label,
				Mini: d.isMiniSession(id), Card: d.cardBound != nil && d.cardBound(id),
			}
			if rec, ok := d.agentRecord(id); ok {
				f.Record, f.Lead, f.Parent = true, rec.Lead, rec.Parent != nil
				f.CompanionRole, f.ClosedAt = rec.CompanionRole, rec.ClosedAt
				r = registrationClosedAt(r, rec.ClosedAt)
			}
			if meta, ok := d.agentSessionMeta(id); ok {
				f.WorkflowModeActive = sessionActiveWorkflowMode(meta)
			}
			f.Lifecycle = DeriveSessionLifecycle(r, s.Hidden, now)
		}
	}
	old, had := d.squad.fingerprints[id]
	// Compare against the old liveness deadline even when no index event
	// arrived at expiry. A later heartbeat must revive a clean empty snapshot.
	if old.deadline != 0 && now.UnixNano() >= old.deadline {
		old.value.Live = false
		old.value.Lifecycle = SessionPendingDeletion
	}
	changed := had != exists || (exists && old.value != f)
	if exists {
		if d.squad.fingerprints == nil {
			d.squad.fingerprints = map[string]squadSessionStamp{}
		}
		d.squad.fingerprints[id] = squadSessionStamp{value: f, deadline: deadline}
	} else {
		delete(d.squad.fingerprints, id)
	}
	d.squad.fingerprintMu.Unlock()
	if changed {
		d.squadDirty()
	}
}
