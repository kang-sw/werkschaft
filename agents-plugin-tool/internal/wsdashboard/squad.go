package wsdashboard

import (
	"sync"
	"sync/atomic"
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

// squadSnapshot returns the current projection, rebuilding it when dirty or
// past its liveness deadline. Phase 1 implements the build.
func (d *Daemon) squadSnapshot() *squadSnapshot {
	return d.squad.snap.Load()
}
