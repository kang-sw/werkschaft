package wslockremote

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const maxManifestEntries = 100000

type entry struct {
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"` // Unix seconds: same fast path as rsync -a.
	Mode  uint32 `json:"mode"`
	Link  string `json:"link,omitempty"`
}
type syncMessage struct {
	Entry        *entry   `json:"entry,omitempty"`
	Excludes     []string `json:"excludes,omitempty"`
	SHA256       string   `json:"sha256,omitempty"`
	Size         int64    `json:"size,omitempty"`
	ContentCheck bool     `json:"content_check,omitempty"`
	Done         bool     `json:"done,omitempty"`
	Abort        bool     `json:"abort,omitempty"`
	Fallback     bool     `json:"fallback,omitempty"`
	Error        string   `json:"error,omitempty"`
	Stage        string   `json:"stage,omitempty"` // sftp_push: worker-owned absolute staging directory
	Archive      bool     `json:"archive,omitempty"`
	// LazyHash (sftp_push, T0 FeatureSyncLazyHash): set on the controller
	// header to request a manifest without upfront file hashes; echoed on the
	// worker's Stage reply when honored. Only an acknowledged request adds the
	// candidate hash round-trip; older peers omit or ignore the field.
	LazyHash bool `json:"lazy_hash,omitempty"`
	// Racy marks a tar_push manifest entry whose wire mtime was racy-bumped.
	// The worker must hash same-size candidates instead of taking the equal
	// size+mtime shortcut. Sent only with FeatureTarLazyHash.
	Racy bool `json:"racy,omitempty"`
	// BulkWindow (tar_push header, T0 FeatureBulkMuxWindow): the controller's
	// offered worker receive window in bytes; a capable worker clamps it and grants
	// the extra credit with a FrameCredit. Older workers ignore it.
	BulkWindow int `json:"bulk_window,omitempty"`
	// Codec / CodecLevel (tar_push, T0 FeatureTransferZstd): on the header,
	// Codec=CodecZstd announces that exactly one post-delta codec message
	// follows the worker's delta Done; on that codec message, Codec is the
	// resolved stream codec (CodecNone or CodecZstd) for the tar that follows.
	Codec      string `json:"codec,omitempty"`
	CodecLevel string `json:"codec_level,omitempty"`
}

// fileHashObserver is a test seam observing every content hash; nil in
// production. Observers must be goroutine-safe: controller and worker hash
// concurrently in in-process fixtures.
var fileHashObserver func(root, name string)

// Length-delimited JSON avoids a decoder reading ahead into the following tar.
func writeMessage(w io.Writer, m syncMessage) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > MaxFramePayload {
		return fmt.Errorf("sync message too large")
	}
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(b)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
func readMessage(r io.Reader) (syncMessage, error) {
	var m syncMessage
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return m, err
	}
	size := binary.BigEndian.Uint32(n[:])
	if size > MaxFramePayload {
		return m, fmt.Errorf("sync message too large")
	}
	b := make([]byte, int(size))
	if _, err := io.ReadFull(r, b); err != nil {
		return m, err
	}
	err := json.Unmarshal(b, &m)
	return m, err
}

func describe(root, name string, i fs.FileInfo) (entry, error) {
	e := entry{Path: name, Size: i.Size(), Mtime: i.ModTime().Unix(), Mode: uint32(i.Mode().Perm())}
	switch {
	case i.IsDir():
		e.Type = "dir"
		e.Size = 0
	case i.Mode().IsRegular():
		e.Type = "file"
	case i.Mode()&os.ModeSymlink != 0:
		e.Type = "link"
		e.Size = 0
		var err error
		e.Link, err = readLink(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return e, err
		}
		if err := checkLink(root, name, e.Link); err != nil {
			return e, err
		}
	default:
		return e, fmt.Errorf("unsupported special file %q", name)
	}
	return e, nil
}

// readLink returns the wire form: Windows stores relative targets with
// backslashes, while manifests and receivers use slash-separated targets.
func readLink(p string) (string, error) {
	target, err := os.Readlink(p)
	return filepath.ToSlash(target), err
}

// Probe a link target only when a directory-only rule could exclude it.
// Stat classifies the target; the walker never descends through the link.
func excludedSyncEntry(fullPath, name string, dir, link bool, excludes []string) bool {
	if excluded(name, dir, excludes) {
		return true
	}
	if !link || !excluded(name, true, excludes) {
		return false
	}
	info, err := os.Stat(fullPath)
	return err == nil && info.IsDir()
}

// Wire manifests cannot be probed on the controller's filesystem.
func excludedWireEntry(e entry, excludes []string) bool {
	return excluded(e.Path, e.Type == "dir" || e.Type == "link", excludes)
}

// Incoming archive links do not exist yet; classify their declared target.
func excludedArchiveEntry(root string, e entry, excludes []string) bool {
	target := filepath.Join(root, filepath.FromSlash(e.Path))
	if e.Type == "link" {
		if filepath.IsAbs(e.Link) {
			target = e.Link
		} else {
			target = filepath.Join(filepath.Dir(target), filepath.FromSlash(e.Link))
		}
	}
	return excludedSyncEntry(target, e.Path, e.Type == "dir", e.Type == "link", excludes)
}

func scanTree(ctx context.Context, root string, excludes []string, checkLinks bool, policies ...string) ([]entry, error) {
	policy, err := symlinkPolicy(policies)
	if err != nil {
		return nil, err
	}
	var entries []entry
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if excludedSyncEntry(p, rel, d.IsDir(), d.Type()&os.ModeSymlink != 0, excludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if _, err := ValidateRelPath(rel); err != nil {
			return err
		}
		i, err := d.Info()
		if err != nil {
			return err
		}
		reparse := IsReparsePoint(p, i)
		if reparse && excludedSyncEntry(p, rel, d.IsDir(), true, excludes) {
			return nil
		}
		if reparse {
			if policy == SymlinkSkip {
				return nil
			}
			if policy == SymlinkError {
				return fmt.Errorf("symlink %q forbidden by symlink_policy error", rel)
			}
		}
		var e entry
		if !checkLinks && reparse {
			e = entry{Path: rel, Type: "link"}
			e.Link, err = readLink(p)
		} else {
			e, err = describe(root, rel, i)
		}
		if err != nil {
			return err
		}
		if len(entries) >= maxManifestEntries {
			return fmt.Errorf("sync tree exceeds %d entries", maxManifestEntries)
		}
		entries = append(entries, e)
		return nil
	})
	return entries, err
}

func validateEntry(e entry) error {
	clean, err := ValidateRelPath(e.Path)
	if err != nil {
		return err
	}
	if clean != e.Path || e.Size < 0 || e.Mode & ^uint32(0777) != 0 {
		return fmt.Errorf("invalid manifest entry %q", e.Path)
	}
	switch e.Type {
	case "file", "dir", "link":
	default:
		return fmt.Errorf("unsupported manifest type for %q", e.Path)
	}
	if e.Type != "file" && e.Size != 0 || e.Type != "link" && e.Link != "" {
		return fmt.Errorf("invalid manifest metadata for %q", e.Path)
	}
	if e.Type == "link" {
		_, err = linkTarget("/", e.Path, e.Link)
	}
	return err
}

func fileHash(ctx context.Context, root, name string) (string, error) {
	if observe := fileHashObserver; observe != nil {
		observe(root, name)
	}
	p, i, err := safeInfo(root, name)
	if err != nil {
		return "", err
	}
	if !i.Mode().IsRegular() {
		return "", fmt.Errorf("hash target %q is not a regular file", name)
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, contextReader{ctx, f})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
