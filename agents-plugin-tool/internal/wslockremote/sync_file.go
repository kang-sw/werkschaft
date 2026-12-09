package wslockremote

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
)

// File operands open their parent and keep exactly one basename in manifests.
// They never grant ownership of sibling entries or the parent's metadata.
func validateSyncSource(info os.FileInfo, rel string, excludes []string) error {
	if info.IsDir() {
		return nil
	}
	if !info.Mode().IsRegular() || rel == "." {
		return fmt.Errorf("sync path %q must be a directory or regular file", rel)
	}
	if excluded(path.Base(rel), false, excludes) {
		return fmt.Errorf("sync file %q is excluded", rel)
	}
	return nil
}

func requireSyncFile(p SyncPlan, rel string, info os.FileInfo) error {
	if info.Mode().IsRegular() && !HasFeature(p.Hello.Features, FeatureSyncFile) {
		return fmt.Errorf("sync path %q requires sync_file support; upgrade remote_bin_path to a compatible ws-mcp", rel)
	}
	return nil
}

func scanSyncSource(ctx context.Context, source, rel string, info os.FileInfo, excludes []string, policy string) (string, []entry, error) {
	if err := validateSyncSource(info, rel, excludes); err != nil {
		return "", nil, err
	}
	if info.IsDir() {
		entries, err := scanTree(ctx, source, excludes, true, policy)
		return source, entries, err
	}
	source = filepath.Dir(source)
	e, err := describe(source, path.Base(rel), info)
	return source, []entry{e}, err
}

func syncOpenPath(rel string, info os.FileInfo) string {
	if info.IsDir() {
		return rel
	}
	return path.Dir(rel)
}

func syncHeader(rel string, info os.FileInfo) entry {
	e := entry{Path: rel, Type: "dir", Mode: uint32(info.Mode().Perm()), Mtime: info.ModTime().Unix()}
	if info.Mode().IsRegular() {
		e.Type, e.Size = "file", info.Size()
	}
	return e
}

// An empty base denotes the unchanged directory protocol.
func syncFileBase(e *entry, dir string) (string, error) {
	if e == nil {
		return "", fmt.Errorf("missing sync-directory metadata")
	}
	if e.Type == "file" {
		if err := validateEntry(*e); err != nil {
			return "", err
		}
		if path.Dir(e.Path) != dir {
			return "", fmt.Errorf("sync file %q disagrees with opened parent %q", e.Path, dir)
		}
		return path.Base(e.Path), nil
	}
	if e.Type != "dir" || e.Path != dir {
		return "", fmt.Errorf("missing sync-directory metadata")
	}
	rootEntry := *e
	rootEntry.Path = "sync-root"
	return "", validateEntry(rootEntry)
}

func scanSyncTarget(ctx context.Context, root, base string, excludes []string, policy string) ([]entry, error) {
	if base == "" {
		return scanTree(ctx, root, excludes, false, policy)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if excluded(base, false, excludes) {
		return nil, fmt.Errorf("sync file %q is excluded", base)
	}
	p, info, err := safeInfo(root, base)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if excludedSyncEntry(p, base, false, true, excludes) {
			return nil, nil
		}
		switch policy {
		case SymlinkSkip:
			return nil, nil
		case SymlinkError:
			return nil, fmt.Errorf("symlink %q forbidden by symlink_policy error", base)
		}
		link, err := readLink(p)
		return []entry{{Path: base, Type: "link", Link: link}}, err
	}
	e, err := describe(root, base, info)
	return []entry{e}, err
}

func validateSyncFileEntry(base string, e entry) error {
	if base != "" && (e.Path != base || e.Type != "file") {
		return fmt.Errorf("single-file manifest must contain only regular file %q", base)
	}
	return nil
}
