package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// outsideProject keeps session capabilities bound to the current project.
// The host anchor has its own MAC namespace and never borrows a session root.
func (d *Daemon) outsideProject(replyID string) (string, bool) {
	if replyID == LocalBrowseAnchor {
		return "", true
	}
	if !ValidReplyID(replyID) || d.index == nil {
		return "", false
	}
	s, ok := d.index.Session(replyID)
	return s.Project, ok && s.Project != ""
}

// openOutsideGrant applies the redeeming request's file policy and the signed
// grant together. A local opener alone would allow a symlinked parent escape.
func (d *Daemon) openOutsideGrant(r *http.Request, g outsideGrant, path string) (*os.File, string, os.FileInfo, bool) {
	native := filepath.FromSlash(path)
	if path == "" || strings.ContainsRune(path, 0) || networkPath(path) ||
		filepath.IsAbs(native) || isRooted(native) || filepath.VolumeName(native) != "" {
		return nil, "", nil, false
	}
	// The mint signed a canonical root. Replacing that root with a symlink
	// must not redirect the entire grant to a different directory.
	if real, err := filepath.EvalSymlinks(g.Root); err != nil || real != g.Root {
		return nil, "", nil, false
	}
	rel, ok := relativeInside(g.Root, path)
	if !ok || (rel != g.Name && (g.Only || framedDenied(r, g.Root, rel))) {
		return nil, "", nil, false
	}
	viewer := d.fileViewer(r)
	deny := viewer.newDenySet()
	if !viewer.owner && g.Only && rel == g.Name {
		if allowed, ok := attachmentDenySet(entrySpelling(g.Root, rel)); ok {
			deny = allowed
		}
	}
	return deny.openLocal(g.Root, rel)
}

// outsideTextTargets is used only in an owner response. It deliberately has
// no OutsideImage fallback and emits no absolute-path action metadata: every
// relative target retains the original grant and its file-only restriction.
func (d *Daemon) outsideTextTargets(r *http.Request, replyID, project string, g outsideGrant, rel string) wswhiteboard.TextTargets {
	if g.Only || !localBrowseViewer(r) || !d.fileViewer(r).owner || screenshotRenderStream(r) {
		return wswhiteboard.TextTargets{}
	}
	capability := d.mintOutside(fsOutFileRoutePart, replyID, project, g)
	if capability == "" {
		return wswhiteboard.TextTargets{}
	}
	target := func(path string) wswhiteboard.FileAction {
		native := filepath.FromSlash(path)
		if path == "" || strings.HasPrefix(path, "~") || networkPath(path) ||
			filepath.IsAbs(native) || isRooted(native) || filepath.VolumeName(native) != "" {
			return wswhiteboard.FileAction{}
		}
		path = filepath.Join(filepath.Dir(rel), native)
		f, checked, _, ok := d.openOutsideGrant(r, g, path)
		if !ok {
			return wswhiteboard.FileAction{}
		}
		f.Close()
		_, image := imageType(checked)
		return wswhiteboard.FileAction{
			Href:  d.capabilityURL(fsOutFileRoutePart, capability, replyID, checked),
			Image: image,
		}
	}
	return wswhiteboard.TextTargets{
		FileActions: target,
		ImageSrc: func(path string) string {
			if a := target(path); a.Image {
				return a.Href
			}
			return ""
		},
	}
}

// handleFSOutsideFile is an authenticated owner file tab, never a cookie-free
// capability exemption. Relative links and images remain under the same grant.
func (d *Daemon) handleFSOutsideFile(w http.ResponseWriter, r *http.Request, replyID, rest string) {
	if !localBrowseViewer(r) || !d.fileViewer(r).owner || screenshotRenderStream(r) {
		fsNotFound(w)
		return
	}
	project, ok := d.outsideProject(replyID)
	capability, path, slash := strings.Cut(rest, "/")
	g, valid := d.outsideCapability(fsOutFileRoutePart, capability, replyID, project)
	if !ok || !slash || !valid {
		fsNotFound(w)
		return
	}
	f, rel, info, ok := d.openOutsideGrant(r, g, path)
	if !ok {
		fsNotFound(w)
		return
	}
	defer f.Close()
	d.serveFileView(w, r, replyID, g.Root, path, f, rel, info, &g)
}
