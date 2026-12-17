package wsdashboard

import (
	"path/filepath"
)

// SessionAddressContext reads already-loaded identity evidence and resolves the
// worktree's live HEAD from disk when available. The runner supplies fallback
// values before its registration has reached the index. It runs on every
// hosted turn admission and steer, so the HEAD lookup goes through a bounded
// worktree -> <admin>/HEAD cache: warm calls cost one ReadFile, cold calls at
// most three file operations, and never a git process or metadata walk.
func (d *Daemon) SessionAddressContext(id, root, label string) (string, string, string) {
	if d == nil {
		return "", "", label
	}
	reg := Registration{Project: root}
	if d.index != nil {
		if live, ok := d.index.Registration(id); ok {
			reg = live
		}
	}
	d.labelMu.RLock()
	liveLabel, known := d.labels[id]
	d.labelMu.RUnlock()
	if known || reg.Hosted {
		label = liveLabel
	}
	repos := map[string]railRepo{}
	if d.rail != nil {
		d.rail.mu.Lock()
		for root, repo := range d.rail.repos {
			repos[root] = repo
		}
		d.rail.mu.Unlock()
	}
	repo, branch, branchKnown := peerRepositoryWorkspace(reg, repos)
	if !branchKnown && !reg.Detached {
		branch = reg.Branch
	}
	worktree := reg.Project
	if worktree == "" {
		worktree = root
	}
	if liveBranch, ok := d.liveWorktreeBranch(worktree); ok {
		branch = liveBranch
	}
	if repo != "" {
		repo = filepath.Clean(repo)
	}
	return repo, branch, label
}

// CachedSessionLabel returns id's cached dashboard display label from the
// in-memory label map only. It is nil-safe, holds only labelMu, and never
// falls back to metadata, session files, session index lookups or Git
// evidence; rail close previews use it so label resolution stays memory-only.
func (d *Daemon) CachedSessionLabel(id string) string {
	if d == nil {
		return ""
	}
	d.labelMu.RLock()
	label := d.labels[id]
	d.labelMu.RUnlock()
	return label
}

// liveWorktreeBranch reports the worktree's live branch. A readable detached or
// non-branch HEAD reports ("", true) so it overrides a stale rail branch; only
// unknown HEAD evidence (missing, unreadable, empty, or the reftable
// refs/heads/.invalid placeholder) reports false for the rail/registry
// fallback.
func (d *Daemon) liveWorktreeBranch(worktree string) (string, bool) {
	branch, kind := d.worktreeHeads.lookup(worktree)
	switch kind {
	case worktreeHeadBranch:
		return branch, true
	case worktreeHeadNonBranch:
		return "", true
	default:
		return "", false
	}
}
