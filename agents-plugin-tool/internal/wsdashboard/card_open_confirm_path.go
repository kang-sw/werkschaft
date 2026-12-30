package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// cardOpenOutside retains the agent's spelling as well as the canonical item
// path: checking only the latter misses a swapped parent link in the former.
type cardOpenOutside struct {
	replyID, root, original string
}

// cardOpenOutsideTarget uses metadata only. The owner must approve before any
// preview reads the file, and owner file-view credential exemptions never apply.
func cardOpenOutsideTarget(root string, kind CardOpenKind, path string) (string, error) {
	if strings.HasPrefix(path, "~") {
		return "", errCardPathHome
	}
	if kind != CardOpenPreview && kind != CardOpenExplorer {
		return "", errCardOpenKind
	}
	if !utf8.ValidString(path) || !validEntrySyntax(path) || deviceElementBeforeClean(path) {
		return "", errCardPathDenied
	}
	full := resolveAgainst(root, filepath.FromSlash(path))
	if !filepath.IsAbs(full) || !driveOrRootPath(full) || networkPath(full) || deviceElement(full) {
		return "", errCardPathDenied
	}
	deny := newDenySet()
	// Retain unresolved components for credential aliases followed by "..".
	raw := filepath.FromSlash(path)
	if !filepath.IsAbs(raw) {
		raw = root + string(filepath.Separator) + raw
	}
	if deny.denied(raw) || deny.denied(full) {
		return "", errCardPathDenied
	}
	info, err := os.Lstat(full)
	if err != nil {
		return "", errCardPathMissing
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errCardPathSymlink
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", errCardPathMissing
	}
	if !utf8.ValidString(real) || !validEntrySyntax(real) || !driveOrRootPath(real) || deny.denied(real) {
		return "", errCardPathDenied
	}
	info, err = os.Lstat(real)
	switch {
	case err != nil:
		return "", errCardPathMissing
	case info.Mode()&os.ModeSymlink != 0:
		return "", errCardPathSymlink
	case deny.opened(info):
		return "", errCardPathDenied
	case kind == CardOpenPreview && !info.Mode().IsRegular():
		return "", errCardPathNotFile
	case kind == CardOpenExplorer && !info.IsDir():
		return "", errCardPathNotDir
	}
	return real, nil
}

func (d *Daemon) recheckCardOpenOutside(replyID string, item *cardOpenItem) error {
	root, err := d.cardOpenRoot(replyID)
	if err != nil {
		return err
	}
	if root != item.outside.root || replyID != item.outside.replyID {
		return errCardOpenMoved
	}
	real, err := cardOpenOutsideTarget(root, item.kind, item.outside.original)
	if err != nil {
		return err
	}
	if real != item.path {
		return errCardOpenMoved
	}
	real, err = cardOpenOutsideTarget(root, item.kind, item.path)
	if err != nil {
		return err
	}
	if real != item.path {
		return errCardOpenMoved
	}
	// Filesystem checks run unlocked; a handoff during them has no close
	// hook, so check the lead's current authority again before returning.
	currentRoot, err := d.cardOpenRoot(replyID)
	if err == nil && currentRoot != root {
		err = errCardOpenMoved
	}
	return err
}
