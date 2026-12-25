package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// The file browser's clipboard route: POST /s/<reply-id>/fs/clipboard-copy
// {"paths": [<path>...][, "root": <abs>]} puts the entries at paths on the
// host's clipboard as files, so a paste in the host's file manager copies
// them: the explorer's Ctrl/Cmd+C and its "Copy file(s)" row menu item. It
// writes the host's clipboard, so it is gated exactly as fs/act is
// (fs_act_route.go), once for every path:
//
//   - the request comes from a browser on this machine (localViewer); a LAN
//     viewer, token or not, gets 404, as if the route did not exist;
//   - it carries an Origin equal to the daemon's own (sameOrigin), which
//     stops a cross-site page's post;
//   - every path names an existing entry inside the browsing root (the
//     session's project root, or the root field under browseRootParam's
//     rules), lexically and once resolved through every symlink
//     (containedEntry), and passes the request's sensitive-path denylist
//     (fileViewer: none for the local owner, the full list for an
//     agent-reachable local requester) as written and as resolved
//     (denySet.localPath); a file or a folder, never a device,
//     a pipe, or a socket. "" and "." (the root itself) are no selection.
//   - the list holds one to fsClipboardMax distinct paths, and one refused
//     path refuses the whole request, so the clipboard is never half written.
//
// The resolved paths are what the host writer is handed (hostFiles.clipboard,
// per OS in fs_clipboard_*.go). The route answers {"copied": n}.

const (
	// fsClipboardMax bounds the paths one request names.
	fsClipboardMax = 500
	// fsClipboardBodyLimit bounds the request body: fsClipboardMax paths of
	// openTargetMax bytes would be far over it, so a body that long is refused
	// as malformed before any path is looked at.
	fsClipboardBodyLimit = 512 << 10
	// fsClipboardTimeout bounds the host writer.
	fsClipboardTimeout = 10 * time.Second
)

// fsClipboardRequest is the route's body. Unknown fields are ignored.
type fsClipboardRequest struct {
	Paths []string `json:"paths"`
	Root  string   `json:"root"`
}

// clipboardTargets checks every path of paths under root as the route's gate
// lists, and returns the resolved paths in request order, without repeats.
func clipboardTargets(deny *denySet, root string, paths []string) ([]string, bool) {
	out := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" || p == "." || len(p) > openTargetMax {
			return nil, false
		}
		real, ok := containedEntry(root, p)
		if !ok {
			return nil, false
		}
		if _, _, ok := deny.localPath(root, p); !ok {
			return nil, false
		}
		info, err := os.Stat(real)
		if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
			return nil, false
		}
		if !seen[real] {
			seen[real] = true
			out = append(out, real)
		}
	}
	return out, true
}

// fileTargets is a validated request: the browsing root it was checked under,
// the paths as the page named them, and what they resolved to.
type fileTargets struct {
	root string
	req  []string
	real []string
}

// hostFileTargets runs the gate this file lists on a request for the session
// replyID, for every route that hands host paths to the host (the clipboard
// route and the native drag routes, fs_drag_route.go). On a refusal it has
// answered the request and ok is false.
func (d *Daemon) hostFileTargets(w http.ResponseWriter, r *http.Request, replyID string) (t fileTargets, ok bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return t, false
	}
	if !localViewer(r) {
		http.NotFound(w, r)
		return t, false
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return t, false
	}
	var root string
	if replyID == LocalBrowseAnchor {
		if crossSiteFetch(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return t, false
		}
	} else {
		if d.index == nil || !ValidReplyID(replyID) {
			http.Error(w, "unknown session", http.StatusNotFound)
			return t, false
		}
		s, found := d.index.Session(replyID)
		if !found || s.Project == "" {
			http.Error(w, "unknown session", http.StatusNotFound)
			return t, false
		}
		root = s.Project
	}
	var req fsClipboardRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, fsClipboardBodyLimit)).Decode(&req); err != nil {
		http.Error(w, "malformed request", http.StatusBadRequest)
		return t, false
	}
	if len(req.Paths) == 0 || len(req.Paths) > fsClipboardMax {
		http.Error(w, fmt.Sprintf("paths must hold 1 to %d entries", fsClipboardMax), http.StatusBadRequest)
		return t, false
	}
	deny := d.fileViewer(r).newDenySet()
	if req.Root != "" || replyID == LocalBrowseAnchor {
		var problem *rootProblem
		if root, problem = validateBrowseRoot(deny, req.Root); problem != nil {
			http.Error(w, problem.message, problem.status)
			return t, false
		}
	}
	targets, valid := clipboardTargets(deny, root, req.Paths)
	if !valid {
		http.Error(w, "every path must name an entry inside the root", http.StatusBadRequest)
		return t, false
	}
	return fileTargets{root: root, req: req.Paths, real: targets}, true
}

// handleFSClipboardCopy serves the clipboard route of one session.
func (d *Daemon) handleFSClipboardCopy(w http.ResponseWriter, r *http.Request, replyID string) {
	t, ok := d.hostFileTargets(w, r, replyID)
	if !ok {
		return
	}
	targets := t.real
	host := d.hostFiles
	if host == nil || host.clipboard == nil {
		http.Error(w, "this host has no file clipboard", http.StatusNotImplemented)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), fsClipboardTimeout)
	defer cancel()
	if err := host.clipboard(ctx, targets); err != nil {
		fmt.Fprintf(d.log, "dashboard: file clipboard: %v\n", err)
		http.Error(w, "the host clipboard could not be written", http.StatusInternalServerError)
		return
	}
	writeFSJSON(w, false, map[string]int{"copied": len(targets)})
}
