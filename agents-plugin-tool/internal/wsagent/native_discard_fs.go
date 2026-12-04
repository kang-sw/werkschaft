package wsagent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

func validDiscardSessionID(id string) bool {
	if id == "" || strings.TrimSpace(id) != id || id == "." || strings.Contains(id, "..") || strings.ContainsAny(id, `/\:*?<>|"`) {
		return false
	}
	for _, c := range id {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func discardAbs(path string) (string, error) {
	p, err := filepath.Abs(wscred.StripWindowsExtendedPrefix(path))
	return filepath.Clean(p), err
}

func discardPathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// discardRelative rejects both the root itself and lexical escapes before
// any filesystem access. Windows paths compare without case distinctions.
func discardRelative(root, path string) (string, bool) {
	rel, err := filepath.Rel(discardPathKey(root), discardPathKey(path))
	return rel, err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// managedDiscardPath checks every component, including the root and target.
// Missing and linked paths are skipped; real I/O errors must reach the caller
// so a later cleanup can retry after a transient file lock.
func managedDiscardPath(root, path string, directory bool) (string, bool, error) {
	root, err := discardAbs(root)
	if err != nil {
		return "", false, err
	}
	path, err = discardAbs(path)
	if err != nil {
		return "", false, err
	}
	if _, ok := discardRelative(root, path); !ok {
		return "", false, nil
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", false, err
	}
	parts := append([]string{""}, strings.Split(rel, string(filepath.Separator))...)
	p := root
	for i, part := range parts {
		p = filepath.Join(p, part)
		info, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", false, nil
		}
		if (i < len(parts)-1 || directory) && !info.IsDir() {
			return "", false, fmt.Errorf("native discard: expected directory %q", p)
		}
		if i == len(parts)-1 && !directory && !info.Mode().IsRegular() {
			return "", false, fmt.Errorf("native discard: expected file %q", p)
		}
	}
	resolve := path
	if !directory {
		resolve = filepath.Dir(path)
	}
	real, err := filepath.EvalSymlinks(resolve)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	real, err = discardAbs(real)
	if err != nil {
		return "", false, err
	}
	if discardPathKey(real) != discardPathKey(resolve) {
		return "", false, nil
	}
	if _, ok := discardRelative(root, real); !ok && (directory || discardPathKey(real) != discardPathKey(root)) {
		return "", false, nil
	}
	return path, true, nil
}

func resolveManagedHarnessSlotDirs(harness string, spec DiscardSpec) (string, []string, error) {
	if spec.SessionID == "" {
		return "", nil, nil
	}
	if !validDiscardSessionID(spec.SessionID) {
		return "", nil, fmt.Errorf("native discard: invalid session ID %q", spec.SessionID)
	}
	if strings.TrimSpace(spec.ManagedSlotsRoot) == "" {
		return "", nil, nil
	}
	if !validDiscardSessionID(harness) {
		return "", nil, fmt.Errorf("native discard: invalid harness %q", harness)
	}
	managedRoot, err := discardAbs(spec.ManagedSlotsRoot)
	if err != nil {
		return "", nil, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(managedRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	resolvedRoot, err = discardAbs(resolvedRoot)
	if err != nil {
		return "", nil, err
	}
	harnessRoot, ok, err := managedDiscardPath(resolvedRoot, filepath.Join(resolvedRoot, harness), true)
	if err != nil || !ok {
		return "", nil, err
	}
	var dirs []string
	seen := map[string]bool{}
	include := func(candidate string) error {
		candidate, err := discardAbs(candidate)
		if err != nil {
			return err
		}
		// The configured managed root itself may be an alias. Substitute
		// only that trusted prefix; never resolve an arbitrary slot symlink.
		if _, inside := discardRelative(managedRoot, candidate); inside {
			rel, err := filepath.Rel(managedRoot, candidate)
			if err != nil {
				return err
			}
			candidate = filepath.Join(resolvedRoot, rel)
		}
		if seen[discardPathKey(candidate)] {
			return nil
		}
		dir, ok, err := managedDiscardPath(harnessRoot, candidate, true)
		if err != nil || !ok {
			return err
		}
		if !seen[discardPathKey(dir)] {
			seen[discardPathKey(dir)] = true
			dirs = append(dirs, dir)
		}
		return nil
	}
	if spec.SlotConfigDir != "" {
		if err := include(spec.SlotConfigDir); err != nil {
			return harnessRoot, nil, err
		}
	}
	if id := spec.AccountSlotID; id != "" && id != wscred.DefaultAccountSlotID && wscred.ValidAccountSlotID(id) {
		if err := include(filepath.Join(harnessRoot, id)); err != nil {
			return harnessRoot, nil, err
		}
	}
	if spec.SearchAllManagedSlots {
		entries, err := os.ReadDir(harnessRoot)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return harnessRoot, dirs, nil
			}
			return harnessRoot, nil, err
		}
		for _, e := range entries {
			if e.IsDir() && e.Type()&os.ModeSymlink == 0 {
				if err := include(filepath.Join(harnessRoot, e.Name())); err != nil {
					return harnessRoot, nil, err
				}
			}
		}
	}
	return harnessRoot, dirs, nil
}

func removeManagedFile(slotRoot, path string) error {
	p, ok, err := managedDiscardPath(slotRoot, path, false)
	if err != nil || !ok {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func removeManagedDir(slotRoot, dir string) error {
	p, ok, err := managedDiscardPath(slotRoot, dir, true)
	if err != nil || !ok {
		return err
	}
	err = os.RemoveAll(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// walkManagedNativeFiles refuses linked roots and never descends through a
// linked entry. The removal helpers recheck containment at the mutation site.
func walkManagedNativeFiles(ctx context.Context, slot, root string, visit fs.WalkDirFunc) error {
	return walkManagedNativeEntries(ctx, slot, root, false, visit)
}

// includeLinks lets age validation reject a whole tree containing links. The
// deletion walkers keep their existing behavior of skipping linked entries.
func walkManagedNativeEntries(ctx context.Context, slot, root string, includeLinks bool, visit fs.WalkDirFunc) error {
	root, ok, err := managedDiscardPath(slot, root, true)
	if err != nil || !ok {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !includeLinks && d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		return visit(p, d, nil)
	})
}
