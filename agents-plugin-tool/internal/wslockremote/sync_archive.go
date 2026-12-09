package wslockremote

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const metadataKey = "WSLOCK.metadata"

// Empty policy preserves Wave 1 behavior. Skip leaves receiver links untouched,
// including links under otherwise deleted directories; replacing those protected
// directories fails. Old workers ignore start.symlink_policy: controller-side
// filtering still applies, but receiver-only link protection requires sync_v2.
func symlinkPolicy(policies []string) (string, error) {
	policy := SymlinkPreserve
	if len(policies) > 0 && policies[0] != "" {
		policy = policies[0]
	}
	switch policy {
	case SymlinkPreserve, SymlinkSkip, SymlinkError:
		return policy, nil
	default:
		return "", fmt.Errorf("unsupported symlink_policy %q", policy)
	}
}

func writeTar(ctx context.Context, dst io.Writer, root string, entries []entry, metadata map[string]bool, policies ...string) error {
	return writeTarBumped(ctx, dst, root, entries, metadata, nil, policies...)
}

// bumped marks only wire-adjusted file mtimes; source validation still checks
// the original local timestamp, while archive headers retain the wire timestamp.
func writeTarBumped(ctx context.Context, dst io.Writer, root string, entries []entry, metadata, bumped map[string]bool, policies ...string) error {
	policy, err := symlinkPolicy(policies)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(dst)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, i, err := safeInfo(root, e.Path)
		if err != nil {
			return err
		}
		if i.Mode()&os.ModeSymlink != 0 {
			if policy == SymlinkSkip {
				continue
			}
			if policy == SymlinkError {
				return fmt.Errorf("symlink %q forbidden by symlink_policy error", e.Path)
			}
		}
		actual, err := describe(root, e.Path, i)
		if err != nil {
			return err
		}
		if bumped[e.Path] {
			actual.Mtime++
		}
		if e.Type == "dir" {
			// Tolerate directory mtime and mode drift: on NTFS a directory's
			// mtime moves on transient child churn (temp files, antivirus, editor
			// metadata) between the initial walk and this re-stat, builds never
			// depend on directory mtimes, the remote worker applies directory
			// metadata from the manifest (serveSftpPush), and the unpacked
			// per-file path already skips directories entirely (pushSftp).
			// Only a type replacement (a directory swapped for a file or
			// symlink) is a real structural conflict.
			if actual.Type != e.Type {
				return fmt.Errorf("source changed during sync: %q", e.Path)
			}
		} else if actual != e {
			// Regular files and symlinks keep strict full-struct enforcement,
			// preserving racy bump mirroring and file-modification detection.
			return fmt.Errorf("source changed during sync: %q", e.Path)
		}
		h := &tar.Header{Name: e.Path, Mode: int64(e.Mode), ModTime: time.Unix(e.Mtime, 0), Size: e.Size, Format: tar.FormatPAX}
		switch e.Type {
		case "dir":
			h.Typeflag = tar.TypeDir
		case "link":
			h.Typeflag = tar.TypeSymlink
			h.Linkname = e.Link
		case "file":
			h.Typeflag = tar.TypeReg
			if metadata[e.Path] {
				h.Size = 0
				h.PAXRecords = map[string]string{metadataKey: "1"}
			}
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if e.Type == "file" && !metadata[e.Path] {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, copyErr := io.CopyN(tw, contextReader{ctx, f}, e.Size)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
	}
	return tw.Close()
}

func setMetadata(p string, mode uint32, mtime int64) error {
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	return updateMetadata(p, mode, mtime, info, os.Chmod, os.Chtimes)
}

// Compare the wire precision before issuing either metadata write.
func updateMetadata(p string, mode uint32, mtime int64, info os.FileInfo,
	chmod func(string, os.FileMode) error, chtimes func(string, time.Time, time.Time) error) error {
	if info.Mode().Perm() != os.FileMode(mode)&0777 {
		if err := chmod(p, os.FileMode(mode)&0777); err != nil {
			return err
		}
	}
	if info.ModTime().Unix() != mtime {
		t := time.Unix(mtime, 0)
		return chtimes(p, t, t)
	}
	return nil
}

// removeEntry only removes unexcluded entries. A directory containing protected
// children remains; replacing such a directory fails instead of deleting them.
func removeEntry(root, name string, excludes []string, policies ...string) error {
	policy, err := symlinkPolicy(policies)
	if err != nil {
		return err
	}
	p, i, err := safeInfo(root, name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	link := IsReparsePoint(p, i)
	if excludedSyncEntry(p, name, i.IsDir(), link, excludes) {
		return nil
	}
	if link {
		if policy == SymlinkSkip {
			return nil
		}
		if policy == SymlinkError {
			return fmt.Errorf("symlink %q forbidden by symlink_policy error", name)
		}
		return os.Remove(p)
	}
	if i.IsDir() {
		children, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := removeEntry(root, path.Join(name, child.Name()), excludes, policy); err != nil {
				return err
			}
		}
		children, err = os.ReadDir(p)
		if err != nil {
			return err
		}
		if len(children) != 0 {
			return nil
		}
	}
	return os.Remove(p)
}

func replaceTarget(root, name string, wantDir bool, excludes []string, policies ...string) (string, error) {
	p, err := checkedPath(root, name, true)
	if err != nil {
		return "", err
	}
	i, err := os.Lstat(p)
	if err == nil && !(wantDir && i.IsDir()) {
		if err := removeEntry(root, name, excludes, policies...); err != nil {
			return "", err
		}
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			return "", fmt.Errorf("cannot replace protected path %q", name)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return p, nil
}

// applyTar is also the fetch receiver. Every archive entry is checked before
// applying it; staged SFTP transfers also run verifyTar before any mutation.
// Existing symlink parents are never traversed; links and special entries
// cannot redirect a later write outside the destination. Hardlinks are rejected
// entirely (the sender never emits them). On Windows an unavailable symlink
// privilege is a clear failure, never a fallback that follows the link.
func applyTar(ctx context.Context, root string, src io.Reader, prefix string, expected map[string]entry, excludes []string, policies ...string) error {
	return processTar(ctx, root, src, prefix, expected, excludes, false, policies...)
}

// verifyTar validates an archive stream and its manifest/policy constraints
// without mutating root.
func verifyTar(ctx context.Context, root string, src io.Reader, prefix string, expected map[string]entry, excludes []string, policies ...string) error {
	return processTar(ctx, root, src, prefix, expected, excludes, true, policies...)
}

func processTar(ctx context.Context, root string, src io.Reader, prefix string, expected map[string]entry, excludes []string, dryRun bool, policies ...string) error {
	policy, err := symlinkPolicy(policies)
	if err != nil {
		return err
	}
	tr := tar.NewReader(contextReader{ctx, src})
	var dirs []entry
	seen := make(map[string]bool)
	plannedDirs := make(map[string]bool)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name, err := ValidateRelPath(h.Name)
		if err != nil {
			return err
		}
		if prefix != "" && name != prefix && !strings.HasPrefix(name, prefix+"/") {
			return fmt.Errorf("archive path %q outside requested %q", name, prefix)
		}
		if seen[name] {
			return fmt.Errorf("duplicate archive path %q", name)
		}
		if len(seen) >= maxManifestEntries+1 {
			return fmt.Errorf("archive exceeds entry limit")
		}
		seen[name] = true
		e := entry{Path: name, Size: h.Size, Mode: uint32(h.Mode) & 0777, Mtime: h.ModTime.Unix(), Link: h.Linkname}
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeRegA:
			e.Type = "file"
		case tar.TypeDir:
			e.Type = "dir"
		case tar.TypeSymlink:
			e.Type = "link"
		default:
			return fmt.Errorf("unsupported archive entry %q (type %d), hardlinks and special files are forbidden", name, h.Typeflag)
		}
		if excludedArchiveEntry(root, e, excludes) {
			continue
		}
		if e.Type == "link" {
			if policy == SymlinkSkip {
				continue
			}
			if policy == SymlinkError {
				return fmt.Errorf("symlink %q forbidden by symlink_policy error", name)
			}
		}
		meta := h.PAXRecords[metadataKey] == "1"
		if expected != nil {
			want, ok := expected[name]
			if !ok || want.Type != e.Type || want.Mode != e.Mode || want.Mtime != e.Mtime || want.Link != e.Link || (!meta && want.Size != e.Size) {
				return fmt.Errorf("archive disagrees with manifest for %q", name)
			}
			if meta {
				e.Size = want.Size
			}
		} else if meta {
			return fmt.Errorf("unsolicited metadata-only entry %q", name)
		}
		if err := validateEntry(e); err != nil {
			return err
		}
		var p string
		var targetInfo os.FileInfo
		if !dryRun {
			p, err = checkedPath(root, name, true)
			if err != nil {
				return err
			}
		} else {
			p, targetInfo, err = checkArchiveParentsDryRun(root, name, plannedDirs)
			if err != nil {
				return err
			}
		}
		switch e.Type {
		case "dir":
			if dryRun {
				if targetInfo != nil && !targetInfo.IsDir() {
					if IsReparsePoint(p, targetInfo) {
						if policy == SymlinkSkip {
							return fmt.Errorf("cannot replace protected path %q", name)
						}
						if policy == SymlinkError {
							return fmt.Errorf("symlink %q forbidden by symlink_policy error", name)
						}
					}
				}
				plannedDirs[name] = true
				continue
			}
			p, err = replaceTarget(root, name, true, excludes, policy)
			if err != nil {
				return err
			}
			if err := os.Mkdir(p, 0755); err != nil && !os.IsExist(err) {
				return err
			}
			dirs = append(dirs, e)
		case "link":
			boundary := root
			linkName := name
			if prefix != "" {
				boundary = filepath.Join(root, filepath.FromSlash(prefix))
				linkName = strings.TrimPrefix(name, prefix+"/")
			}
			if err := checkLink(boundary, linkName, e.Link); err != nil {
				return err
			}
			if dryRun {
				if targetInfo != nil && targetInfo.IsDir() && expected == nil {
					return fmt.Errorf("fetch cannot replace directory %q with a symlink without deleting local files", name)
				}
				continue
			}
			if i, err := os.Lstat(p); expected == nil && err == nil && i.IsDir() {
				return fmt.Errorf("fetch cannot replace directory %q with a symlink without deleting local files", name)
			}
			p, err = replaceTarget(root, name, false, excludes, policy)
			if err != nil {
				return err
			}
			if err := os.Symlink(e.Link, p); err != nil {
				return fmt.Errorf("create symlink %q (receiver must support symlinks): %w", name, err)
			}
		case "file":
			if meta {
				targetPath, i, err := safeInfo(root, name)
				if err != nil {
					return err
				}
				if !i.Mode().IsRegular() || i.Size() != e.Size {
					return fmt.Errorf("metadata target changed: %q", name)
				}
				if dryRun {
					continue
				}
				if err := setMetadata(targetPath, e.Mode, e.Mtime); err != nil {
					return err
				}
				continue
			}
			if dryRun {
				if targetInfo != nil {
					if targetInfo.IsDir() && expected == nil {
						return fmt.Errorf("fetch cannot replace directory %q with a file without deleting local files", name)
					}
					if IsReparsePoint(p, targetInfo) {
						if policy == SymlinkSkip {
							return fmt.Errorf("cannot replace protected link %q", name)
						}
						if policy == SymlinkError {
							return fmt.Errorf("symlink %q forbidden by symlink_policy error", name)
						}
					}
				}
				if _, err := io.CopyN(io.Discard, tr, h.Size); err != nil {
					return err
				}
				continue
			}
			// A regular destination is replaced by rename, so even another
			// hardlink to its old inode cannot receive these writes.
			f, err := os.CreateTemp(filepath.Dir(p), ".ws-sync-*")
			if err != nil {
				return err
			}
			err = func() error {
				defer os.Remove(f.Name())
				_, copyErr := io.CopyN(f, tr, h.Size)
				closeErr := f.Close()
				if copyErr != nil {
					return copyErr
				}
				if closeErr != nil {
					return closeErr
				}
				if err := setMetadata(f.Name(), e.Mode, e.Mtime); err != nil {
					return err
				}
				if i, err := os.Lstat(p); err == nil && i.IsDir() {
					if expected == nil {
						return fmt.Errorf("fetch cannot replace directory %q with a file without deleting local files", name)
					}
					if _, err := replaceTarget(root, name, false, excludes, policy); err != nil {
						return err
					}
				} else if err == nil && IsReparsePoint(p, i) {
					if policy == SymlinkSkip {
						return fmt.Errorf("cannot replace protected link %q", name)
					}
					if policy == SymlinkError {
						return fmt.Errorf("symlink %q forbidden by symlink_policy error", name)
					}
					if i.Mode()&os.ModeSymlink == 0 {
						if _, err := replaceTarget(root, name, false, excludes, policy); err != nil {
							return err
						}
					}
				} else if err != nil && !os.IsNotExist(err) {
					return err
				}
				return os.Rename(f.Name(), p)
			}()
			if err != nil {
				return fmt.Errorf("write %q: %w", name, err)
			}
		}
	}
	if expected != nil && len(seen) != len(expected) {
		return fmt.Errorf("archive is missing requested entries")
	}
	if dryRun {
		return nil
	}
	// Children and deletes change directory mtimes; callers restore them again
	// after deletes. Deepest directories are finalized first.
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i].Path) > len(dirs[j].Path) })
	for _, e := range dirs {
		p, err := checkedPath(root, e.Path, false)
		if err != nil {
			return err
		}
		if err := setMetadata(p, e.Mode, e.Mtime); err != nil {
			return err
		}
	}
	return nil
}

func checkArchiveParentsDryRun(root, name string, plannedDirs map[string]bool) (string, os.FileInfo, error) {
	parts := strings.Split(name, "/")
	cur := root
	relCur := ""
	missingParent := false
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		if relCur == "" {
			relCur = part
		} else {
			relCur += "/" + part
		}
		if missingParent {
			continue
		}
		i, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			missingParent = true
			continue
		}
		if err != nil {
			return "", nil, err
		}
		link := IsReparsePoint(cur, i)
		if !i.IsDir() || link {
			if plannedDirs[relCur] && !link {
				missingParent = true
				continue
			}
			return "", nil, fmt.Errorf("symlink or non-directory parent %q", cur)
		}
	}
	target := filepath.Join(cur, parts[len(parts)-1])
	if missingParent {
		return target, nil, nil
	}
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return target, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return target, info, nil
}
