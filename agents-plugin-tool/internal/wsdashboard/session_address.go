package wsdashboard

import "path/filepath"

// SessionAddressContext reads only already-loaded identity evidence. The runner
// supplies fallback values before its registration has reached the index.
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
	if repo != "" {
		repo = filepath.Clean(repo)
	}
	return repo, branch, label
}
