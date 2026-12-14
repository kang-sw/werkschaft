package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Fixed shared-storage prefixes: refuse /storage itself and its direct children.
// A configured root deeper below /storage may still own prunable workspaces.
func remotePruneProtected(path string) bool {
	path = filepath.ToSlash(filepath.Clean(path))
	return path == "/storage" || filepath.ToSlash(filepath.Dir(path)) == "/storage"
}

func remotePruneSafeRoot(root string) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return fmt.Errorf("unsafe remote root")
	}
	for cur := root; ; cur = filepath.Dir(cur) {
		info, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
			return fmt.Errorf("unsafe remote root ancestor %q", cur)
		}
		if filepath.Dir(cur) == cur {
			break
		}
	}
	return nil
}

// All ancestry is checked with Lstat, including remote_root. Go's RemoveAll
// unlinks internal symlinks and Windows name-surrogate reparse points (junctions)
// rather than descending into their targets; the ancestry check confines removal.
func remotePruneConfined(root, path string) error {
	if err := remotePruneSafeRoot(root); err != nil {
		return err
	}
	root, path = filepath.Clean(root), filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("prune path outside root: %q", path)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 3 || parts[0] != "Projects" || wslock.ValidateLane(parts[1]) != nil || remotePruneProtected(path) {
		return fmt.Errorf("protected prune path: %q", path)
	}
	cur := root
	for i := -1; i < len(parts); i++ {
		if i >= 0 {
			cur = filepath.Join(cur, parts[i])
		}
		info, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
			return fmt.Errorf("unsafe prune directory: %q", cur)
		}
	}
	return nil
}

func remoteWorkspaceName(name string) bool {
	// Both segments admit underscores, so protect by the joined on-disk name,
	// rather than guessing a unique split of key__lane.
	for i := 0; i+2 <= len(name); i++ {
		if name[i:i+2] == "__" && wslock.ValidateLane(name[:i]) == nil && wslock.ValidateLane(name[i+2:]) == nil {
			return true
		}
	}
	return false
}

func remoteWorkspaceID(project, name string) string { return project + "/" + name }

func remoteWorkspaceIdentity(s wslockremote.Control) *wslock.Workspace {
	return &wslock.Workspace{Project: s.Project, WorktreeKey: s.WorktreeKey, Lane: s.Lane}
}

// Last use is a type-5 interprocess sidecar outside every sync driver's root.
// Payloads need no marker handling and full-root sync cannot remove this file.
func remoteWorkspaceTouch(s wslockremote.Control, now time.Time) error {
	dir, err := remoteWorkspaceSidecar(s)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, s.WorktreeKey+"__"+s.Lane)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe last-use marker %q", path)
	}
	return os.Chtimes(path, now, now)
}

// remoteWorkspaceSidecar returns the project's confined .ws-prune directory,
// creating it when absent. It holds last-use markers and workspace claim locks;
// prune never collects or sizes it (remotePruneCandidates skips dot names).
func remoteWorkspaceSidecar(s wslockremote.Control) (string, error) {
	dir := filepath.Join(s.RemoteRoot, "Projects", s.Project, ".ws-prune")
	parent := filepath.Dir(dir)
	// Check project ancestry before creating the sidecar directory.
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(parent, info) {
		return "", fmt.Errorf("unsafe workspace project")
	}
	if err := remotePruneConfined(s.RemoteRoot, filepath.Join(parent, s.WorktreeKey+"__"+s.Lane)); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if err := remotePruneConfined(s.RemoteRoot, dir); err != nil {
		return "", err
	}
	return dir, nil
}

func remoteWorkspaceLastUse(root, project, name string, fallback time.Time) (time.Time, error) {
	dir := filepath.Join(root, "Projects", project, ".ws-prune")
	if err := remotePruneConfined(root, dir); os.IsNotExist(err) {
		return fallback, nil
	} else if err != nil {
		return time.Time{}, err
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if os.IsNotExist(err) {
		return fallback, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	if !info.Mode().IsRegular() {
		return time.Time{}, fmt.Errorf("unsafe last-use marker")
	}
	return info.ModTime(), nil
}

// Sizing is best effort: undercounting may evict an extra idle LRU workspace.
// The post-deletion statfs check reports any remaining watermark shortfall.
type remotePruneNotices struct {
	details []error
	count   int
}

func (n *remotePruneNotices) add(err error) {
	if err == nil {
		return
	}
	n.count++
	if len(n.details) < 8 {
		n.details = append(n.details, err)
	}
}
func (n *remotePruneNotices) err() error {
	details := append([]error(nil), n.details...)
	if n.count > len(details) {
		details = append(details, fmt.Errorf("prune sizing notice: and %d more", n.count-len(details)))
	}
	return errors.Join(details...)
}

func remotePruneSize(path string) (int64, error) {
	var size int64
	var first error
	var skipped int
	record := func(err error) {
		if !errors.Is(err, fs.ErrNotExist) {
			skipped++
			if first == nil {
				first = err
			}
		}
	}
	err := filepath.WalkDir(path, func(entryPath string, d fs.DirEntry, err error) error {
		if err != nil {
			record(err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			record(err)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if wslockremote.IsReparsePoint(entryPath, info) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			size += info.Size()
		}
		return nil
	})
	if err != nil {
		record(err)
	}
	if first != nil {
		return size, fmt.Errorf("prune sizing notice: %s: skipped %d entries/subtrees: %w", path, skipped, first)
	}
	return size, nil
}

func remotePruneGoCacheDirConfined(root, cacheRoot, resolvedCacheRoot, dir string) (remotePruneFileID, error) {
	root, cacheRoot, dir = filepath.Clean(root), filepath.Clean(cacheRoot), filepath.Clean(dir)
	rel, err := filepath.Rel(root, dir)
	if err != nil || remotePruneProtected(cacheRoot) || remotePruneProtected(dir) ||
		rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return remotePruneFileID{}, fmt.Errorf("unsafe go cache directory: %q", dir)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if parts[0] != remoteGoCacheDirName || cacheRoot != remoteGoCacheDir(root) {
		return remotePruneFileID{}, fmt.Errorf("unsafe go cache directory: %q", dir)
	}
	cur := root
	var id remotePruneFileID
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		var info os.FileInfo
		if i == len(parts)-1 {
			info, id, err = remotePruneLstatIdentity(cur)
		} else {
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return remotePruneFileID{}, err
		}
		if info.Mode().Type() != fs.ModeDir {
			return remotePruneFileID{}, fmt.Errorf("unsafe go cache directory: %q", cur)
		}
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return remotePruneFileID{}, err
	}
	rel, err = filepath.Rel(resolvedCacheRoot, resolvedDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return remotePruneFileID{}, fmt.Errorf("go cache directory outside root: %q", dir)
	}
	return id, nil
}

func remotePruneGoCacheConfined(root, path string) error {
	if err := remotePruneSafeRoot(root); err != nil {
		return err
	}
	root, path = filepath.Clean(root), filepath.Clean(path)
	cacheRoot := remoteGoCacheDir(root)
	rel, err := filepath.Rel(root, path)
	if err != nil || remotePruneProtected(cacheRoot) || remotePruneProtected(path) ||
		rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("unsafe go cache path: %q", path)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 2 || parts[0] != remoteGoCacheDirName {
		return fmt.Errorf("unsafe go cache path: %q", path)
	}
	rootInfo, err := os.Lstat(cacheRoot)
	if err != nil {
		return err
	}
	if rootInfo.Mode().Type() != fs.ModeDir {
		return fmt.Errorf("unsafe go cache directory: %q", cacheRoot)
	}
	resolved, err := filepath.EvalSymlinks(cacheRoot)
	if err != nil {
		return err
	}
	if _, err := remotePruneGoCacheDirConfined(root, cacheRoot, resolved, filepath.Dir(path)); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode().Type() != fs.ModeDir && !info.Mode().IsRegular() {
		return fmt.Errorf("unsafe go cache entry: %q", path)
	}
	return nil
}
