package mcp

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// normalizeGeneratedPathKey aligns Windows path separator variants (/ vs \
// and repeated interior backslashes) without resolving . or .. segments so
// traversal aliases remain rejected.
func normalizeGeneratedPathKey(path string) string {
	return normalizeGeneratedPathKeyForOS(path, runtime.GOOS == "windows")
}

func normalizeGeneratedPathKeyForOS(path string, isWindows bool) string {
	// Accept paths pasted from the legacy newline-terminated path.generate
	// response without stripping legitimate spaces from a filename.
	path = strings.Trim(path, "\r\n")
	if !isWindows || path == "" {
		return path
	}
	if !strings.ContainsRune(path, '/') && !strings.Contains(path, `\\`) {
		return path
	}
	normalized := strings.ReplaceAll(path, "/", `\`)
	prefix := ""
	rest := normalized
	if strings.HasPrefix(normalized, `\\`) {
		prefix = `\\`
		rest = normalized[2:]
	}
	for strings.Contains(rest, `\\`) {
		rest = strings.ReplaceAll(rest, `\\`, `\`)
	}
	return prefix + rest
}

// generatedPathWrites records cache-artifact capabilities minted by
// path.generate. Repository-local plan paths and clone-shared documents are
// deliberately excluded: path.write exists only for sandbox-independent
// review/report/prompt handoffs. Allocation (path.generate) and write
// authority (path.write) stay separate: a report grant is usable only by a
// caller whose profile already carries path.write.
type generatedPathWrites struct {
	mu    sync.RWMutex
	paths map[string]map[string]*generatedPathGrant
}

type generatedPathGrant struct {
	mu sync.Mutex
	// file is the held path.write descriptor where holdGeneratedPathGrant is
	// set; nil on Windows, where path.write reopens the path instead.
	file *os.File
	// identity is the granted file as opened at grant time; path.write
	// refuses any file that is not this one.
	identity os.FileInfo
	created  time.Time
	consumed bool
}

// close releases the held descriptor, if any. The caller holds g.mu or owns
// the grant exclusively.
func (g *generatedPathGrant) close() {
	if g.file != nil {
		_ = g.file.Close()
		g.file = nil
	}
}

const maxGeneratedPathGrants = 64

// processGeneratedWrites is shared by the daemon's per-connection MCP
// servers, so an ordinary reconnect does not lose a session's minted path.
// Session keys are globally unique within the cache root; a daemon restart
// intentionally revokes these short-lived cache-write capabilities instead
// of introducing a persisted authority record.
var processGeneratedWrites generatedPathWrites

func (g *generatedPathWrites) grant(sessionKey string, generated []wsstate.GeneratedPath) error {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return fmt.Errorf("path.generate: session_key is required for writable cache artifacts")
	}
	eligible := make([]wsstate.GeneratedPath, 0, len(generated))
	for _, item := range generated {
		if item.Kind != "review" && item.Kind != "report" && item.Kind != "prompt" {
			continue
		}
		eligible = append(eligible, item)
	}
	// The descriptor budget bounds path.write capabilities, not path.generate:
	// a legacy batch larger than the budget still returns every path, and only
	// its newest maxGeneratedPathGrants entries become writable, matching the
	// oldest-first eviction a sequence of smaller batches would produce.
	if len(eligible) > maxGeneratedPathGrants {
		eligible = eligible[len(eligible)-maxGeneratedPathGrants:]
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.paths == nil {
		g.paths = make(map[string]map[string]*generatedPathGrant)
	}

	// Every new grant is validated and opened before any earlier grant is
	// evicted, so a refused call leaves the existing grants intact.
	opened := make(map[string]*generatedPathGrant, len(eligible))
	for _, item := range eligible {
		// A reservation whose creation identity is unknown cannot be told
		// from an entry another process put there: refuse, fail closed.
		if item.Created == nil {
			closeGeneratedPathGrants(opened)
			return fmt.Errorf("path.generate: writable cache artifact %q has no creation identity", item.Path)
		}
		itemPath := normalizeGeneratedPathKey(item.Path)
		before, err := lstatGeneratedPath(itemPath)
		if err != nil {
			closeGeneratedPathGrants(opened)
			return fmt.Errorf("path.generate: inspect writable cache artifact %q: %w", item.Path, err)
		}
		if !before.Mode().IsRegular() {
			closeGeneratedPathGrants(opened)
			return fmt.Errorf("path.generate: writable cache artifact %q is not a regular file", item.Path)
		}
		file, err := openGeneratedPathGrant(itemPath)
		if err != nil {
			closeGeneratedPathGrants(opened)
			return fmt.Errorf("path.generate: open writable cache artifact %q: %w", item.Path, err)
		}
		after, err := file.Stat()
		if err != nil || !os.SameFile(before, after) || !os.SameFile(item.Created, after) {
			_ = file.Close()
			closeGeneratedPathGrants(opened)
			return fmt.Errorf("path.generate: writable cache artifact %q changed while it was granted", item.Path)
		}
		grant := &generatedPathGrant{identity: after, created: time.Now()}
		if holdGeneratedPathGrant {
			grant.file = file
		} else {
			_ = file.Close()
		}
		opened[itemPath] = grant
	}
	for g.grantCountLocked()+len(opened) > maxGeneratedPathGrants {
		g.evictOldestLocked()
	}
	for path, grant := range opened {
		if g.paths[sessionKey] == nil {
			g.paths[sessionKey] = make(map[string]*generatedPathGrant)
		}
		if prior := g.paths[sessionKey][path]; prior != nil {
			prior.mu.Lock()
			prior.close()
			prior.mu.Unlock()
		}
		g.paths[sessionKey][path] = grant
	}
	return nil
}

func closeGeneratedPathGrants(grants map[string]*generatedPathGrant) {
	for _, grant := range grants {
		grant.close()
	}
}

func (g *generatedPathWrites) grantCountLocked() int {
	total := 0
	for _, paths := range g.paths {
		total += len(paths)
	}
	return total
}

func (g *generatedPathWrites) evictOldestLocked() {
	var oldestKey, oldestPath string
	var oldest *generatedPathGrant
	for key, paths := range g.paths {
		for path, grant := range paths {
			if oldest == nil || grant.created.Before(oldest.created) {
				oldestKey, oldestPath, oldest = key, path, grant
			}
		}
	}
	if oldest == nil {
		return
	}
	delete(g.paths[oldestKey], oldestPath)
	if len(g.paths[oldestKey]) == 0 {
		delete(g.paths, oldestKey)
	}
	oldest.mu.Lock()
	oldest.close()
	oldest.mu.Unlock()
}

func (g *generatedPathWrites) write(sessionKey, path, content string) error {
	sessionKey = strings.TrimSpace(sessionKey)
	path = normalizeGeneratedPathKey(path)
	g.mu.Lock()
	grant := g.paths[sessionKey][path]
	if grant == nil {
		g.mu.Unlock()
		return fmt.Errorf("path.write refused: path was not generated for this session key as a writable cache artifact; call path.generate with your own key and return that path to your caller")
	}
	if grant.consumed {
		g.mu.Unlock()
		return fmt.Errorf("path.write refused: one-shot path was already consumed; call path.generate to mint a new path")
	}
	// Retain a tombstone within the existing global 64-entry budget. It
	// carries no open descriptor after the write and adds no file reads.
	grant.consumed = true
	grant.mu.Lock()
	g.mu.Unlock()
	defer func() {
		grant.close()
		grant.mu.Unlock()
	}()

	pathInfo, err := lstatGeneratedPath(path)
	if err != nil {
		return fmt.Errorf("path.write inspect target: %w", err)
	}
	file := grant.file
	if file == nil {
		// Windows: no descriptor was held, so a replace-save stays possible;
		// reopen and let the identity check below refuse a replaced file.
		file, err = openGeneratedPathGrant(path)
		if err != nil {
			return fmt.Errorf("path.write open artifact: %w", err)
		}
		defer file.Close()
	}
	fileInfo, err := file.Stat()
	if err != nil {
		return fmt.Errorf("path.write inspect granted artifact: %w", err)
	}
	if !pathInfo.Mode().IsRegular() || !fileInfo.Mode().IsRegular() || !os.SameFile(grant.identity, fileInfo) || !os.SameFile(pathInfo, fileInfo) {
		return fmt.Errorf("path.write refused: generated target is not a regular file")
	}
	if err := file.Truncate(0); err != nil {
		return fmt.Errorf("path.write truncate artifact: %w", err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		return fmt.Errorf("path.write seek artifact: %w", err)
	}
	if _, err := file.WriteString(content); err != nil {
		return fmt.Errorf("path.write content: %w", err)
	}
	return nil
}
