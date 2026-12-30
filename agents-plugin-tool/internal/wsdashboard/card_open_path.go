package wsdashboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Card path refusals. None names the resolved location, so an answer never
// tells where a link inside the root leads.
var (
	errCardPathOutside = errors.New("path is outside the session's project root")
	errCardPathSymlink = errors.New("path is a symbolic link; retry with the real path it points to")
	errCardPathMissing = errors.New("path does not exist or cannot be read")
	errCardPathNotFile = errors.New("path is not a regular file; use kind explorer for a directory")
	errCardPathNotDir  = errors.New("path is not a directory; use kind preview for a file")
	errCardPathHome    = errors.New("path must not start with ~; use a path relative to the session's project root")
	errCardPathDenied  = errors.New("path is not allowed: it is, or leads to, a protected location")
)

// cardOpenTarget checks an agent-supplied path under root and returns the
// canonical spelling a page may receive: slash-separated, relative to root and
// resolved through every symlink, "" for root itself. It is the whole check,
// run when a request arrives and again right before each write to a page.
func cardOpenTarget(root string, kind CardOpenKind, path string) (string, error) {
	if strings.HasPrefix(path, "~") {
		return "", errCardPathHome
	}
	// These are validEntrySyntax's checks, but the device check waits for the
	// root check below: on Windows it refuses a leading ".." as well, which is
	// outside the root and not a protected name.
	if len(path) > openTargetMax || strings.ContainsRune(path, 0) || networkPath(path) || !utf8.ValidString(path) {
		return "", errCardPathDenied
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", errCardOpenNoRoot
	}
	rel, ok := cardPathRel(root, path)
	if !ok {
		// An agent may name the root by its resolved spelling.
		rel, ok = cardPathRel(realRoot, path)
	}
	if !ok {
		return "", errCardPathOutside
	}
	if deviceElement(rel) {
		return "", errCardPathDenied
	}
	if err := checkCardPath(root, kind, rel); err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return "", errCardPathMissing
	}
	rel, ok = cardPathRel(realRoot, real)
	if !ok {
		return "", errCardPathOutside
	}
	// The page opens this spelling, not the one the agent gave.
	if err := checkCardPath(root, kind, rel); err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// cardPathRel is relativeInside that also accepts root itself, as "".
func cardPathRel(root, path string) (string, bool) {
	if path == "" || resolveAgainst(root, filepath.FromSlash(path)) == filepath.Clean(root) {
		return "", true
	}
	return relativeInside(root, path)
}

// checkCardPath runs the strict agent checks on rel, never the owner's file
// viewer policy: the page that opens rel applies only the latter.
func checkCardPath(root string, kind CardOpenKind, rel string) error {
	// The page's file routes expand a leading "~/" to the user's home, so a
	// folder named "~" in the root would pass here and open the home there.
	if slashed := filepath.ToSlash(rel); strings.HasPrefix(slashed, "~") {
		return errCardPathHome
	}
	if kind == CardOpenPreview {
		if f, _, _, ok := openLocalContained(root, rel); ok {
			_ = f.Close()
			return nil
		}
	} else if _, _, ok := containedDir(root, rel); ok {
		// containedDir applies no credential denial.
		if _, _, ok := newDenySet().localPath(root, rel); ok {
			return nil
		}
	}
	return cardPathRefusal(root, kind, rel)
}

// cardPathRefusal says why checkCardPath refused rel. A protected or outside
// location answers the same whether or not the entry exists.
func cardPathRefusal(root string, kind CardOpenKind, rel string) error {
	full := filepath.Join(root, rel)
	if newDenySet().denied(full) {
		return errCardPathDenied
	}
	if rel != "" && !cardParentInside(root, filepath.Dir(full)) {
		return errCardPathOutside
	}
	info, err := os.Lstat(full)
	switch {
	case err != nil:
		return errCardPathMissing
	case rel != "" && info.Mode()&os.ModeSymlink != 0:
		return errCardPathSymlink
	case kind == CardOpenPreview && !info.Mode().IsRegular():
		return errCardPathNotFile
	case kind == CardOpenExplorer && !info.IsDir():
		return errCardPathNotDir
	}
	return errCardPathDenied
}

// cardParentInside reports whether dir, or its nearest ancestor that exists,
// resolves inside root.
func cardParentInside(root, dir string) bool {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			_, ok := cardPathRel(realRoot, real)
			return ok
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}
