package wsdashboard

import (
	"context"
	"sync"
	"time"
)

// RailVirtualGroup is one named virtual group as rendered in the virtual zone.
type RailVirtualGroup struct {
	ID       string
	Name     string
	Position int
	Rows     []RailRow
	Count    int
}

// railVirtualMigrationReserved reports a presentation-only pre-registration
// migration destination row. Its reserved reply ID is not indexed yet, so the
// physical rail keeps it visible without treating it as a live session.
func railVirtualMigrationReserved(r *RailRow) bool {
	return r != nil && r.MigrationReserved
}

// railVirtualFactsOf reads assignment eligibility from the ordered rail view
// (before presentation partitioning): only live, admitted, top-level roots
// are eligible; children, ended/archived rows, pending/rejected workspaces,
// and unadmitted worktrees are classified for stable refusals. Unindexed
// migration-reserved destination rows are not live sessions and stay unknown.
func railVirtualFactsOf(view RailView, workspacesEnabled bool) railVirtualFacts {
	f := railVirtualFacts{kinds: map[string]railVirtualSessionKind{}}
	var mark func([]RailRow, railVirtualSessionKind)
	mark = func(rows []RailRow, kind railVirtualSessionKind) {
		for i := range rows {
			r := &rows[i]
			if railVirtualMigrationReserved(r) {
				continue
			}
			if r.ReplyID != "" {
				if _, exists := f.kinds[r.ReplyID]; !exists {
					f.kinds[r.ReplyID] = kind
				}
			}
			if len(r.Children) > 0 {
				mark(r.Children, railVirtualChild)
			}
		}
	}
	markWorkspace := func(ws RailWorkspace, admitted bool) {
		if !ws.Repo {
			for i := range ws.Sessions {
				r := &ws.Sessions[i]
				if railVirtualMigrationReserved(r) {
					continue
				}
				kind := railVirtualEligible
				if r.Child {
					kind = railVirtualChild
				} else if !admitted {
					kind = railVirtualUnadmitted
				}
				if r.ReplyID != "" {
					f.kinds[r.ReplyID] = kind
				}
				if len(r.Children) > 0 {
					mark(r.Children, railVirtualChild)
				}
			}
			mark(ws.Ended, railVirtualEnded)
			mark(ws.Archived, railVirtualEnded)
			return
		}
		for i := range ws.Worktrees {
			wt := &ws.Worktrees[i]
			wtAdmitted := admitted && (wt.Admission == "" || wt.Admission == "admitted")
			for j := range wt.Sessions {
				r := &wt.Sessions[j]
				if railVirtualMigrationReserved(r) {
					continue
				}
				kind := railVirtualEligible
				if r.Child {
					kind = railVirtualChild
				} else if !wtAdmitted {
					kind = railVirtualUnadmitted
				}
				if r.ReplyID != "" {
					f.kinds[r.ReplyID] = kind
				}
				if len(r.Children) > 0 {
					mark(r.Children, railVirtualChild)
				}
			}
			mark(wt.Ended, railVirtualEnded)
			mark(wt.Archived, railVirtualEnded)
		}
	}
	for _, ws := range view.Workspaces {
		admitted := !workspacesEnabled || ws.Stored
		markWorkspace(ws, admitted)
	}
	// Pending and rejected workspaces are presentation partitions; their rows
	// are never assignable.
	for _, ws := range view.PendingWorkspaces {
		markWorkspace(ws, false)
	}
	for _, ws := range view.RejectedWorkspaces {
		markWorkspace(ws, false)
	}
	return f
}

// projectRailVirtualGroups fills the server-side virtual projection from the
// cached store snapshot and the canonical ordered view. It marks eligible
// physical root rows with origin data and any live assignment, computes the
// physical workspace/worktree assigned-empty state, and never touches disk.
func projectRailVirtualGroups(view *RailView, snap railVirtualGroupsSnapshot, workspacesEnabled bool) {
	if view == nil {
		return
	}
	view.VirtualGen = snap.Gen
	view.VirtualGroups = nil
	eligible := map[string]*RailRow{}
	assigned := map[string]bool{}
	workspaceStats := make([]struct {
		live, assigned int
		blocked        bool
	}, len(view.Workspaces))
	worktreeStats := make([][]struct {
		live, assigned int
		blocked        bool
	}, len(view.Workspaces))

	setOrigin := func(r *RailRow, wsName, wsPath, branch string) {
		if r == nil {
			return
		}
		if wsName == "" {
			wsName = lastElem(wsPath)
		}
		r.OriginFolder = wsName
		r.OriginPath = wsPath
		r.OriginBranch = branch
		r.OriginTooltip = wsPath
		if branch != "" {
			r.OriginTooltip = wsPath + " | " + branch
		}
		r.VirtualEligible = true
	}
	for wi := range view.Workspaces {
		ws := &view.Workspaces[wi]
		wsName := ws.Name
		if wsName == "" {
			wsName = lastElem(ws.Path)
		}
		admitted := !workspacesEnabled || ws.Stored
		stats := &workspaceStats[wi]
		if !ws.Repo {
			for i := range ws.Sessions {
				r := &ws.Sessions[i]
				if railVirtualMigrationReserved(r) {
					if admitted {
						// A visible preparing row blocks the assigned-empty
						// placeholder that would hide physical rows.
						stats.blocked = true
					}
					continue
				}
				if r.Child || !admitted {
					continue
				}
				setOrigin(r, wsName, ws.Path, "")
				eligible[r.ReplyID] = r
				stats.live++
			}
			if len(ws.Ended) > 0 || len(ws.Archived) > 0 {
				stats.blocked = true
			}
			ws.VirtualLiveRoots = stats.live
			continue
		}
		worktreeStats[wi] = make([]struct {
			live, assigned int
			blocked        bool
		}, len(ws.Worktrees))
		for j := range ws.Worktrees {
			wt := &ws.Worktrees[j]
			wstats := &worktreeStats[wi][j]
			wtAdmitted := admitted && (wt.Admission == "" || wt.Admission == "admitted")
			if !wtAdmitted {
				if len(wt.Sessions) > 0 || len(wt.Ended) > 0 || len(wt.Archived) > 0 {
					wstats.blocked = true
					stats.blocked = true
				}
				continue
			}
			branch := wt.Branch
			if wt.Detached {
				branch = ""
			}
			for i := range wt.Sessions {
				r := &wt.Sessions[i]
				if railVirtualMigrationReserved(r) {
					if wtAdmitted {
						wstats.blocked = true
						stats.blocked = true
					}
					continue
				}
				if r.Child || !wtAdmitted {
					continue
				}
				setOrigin(r, wsName, ws.Path, branch)
				eligible[r.ReplyID] = r
				wstats.live++
				stats.live++
			}
			if len(wt.Ended) > 0 || len(wt.Archived) > 0 {
				wstats.blocked = true
				stats.blocked = true
			}
			wt.VirtualLiveRoots = wstats.live
		}
		ws.VirtualLiveRoots = stats.live
	}
	// Build groups in stored order; only live admitted top-level roots render.
	// Ended/archived/nested assignments stay stored as dormant.
	for _, g := range snap.Groups {
		if g == nil {
			continue
		}
		vg := RailVirtualGroup{ID: g.ID, Name: g.Name, Position: g.Position}
		for _, rid := range g.Members {
			r := eligible[rid]
			if r == nil || assigned[rid] {
				continue
			}
			assigned[rid] = true
			r.VirtualGroup = g.ID
			cp := *r
			cp.VirtualGroup = g.ID
			cp.Children = append([]RailRow(nil), r.Children...)
			vg.Rows = append(vg.Rows, cp)
		}
		vg.Count = len(vg.Rows)
		view.VirtualGroups = append(view.VirtualGroups, vg)
	}
	// Physical assigned-empty state: a workspace/worktree keeps its header and
	// shows the assigned placeholder only when every live root is assigned and
	// no other physical content (ended/archived folds, unadmitted worktrees)
	// remains.
	for wi := range view.Workspaces {
		ws := &view.Workspaces[wi]
		stats := &workspaceStats[wi]
		if !ws.Repo {
			for i := range ws.Sessions {
				r := &ws.Sessions[i]
				if !railVirtualMigrationReserved(r) && r.VirtualGroup != "" {
					stats.assigned++
				}
			}
			ws.VirtualAssigned = stats.assigned
			ws.VirtualAllAssigned = stats.live > 0 && stats.assigned == stats.live && !stats.blocked
			continue
		}
		totalAssigned := 0
		for j := range ws.Worktrees {
			wt := &ws.Worktrees[j]
			wstats := &worktreeStats[wi][j]
			for i := range wt.Sessions {
				if !railVirtualMigrationReserved(&wt.Sessions[i]) && wt.Sessions[i].VirtualGroup != "" {
					wstats.assigned++
				}
			}
			wt.VirtualAssigned = wstats.assigned
			wt.VirtualAllAssigned = wstats.live > 0 && wstats.assigned == wstats.live && !wstats.blocked
			totalAssigned += wstats.assigned
		}
		ws.VirtualAssigned = totalAssigned
		ws.VirtualAllAssigned = stats.live > 0 && totalAssigned == stats.live && !stats.blocked
	}
}

// railVirtualRetainCache caches dormant catalog membership by catalog epoch
// so unrelated virtual-group edits do not re-read historical rows.
type railVirtualRetainCache struct {
	mu    sync.Mutex
	epoch uint64
	known map[string]bool
	// fences tracks per-ID invalidation generations for lookups currently in
	// flight; entries drop when the last lookup finishes so long-lived daemons
	// retain no per-deleted-ID state.
	fences map[string]*railVirtualRetainFence
	// beforePublish is a test seam run after a catalog read and before its
	// result is published.
	beforePublish func()
}

type railVirtualRetainFence struct {
	refs int
	gen  uint64
}

// forget drops specific catalog memberships without discarding unrelated
// cached evidence; the next lookup re-reads only those IDs. In-flight
// lookups for a forgotten ID advance its fence so their stale result cannot
// be published after the invalidation.
func (c *railVirtualRetainCache) forget(ids ...string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range ids {
		if id == "" {
			continue
		}
		delete(c.known, id)
		if f := c.fences[id]; f != nil {
			f.gen++
		}
	}
}

// railVirtualGroupRetain resolves the current dormant members in one batched
// catalog read outside the virtual groups store mutex, reusing cached
// membership while the archive catalog epoch is unchanged. Its predicate is
// safe to call under the store mutex.
func (d *Daemon) railVirtualGroupRetain(facts railVirtualFacts) func(string) bool {
	if d == nil || d.index == nil {
		return func(string) bool { return true }
	}
	archive := d.archive
	if archive == nil || !archive.Enabled() {
		return func(rid string) bool {
			_, ok := d.index.PeekSession(rid)
			return ok
		}
	}
	classified := false
	if ok, err := archive.isClassified(context.Background()); err == nil && ok {
		classified = true
	}
	if !classified {
		return func(string) bool { return true }
	}
	ids := map[string]bool{}
	if d.virtualGroups != nil {
		snap := d.virtualGroups.current()
		for _, g := range snap.Groups {
			if g == nil {
				continue
			}
			for _, rid := range g.Members {
				if rid != "" && !facts.known(rid) {
					ids[rid] = true
				}
			}
		}
		for _, list := range snap.Orphans {
			for _, rid := range list {
				if rid != "" && !facts.known(rid) {
					ids[rid] = true
				}
			}
		}
	}
	retained := map[string]bool{}
	active := map[string]bool{}
	for rid := range ids {
		if _, ok := d.index.PeekSession(rid); ok {
			active[rid] = true
			retained[rid] = true
		}
	}
	cache := &d.virtualRetain
	epoch := archive.catalogEpoch.Load()
	cache.mu.Lock()
	if cache.epoch != epoch || cache.known == nil {
		cache.epoch = epoch
		cache.known = map[string]bool{}
	}
	var missing []string
	captured := map[string]uint64{}
	for rid := range ids {
		if active[rid] {
			continue
		}
		if v, ok := cache.known[rid]; ok {
			retained[rid] = v
		} else {
			missing = append(missing, rid)
			fence := cache.fences[rid]
			if fence == nil {
				if cache.fences == nil {
					cache.fences = map[string]*railVirtualRetainFence{}
				}
				fence = &railVirtualRetainFence{}
				cache.fences[rid] = fence
			}
			fence.refs++
			captured[rid] = fence.gen
		}
	}
	cache.mu.Unlock()
	if len(missing) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		rows, err := archive.meta.CatalogGet(ctx, missing)
		cancel()
		if hook := cache.beforePublish; hook != nil {
			hook()
		}
		cache.mu.Lock()
		epochCurrent := cache.epoch == epoch
		for _, rid := range missing {
			fence := cache.fences[rid]
			fenced := fence != nil && fence.gen == captured[rid]
			switch {
			case !epochCurrent || !fenced:
				// Invalidation raced this lookup: conservatively retain for this
				// caller and leave the cache entry missing for a fresh re-read.
				retained[rid] = true
			case err != nil:
				if cache.known == nil {
					cache.known = map[string]bool{}
				}
				cache.known[rid] = true
				retained[rid] = true
			default:
				if cache.known == nil {
					cache.known = map[string]bool{}
				}
				_, ok := rows[rid]
				cache.known[rid] = ok
				retained[rid] = ok
			}
			if fence != nil {
				fence.refs--
				if fence.refs == 0 {
					delete(cache.fences, rid)
				}
			}
		}
		cache.mu.Unlock()
	}
	return func(rid string) bool {
		if v, ok := retained[rid]; ok {
			return v
		}
		if _, ok := d.index.PeekSession(rid); ok {
			return true
		}
		return true
	}
}
