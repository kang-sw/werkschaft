package wsdashboard

import (
	"context"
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

// railVirtualFactsOf reads assignment eligibility from the ordered rail view
// (before presentation partitioning): only live, admitted, top-level roots
// are eligible; children, ended/archived rows, pending/rejected workspaces,
// and unadmitted worktrees are classified for stable refusals.
func railVirtualFactsOf(view RailView, workspacesEnabled bool) railVirtualFacts {
	f := railVirtualFacts{kinds: map[string]railVirtualSessionKind{}}
	var mark func([]RailRow, railVirtualSessionKind)
	mark = func(rows []RailRow, kind railVirtualSessionKind) {
		for i := range rows {
			r := &rows[i]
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
				if r.VirtualGroup != "" {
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
				if wt.Sessions[i].VirtualGroup != "" {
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

// railVirtualGroupMemberRetained conservatively keeps assignments whose
// authoritative catalog membership is uncertain. Pruning is only reached when
// the index has loaded; an enabled archive store that has not completed
// classification, or whose catalog cannot be read, retains every member.
func (d *Daemon) railVirtualGroupMemberRetained(rid string) bool {
	if d == nil || d.index == nil {
		return true
	}
	if _, ok := d.index.PeekSession(rid); ok {
		return true
	}
	if d.archive == nil || !d.archive.Enabled() {
		return false
	}
	classified, err := d.archive.isClassified(context.Background())
	if err != nil || !classified {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rows, err := d.archive.meta.CatalogGet(ctx, []string{rid})
	if err != nil {
		return true
	}
	if _, ok := rows[rid]; ok {
		return true
	}
	return false
}
