package wsdashboard

import (
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// The file browser's download route: GET /s/<reply-id>/fs/download?path=<p>
// [&root=<abs>] sends one regular file as an attachment, for the explorer
// row menu's "Download" item and the Chromium DownloadURL drag a row starts
// toward the desktop or a file manager.
//
// It reads as fs/raw reads: the same browsing root (browseRootWith), the
// same local open for a browser on this machine (openViewerFile), and the
// confined open for a LAN viewer with the denylist and secret names added
// (openDownloadFile). Both refuse a traversal, a NUL, a directory, a device,
// a FIFO, and a symlink out of the root; the LAN open and an agent-reachable
// local requester (fileViewer) also refuse a sensitive path both as written
// and once resolved. Every refusal answers 404, as the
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
	deny := d.fileViewer(r).newDenySet()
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
	f, rel, info, ok := openDownloadFile(r, deny, root, path)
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

// openDownloadFile is openViewerFile with the denylist also held against a
// LAN viewer. A local browser gets openViewerFile as is. A LAN token holder
// keeps the confined open, whose check now also refuses, as written and once
// resolved, a credential location (the daemon's state, provider logins, ~/.ssh
// and the like, when the root holds one), and a name that usually holds a
// secret (lanSecretName): unlike the file view, a download hands out the
// bytes of any file, so a remote holder does not get a workspace's .env, git
// metadata or private keys through it. The owner on this machine still can.
func openDownloadFile(r *http.Request, deny *denySet, root, path string) (*os.File, string, os.FileInfo, bool) {
	if localViewer(r) {
		return openViewerFile(r, deny, root, path)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", nil, false
	}
	return openContainedVia(root, path, func(full, real string) bool {
		return !deny.lexical(full) && !deny.lexical(real) && !deny.identityAtOrAbove(filepath.Dir(real)) &&
			!lanSecretName(root, full) && !lanSecretName(realRoot, real)
	}, deny.opened)
}

// lanSecretName reports whether path, under root, is named like a secret: a
// segment of it is git metadata or a credential folder, or its base is a dotenv
// file, a key or certificate store, or a well-known token file. Case does not
// matter. A root that itself sits under such a folder is not held against its
// files.
func lanSecretName(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return true
	}
	parts := strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/")
	for i, p := range parts {
		switch p {
		case ".git", ".ssh", ".aws", ".gnupg", ".kube", ".docker":
			return true
		}
		if i < len(parts)-1 {
			continue
		}
		if p == ".env" || strings.HasPrefix(p, ".env.") || strings.HasSuffix(p, ".env") {
			return true
		}
		switch p {
		case ".netrc", ".npmrc", ".pypirc", ".htpasswd", ".git-credentials", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "credentials.json", "secret-keyring.json", "http-auth.json", "http-auth.json.staged":
			return true
		}
		switch filepath.Ext(p) {
		case ".pem", ".key", ".p12", ".pfx", ".kdbx", ".jks", ".keystore":
			return true
		}
	}
	return false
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

// IsSecretPathName applies the shared credential-name deny rules to a path.
// Scoped agent reads also refuse any credential-named file.
func IsSecretPathName(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err != nil || strings.HasPrefix(strings.ToLower(filepath.Base(path)), ".env") ||
		lanSecretName(root, path) || strings.Contains(strings.ToLower(relative), "credentials")
}
