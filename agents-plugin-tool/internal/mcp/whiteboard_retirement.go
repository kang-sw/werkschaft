package mcp

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// One sweep per project/cache pair in the daemon, shared by its connections
// and page reader. No recovery marker is needed: repeating the closed-set
// sweep after a restart is harmless, including after an older writer ran.
type whiteboardRetirement struct {
	roots sync.Map
	// sweep is an instance-local test seam for holding the background scan.
	sweep func(string, func() (map[string]bool, bool))
	// now is an instance-local clock for the artifact retention sweep.
	now func() time.Time
	// logf receives artifact retention failures; nil drops them.
	logf func(format string, args ...any)
}

var retiredWhiteboardPages whiteboardRetirement

// whiteboardSweepGuard is what the artifact sweep needs from the board stores:
// whether a folder is open, and an admission-serialized removal.
type whiteboardSweepGuard struct {
	held      func(dir string) bool
	exclusive func(dir string, fn func() error) (bool, error)
	logf      func(format string, args ...any)
}

func (r *whiteboardRetirement) afterOpen(root, cacheHome string, live func() (map[string]bool, bool), guard whiteboardSweepGuard) {
	if strings.TrimSpace(root) == "" {
		return
	}
	key := struct{ root, cache string }{filepath.Clean(root), cacheHome}
	if _, loaded := r.roots.LoadOrStore(key, true); loaded {
		return
	}
	sweep := r.sweep
	if sweep == nil {
		sweep = func(dir string, live func() (map[string]bool, bool)) {
			sweepRetiredWhiteboardPages(dir, live)
			// Artifact retention shares this one background pass: it never runs
			// on Apply, Read or a page render.
			logf := r.logf
			if logf == nil {
				logf = guard.logf
			}
			sweepWhiteboardArtifacts(dir, live, guard, r.now, logf)
		}
	}
	go sweep(filepath.Join(root, filepath.FromSlash(whiteboardDirRel)), live)
}

// sweepWhiteboardArtifacts applies the age and count retention of migrated
// legacy files, backup folders and retired session boards (wswhiteboard
// SweepArtifacts). Unknown session liveness skips retired-board removal.
func sweepWhiteboardArtifacts(dir string, live func() (map[string]bool, bool), guard whiteboardSweepGuard, now func() time.Time, logf func(string, ...any)) wswhiteboard.ArtifactGCResult {
	liveIDs, known := live()
	return wswhiteboard.SweepArtifacts(dir, wswhiteboard.ArtifactGCOptions{
		Now: now, Live: liveIDs, LiveKnown: known, Held: guard.held, Exclusive: guard.exclusive, Logf: logf,
	})
}

var (
	retiredMermaidFile = regexp.MustCompile(`^wb-mermaid-[0-9a-f]{12}\.js$`)
	retiredEmbedFile   = regexp.MustCompile(`^([a-z0-9]+)-[0-9a-f]+\.html$`)
)

func sweepRetiredWhiteboardPages(dir string, live func() (map[string]bool, bool)) {
	// A failed session listing cannot establish that an embed is dead.
	liveIDs, known := live()
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		name := entry.Name()
		remove := name == "index.html" || name == "index.stamp.js" || retiredMermaidFile.MatchString(name)
		// Legacy embeds were flat children of this directory. Never walk a
		// host-owned embed folder or interpret topic panel files as embeds.
		if !remove && known && filepath.Dir(path) == dir {
			match := retiredEmbedFile.FindStringSubmatch(name)
			remove = match != nil && !liveIDs[match[1]]
		}
		if remove {
			_ = os.Remove(path)
		}
		return nil
	})
}

func (s *sessionStore) retireWhiteboardPages(root string) {
	// Session lookup already resolved and memoized this path. Use the same
	// identity for a hosted caller's explicit cache and the daemon's environment.
	cacheHome, err := wsstate.CacheRoot(wsstate.Options{CacheHome: s.cacheHome})
	if err != nil {
		return
	}
	r := s.boardRetirement
	if r == nil {
		r = &retiredWhiteboardPages
	}
	guard := whiteboardSweepGuard{}
	if boards := s.boards; boards != nil {
		guard.held = boards.holdsDir
		guard.exclusive = boards.trySweepDir
		guard.logf = boards.options.Logf
	}
	r.afterOpen(root, cacheHome, s.liveReplyIDs, guard)
}
