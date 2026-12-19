package mcp

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// One cache sweep and one legacy sweep per project/cache pair, shared by connections
// and page reader. No recovery marker is needed: repeating the closed-set
// sweep after a restart is harmless, including after an older writer ran.
type whiteboardRetirement struct {
	cacheRoots  sync.Map
	legacyRoots sync.Map
	// sweep is an instance-local test seam for holding the background scan.
	sweep func(string, func() (map[string]bool, bool))
	// now is an instance-local clock for the artifact retention sweep.
	now func() time.Time
	// logf receives artifact retention failures; nil drops them.
	logf func(format string, args ...any)
	// running counts the launched sweeps until they return (wait).
	running inflight
}

var retiredWhiteboardPages whiteboardRetirement

// whiteboardSweepGuard is what the artifact sweep needs from the board stores:
// whether a folder is open, and an admission-serialized removal.
type whiteboardSweepGuard struct {
	held      func(dir string) bool
	exclusive func(dir string, fn func() error) (bool, error)
	logf      func(format string, args ...any)
}

func (r *whiteboardRetirement) afterOpen(boardsDir, root, cacheRoot string, live func() (map[string]bool, bool), guard whiteboardSweepGuard) {
	logf := r.logf
	if logf == nil {
		logf = guard.logf
	}
	if boardsDir != "" {
		if _, loaded := r.cacheRoots.LoadOrStore(filepath.Clean(boardsDir), true); !loaded {
			r.running.add()
			go func() {
				defer r.running.done()
				if r.sweep != nil {
					r.sweep(boardsDir, live)
					return
				}
				sweepWhiteboardArtifacts(boardsDir, live, guard, r.now, logf)
			}()
		}
	}
	if strings.TrimSpace(root) == "" {
		return
	}
	key := struct{ root, cache string }{filepath.Clean(root), cacheRoot}
	if _, loaded := r.legacyRoots.LoadOrStore(key, true); !loaded {
		legacyDir := filepath.Join(root, filepath.FromSlash(legacyWhiteboardDirRel))
		if _, err := os.Stat(legacyDir); err == nil {
			r.running.add()
			go func() {
				defer r.running.done()
				if r.sweep != nil {
					r.sweep(legacyDir, live)
					return
				}
				sweepRetiredWhiteboardPages(legacyDir, live)
				sweepWhiteboardArtifacts(legacyDir, live, guard, r.now, logf)
			}()
		}
	}
}

// wait blocks until the sweeps launched before the call return or ctx ends,
// and returns how many were still running when ctx ended. The dedup state
// stays, so a later open of a swept root starts no second sweep.
func (r *whiteboardRetirement) wait(ctx context.Context) int {
	return r.running.wait(ctx)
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
	if s.boards == nil {
		return
	}
	boards := s.boards
	boardsDir, daemonCacheRoot := boards.boardsRoot(), boards.cacheRoot()
	daemonLive := func() (map[string]bool, bool) { return liveReplyIDsInCache(daemonCacheRoot, boards.sessionRecords()) }
	r := s.boardRetirement
	if r == nil {
		r = &retiredWhiteboardPages
	}
	guard := whiteboardSweepGuard{held: boards.holdsDir, exclusive: boards.trySweepDir, logf: boards.options.Logf}
	r.afterOpen(boardsDir, root, daemonCacheRoot, daemonLive, guard)
}
