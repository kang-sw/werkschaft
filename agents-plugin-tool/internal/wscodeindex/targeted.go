package wscodeindex

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// refreshHints is what the manager knows about a worktree since the
// previous snapshot it passes to refreshWithHints. The zero value is a plain
// refresh: a warm hit within snapshotTTL, otherwise git status.
//
// Contract for the manager:
//   - watching: a subtree watcher on this root is healthy, was armed before
//     the git status that produced previous ran, and every event it has
//     delivered so far (drained without blocking just before the call) is
//     in paths. It lets a vouched snapshot answer, and a targeted refresh
//     run, past snapshotTTL. Set it false on overflow, failure, or an
//     unsupported root; the snapshot then falls back to the TTL.
//   - full: the manager lost track of changes (watcher overflow or error, a
//     hint queue that dropped entries): run git status. paths still name
//     the touched paths, whose fingerprints are then distrusted.
//   - distrustAll: the manager dropped its path list (more hints than it
//     keeps), so no list names the touched paths; set with full, and every
//     fingerprint of the previous overlay is distrusted.
//   - admitStatus: when set, called once just before git status starts;
//     false stops the refresh with errStatusDeferred before it writes any
//     mapping, and the manager keeps previous and every hint. A warm hit
//     or a path-targeted refresh never calls it.
//   - detached: this is a detached refresh of a bounded search; a git status
//     refresh then also stamps snapshot.detachedReadyAt when it completes.
//   - paths: every worktree path written through this manager (fs.write,
//     fs.edit) or reported by the watcher since previous, as clean
//     '/'-separated paths relative to the root, spelled exactly as written
//     or reported. Never drop an unknown path: anything this refresh cannot
//     prove tracked and indexable falls back to git status (see
//     targetedChanges). Paths under .git/ that only describe git's own
//     state (objects, refs, logs, index) may be filtered by the caller; HEAD
//     and index changes are caught by their stamps. .git/info/exclude and
//     .git/config must be passed (or set full), because they change ignore
//     rules.
//
// A returned snapshot accounts for every hint passed in: the manager clears
// those hints and keeps only events recorded after it started the call
// (its generation counter must be read before the call, so a write racing
// the refresh stays pending for the next one). On error the manager drops
// previous, as for refresh, and keeps the hints or sets full.
type refreshHints struct {
	watching, full, distrustAll bool
	detached                    bool
	paths                       []string
	admitStatus                 func() bool
}

// errStatusDeferred stops a refresh whose hints.admitStatus refused git
// status. Nothing was written to the mapping; previous stays valid.
var errStatusDeferred = errors.New("wscodeindex: git status deferred")

// distrustedPaths returns the hinted paths that hold a fingerprint in the
// previous overlay, or every overlay path when all is set. Their next read
// never trusts that fingerprint, so a same-size edit within one timestamp
// tick is still seen, whether the refresh is targeted or runs git status.
func distrustedPaths(overlay map[string]overlayEntry, paths []string, all bool) map[string]bool {
	if all {
		if len(overlay) == 0 {
			return nil
		}
		out := make(map[string]bool, len(overlay))
		for p := range overlay {
			out[p] = true
		}
		return out
	}
	var out map[string]bool
	for _, p := range paths {
		if _, ok := overlay[p]; !ok {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[p] = true
	}
	return out
}

// targetedChanges plans a path-targeted refresh of previous, which is
// vouched for and refreshable incrementally, without git status. Every
// hinted path must be a tracked indexable file or a deleted one; any other
// path returns ok false and the caller runs git status. The changes are the
// previous overlay's paths with their recorded actions, which carry keeps
// verbatim (no read, no lookup, no restore through ls-tree), plus the
// hinted paths classified as read or unmap. The union stays within
// maxOverlayPaths. The stored mappings of the hinted paths are left in
// r.existing.
func (r *refresher) targetedChanges(previous *snapshot, paths []string) (map[string]overlayAction, map[string]overlayEntry, bool, error) {
	hinted := make(map[string]overlayAction, min(len(paths), maxOverlayPaths+1))
	union := len(previous.overlay)
	for _, p := range paths {
		if _, dup := hinted[p]; dup {
			continue
		}
		hinted[p] = 0
		if _, ok := previous.overlay[p]; !ok {
			union++
		}
		if union > maxOverlayPaths {
			return nil, nil, false, nil
		}
	}
	stmt, err := r.db.PrepareContext(r.ctx, readMappingSQL)
	if err != nil {
		return nil, nil, false, fmt.Errorf("wscodeindex: read mapping: %w", err)
	}
	defer stmt.Close()
	r.existing = make(map[string]mapping, len(hinted))
	for _, p := range sortedKeys(hinted) {
		action, ok, err := r.classifyHint(stmt, previous, p)
		if err != nil || !ok {
			return nil, nil, false, err
		}
		hinted[p] = action
	}
	changes := make(map[string]overlayAction, len(previous.overlay)+len(hinted))
	carry := make(map[string]overlayEntry, len(previous.overlay))
	for p, e := range previous.overlay {
		if _, ok := hinted[p]; !ok {
			changes[p], carry[p] = e.action, e
		}
	}
	for p, a := range hinted {
		changes[p] = a
	}
	return changes, carry, true, nil
}

// classifyHint decides one hinted path for a targeted refresh: read for a
// tracked indexable file that exists, unmap for one that is gone, and ok
// false whenever only git status can decide.
//
// Ignore rules. Git status -uall never lists ignored files, and no ignore
// matcher runs in process, so a path is taken without git status only when
// it is proven tracked, which makes ignore rules irrelevant to it: either
// its stored row is clean (the HEAD listing mapped it, and the index stamp
// is unchanged since), or its row is dirty and the previous complete
// overlay recorded it as a tracked read (never a "??" path, whose row
// proves nothing). Everything else goes to git status, which applies every
// ignore source itself:
//   - .gitignore files anywhere and any path under a .git directory
//     (.git/info/exclude, .git/config, which may name core.excludesFile),
//     matched case-insensitively for case-insensitive file systems;
//   - untracked, unknown, or non-indexable paths (an in-root
//     core.excludesFile is one of them), directories, and paths that are
//     not clean relative paths.
//
// Residual limitation: an ignore source outside the worktree (the global or
// a configured core.excludesFile, or info/exclude of a linked worktree's
// common dir) produces no in-root event, and nothing stats it here. A
// change to it can therefore go unnoticed while snapshots stay warm or
// targeted: a path it newly ignores stays indexed and one it un-ignores
// stays missing. This self-heals at the next git status refresh: the next
// hint of an untracked or unknown path, a full hint, the TTL when no
// watcher vouches, a HEAD or index change, or a cold start. Tracked files
// are never affected, since ignore rules do not apply to them.
func (r *refresher) classifyHint(stmt *sql.Stmt, previous *snapshot, p string) (overlayAction, bool, error) {
	if !validHintPath(p) || ignoreSource(p) {
		return 0, false, nil
	}
	if _, ok := indexablePath(p); !ok {
		return 0, false, nil
	}
	m, found, err := readMapping(r.ctx, stmt, r.worktreeID, p)
	if err != nil || !found {
		return 0, false, err
	}
	if e, listed := previous.overlay[p]; listed && (e.untracked || e.action != overlayRead) || !listed && m.dirty {
		return 0, false, nil
	}
	r.existing[p] = m
	fi, err := os.Lstat(filepath.Join(r.root, filepath.FromSlash(p)))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return overlayUnmap, true, nil
	case err != nil, fi.IsDir():
		return 0, false, nil
	}
	return overlayRead, true, nil
}

// validHintPath reports whether p is a clean '/'-separated path inside the
// worktree root.
func validHintPath(p string) bool {
	if p == "" || p == "." || strings.ContainsRune(p, 0) || path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	if p == ".." || strings.HasPrefix(p, "../") {
		return false
	}
	return filepath.IsLocal(filepath.FromSlash(p))
}

// ignoreSource reports whether p names an in-root ignore source, or lies
// under a .git directory, compared case-insensitively.
func ignoreSource(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.EqualFold(seg, ".git") {
			return true
		}
	}
	return strings.EqualFold(path.Base(p), ".gitignore")
}
