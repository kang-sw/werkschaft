package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// The sentinel is a type-5 interprocess ownership/eligibility file AND the
// process-safe shared-use/exclusive-trim lease. Never remove or replace it.
// Enrollment asserts exclusive native management: detached applications which
// close inherited lease descriptors (including close_fds subprocesses) and
// Windows breakaway applications are unmanaged and ineligible for these roots.
const remoteSharedCacheMarker = ".ws-managed-cache"
const remoteSharedCacheMarkerText = "ws-managed-cache-v1\nnative-inherited-leases-only\n"
const remoteSharedCacheMaxDepth = 256

var (
	errRemoteSharedCacheBusy      = errors.New("managed cache lease busy")
	errRemoteSharedCacheUnmanaged = errors.New("unmanaged cache")
)

type remoteSharedCacheIdentity struct {
	path string
	id   remotePruneFileID
}

// remoteSharedCacheLease is tied to the original open root and marker, not
// merely their names. There is no age override and no global sweep lock.
type remoteSharedCacheLease struct {
	root        string
	remoteRoot  string
	lockRoot    string
	dir, marker *os.File
	ancestry    []remoteSharedCacheIdentity
	markerID    remotePruneFileID
	exclusive   bool
}

func remoteSharedCacheError(root string, err error) error {
	return fmt.Errorf("shared cache %q (%s): %w", root, remoteSharedCacheMarker, err)
}

func remoteSharedCacheDirectory(path string, info os.FileInfo) error {
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(path, info) {
		return fmt.Errorf("unsafe directory %q", path)
	}
	return nil
}

// Capture every ancestor rather than just the resolved spelling: replacing a
// directory by another real directory must fail the subsequent identity check.
func remoteSharedCacheAncestry(root string) ([]remoteSharedCacheIdentity, error) {
	var out []remoteSharedCacheIdentity
	for cur := root; ; cur = filepath.Dir(cur) {
		if len(out) == remoteSharedCacheMaxDepth {
			return nil, errors.New("cache ancestry too deep")
		}
		info, id, err := remotePruneLstatIdentity(cur)
		if err != nil {
			return nil, err
		}
		if err := remoteSharedCacheDirectory(cur, info); err != nil {
			return nil, err
		}
		if err := remoteSharedCacheAncestorOwner(cur, info); err != nil {
			return nil, err
		}
		if cur != root {
			_, err := os.Lstat(filepath.Join(cur, remoteSharedCacheMarker))
			if err == nil {
				return nil, fmt.Errorf("overlapping managed cache ancestor %q", cur)
			}
			if !os.IsNotExist(err) {
				return nil, err
			}
		}
		out = append(out, remoteSharedCacheIdentity{cur, id})
		if filepath.Dir(cur) == cur {
			return out, nil
		}
	}
}

func remoteSharedCacheRecheckAncestry(ancestry []remoteSharedCacheIdentity) error {
	for _, original := range ancestry {
		info, err := os.Lstat(original.path)
		if err != nil {
			return err
		}
		if err := remoteSharedCacheDirectory(original.path, info); err != nil {
			return err
		}
		if !remotePruneSameIdentity(original.path, info, original.id) {
			return fmt.Errorf("cache ancestor identity changed: %q", original.path)
		}
		if err := remoteSharedCacheAncestorOwner(original.path, info); err != nil {
			return err
		}
	}
	return nil
}

// Recheck verifies the held handles as well as the original path identities.
// A failure withdraws permission to remove anything, including at Release.
func (l *remoteSharedCacheLease) Recheck() error {
	if l == nil || l.dir == nil || l.marker == nil {
		return errors.New("cache lease is closed")
	}
	fail := func(err error) error { return remoteSharedCacheError(l.root, err) }
	if err := wslockremote.ValidateSharedCacheRoot(l.root, l.remoteRoot, l.lockRoot); err != nil {
		return fail(err)
	}
	if err := remoteSharedCacheRecheckAncestry(l.ancestry); err != nil {
		return fail(err)
	}
	for _, ancestor := range l.ancestry[1:] {
		_, err := os.Lstat(filepath.Join(ancestor.path, remoteSharedCacheMarker))
		if err == nil {
			return fail(fmt.Errorf("overlapping managed cache ancestor %q", ancestor.path))
		}
		if !os.IsNotExist(err) {
			return fail(err)
		}
	}
	markerPath := filepath.Join(l.root, remoteSharedCacheMarker)
	info, err := os.Lstat(markerPath)
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() || wslockremote.IsReparsePoint(markerPath, info) ||
		!remotePruneSameIdentity(markerPath, info, l.markerID) {
		return fail(errors.New("marker identity or type changed"))
	}
	if err := remoteSharedCacheMatchPath(l.dir, l.root, true); err != nil {
		return fail(err)
	}
	if err := remoteSharedCacheMatchPath(l.marker, markerPath, false); err != nil {
		return fail(err)
	}
	if err := remoteSharedCacheOwned(l.dir, true); err != nil {
		return fail(err)
	}
	if err := remoteSharedCacheOwned(l.marker, false); err != nil {
		return fail(err)
	}
	var contents [len(remoteSharedCacheMarkerText) + 1]byte
	n, err := l.marker.ReadAt(contents[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return fail(err)
	}
	if string(contents[:n]) != remoteSharedCacheMarkerText {
		return fail(errors.New("marker does not assert native managed-cache eligibility"))
	}
	return nil
}

// Release always closes handles, even when replacement/ancestry rechecks fail.
// Unix uses close, never LOCK_UN: inherited references must retain their flock.
func (l *remoteSharedCacheLease) Release() error {
	if l == nil || (l.dir == nil && l.marker == nil) {
		return nil
	}
	err := l.Recheck()
	if l.marker != nil {
		err = errors.Join(err, l.marker.Close())
		l.marker = nil
	}
	if l.dir != nil {
		err = errors.Join(err, l.dir.Close())
		l.dir = nil
	}
	return err
}

// CheckRemoval authorizes only a scanned strict descendant under an exclusive
// lease. Call immediately before EACH removal and stop that root on failure.
// The caller still owns candidate selection, budgeting and removal; root and
// sentinel removal are never authorized. The subtree check is bounded and
// streaming, protecting nested markers even from a recursive RemoveAll caller.
func (l *remoteSharedCacheLease) CheckRemoval(path string, want remotePruneFileID) error {
	if l == nil || !l.exclusive {
		return errors.New("exclusive cache trim lease required")
	}
	if err := l.Recheck(); err != nil {
		return err
	}
	fail := func(err error) error { return remoteSharedCacheError(l.root, err) }
	rel, err := filepath.Rel(l.root, path)
	if err != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
		rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fail(errors.New("removal is not a strict cache descendant"))
	}
	cur := l.root
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		if strings.EqualFold(part, remoteSharedCacheMarker) {
			return fail(errors.New("managed-cache marker is never removable"))
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return fail(err)
		}
		if info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
			return fail(fmt.Errorf("unsafe removal ancestry %q", cur))
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return fail(fmt.Errorf("non-directory removal ancestor %q", cur))
			}
		} else {
			if !remotePruneSameIdentity(cur, info, want) {
				return fail(fmt.Errorf("candidate identity changed: %q", cur))
			}
			remaining := 100000
			if err := remoteSharedCacheRemovalTree(cur, info, 0, &remaining); err != nil {
				return fail(err)
			}
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fail(err)
	}
	if !remotePruneSameIdentity(path, info, want) {
		return fail(fmt.Errorf("candidate identity changed: %q", path))
	}
	return l.Recheck()
}

func remoteSharedCacheRemovalTree(path string, info os.FileInfo, depth int, remaining *int) error {
	*remaining--
	if *remaining < 0 || depth >= remoteSharedCacheMaxDepth {
		return errors.New("cache removal safety scan limit exceeded")
	}
	if strings.EqualFold(filepath.Base(path), remoteSharedCacheMarker) ||
		info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(path, info) {
		return fmt.Errorf("protected marker/link in removal subtree: %q", path)
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular cache entry: %q", path)
		}
		return nil
	}
	dir, err := remoteSharedCacheOpenDir(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := remoteSharedCacheMatchPath(dir, path, true); err != nil {
		return err
	}
	for {
		entries, err := dir.Readdir(64)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		for _, entry := range entries {
			if err := remoteSharedCacheRemovalTree(filepath.Join(path, entry.Name()), entry, depth+1, remaining); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

// acquireRemoteSharedCacheTrim never creates/enrolls a root and never waits for
// readers. Every error is local to cacheRoot: the caller reports it and proceeds
// with unrelated safe roots and workspace pruning.
func acquireRemoteSharedCacheTrim(s wslockremote.Control, lockRoot, cacheRoot string) (*remoteSharedCacheLease, error) {
	return acquireRemoteSharedCache(s, lockRoot, cacheRoot, false, true)
}

func acquireRemoteSharedCache(s wslockremote.Control, lockRoot, root string, enroll, exclusive bool) (_ *remoteSharedCacheLease, result error) {
	fail := func(err error) (*remoteSharedCacheLease, error) { return nil, remoteSharedCacheError(root, err) }
	if err := wslockremote.ValidateSharedCacheRoot(root, s.RemoteRoot, lockRoot); err != nil {
		return fail(err)
	}
	if enroll {
		if _, err := os.Lstat(root); os.IsNotExist(err) {
			// Never MkdirAll: all ancestors must exist, be link-free and retain
			// their identities across the single-directory creation.
			parent := filepath.Dir(root)
			ancestors, err := remoteSharedCacheAncestry(parent)
			if err != nil {
				return fail(fmt.Errorf("%w: cannot safely create root: %v", errRemoteSharedCacheUnmanaged, err))
			}
			if _, err := os.Lstat(filepath.Join(parent, remoteSharedCacheMarker)); err == nil {
				return fail(errors.New("overlapping managed cache parent"))
			} else if !os.IsNotExist(err) {
				return fail(err)
			}
			dir, err := remoteSharedCacheOpenDir(parent)
			if err != nil {
				return fail(err)
			}
			defer dir.Close()
			if err := remoteSharedCacheMatchPath(dir, parent, true); err != nil {
				return fail(err)
			}
			if err := remoteSharedCacheRecheckAncestry(ancestors); err != nil {
				return fail(err)
			}
			if err := remoteSharedCacheMkdir(dir, filepath.Base(root)); err != nil && !os.IsExist(err) {
				return fail(err)
			}
			if err := remoteSharedCacheRecheckAncestry(ancestors); err != nil {
				return fail(err)
			}
		} else if err != nil {
			return fail(err)
		}
	}
	ancestry, err := remoteSharedCacheAncestry(root)
	if os.IsNotExist(err) {
		return fail(fmt.Errorf("%w: root absent; not enrolled", errRemoteSharedCacheUnmanaged))
	}
	if err != nil {
		return fail(err)
	}
	dir, err := remoteSharedCacheOpenDir(root)
	if err != nil {
		return fail(err)
	}
	l := &remoteSharedCacheLease{root: root, remoteRoot: s.RemoteRoot, lockRoot: lockRoot, dir: dir, ancestry: ancestry, exclusive: exclusive}
	defer func() {
		if result != nil {
			if l.marker != nil {
				_ = l.marker.Close()
			}
			_ = dir.Close()
		}
	}()
	if err := remoteSharedCacheMatchPath(dir, root, true); err != nil {
		return fail(err)
	}
	// Match the open directory against the originally captured path too.
	if err := remoteSharedCacheRecheckAncestry(ancestry); err != nil {
		return fail(err)
	}
	createdMarker := false
	l.marker, err = remoteSharedCacheOpenMarker(dir, false)
	if os.IsNotExist(err) {
		if !enroll {
			return fail(fmt.Errorf("%w: marker absent; root not enrolled", errRemoteSharedCacheUnmanaged))
		}
		empty, err := remoteSharedCacheEmpty(dir, false)
		if err != nil {
			return fail(err)
		}
		if !empty {
			return fail(fmt.Errorf("%w: existing nonempty unmarked root; preserved without enrollment", errRemoteSharedCacheUnmanaged))
		}
		if err := remoteSharedCacheOwned(dir, true); err != nil {
			return fail(err)
		}
		if err := remoteSharedCacheRecheckAncestry(ancestry); err != nil {
			return fail(err)
		}
		l.marker, err = remoteSharedCacheOpenMarker(dir, true)
		createdMarker = err == nil
		if err != nil {
			return fail(err)
		} // Concurrent enrollment is retried by a later job.
		// Keep the new sentinel exclusively locked until eligibility is complete.
		if err := remoteSharedCacheLock(l.marker, true); err != nil {
			return fail(err)
		}
		if err := remoteSharedCacheMatchPath(dir, root, true); err != nil {
			return fail(err)
		}
		if err := remoteSharedCacheRecheckAncestry(ancestry); err != nil {
			return fail(err)
		}
		empty, err = remoteSharedCacheEmpty(dir, true)
		if err != nil || !empty {
			// Do not leave a valid eligibility assertion if a writer raced enrollment.
			// Leave the empty sentinel fail-closed rather than unlink a lock inode that
			// another process may already have opened.
			return fail(fmt.Errorf("cache changed during enrollment; marker ineligible: %v", err))
		}
		if err := remoteSharedCacheOwned(l.marker, false); err != nil {
			return fail(err)
		}
		if err := remoteSharedCacheMatchPath(l.marker, filepath.Join(root, remoteSharedCacheMarker), false); err != nil {
			return fail(err)
		}
		if _, err := l.marker.WriteString(remoteSharedCacheMarkerText); err != nil {
			return fail(err)
		}
	} else if err != nil {
		return fail(err)
	}
	if createdMarker {
		if !exclusive {
			if err := remoteSharedCacheDowngrade(l.marker); err != nil {
				return fail(err)
			}
		}
	} else if err := remoteSharedCacheLock(l.marker, exclusive); err != nil {
		return fail(err)
	}
	markerPath := filepath.Join(root, remoteSharedCacheMarker)
	_, l.markerID, err = remotePruneLstatIdentity(markerPath)
	if err != nil {
		return fail(err)
	}
	if err := l.Recheck(); err != nil {
		return nil, err
	}
	return l, nil
}

// Reading at most two names proves emptiness without allocating in proportion
// to a pre-existing unmarked cache. Reopen for a fresh directory cursor.
func remoteSharedCacheEmpty(dir *os.File, markerOnly bool) (bool, error) {
	fresh, err := remoteSharedCacheOpenDir(dir.Name())
	if err != nil {
		return false, err
	}
	defer fresh.Close()
	if err := remoteSharedCacheMatchPath(dir, dir.Name(), true); err != nil {
		return false, err
	}
	names, err := fresh.Readdirnames(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if markerOnly {
		return len(names) == 1 && names[0] == remoteSharedCacheMarker, nil
	}
	return len(names) == 0, nil
}
