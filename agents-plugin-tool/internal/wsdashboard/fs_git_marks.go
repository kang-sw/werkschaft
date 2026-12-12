package wsdashboard

import (
	"encoding/json"
	"net/http"
	"path/filepath"
)

type fsGitMark struct {
	Status  string `json:"st,omitempty"`
	Ignored bool   `json:"ign,omitempty"`
}
type fsGitMarksAnswer struct {
	Dir        string               `json:"dir"`
	GitAllowed bool                 `json:"gitAllowed"`
	Repo       bool                 `json:"repo"`
	Marks      map[string]fsGitMark `json:"marks"`
	Deleted    []fsEntry            `json:"deleted"`
	Limit      int                  `json:"limit"`
	More       bool                 `json:"more,omitempty"`
}

func emptyFSGitMarks() fsGitMarksAnswer {
	return fsGitMarksAnswer{Marks: map[string]fsGitMark{}, Deleted: []fsEntry{}, Limit: fsListMax}
}

func projectFSGitMarks(entries []fsEntry, more, repo bool) fsGitMarksAnswer {
	a := emptyFSGitMarks()
	a.GitAllowed, a.Repo, a.More = true, repo, more
	for _, e := range entries {
		if e.Status != "" || e.Ignored {
			a.Marks[e.Name] = fsGitMark{e.Status, e.Ignored}
		}
		if e.Gone {
			a.Deleted = append(a.Deleted, e)
		}
	}
	return a
}

// Admission deliberately precedes the cache, including readdir and Git trust.
// A previous local reader cannot lend its authorization to another viewer.
func (d *Daemon) handleFSGitMarks(w http.ResponseWriter, r *http.Request, replyID string) {
	deny := newDenySet()
	root, session, ok := d.browseRootWith(r, replyID, deny)
	if !ok {
		fsNotFound(w)
		return
	}
	dir := r.URL.Query().Get("dir")
	if len(dir) > filesQueryMax {
		fsNotFound(w)
		return
	}
	full, rel, ok := viewerDir(r, deny, root, dir)
	if !ok {
		fsNotFound(w)
		return
	}
	read, err := deny.readViewerDir(r, full)
	if err != nil {
		fsNotFound(w)
		return
	}
	a := emptyFSGitMarks()
	if d.listingGitAllowed(full) {
		key := fsGitMarksKey{filepath.Clean(full), localViewer(r), session}
		raw, err := d.fsGitMarks.get(r.Context(), key, func() ([]byte, bool, error) {
			entries, more, repo, err := listDirEntries(full, read, true)
			if err != nil {
				return nil, false, err
			}
			raw, err := json.Marshal(projectFSGitMarks(entries, more, repo))
			return raw, repo, err
		})
		if err != nil {
			fsNotFound(w)
			return
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			fsNotFound(w)
			return
		}
	}
	// Relative spelling belongs to the request's root, not the cache key:
	// the same absolute directory may be reached from several browsing roots.
	a.Dir = filepath.ToSlash(rel)
	writeFSJSON(w, !session, a)
}

func (d *Daemon) beginFSGitMarksWrite() func() {
	d.fsGitMarks.invalidateAll()
	return d.fsGitMarks.invalidateAll
}
