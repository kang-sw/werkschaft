package wsdashboard

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/wslive"
)

const SessionPeersPath = "/session-peers"

// SessionPeer is a mailbox destination discovered from daemon memory.
type SessionPeer struct {
	Mailbox  string `json:"mailbox"`
	Label    string `json:"label"`
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	Harness  string `json:"harness"`
	Status   string `json:"status"`
	Role     string `json:"role,omitempty"`
}

func (d *Daemon) handleSessionPeers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !localViewer(r) || len(r.Header.Values("Origin")) > 0 || crossSiteFetch(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !d.machineAuth(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	rows, err := d.WorkspacePeers(r.URL.Query().Get("requester"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// WorkspacePeers projects the current index, runner lineage and already-loaded
// rail evidence. Do not use railBaseView or sessionStore.children here: their
// cold paths read files and can schedule Git work. Unknown evidence stays empty.
func (d *Daemon) WorkspacePeers(replyID string) ([]SessionPeer, error) {
	if !ValidReplyID(replyID) {
		return nil, fmt.Errorf("unknown requester")
	}
	rows := []SessionPeer{}
	if d.index == nil {
		return rows, nil
	}
	sessions := d.index.sessionRows()
	repos := map[string]railRepo{}
	if d.rail != nil {
		d.rail.mu.Lock()
		for root, repo := range d.rail.repos {
			repos[root] = repo
		}
		d.rail.mu.Unlock()
	}
	stored := d.workspaces.workspaces()
	type peerInput struct {
		session   Session
		row       RailRow
		workspace string
		parent    string
		child     bool
		branch    string
		companion string
	}
	inputs := make([]peerInput, 0, d.index.membershipCount())
	caller := -1
	now := d.index.opts.Now()
	for session := range sessions {
		if d.isMiniSession(session.ReplyID) {
			continue
		}
		reg := session.Registration
		companion := ""
		parent, child := reg.ParentReplyID, reg.Agent || reg.ParentReplyID != ""
		if rec, ok := d.agentRecord(reg.ReplyID); ok {
			companion = rec.CompanionRole
			child = child || !rec.Lead || rec.Parent != nil
			session.Registration = registrationClosedAt(reg, rec.ClosedAt)
			if rec.Parent != nil {
				parent = rec.Parent.ReplyID
			}
		}
		var snap *wslive.Snapshot
		if d.snapshots != nil {
			snap = d.snapshots.lastKnown(d.dir, reg.ReplyID)
		}
		row := railRow(railInput{Session: session, Snapshot: snap}, session.Live, now)
		workspace, branch, branchKnown := peerWorkspace(reg, repos, stored)
		if !branchKnown && snap != nil && snap.Repo != nil && !snap.Repo.Detached {
			branch = snap.Repo.Branch
		}
		inputs = append(inputs, peerInput{session, row, workspace, parent, child, branch, companion})
		if reg.ReplyID == replyID {
			caller = len(inputs) - 1
		}
	}
	if caller < 0 {
		return rows, nil
	}
	self := inputs[caller]
	for _, in := range inputs {
		reg, row := in.session.Registration, in.row
		if reg.ReplyID == replyID || (reg.Unlisted && in.companion != "rig-studio") || in.session.Hidden || !row.InSessionList() {
			continue
		}
		role := ""
		if !self.child && !in.child && ((self.companion == "rig-studio" && in.companion == "") || (self.companion == "" && in.companion == "rig-studio")) {
			// Studio and dashboard leads coordinate across workspace boundaries.
			if row.Stopped() || reg.HostStopped {
				continue
			}
			role = "dashboard-lead"
			if in.companion == "rig-studio" {
				role = "rig-studio"
			}
		} else if self.child {
			switch {
			case self.parent != "" && reg.ReplyID == self.parent:
				role = "parent"
			case self.parent != "" && in.parent == self.parent:
				role = "sibling"
			default:
				continue
			}
		} else if in.child || in.workspace != self.workspace || reg.Unlisted {
			continue
		}
		status := "idle"
		if row.Stopped() || reg.HostStopped {
			status = "stopped"
		} else if row.Working || row.permission {
			status = "running"
		}
		rows = append(rows, SessionPeer{Mailbox: "id:" + reg.ReplyID, Label: row.Label, Worktree: reg.Project, Branch: in.branch, Harness: row.Harness, Status: status, Role: role})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Mailbox < rows[j].Mailbox })
	return rows, nil
}

// peerRepositoryWorkspace returns only repository-backed rail evidence.
// Its cold path stays in memory; unresolved projects return an empty root.
func peerRepositoryWorkspace(reg Registration, repos map[string]railRepo) (string, string, bool) {
	project := filepath.Clean(reg.Project)
	root := ""
	if common := reg.GitCommonDir; common != "" && filepath.Base(filepath.Clean(common)) == ".git" {
		root = filepath.Dir(filepath.Clean(common))
	} else if cached, ok := railFallbacks.Load(reg.Project); ok {
		root, _ = cached.(string)
	}
	branch, best := "", ""
	inferredRoot := ""
	for repoRoot, repo := range repos {
		if root != "" && admissionPathKey(root) != admissionPathKey(repoRoot) {
			continue
		}
		for _, entry := range repo.Entries {
			path := filepath.Clean(entry.Path)
			if railPathUnder(admissionPathKey(path), admissionPathKey(project)) && len(path) > len(best) {
				best, branch = path, entry.Branch
				if entry.Detached {
					branch = ""
				}
				inferredRoot = repoRoot
			}
		}
	}
	if root == "" {
		root = inferredRoot
	}
	if root != "" {
		return admissionPathKey(root), branch, best != ""
	}
	return "", branch, false
}

// peerWorkspace also groups registrations without repository evidence by their
// stored plain-folder workspace or project root.
func peerWorkspace(reg Registration, repos map[string]railRepo, stored []storedWorkspace) (string, string, bool) {
	root, branch, known := peerRepositoryWorkspace(reg, repos)
	if root != "" {
		return root, branch, known
	}
	project := filepath.Clean(reg.Project)
	best := ""
	for _, folder := range stored {
		path := filepath.Clean(folder.Path)
		if !folder.Repo && railPathUnder(admissionPathKey(path), admissionPathKey(project)) && len(path) > len(best) {
			best = path
		}
	}
	if best == "" {
		best = project
	}
	return admissionPathKey(best), branch, false
}
