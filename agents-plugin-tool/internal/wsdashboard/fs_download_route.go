package wsdashboard

import (
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// The file browser's download route: GET /s/<reply-id>/fs/download?path=<p>
// [&root=<abs>] sends one regular file as an attachment, for the explorer
// row menu's "Download" item and the Chromium DownloadURL drag a row starts
// toward the desktop or a file manager.
//
// It reads as fs/raw reads: the same browsing root (browseRootWith), the
// same confined open for a LAN viewer and the same local open for a browser
// on this machine (openViewerFile), which refuses a traversal, a NUL, a
// directory, a device, a FIFO, a symlink out of the root, and a sensitive
// path both as written and once resolved. Every refusal answers 404, as the
// other file routes do. The bytes stream from the open handle through
// http.ServeContent (Range included); the file is never read whole.
//
// The answer is always an attachment with nosniff, so a browser saves what
// it receives and never renders it in the daemon's origin, whatever the
// file's type (HTML and SVG included).

// handleFSDownload serves the download route of one session.
func (d *Daemon) handleFSDownload(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	deny := newDenySet()
	root, _, ok := d.browseRootWith(r, replyID, deny)
	if !ok {
		fsNotFound(w)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" || len(path) > filesQueryMax || strings.ContainsRune(path, 0) {
		fsNotFound(w)
		return
	}
	f, rel, info, ok := openViewerFile(r, deny, root, path)
	if !ok {
		fsNotFound(w)
		return
	}
	defer f.Close()
	name := downloadBaseName(filepath.Base(rel))
	h := w.Header()
	h.Set("Content-Type", downloadType(name))
	h.Set("Content-Disposition", attachmentDisposition(name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "no-cache")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// downloadType is the media type the file name's extension names, else
// application/octet-stream.
func downloadType(name string) string {
	if ctype := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); ctype != "" {
		return ctype
	}
	return "application/octet-stream"
}

// downloadBaseName is name with every control character removed and a path
// separator turned into "_", so the saved name can never name a folder; a
// name nothing is left of is "download".
func downloadBaseName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029:
		case r == '/' || r == '\\':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "download"
	}
	return out
}

// attachmentDisposition is the Content-Disposition of an attachment named
// name: an ASCII filename with every quote, backslash, percent, semicolon,
// and non-ASCII character replaced by "_" (an old client's fallback), and
// the exact UTF-8 name as an RFC 5987 filename* (RFC 6266).
func attachmentDisposition(name string) string {
	var ascii strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e || strings.ContainsRune(`"\%;`, r) {
			ascii.WriteByte('_')
			continue
		}
		ascii.WriteRune(r)
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii.String(), rfc5987Escape(name))
}

// rfc5987Escape percent-encodes every byte of s but the attr-char set.
func rfc5987Escape(s string) string {
	const attr = "!#$&+-.^_`|~"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || strings.IndexByte(attr, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
