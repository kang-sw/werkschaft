package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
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

// generatedPathWrites pairs token authority with the optional held-FD cache.
// After restart or FD eviction POSIX inode reuse remains possible; the 24h TTL
// and the session's own cache path bound that residual identity window.
type generatedPathWrites struct {
	tokens generatedPathTokenStore
	fds    *generatedPathFDCache
	// fileID is an isolated grant test seam. Writes always use the OS helper.
	fileID func(*os.File, os.FileInfo, os.FileInfo) (wsstate.FileID, error)
	// afterParentPinned is a write-path test barrier that runs after the
	// parent directory handle is pinned and before any leaf access.
	afterParentPinned func()
}

var processGeneratedWrites = generatedPathWrites{tokens: &processGeneratedPathTokens, fds: &processGeneratedPathFDs}

func (s *Server) generatedWrites() generatedPathWrites {
	if s.generatedPathTokens != nil {
		return generatedPathWrites{tokens: s.generatedPathTokens, fds: &processGeneratedPathFDs}
	}
	return processGeneratedWrites
}

func generatedPathKindMatches(path, kind string) bool {
	return (kind == "review" || kind == "report" || kind == "prompt") && filepath.Base(filepath.Dir(path)) == kind+"-paths"
}

func (g generatedPathWrites) grant(sessionKey string, generated []wsstate.GeneratedPath) error {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return fmt.Errorf("path.generate: session_key is required for writable cache artifacts")
	}
	eligible := make([]wsstate.GeneratedPath, 0, wsmeta.MaxGeneratedPathGrantsPerSession)
	seen := make(map[string]bool)
	for i := len(generated) - 1; i >= 0 && len(eligible) < wsmeta.MaxGeneratedPathGrantsPerSession; i-- {
		item := generated[i]
		if item.Kind != "review" && item.Kind != "report" && item.Kind != "prompt" {
			continue
		}
		item.Path = normalizeGeneratedPathKey(item.Path)
		if seen[item.Path] {
			continue
		}
		seen[item.Path] = true
		eligible = append(eligible, item)
	}
	if len(eligible) == 0 {
		return nil
	}
	g.fds.grantMu.Lock()
	defer g.fds.grantMu.Unlock()
	staged := make(map[wsmeta.GeneratedPathKey]*os.File, len(eligible))
	defer func() {
		for _, file := range staged {
			_ = file.Close()
		}
	}()
	grants := make([]wsmeta.GeneratedPathGrant, 0, len(eligible))
	for i := len(eligible) - 1; i >= 0; i-- {
		item := eligible[i]
		if item.Created == nil {
			return fmt.Errorf("path.generate: writable cache artifact %q has no creation identity", item.Path)
		}
		if !generatedPathKindMatches(item.Path, item.Kind) {
			return fmt.Errorf("path.generate: writable cache artifact %q has invalid kind", item.Path)
		}
		before, err := lstatGeneratedPath(item.Path)
		if err != nil {
			return fmt.Errorf("path.generate: inspect writable cache artifact %q: %w", item.Path, err)
		}
		if !before.Mode().IsRegular() {
			return fmt.Errorf("path.generate: writable cache artifact %q is not a regular file", item.Path)
		}
		file, err := openGeneratedPathGrant(item.Path)
		if err != nil {
			return fmt.Errorf("path.generate: open writable cache artifact %q: %w", item.Path, err)
		}
		key := wsmeta.GeneratedPathKey{SessionKey: sessionKey, Path: item.Path}
		staged[key] = file
		after, err := file.Stat()
		if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || !os.SameFile(item.Created, after) {
			return fmt.Errorf("path.generate: writable cache artifact %q changed while it was granted", item.Path)
		}
		identity := generatedPathFileID
		if g.fileID != nil {
			identity = g.fileID
		}
		id, err := identity(file, before, after)
		grant := wsmeta.GeneratedPathGrant{Path: item.Path, Kind: item.Kind, ID: id}
		if err != nil || !grant.Valid() {
			return fmt.Errorf("path.generate: writable cache artifact %q has invalid file identity: %v", item.Path, err)
		}
		if !holdGeneratedPathGrant {
			_ = file.Close()
			delete(staged, key)
		}
		grants = append(grants, grant)
	}
	g.fds.mu.Lock()
	defer g.fds.mu.Unlock()
	removed, err := g.tokens.GrantGeneratedPaths(context.Background(), sessionKey, grants)
	if err != nil {
		return fmt.Errorf("path.generate: store writable cache artifacts: %w", err)
	}
	absent := make(map[wsmeta.GeneratedPathKey]bool, len(removed))
	for _, key := range removed {
		absent[key] = true
		g.fds.dropLocked(key)
	}
	for _, grant := range grants {
		key := wsmeta.GeneratedPathKey{SessionKey: sessionKey, Path: grant.Path}
		g.fds.dropLocked(key)
		if holdGeneratedPathGrant && !absent[key] {
			g.fds.putLocked(key, staged[key])
			delete(staged, key)
		}
	}
	return nil
}

func (g generatedPathWrites) write(sessionKey, path, content string) error {
	sessionKey = strings.TrimSpace(sessionKey)
	path = normalizeGeneratedPathKey(path)
	key := wsmeta.GeneratedPathKey{SessionKey: sessionKey, Path: path}
	g.fds.mu.Lock()
	grant, err := g.tokens.ConsumeGeneratedPath(context.Background(), key)
	var file *os.File
	if err == nil || errors.Is(err, wsmeta.ErrGeneratedPathMissing) || errors.Is(err, wsmeta.ErrGeneratedPathConsumed) {
		file = g.fds.takeLocked(key)
	}
	g.fds.mu.Unlock()
	if file != nil {
		defer file.Close()
	}
	if errors.Is(err, wsmeta.ErrGeneratedPathConsumed) {
		return fmt.Errorf("path.write refused: one-shot path was already consumed; call path.generate to mint a new path")
	}
	if errors.Is(err, wsmeta.ErrGeneratedPathMissing) {
		return fmt.Errorf("path.write refused: path was not generated for this session key as a writable cache artifact; call path.generate with your own key and return that path to your caller")
	}
	if err != nil {
		return fmt.Errorf("path.write claim artifact: %w", err)
	}
	if !grant.Valid() || grant.Path != path || !generatedPathKindMatches(path, grant.Kind) {
		return fmt.Errorf("path.write refused: generated target is not a regular file")
	}
	refused := fmt.Errorf("path.write refused: generated target is not a regular file")
	dir, name := filepath.Dir(path), filepath.Base(path)
	parentInfo, err := lstatGeneratedPath(dir)
	if err != nil {
		return fmt.Errorf("path.write inspect target: %w", err)
	}
	if parentInfo.Mode().Type() != os.ModeDir {
		return refused
	}
	// Every leaf lookup below resolves through this no-follow directory handle,
	// never through the mutable pathname, so a parent swapped after this point
	// cannot redirect the lookup; the binding is re-verified before mutation.
	parent, err := openGeneratedPathParent(dir)
	if err != nil {
		return fmt.Errorf("path.write inspect target: %w", err)
	}
	defer parent.Close()
	pinnedInfo, err := parent.Stat()
	if err != nil || !pinnedInfo.IsDir() || !os.SameFile(parentInfo, pinnedInfo) {
		return refused
	}
	if g.afterParentPinned != nil {
		g.afterParentPinned()
	}
	if !generatedPathMatchesAt(parent, name, grant.ID) {
		return refused
	}
	if file == nil {
		file, err = openGeneratedPathAt(parent, name)
		if err != nil {
			return fmt.Errorf("path.write open artifact: %w", err)
		}
		defer file.Close()
	}
	fileInfo, err := file.Stat()
	if err != nil {
		return fmt.Errorf("path.write inspect granted artifact: %w", err)
	}
	if !fileInfo.Mode().IsRegular() {
		return refused
	}
	// The leaf name was matched to grant.ID through the pinned parent above, so
	// the descriptor's own identity stands in for the path-side probe here.
	id, err := generatedPathFileID(file, fileInfo, fileInfo)
	if err != nil || id.Index == 0 || id != grant.ID {
		return refused
	}
	// Re-verify, immediately before mutation, that the pathname's parent is still
	// the pinned directory and that its leaf is still the granted file.
	currentParent, err := lstatGeneratedPath(dir)
	if err != nil || currentParent.Mode().Type() != os.ModeDir || !os.SameFile(currentParent, pinnedInfo) {
		return refused
	}
	if !generatedPathMatchesAt(parent, name, grant.ID) {
		return refused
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
