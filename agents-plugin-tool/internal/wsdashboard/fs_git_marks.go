package wsdashboard

import (
	"context"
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
	for {
		// A mutation during admission or a capacity wait may have replaced
		// the directory. Repeat all viewer checks with a new handle.
		generation := d.fsGitMarks.currentGeneration()
		a, session, err := d.readFSGitMarks(r, replyID, generation)
		if err == errFSGitMarksInvalidated {
			continue
		}
		if err != nil {
			fsNotFound(w)
			return
		}
		writeFSJSON(w, !session, a)
		return
	}
}

func (d *Daemon) readFSGitMarks(r *http.Request, replyID string, generation uint64) (fsGitMarksAnswer, bool, error) {
	var a fsGitMarksAnswer
	deny := d.fileViewer(r).newDenySet()
	root, session, ok := d.browseRootWith(r, replyID, deny)
	if !ok {
		return a, false, os.ErrPermission
	}
	dir := r.URL.Query().Get("dir")
	if len(dir) > filesQueryMax {
		return a, false, os.ErrPermission
	}
	full, rel, ok := viewerDir(r, deny, root, dir)
	if !ok {
		return a, false, os.ErrPermission
	}
	local := localViewer(r)
	f, err := deny.openViewerDir(full, local)
	if err != nil {
		return a, false, err
	}
	a = emptyFSGitMarks()
	if !d.listingGitAllowed(full) {
		// Preserve read errors even when there are no Git marks to show.
		_, err := f.ReadDir(-1)
		f.Close()
		if err != nil {
			return a, false, err
		}
	} else {
		key := fsGitMarksKey{filepath.Clean(full), local, session}
		load := func(ctx context.Context) ([]byte, bool, error) {
			read, err := f.ReadDir(-1)
			f.Close()
			if err != nil {
				return nil, false, err
			}
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			// Git uses the path, which may have changed during enumeration.
			if !d.listingGitAllowed(full) {
				return nil, false, os.ErrPermission
			}
			entries, more, repo := markedDirEntries(ctx, full, read, true, nil)
			raw, err := json.Marshal(projectFSGitMarks(entries, more, repo))
			return raw, repo, err
		}
		raw, err := d.fsGitMarks.getChecked(r.Context(), key, generation, load, func() { f.Close() })
		if err != nil {
			return a, false, err
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return a, false, err
		}
	}
	// Relative spelling belongs to the request's root, not the cache key:
	// the same absolute directory may be reached from several browsing roots.
	a.Dir = filepath.ToSlash(rel)
	return a, session, nil
}

func (d *Daemon) beginFSGitMarksWrite() func() {
	d.fsGitMarks.invalidateAll()
	return d.fsGitMarks.invalidateAll
}
