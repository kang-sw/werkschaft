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

func writeTar(ctx context.Context, dst io.Writer, root string, entries []entry, metadata map[string]bool) error {
	tw := tar.NewWriter(dst)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, i, err := safeInfo(root, e.Path)
		if err != nil {
			return err
		}
		actual, err := describe(root, e.Path, i)
		if err != nil {
			return err
		}
		if actual != e {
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
	if err := os.Chmod(p, os.FileMode(mode)&0777); err != nil {
		return err
	}
	t := time.Unix(mtime, 0)
	return os.Chtimes(p, t, t)
}

// removeEntry only removes unexcluded entries. A directory containing protected
// children remains; replacing such a directory fails instead of deleting them.
func removeEntry(root, name string, excludes []string) error {
	p, i, err := safeInfo(root, name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if excluded(name, i.IsDir(), excludes) {
		return nil
	}
	if i.IsDir() {
		children, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := removeEntry(root, path.Join(name, child.Name()), excludes); err != nil {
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

func replaceTarget(root, name string, wantDir bool, excludes []string) (string, error) {
	p, err := checkedPath(root, name, true)
	if err != nil {
		return "", err
	}
	i, err := os.Lstat(p)
	if err == nil && !(wantDir && i.IsDir()) {
		if err := removeEntry(root, name, excludes); err != nil {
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

// applyTar is also the fetch receiver. Every archive name is checked before any
// mutation. Existing symlink parents are never traversed; links and special
// entries cannot redirect a later write outside the destination. Hardlinks are
// rejected entirely (the sender never emits them). On Windows an unavailable
// symlink privilege is a clear failure, never a fallback that follows the link.
func applyTar(ctx context.Context, root string, src io.Reader, prefix string, expected map[string]entry, excludes []string) error {
	tr := tar.NewReader(contextReader{ctx, src})
	var dirs []entry
	seen := make(map[string]bool)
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
		if excluded(name, e.Type == "dir", excludes) {
			return fmt.Errorf("archive contains excluded path %q", name)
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
		p, err := checkedPath(root, name, true)
		if err != nil {
			return err
		}
		switch e.Type {
		case "dir":
			p, err = replaceTarget(root, name, true, excludes)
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
			if i, err := os.Lstat(p); expected == nil && err == nil && i.IsDir() {
				return fmt.Errorf("fetch cannot replace directory %q with a symlink without deleting local files", name)
			}
			p, err = replaceTarget(root, name, false, excludes)
			if err != nil {
				return err
			}
			if err := os.Symlink(e.Link, p); err != nil {
				return fmt.Errorf("create symlink %q (receiver must support symlinks): %w", name, err)
			}
		case "file":
			if meta {
				_, i, err := safeInfo(root, name)
				if err != nil {
					return err
				}
				if !i.Mode().IsRegular() || i.Size() != e.Size {
					return fmt.Errorf("metadata target changed: %q", name)
				}
				if err := setMetadata(p, e.Mode, e.Mtime); err != nil {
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
					if _, err := replaceTarget(root, name, false, excludes); err != nil {
						return err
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
