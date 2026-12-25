package wsdashboard

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

type mkdirRoot interface {
	Mkdir(string, os.FileMode) error
	Close() error
}

type fsMkdirRequest struct {
	Root string `json:"root"`
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

// handleFSMkdir creates one type-5 user filesystem entry. Validation performs
// bounded path checks; the mutation is exactly one Mkdir, with no tree walk.
func (d *Daemon) handleFSMkdir(w http.ResponseWriter, r *http.Request, replyID string) {
	fail := func(status int, code, message string) {
		writeJSON(w, status, map[string]string{"error": message, "code": code})
	}
	local, own := TrustedWrite(r)
	if !local || !own || !localBrowseViewer(r) {
		fail(http.StatusForbidden, "forbidden", "local same-origin access required")
		return
	}
	if r.Method != http.MethodPost {
		fail(http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req fsMkdirRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := dec.Decode(&req); err != nil {
		fail(400, "invalid_request", "malformed request")
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		fail(400, "invalid_request", "malformed request")
		return
	}
	if !uploadName(req.Name) || strings.TrimSpace(req.Name) == "" || windowsReserved(strings.NewReplacer("¹", "1", "²", "2", "³", "3").Replace(req.Name)) || strings.EqualFold(req.Name, ".git") || strings.ContainsFunc(req.Name, unicode.IsControl) {
		fail(400, "invalid_name", "name must be a portable folder name")
		return
	}
	raw := req.Root
	if replyID != LocalBrowseAnchor {
		if d.index == nil || !ValidReplyID(replyID) {
			fail(404, "session", "unknown session")
			return
		}
		s, ok := d.index.Session(replyID)
		if !ok || s.Project == "" {
			fail(404, "session", "unknown session")
			return
		}
		if raw == "" {
			raw = s.Project
		}
	}
	deny := d.fileViewer(r).newDenySet()
	root, problem := validateBrowseRoot(deny, raw)
	if problem != nil {
		fail(problem.status, "invalid_root", problem.message)
		return
	}
	if len(req.Dir) > filesQueryMax {
		fail(400, "invalid_dir", "dir is too long")
		return
	}
	dir := req.Dir
	if filepath.Clean(dir) == filepath.Clean(root) {
		dir = ""
	}
	_, relDir, ok := containedDir(root, dir)
	if !ok {
		fail(400, "invalid_dir", "dir must be an existing folder inside root")
		return
	}
	// Apply write denylist, .git, and startup-location rules to the resolved
	// parent too; containedDir alone only establishes containment.
	parent, guard, ok := fsWriteDest(w, deny, root, relDir)
	if !ok {
		return
	}
	target := filepath.Join(parent, req.Name)
	if deny.lexical(target) || guard.blocks(target, false) {
		fail(400, "denied", "folder path is protected")
		return
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		fail(400, "invalid_root", "root could not be resolved")
		return
	}
	rootFS, err := openMkdirRoot(realRoot)
	if err != nil {
		fail(400, "invalid_root", "root could not be opened")
		return
	}
	defer rootFS.Close()
	rel, err := filepath.Rel(realRoot, target)
	if err != nil || !insideRel(rel) {
		fail(400, "invalid_dir", "folder must be inside root")
		return
	}
	defer d.beginFSGitMarksWrite()()
	if err := rootFS.Mkdir(rel, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			fail(409, "exists", "a file or folder with this name already exists")
		} else {
			fail(400, "mkdir_failed", "folder could not be created")
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"name": req.Name, "path": target, "rel": filepath.ToSlash(rel), "dir": true})
}
