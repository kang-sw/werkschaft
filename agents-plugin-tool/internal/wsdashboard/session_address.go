package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
)

// SessionAddressContext reads already-loaded identity evidence and resolves the
// worktree's live HEAD from disk when available. The runner supplies fallback
// values before its registration has reached the index.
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
	if liveBranch, ok := liveWorktreeBranch(worktree); ok {
		branch = liveBranch
	}
	if repo != "" {
		repo = filepath.Clean(repo)
	}
	return repo, branch, label
}

func liveWorktreeBranch(worktree string) (string, bool) {
	if worktree == "" {
		return "", false
	}
	dirs, err := resolveGitDirs(worktree)
	if err != nil {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(dirs.admin, "HEAD"))
	if err != nil {
		return "", false
	}
	if branch, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "ref: refs/heads/"); ok {
		return branch, true
	}
	return "", true
}
