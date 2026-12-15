package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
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

// Admission deliberately precedes the cache, including the opened handle and Git trust.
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
	local := localViewer(r)
	f, err := deny.openViewerDir(full, local)
	if err != nil {
		fsNotFound(w)
		return
	}
	a := emptyFSGitMarks()
	if !d.listingGitAllowed(full) {
		// Preserve read errors even when there are no Git marks to show.
		_, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			fsNotFound(w)
			return
		}
	} else {
		key := fsGitMarksKey{filepath.Clean(full), local, session}
		load := func() ([]byte, bool, error) {
			read, err := f.ReadDir(-1)
			f.Close()
			if err != nil {
				return nil, false, err
			}
			// Git uses the path, which may have changed during enumeration.
			if !d.listingGitAllowed(full) {
				return nil, false, os.ErrPermission
			}
			entries, more, repo := markedDirEntries(full, read, true, nil)
			raw, err := json.Marshal(projectFSGitMarks(entries, more, repo))
			return raw, repo, err
		}
		raw, err := d.fsGitMarks.getWithDiscard(r.Context(), key, load, func() { f.Close() })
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
