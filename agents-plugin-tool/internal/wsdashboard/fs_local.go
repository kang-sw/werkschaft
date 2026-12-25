package wsdashboard

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// lineCountChunk is the fixed read size of CountWorktreeTextLines.
const lineCountChunk = 32 << 10

// fileViewerPolicy is scoped to a dashboard file request. Its zero value
// retains the full credential protections used by agent and shared readers.
type fileViewerPolicy struct{ owner bool }

// fileViewer excludes both agent-reachable loopback callers, daemon.curl
// (which has the localhost credential) and daemon.screenshot (including
// cookie-free sandbox loads). Add any new in-process or headless requester
// here before giving it local access. Routes still enforce their own origin,
// authentication, capability and path checks.
func (d *Daemon) fileViewer(r *http.Request) fileViewerPolicy {
	return fileViewerPolicy{owner: localViewer(r) &&
		r.Context().Value(daemonCurlKey{}) == nil &&
		r.Header.Get(screenshotRenderHeader) == "" &&
		!d.isScreenshotRenderOnly(r)}
}

// newDenySet selects the credential bases for one check. An explicitly
// empty base list keeps all ordinary path and handle checks, including the
// Linux process environment rule. Never share a set across requests or save
// retries.
//
// The owner set's single empty home is a sentinel, never a real home: a home
// list that is not empty disables lexical's name-only rule for a daemon that
// cannot tell its home, which would otherwise still refuse credential folder
// names to the owner. Callers that need real homes (wideFolder and the
// startup guard) read guardHomes, which resolves them only when asked.
func (v fileViewerPolicy) newDenySet() *denySet {
	if v.owner {
		return &denySet{loaded: true, homes: []string{""}}
	}
	return newDenySet()
}

// guardHomes are the real homes for wideFolder and the startup guard: an
// owner set's sentinel resolves the current homes (none when the daemon
// cannot tell), any other set reports the homes it checks against.
func (s *denySet) guardHomes() []string {
	if s.loaded && !s.fixed && len(s.homes) == 1 && s.homes[0] == "" {
		return homeDirs()
	}
	return s.homeDirs()
}

// homePath is expanded only by local request handlers, never while rendering
// shared markup (which LAN viewers receive too).
func homePath(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, filepath.FromSlash(path[2:]))
		}
	}
	return path
}

// localPath checks both spellings before a local viewer reads a file or
// directory. Network/device paths and, under a set with credential bases,
// sensitive home paths stay closed even when reached through a symlink or a
// .. step.
func localPath(root, path string) (full, real string, ok bool) {
	return newDenySet().localPath(root, path)
}

func (s *denySet) localPath(root, path string) (full, real string, ok bool) {
	if len(path) > openTargetMax || strings.ContainsRune(path, 0) || networkPath(path) {
		return "", "", false
	}
	full = resolveAgainst(root, filepath.FromSlash(homePath(path)))
	if !filepath.IsAbs(full) || !driveOrRootPath(full) || networkPath(full) || deviceElement(full) || s.lexical(full) {
		return "", "", false
	}
	real, err := filepath.EvalSymlinks(full)
	// The identity of real and its ancestors also stands for full's, which
	// resolves to it.
	if err != nil || networkPath(real) || !driveOrRootPath(real) || deviceElement(real) || s.lexical(real) || s.identityAtOrAbove(real) {
		return "", "", false
	}
	return full, real, true
}

// openViewerFile preserves the confined open for LAN/token viewers. A local
// read opens the resolved regular file using the same identity check.
func openViewerFile(r *http.Request, deny *denySet, root, path string) (*os.File, string, os.FileInfo, bool) {
	if !localViewer(r) {
		return openContained(root, path)
	}
	if path == "" || crossSiteFetch(r) {
		return nil, "", nil, false
	}
	full, real, ok := deny.localPath(root, path)
	if !ok {
		return nil, "", nil, false
	}
	rel, err := filepath.Rel(filepath.Clean(root), full)
	if err != nil {
		// Windows paths on another drive cannot be relative to this root.
		rel = full
	}
	f, _, info, ok := deny.openLocal(filepath.Dir(real), filepath.Base(real))
	return f, rel, info, ok
}

// openLocalContained opens under the full protections, for callers without a
// request policy.
func openLocalContained(root, path string) (*os.File, string, os.FileInfo, bool) {
	return newDenySet().openLocal(root, path)
}

// openLocal opens a file for a local viewer. Before the open it checks both
// spellings by string and the resolved file's ancestors by identity; the file
// itself is checked by identity on the opened handle, which needs no path
// syscall and sees the file actually read.
func (s *denySet) openLocal(root, path string) (*os.File, string, os.FileInfo, bool) {
	f, rel, info, ok := openContainedVia(root, path, func(full, resolved string) bool {
		if s.attachment != nil {
			if !s.attachmentTarget(resolved, full) {
				return false
			}
		}
		return !networkPath(resolved) && driveOrRootPath(resolved) && !deviceElement(resolved) &&
			!s.lexical(full) && !s.lexical(resolved) && !s.identityAtOrAbove(filepath.Dir(resolved))
	}, s.opened)
	if ok && s.attachment != nil {
		multiple, err := wsfs.HasMultipleLinks(f, info)
		if err != nil || multiple {
			f.Close()
			return nil, "", nil, false
		}
	}
	return f, rel, info, ok
}

// ReadWorktreeTextFiles returns whole UTF-8 files from one worktree. A fresh
// deny set protects provider credentials and daemon state for each read batch.
func ReadWorktreeTextFiles(root string, paths []string, maxBytes int64) map[string]string {
	deny := newDenySet()
	out := make(map[string]string)
	seen := make(map[string]bool)
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		file, _, info, ok := deny.openLocal(root, path)
		if !ok {
			continue
		}
		data, ok := readWholeText(file, info, maxBytes)
		_ = file.Close()
		if ok {
			out[path] = string(data)
		}
	}
	return out
}

// CountWorktreeTextLines counts lines of text files under one worktree for
// the compaction <rereads> index. Each unique path opens through the same
// containment and fresh deny set as ReadWorktreeTextFiles and streams in fixed
// chunks up to maxScanBytes (non-positive selects
// wscompact.RereadLineScanBytes); a file longer than that is reported Capped
// with the newlines scanned so far. Denied, unreadable, or non-text paths (a
// NUL byte or invalid UTF-8 in the scanned bytes) are absent from the result.
func CountWorktreeTextLines(root string, paths []string, maxScanBytes int64) map[string]wscompact.LineCount {
	out := make(map[string]wscompact.LineCount)
	if len(paths) == 0 {
		return out
	}
	if maxScanBytes <= 0 {
		maxScanBytes = wscompact.RereadLineScanBytes
	}
	deny := newDenySet()
	// One buffer per call: room for a carried partial rune plus one chunk.
	buf := make([]byte, utf8.UTFMax-1+lineCountChunk)
	seen := make(map[string]bool)
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		file, _, _, ok := deny.openLocal(root, path)
		if !ok {
			continue
		}
		count, ok := countTextLines(file, buf, maxScanBytes)
		_ = file.Close()
		if ok {
			out[path] = count
		}
	}
	return out
}

// countTextLines streams r in chunks of len(buf)-(utf8.UTFMax-1) bytes,
// validating UTF-8 across chunk boundaries. It reports false for a NUL byte,
// invalid UTF-8, a rune left incomplete at EOF, or a read error.
func countTextLines(r io.Reader, buf []byte, maxScanBytes int64) (wscompact.LineCount, bool) {
	const carryMax = utf8.UTFMax - 1
	var (
		newlines int
		scanned  int64
		carry    int
		last     byte
	)
	for scanned < maxScanBytes {
		want := min(int64(len(buf)-carryMax), maxScanBytes-scanned)
		n, err := r.Read(buf[carry : carry+int(want)])
		if n > 0 {
			chunk := buf[carry : carry+n]
			if bytes.IndexByte(chunk, 0) >= 0 {
				return wscompact.LineCount{}, false
			}
			newlines += bytes.Count(chunk, []byte{'\n'})
			scanned += int64(n)
			last = chunk[n-1]
			data := buf[:carry+n]
			cut := incompleteRuneTail(data)
			if !utf8.Valid(data[:cut]) {
				return wscompact.LineCount{}, false
			}
			carry = copy(buf, data[cut:])
		}
		if errors.Is(err, io.EOF) {
			return finishLineCount(newlines, scanned, last, carry)
		}
		if err != nil {
			return wscompact.LineCount{}, false
		}
	}
	// The cap was reached; a one-byte probe tells EOF from more content.
	var probe [1]byte
	for {
		n, err := r.Read(probe[:])
		if n > 0 {
			// A rune cut by the cap is not invalid.
			return wscompact.LineCount{Lines: newlines, Capped: true}, true
		}
		if errors.Is(err, io.EOF) {
			return finishLineCount(newlines, scanned, last, carry)
		}
		if err != nil {
			return wscompact.LineCount{}, false
		}
	}
}

// finishLineCount completes a scan that reached EOF.
func finishLineCount(newlines int, scanned int64, last byte, carry int) (wscompact.LineCount, bool) {
	if carry > 0 {
		return wscompact.LineCount{}, false
	}
	if scanned > 0 && last != '\n' {
		newlines++
	}
	return wscompact.LineCount{Lines: newlines}, true
}

// incompleteRuneTail returns where a trailing, possibly incomplete rune of
// data starts, or len(data) when data ends on a complete rune or on bytes that
// cannot start one (left for utf8.Valid to reject).
func incompleteRuneTail(data []byte) int {
	for i := len(data) - 1; i >= 0 && i >= len(data)-(utf8.UTFMax-1); i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return i
			}
			return len(data)
		}
	}
	return len(data)
}

// ownRootFile prevents local symlink escapes from gaining an in-root HTML
// capability or markdown link rules. Outside browsing remains source-only.
func ownRootFile(root, path string) bool {
	f, _, _, ok := openContained(root, path)
	if ok {
		f.Close()
	}
	return ok
}

// readViewerDir reads through the checked handle, not a pathname that could
// have been redirected after viewerDir approved it.
func readViewerDir(r *http.Request, full string) ([]os.DirEntry, error) {
	return newDenySet().readViewerDir(r, full)
}

func (s *denySet) readViewerDir(r *http.Request, full string) ([]os.DirEntry, error) {
	if !localViewer(r) {
		return os.ReadDir(full)
	}
	f, err := s.openViewerDir(full, true)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// openViewerDir separates admission from enumeration. Callers must close
// the checked handle even when another reader supplies the directory data.
func (s *denySet) openViewerDir(full string, local bool) (*os.File, error) {
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.IsDir() || (local && s.opened(info)) {
		f.Close()
		return nil, os.ErrPermission
	}
	if local {
		_, real, ok := s.localPath(full, ".")
		if !ok {
			f.Close()
			return nil, os.ErrPermission
		}
		checked, err := os.Stat(real)
		if err != nil || !os.SameFile(info, checked) {
			f.Close()
			return nil, os.ErrPermission
		}
	}
	return f, nil
}

// viewerCandidates are the name-search candidates a local viewer may see.
// They come from the root's file list (git's, or a walk that follows no
// symlinked directory), so below the root no name resolves elsewhere: each
// one is checked by string, with no syscall per candidate, under the root as
// written and as resolved, against the denied bases plus their spellings
// under a root that aliases one of their ancestors (aliasRoots). A symlink or
// hardlink among them shows by its own name only; reading it runs the full
// identity check (openLocal).
func viewerCandidates(r *http.Request, deny *denySet, root string, candidates []fileCandidate) []fileCandidate {
	if !localViewer(r) {
		return candidates
	}
	if crossSiteFetch(r) {
		return nil
	}
	roots := []string{filepath.Clean(root)}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != roots[0] {
		roots = append(roots, real)
	}
	deny.aliasRoots(roots)
	var allowed []fileCandidate
	for _, c := range candidates {
		if deny.listedName(roots, c.path) {
			allowed = append(allowed, c)
		}
	}
	return allowed
}

// listedName is localPath's string checks of path under each of roots.
func (s *denySet) listedName(roots []string, path string) bool {
	if len(path) > openTargetMax || strings.ContainsRune(path, 0) || networkPath(path) {
		return false
	}
	native := filepath.FromSlash(homePath(path))
	for _, root := range roots {
		full := resolveAgainst(root, native)
		if !filepath.IsAbs(full) || !driveOrRootPath(full) || networkPath(full) || deviceElement(full) || s.lexical(full) {
			return false
		}
	}
	return true
}

func viewerDir(r *http.Request, deny *denySet, root, path string) (full, rel string, ok bool) {
	if !localViewer(r) {
		return containedDir(root, path)
	}
	if crossSiteFetch(r) {
		return "", "", false
	}
	full, real, ok := deny.localPath(root, path)
	if !ok {
		return "", "", false
	}
	if info, err := os.Stat(real); err != nil || !info.IsDir() {
		return "", "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), full)
	if err != nil {
		rel = full
	}
	if rel == "." {
		rel = ""
	}
	return full, rel, true
}
