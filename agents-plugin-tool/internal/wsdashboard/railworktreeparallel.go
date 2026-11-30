package wsdashboard

import (
	"errors"
	"net/http"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const worktreeParallelModeRoute = "/api/worktree/parallel-mode"

type worktreeParallelModeRequest struct {
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

type worktreeParallelModeResponse struct {
	OK      bool `json:"ok"`
	Enabled bool `json:"enabled"`
}

// handleWorktreeParallelMode toggles persisted per-worktree parallel mode for a
// Git worktree shown in the rail, refreshes hosted-lead ambient blocks, and
// wakes rail SSE streams.
func (d *Daemon) handleWorktreeParallelMode(w http.ResponseWriter, r *http.Request) {
	var req worktreeParallelModeRequest
	if !workspaceBody(w, r, &req) {
		return
	}
	if req.Path == "" || !filepath.IsAbs(req.Path) {
		http.Error(w, "invalid worktree path", http.StatusBadRequest)
		return
	}
	target, found, plain := d.resolveRailGitWorktree(req.Path)
	if plain {
		http.Error(w, wsstate.ErrNotGitWorktree.Error(), http.StatusBadRequest)
		return
	}
	if !found {
		http.Error(w, "unknown worktree", http.StatusNotFound)
		return
	}
	if err := wsstate.NewManager(d.stateOptions()).SetParallelWorktreeMode(target, req.Enabled); err != nil {
		if errors.Is(err, wsstate.ErrNotGitWorktree) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if refresher, ok := d.agents.(AgentAmbientRefresher); ok {
		refresher.RefreshAmbient()
	}
	if d.broker != nil {
		d.broker.wake(railListRepoKey)
	}
	writeJSON(w, http.StatusOK, worktreeParallelModeResponse{OK: true, Enabled: req.Enabled})
}

// resolveRailGitWorktree matches path against the rail's current workspace and
// worktree inventory so non-rail paths and plain folders are rejected cleanly.
func (d *Daemon) resolveRailGitWorktree(path string) (target string, found bool, plain bool) {
	clean := filepath.Clean(path)
	view := d.railOrderedView(d.pages())
	for _, ws := range view.Workspaces {
		if !ws.Repo {
			if samePath(ws.Path, clean) {
				return "", false, true
			}
			continue
		}
		for _, wt := range ws.Worktrees {
			if samePath(wt.Path, clean) {
				return wt.Path, true, false
			}
		}
	}
	return "", false, false
}
