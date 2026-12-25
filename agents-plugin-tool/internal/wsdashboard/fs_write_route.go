package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// The explorer's copy and move routes:
//
//	POST /s/<reply-id>/fs/copy {"paths": [...], "dest": <dir>[, "root": <abs>]}
//	POST /s/<reply-id>/fs/move {"paths": [...], "dest": <dir>[, "root": <abs>]}
//
// copy copies each entry at paths into the folder dest, both inside the
// browsing root; move moves them there. They write the host's disk, so they
// are gated as fs/act is (fs_act_route.go) and stricter (fsWriteSession):
// only a browser on this machine (localViewer; anyone else gets 404), with
// the daemon's own Origin and no cross-site fetch (403), for a session (the
// host anchor's directory picker writes nothing: 404). The paths, the
// destination and the result keep the rules fs_write.go lists; one refused
// path refuses the whole request (400) before anything is written.
//
// Both answer {"done": n, "renamed": k, "skipped": s, "unchanged": u,
// "names": [...]}: the entries written, how many of them took a " (n)"
// name, the links and special files a copy skipped, the entries a move
// found already in dest (left alone), and the names written, in order. A
// failure part way answers 500 with how far it got.

// fsWriteRequest is the body of fs/copy and fs/move. Unknown fields are
// ignored.
type fsWriteRequest struct {
	Paths []string `json:"paths"`
	Dest  string   `json:"dest"`
	Root  string   `json:"root"`
}

// fsWriteResult is the answer of the write routes.
type fsWriteResult struct {
	Done      int      `json:"done"`
	Renamed   int      `json:"renamed"`
	Skipped   int      `json:"skipped"`
	Unchanged int      `json:"unchanged"`
	Names     []string `json:"names"`
}

// fsWriteSession runs the request-level part of the write routes' gate and
// returns the session's project root. On a refusal it has answered.
func (d *Daemon) fsWriteSession(w http.ResponseWriter, r *http.Request, replyID string) (string, bool) {
	// Anyone off this machine gets 404 whatever the method, so the routes'
	// existence shows to no LAN peer.
	if !localViewer(r) {
		http.NotFound(w, r)
		return "", false
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return "", false
	}
	if !sameOrigin(r) || crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return "", false
	}
	if replyID == LocalBrowseAnchor || d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return "", false
	}
	s, found := d.index.Session(replyID)
	if !found || s.Project == "" {
		http.Error(w, "unknown session", http.StatusNotFound)
		return "", false
	}
	return s.Project, true
}

// fsWriteRoot is the browsing root of a write: the project root, or raw
// under browseRootParam's rules. On a refusal it has answered.
func fsWriteRoot(w http.ResponseWriter, deny *denySet, project, raw string) (string, bool) {
	if raw == "" {
		return project, true
	}
	root, problem := validateBrowseRoot(deny, raw)
	if problem != nil {
		http.Error(w, problem.message, problem.status)
	}
	return root, problem == nil
}

// fsWriteDest is writeDest answering its refusal, with the write's startup
// location guard (persistGuard). Before it, deny learns the denied paths'
// spellings under root (aliasRoots), for every string check the write's
// entries take.
func fsWriteDest(w http.ResponseWriter, deny *denySet, root, dest string) (string, *persistGuard, bool) {
	roots := writeRoots(root)
	deny.aliasRoots(roots)
	real, ok := writeDest(deny, root, dest)
	if !ok {
		http.Error(w, "dest must name a folder inside the root, outside .git", http.StatusBadRequest)
		return "", nil, false
	}
	guard := newPersistGuard(deny.guardHomes(), append(roots, real)...)
	if guard.blocks(real, false) {
		http.Error(w, errWritePersist.Error(), http.StatusBadRequest)
		return "", nil, false
	}
	return real, guard, true
}

// writeStatus is the status a refusal of err answers.
func writeStatus(err error) int {
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, errWriteTooLarge), errors.As(err, &tooBig):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, errWriteGit), errors.Is(err, errWriteDenied), errors.Is(err, errWriteLinks), errors.Is(err, errWritePersist):
		return http.StatusBadRequest
	case errors.Is(err, errWriteChanged):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func (d *Daemon) handleFSCopy(w http.ResponseWriter, r *http.Request, replyID string) {
	d.handleFSWrite(w, r, replyID, false)
}

func (d *Daemon) handleFSMove(w http.ResponseWriter, r *http.Request, replyID string) {
	d.handleFSWrite(w, r, replyID, true)
}

// handleFSWrite serves fs/copy (move false) and fs/move of one session.
func (d *Daemon) handleFSWrite(w http.ResponseWriter, r *http.Request, replyID string, move bool) {
	project, ok := d.fsWriteSession(w, r, replyID)
	if !ok {
		return
	}
	var req fsWriteRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, fsClipboardBodyLimit)).Decode(&req); err != nil {
		http.Error(w, "malformed request", http.StatusBadRequest)
		return
	}
	if len(req.Paths) == 0 || len(req.Paths) > fsClipboardMax {
		http.Error(w, fmt.Sprintf("paths must hold 1 to %d entries", fsClipboardMax), http.StatusBadRequest)
		return
	}
	deny := d.fileViewer(r).newDenySet()
	root, ok := fsWriteRoot(w, deny, project, req.Root)
	if !ok {
		return
	}
	dest, guard, ok := fsWriteDest(w, deny, root, req.Dest)
	if !ok {
		return
	}
	srcs, ok := writeSources(deny, root, req.Paths)
	if !ok {
		http.Error(w, "every path must name an entry inside the root, outside .git", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	var res fsWriteResult
	plans := make([]*copyPlan, len(srcs))
	budget := fsWriteMaxEntries
	var bytes int64
	for i, s := range srcs {
		// The name checked is the one asked for: a " (n)" name, taken only
		// at the write, may differ, which errs on the safe side. A moved
		// folder is never walked, so it may not be a folder above a startup
		// location either.
		if guard.blocks(filepath.Join(dest, s.name), move && s.dir) {
			http.Error(w, errWritePersist.Error(), http.StatusBadRequest)
			return
		}
		// What would contain dest: the entry a move renames (a link moves as
		// itself), the folder a copy reads.
		self := s.real
		if move {
			self = s.entry
		}
		if info, err := os.Lstat(self); err == nil && info.IsDir() && within(dest, info) {
			http.Error(w, "a folder cannot go into itself", http.StatusBadRequest)
			return
		}
		if move {
			if s.dir && !s.link {
				if git, err := hasGitChild(s.entry); err != nil || git {
					http.Error(w, errWriteGit.Error(), http.StatusBadRequest)
					return
				}
			}
			continue
		}
		plans[i] = &copyPlan{}
		if !s.dir {
			info, err := os.Stat(s.real)
			if err != nil {
				http.Error(w, "every path must name an entry inside the root", http.StatusBadRequest)
				return
			}
			bytes += info.Size()
		} else if err := plans[i].walk(ctx, deny, s.real, "", &budget); err != nil {
			http.Error(w, writeCause(err).Error(), writeStatus(err))
			return
		} else {
			bytes += plans[i].bytes
		}
		for _, it := range plans[i].items {
			if guard.blocks(filepath.Join(dest, s.name, it.rel), false) {
				http.Error(w, errWritePersist.Error(), http.StatusBadRequest)
				return
			}
		}
		if bytes > fsWriteMaxBytes {
			http.Error(w, errWriteTooLarge.Error(), http.StatusRequestEntityTooLarge)
			return
		}
	}
	defer d.beginFSGitMarksWrite()()
	for i, s := range srcs {
		var created string
		err := ctx.Err()
		switch {
		case err != nil:
		case move && sameFolder(filepath.Dir(s.entry), dest):
			res.Unchanged++
			continue
		case move:
			created, err = runMove(ctx, deny, s, dest)
		default:
			created, err = runCopy(ctx, deny, s, plans[i], dest, false)
			res.Skipped += plans[i].skipped
		}
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: file write: %v\n", err)
			http.Error(w, fmt.Sprintf("%d of %d done; %s: %v", res.Done, len(srcs), s.name, writeCause(err)), writeStatus(err))
			return
		}
		res.Done++
		res.Names = append(res.Names, filepath.Base(created))
		if filepath.Base(created) != s.name {
			res.Renamed++
		}
	}
	writeFSJSON(w, false, res)
}
