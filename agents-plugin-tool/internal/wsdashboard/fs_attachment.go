package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Attachment blobs are storage type 5. One request can exempt one validated
// file; its parent never becomes a general browse root or capability grant.
type attachmentFile struct {
	root, realRoot, rel, real, dashboard string
	info                                 os.FileInfo
}

func attachmentDenySet(path string) (*denySet, bool) {
	deny, status := attachmentAccess(path)
	return deny, status == http.StatusOK
}

// status zero means outside the attachment namespace; 404 means an eligible
// file is missing, and 403 means an unsafe attachment candidate.
func attachmentAccess(path string) (*denySet, int) {
	for _, part := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		if part == "." || part == ".." {
			return nil, 0
		}
	}
	path = homePath(path)
	clean, ok := outsidePath(path)
	if !ok {
		return nil, 0
	}
	// Inspect the suffix lexically before resolving anything. Ordinary file
	// links therefore do not probe the dashboard directory.
	parts := strings.Split(filepath.ToSlash(clean), "/")
	if len(parts) < 6 {
		return nil, 0
	}
	tail := parts[len(parts)-5:]
	if tail[0] != "sessions" || !ValidReplyID(tail[1]) || tail[2] != "inbox" ||
		tail[3] != "attachments" || !(wsinbox.ValidAttachmentName(tail[4]) || wsinbox.ValidTextAttachmentName(tail[4])) {
		return nil, 0
	}
	dashboard, err := Dir("")
	if err != nil || networkPath(dashboard) || deviceElement(dashboard) {
		return nil, 0
	}
	dashboard = filepath.Clean(dashboard)
	realDashboard, err := filepath.EvalSymlinks(dashboard)
	if err != nil {
		return nil, 0
	}
	rel := filepath.FromSlash(strings.Join(tail, "/"))
	real := filepath.Join(realDashboard, rel)
	writtenRoot := clean
	for range 5 {
		writtenRoot = filepath.Dir(writtenRoot)
	}
	if !sameLocalSpelling(writtenRoot, dashboard) && !sameLocalSpelling(writtenRoot, realDashboard) {
		// HOME and cache parent aliases are common on macOS. Only a root that
		// resolves to this active dashboard can use the attachment exception.
		resolved, err := filepath.EvalSymlinks(writtenRoot)
		if err != nil || !sameLocalSpelling(resolved, realDashboard) {
			return nil, 0
		}
	}
	pin := &attachmentFile{root: writtenRoot, realRoot: realDashboard, rel: rel, real: real, dashboard: dashboard}
	deny := newDenySet()
	deny.attachment = pin
	// Only classified blanket dashboard entries are skipped during load.
	// Credential directories that alias this root remain independently denied.
	if deny.lexical(clean) || deny.lexical(real) || deny.identityAtOrAbove(real) {
		return nil, http.StatusForbidden
	}
	info, status := pin.verify(clean)
	if status != http.StatusOK {
		return nil, status
	}
	pin.info = info
	return deny, http.StatusOK
}

func sameLocalSpelling(a, b string) bool {
	if runtime.GOOS == "windows" {
		return credentialComparisonPath(a) == credentialComparisonPath(b)
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// verify reuses the request's pinned location and identity. It never rebuilds
// the deny set. Both a written HOME alias and the capability's resolved root
// are accepted, while symlinks below either dashboard root are refused.
func (p *attachmentFile) verify(path string) (os.FileInfo, int) {
	if info, err := os.Lstat(p.dashboard); err != nil || !info.IsDir() || wscred.CredentialNameIsLink(info) {
		return nil, http.StatusForbidden
	}
	for _, part := range strings.Split(strings.ReplaceAll(path, "\\", "/"), "/") {
		if part == "." || part == ".." {
			return nil, http.StatusForbidden
		}
	}
	path = homePath(path)
	clean, ok := outsidePath(path)
	if !ok {
		return nil, http.StatusForbidden
	}
	base := p.root
	if sameLocalSpelling(clean, p.real) {
		base = p.realRoot
	} else if !sameLocalSpelling(clean, filepath.Join(p.root, p.rel)) {
		return nil, http.StatusForbidden
	}
	current := base
	// Reject a symlinked/reparse-point dashboard root too. Parent aliases such
	// as a symlinked HOME or macOS /var are allowed and resolved below.
	if info, err := os.Lstat(current); err != nil || !info.IsDir() || wscred.CredentialNameIsLink(info) {
		return nil, http.StatusForbidden
	}
	var info os.FileInfo
	parts := strings.Split(filepath.ToSlash(p.rel), "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		var err error
		info, err = os.Lstat(current)
		if os.IsNotExist(err) {
			return nil, http.StatusNotFound
		}
		if err != nil || wscred.CredentialNameIsLink(info) {
			return nil, http.StatusForbidden
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return nil, http.StatusForbidden
			}
		} else if !info.Mode().IsRegular() || !attachmentSingleLink(current, info) {
			return nil, http.StatusForbidden
		}
	}
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || !sameLocalSpelling(real, p.real) || p.info != nil && !os.SameFile(p.info, info) {
		return nil, http.StatusForbidden
	}
	return info, http.StatusOK
}

// entrySpelling preserves dot steps until attachment validation has seen them.
func entrySpelling(root, path string) string {
	if filepath.IsAbs(path) || isRooted(path) {
		return path
	}
	if path == "" {
		return root
	}
	if root == "~" {
		return "~/" + path
	}
	return root + string(filepath.Separator) + path
}

func entryDenySet(root, path string) (*denySet, int) {
	deny, status := attachmentAccess(entrySpelling(root, path))
	if status != 0 {
		return deny, status
	}
	return newDenySet(), 0
}

// attachmentAccess is the attachment exception for a viewer that needs one.
// An owner's set protects no credential base, so an owner takes the ordinary
// path checks instead (status zero). Read-only edit classification keeps the
// plain attachmentAccess for every viewer.
func (v fileViewerPolicy) attachmentAccess(path string) (*denySet, int) {
	if v.owner {
		return nil, 0
	}
	return attachmentAccess(path)
}

// entryDenySet is entryDenySet under the viewer's policy. Callers run the
// invalid-entry preflight (validEntrySyntax) first.
func (v fileViewerPolicy) entryDenySet(root, path string) (*denySet, int) {
	if v.owner {
		return v.newDenySet(), 0
	}
	return entryDenySet(root, path)
}

func (s *denySet) attachmentTarget(target, spelling string) bool {
	if s.attachment == nil {
		return true
	}
	if !sameLocalSpelling(target, s.attachment.real) {
		return false
	}
	_, status := s.attachment.verify(spelling)
	return status == http.StatusOK
}
