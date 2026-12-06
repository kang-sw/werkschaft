package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
)

// GET /s/<id>/fs/stat?root=...&path=... is an on-demand local link probe.
// The outer handler supplies localhost authentication; LAN and cross-site
// requests cannot learn path metadata, even with a valid LAN token.
func (d *Daemon) handleFSStat(w http.ResponseWriter, r *http.Request, replyID string) {
	if !localBrowseViewer(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	var root string
	if replyID != LocalBrowseAnchor {
		if d.index == nil || !ValidReplyID(replyID) {
			fsNotFound(w)
			return
		}
		session, ok := d.index.Session(replyID)
		if !ok || session.Project == "" {
			fsNotFound(w)
			return
		}
		root = session.Project
	}
	rawRoot, path := r.URL.Query().Get("root"), r.URL.Query().Get("path")
	if rawRoot == "" && replyID != LocalBrowseAnchor {
		rawRoot = root
	}
	if len(path) > openTargetMax {
		http.Error(w, "path too long", http.StatusBadRequest)
		return
	}
	deny, attachmentStatus := entryDenySet(rawRoot, path)
	if attachmentStatus != 0 && attachmentStatus != http.StatusOK {
		if attachmentStatus == http.StatusNotFound {
			fsNotFound(w)
		} else {
			http.Error(w, "root_protected: unsafe attachment path", http.StatusForbidden)
		}
		return
	}
	if r.URL.Query().Get("root") != "" || replyID == LocalBrowseAnchor {
		var problem *rootProblem
		root, problem = validateBrowseRoot(deny, rawRoot)
		if problem != nil {
			status := problem.status
			if problem.code == "root_missing" {
				status = http.StatusNotFound
			}
			http.Error(w, problem.code+": "+problem.message, status)
			return
		}
	}
	if rel, ok := relativeInside(root, path); ok && deny.lexical(filepath.Join(root, rel)) {
		http.Error(w, "root_protected: protected system or credential path is blocked", http.StatusForbidden)
		return
	}
	target, ok := containedEntry(root, path)
	if !ok {
		fsNotFound(w)
		return
	}
	if deny.denied(target) {
		http.Error(w, "root_protected: protected system or credential path is blocked", 403)
		return
	}
	if !deny.attachmentTarget(target, entrySpelling(rawRoot, path)) {
		http.Error(w, "root_protected: attachment no longer matches the validated file", http.StatusForbidden)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		fsNotFound(w)
		return
	}
	writeFSJSON(w, true, struct {
		IsDir bool `json:"is_dir"`
	}{info.IsDir()})
}
