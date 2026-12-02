package wsdashboard

import (
	"net/http"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// The attachment route: GET /s/<reply-id>/attachment/<name> serves an image or
// text file the user attached to a message from the page, from that session's
// inbox attachments directory. name must match either the image attachment name
// grammar (wsinbox.ValidAttachmentName) or the text attachment name grammar
// (wsinbox.ValidTextAttachmentName), so it never names another path, and the
// file must be a regular file there, not a symlink. It has the image route's
// access rules: the daemon's guard admits a loopback browser, or the LAN
// token in LAN mode. Every refusal answers 404.

const textAttachmentContentSecurityPolicy = "default-src 'none'; sandbox"

// AttachmentSrc is the attachment route URL for the attachment name of the
// session replyID.
func AttachmentSrc(replyID, name string) string {
	return "/s/" + replyID + "/attachment/" + name
}

// handleAttachment serves the attachment route of one session.
func (d *Daemon) handleAttachment(w http.ResponseWriter, r *http.Request, replyID, name string) {
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	var ctype, csp string
	switch {
	case wsinbox.ValidAttachmentName(name):
		var ok bool
		ctype, ok = imageType(name)
		if !ok {
			http.Error(w, "attachment not found", http.StatusNotFound)
			return
		}
		csp = imageContentSecurityPolicy
	case wsinbox.ValidTextAttachmentName(name):
		ctype = "text/plain; charset=utf-8"
		csp = textAttachmentContentSecurityPolicy
	default:
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	if _, ok := d.index.Session(replyID); !ok {
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	f, info, ok := openAttachment(filepath.Join(wsinbox.AttachmentsDir(sessionInbox(d.dir, replyID)), name))
	if !ok {
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", csp)
	h.Set("Cache-Control", "no-cache")
	h.Set("Referrer-Policy", "no-referrer")
	http.ServeContent(w, r, "", info.ModTime(), f)
}
