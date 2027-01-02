package mcp

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// prepareSpillReadPath proves an existing ordinary file under this connection's
// daemon-owned prepare directory. It grants only a prepare unlock exception;
// callFS must still apply the ordinary credential, cache and confinement guards.
func (s *Server) prepareSpillReadPath(raw any) bool {
	path, ok := raw.(string)
	if !ok || !filepath.IsAbs(path) || path != filepath.Clean(path) ||
		path != strings.TrimSpace(path) || strings.ContainsRune(path, '\x00') || s.fileWrites == nil {
		return false
	}
	scratch := s.fileWrites.Scratch
	session := scratch.SessionDir()
	if session == "" {
		return false
	}
	root := filepath.Join(session, "prepare")
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || !filepath.IsLocal(rel) || strings.ContainsAny(filepath.ToSlash(rel), `\:`) {
		return false
	}
	// CheckScratchBoundary rejects links and reparse points in every existing
	// directory below the trusted cache root. The full physical spelling must
	// also match, including the cache root and leaf, without normalizing input.
	if wsfs.CheckScratchBoundary(scratch.CacheRoot, filepath.Dir(path)) != nil {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	canonical, err := filepath.EvalSymlinks(path)
	return err == nil && canonical == path && fsResolvePath("", path) == path
}

func (s *Server) prepareSpillReadAdvice() string {
	return "fs.read requires a verified literal absolute payload_path from " + s.runtimeNamespace() +
		"/prepare for an own-session prepare file; use that literal path, or call " + s.runtimeNamespace() +
		"/prepare with a broader eligible read intent to unlock fs.read."
}
