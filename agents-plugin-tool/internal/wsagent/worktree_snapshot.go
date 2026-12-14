package wsagent

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// WorktreeChildrenSnapshot observes retained occupancy without performing
// admission checks. worktree is the canonical path from Git's inventory.
// Unlike ActiveChildrenInWorktree it never refreshes holders, reads release
// markers, resolves symlinks, hydrates a record, or unparks a conversation.
// Its point-in-time evidence must not authorize lifecycle mutations.
func (r *Runner) WorktreeChildrenSnapshot(worktree string) []BoundWorktreeChild {
	target := retainedWorktreePath(worktree)
	if target == "" {
		return nil
	}
	release := r.knownCheckoutRelease(target)
	type match struct {
		created string
		child   BoundWorktreeChild
	}
	matches := map[string]match{}
	add := func(created string, child BoundWorktreeChild) {
		matches[child.Address] = match{created: created, child: child}
	}
	r.mu.Lock()
	residents := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		residents = append(residents, c)
	}
	for id := range r.parked {
		s, ok := r.closedIndex[id]
		if !ok || r.convs[id] != nil {
			continue
		}
		root, cwd := s.worktreeRoot, s.worktreeCwd
		if root == "" {
			root = retainedWorktreePath(s.state.Root)
		}
		if cwd == "" {
			cwd = retainedWorktreePath(s.state.Cwd)
			if cwd == "" {
				cwd = root
			}
		}
		if !worktreePathContains(target, root) && !worktreePathContains(target, cwd) {
			continue
		}
		rec := s.record()
		before := releaseBound(rec) && release.ok && wsgit.BoundBeforeRelease(rec.CreatedAt, s.worktreeCreatedNano, release.at)
		// A parked child can own a surviving job until BindExecJobs
		// rehydrates it.
		add(s.state.CreatedAt, BoundWorktreeChild{
			Address: AgentAddress(id), State: AgentWaiting, Cwd: s.state.Cwd,
			BoundBeforeRelease: before, Live: r.observedExecLive(id) > 0, Holder: s.holderID, PID: s.hostPID,
		})
	}
	// These bindings already retain canonical paths and known process facts.
	// Diagnostics neither reconcile holder liveness nor prune these maps.
	for _, binding := range r.retiredPiBindings {
		if worktreePathContains(target, binding.root) || worktreePathContains(target, binding.cwd) {
			add(binding.createdAt, binding.child)
		}
	}
	for id, binding := range r.deadBindings {
		if binding.holderExited {
			continue
		}
		releasedHere := sameWorktreePath(binding.checkout, target)
		if !releasedHere && !worktreePathContains(target, binding.root) && !worktreePathContains(target, binding.cwd) {
			continue
		}
		rec := binding.rec
		before := releaseBound(rec) && (releasedHere || release.ok && wsgit.BoundBeforeRelease(rec.CreatedAt, rec.CreatedUnixNano, release.at))
		add(rec.CreatedAt, BoundWorktreeChild{
			Address: AgentAddress(id), State: AgentClosed, Cwd: rec.Cwd,
			BoundBeforeRelease: before, Live: true, Holder: rec.HolderID, PID: rec.HostPID,
		})
	}
	r.mu.Unlock()
	for _, c := range residents {
		c.mu.Lock()
		if !worktreePathContains(target, c.canonRoot) && !worktreePathContains(target, c.canonCwd) {
			c.mu.Unlock()
			continue
		}
		rec := c.rec
		live := c.proc != nil || c.starting || c.turn || c.bgTasks != 0 || rec.HolderID != "" || r.observedExecLive(rec.ReplyID) > 0
		status := State{Status: StatusIdle, Process: c.proc != nil, BackgroundTasks: c.bgTasks, Held: c.held, Error: c.lastErr}
		if c.turn {
			status.Status = StatusRunning
		}
		if c.closed || rec.handedOff() {
			status.Status = StatusClosed
		}
		before := releaseBound(rec) && (release.ok && wsgit.BoundBeforeRelease(rec.CreatedAt, rec.CreatedUnixNano, release.at) ||
			sameWorktreePath(c.releasedCheckout, target))
		c.mu.Unlock()
		if status.Status == StatusClosed && !live {
			continue
		}
		add(rec.CreatedAt, BoundWorktreeChild{
			Address: AgentAddress(rec.ReplyID), State: AgentStatus(status), Cwd: rec.Cwd,
			BoundBeforeRelease: before, Live: live, Holder: rec.HolderID, PID: rec.HostPID,
		})
	}
	ordered := make([]match, 0, len(matches))
	for _, m := range matches {
		ordered = append(ordered, m)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].created != ordered[j].created {
			return ordered[i].created < ordered[j].created
		}
		return ordered[i].child.Address < ordered[j].child.Address
	})
	out := make([]BoundWorktreeChild, 0, len(ordered))
	for _, m := range ordered {
		out = append(out, m.child)
	}
	return out
}

// retainedWorktreePath normalizes a retained spelling without filesystem I/O,
// trimming and cleaning it as canonicalWorktreePath does for an unresolved
// path.
func retainedWorktreePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}

// noteParkedWorktreeBindingLocked retains parked id's canonical binding
// paths for occupancy (boundParkedConvs) and diagnostics
// (WorktreeChildrenSnapshot). Only a path EvalSymlinks resolved is retained;
// an unresolved one is stored as "", which occupancy re-resolves per query
// (the path may be provisioned later) and the snapshot renders as the
// record's cleaned spelling. A retained path refreshes only on unpark.
func (r *Runner) noteParkedWorktreeBindingLocked(id, root, cwd string, rootResolved, cwdResolved bool) {
	if !rootResolved {
		root = ""
	}
	if !cwdResolved {
		cwd = ""
	}
	if s, ok := r.closedIndex[id]; ok {
		s.worktreeRoot, s.worktreeCwd = root, cwd
		r.closedIndex[id] = s
	}
}
