// Package wslockremote carries transfers over the existing framed Conn. Data
// are type-5 workspace files; manifests exist only in bounded per-operation
// memory, with at most 100000 entries and 64 KiB per JSON record. File contents
// are always streamed. There is no persistent sync index or idle file I/O.
//
// Open kinds: rsync is a validated push-only server stream; tar_push is the
// hash-delta protocol; tar_pull is a Go-validated archive for fetch. On tar_push
// the controller sends length-prefixed JSON: excludes and sync-directory
// metadata header, manifest entries,
// done. The worker replies with needed entries and, for same-size regular files
// with differing second-resolution mtimes, SHA256. Size differences already
// prove different content and require no hash. Equal size/mtime skips content;
// a mode-only change sends metadata. Directories always send metadata so child
// updates do not perturb their mtimes. The controller sends a tar of requested
// entries, using PAX WSLOCK.metadata=1 and size zero for a matching hash or a
// mode-only update. After controller EOF, the worker applies deletes absent
// from the manifest, restores directory metadata, and sends JSON done then EOF.
// FeatureBulkMuxWindow offers a bulk receive window in the header only after
// the controller raises its send cap before ControlOpen; the worker grants the
// extra credit once. FeatureTransferZstd adds exactly one codec message after
// delta done, selecting raw tar or zstd from needed content, excluding metadata.
// FeatureTarLazyHash bumps racy regular-file wire mtimes by one second and marks
// those manifest entries Racy so even equal size/mtime requests a candidate hash.
// Source re-stat checks still compare the unadjusted local timestamp.
// Failures reset the channel. tar_pull sends the requested file or directory
// with its workspace-relative prefix, then EOF; fetch adds/overwrites only.
//
// Excludes use portable segment globs, including whole ** segments, optionally
// ending in / for directories only. Relative in-tree symlinks are preserved; absolute targets
// are refused with relative-link guidance, since rsync would preserve their
// controller-specific absolute path. A Windows receiver fails explicitly if it
// cannot create a symlink; it never dereferences it as a fallback.
package wslockremote

import (
	"context"
	"fmt"
	"io"
	"path"
	"sort"
	"time"
)

// SyncOptions is the legacy mux push adapter. New controllers use SyncPlan and
// SelectSyncDriver; existing channel-only callers retain this narrow API.
type SyncOptions struct {
	Env             []string // complete controller environment; nil retains standalone compatibility
	LocalRoot       string
	Dirs            []string
	Excludes        []string
	RemoteLinkRoots []string
	Transport       string // "rsync" or "tar"
	BridgeExe       string
	Rsync           string
	SymlinkPolicy   string
	ContentCheck    bool
	LazyHash        bool
	Features        []string
	Tuner           TransferTuner
	now             func() time.Time // nil uses time.Now
}

func PushSync(ctx context.Context, op Opener, opts SyncOptions) error {
	// Both legacy transports stream over the mux, including legacy rsync.
	guardFrom(ctx).observable()
	if err := validateExcludes(opts.Excludes); err != nil {
		return err
	}
	for _, r := range opts.RemoteLinkRoots {
		if _, err := ValidateRelPath(r); err != nil {
			return fmt.Errorf("remote_links key %q: %w", r, err)
		}
	}
	if opts.Transport != "tar" && opts.Transport != "rsync" {
		return fmt.Errorf("unknown sync transport %q", opts.Transport)
	}
	policy, err := symlinkPolicy([]string{opts.SymlinkPolicy})
	if err != nil {
		return err
	}
	root, err := canonicalRoot(opts.LocalRoot)
	if err != nil {
		return err
	}
	planned := make([]scannedSyncDir, 0, len(opts.Dirs))
	now := opts.now
	if now == nil {
		now = time.Now
	}
	for _, dir := range opts.Dirs {
		dir, err := ValidateSyncRoot(dir)
		if err != nil {
			return err
		}
		linkExcludes, err := RemoteLinkExcludesForSync(opts.RemoteLinkRoots, dir)
		if err != nil {
			return err
		}
		effExcludes := combineExcludes(opts.Excludes, linkExcludes)
		p, i, err := syncRootInfo(root, dir)
		if err != nil {
			return err
		}
		if err := validateSyncSource(i, dir, effExcludes); err != nil {
			return err
		}
		if i.Mode().IsRegular() && opts.Transport == "rsync" {
			return fmt.Errorf("legacy mux rsync does not support sync file %q", dir)
		}
		scanStart := now()
		p, entries, err := scanSyncSource(ctx, p, dir, i, effExcludes, policy)
		if err != nil {
			return fmt.Errorf("sync %q: %w", dir, err)
		}
		planned = append(planned, scannedSyncDir{source: p, dir: dir, entries: entries, excludes: effExcludes, info: i, scanStart: scanStart})
	}
	for _, item := range planned {
		p, dir := item.source, item.dir
		if opts.Transport == "rsync" && policy == SymlinkPreserve {
			err = pushRsync(ctx, op, opts, item.excludes, p, dir)
		} else {
			err = pushTar(ctx, op, item, opts, policy)
		}
		if err != nil {
			return fmt.Errorf("sync %q: %w", dir, err)
		}
	}
	return nil
}

func abortOnCancel(ctx context.Context, ch *Channel) func() {
	stop := context.AfterFunc(ctx, func() { ch.Reset(ctx.Err().Error()) })
	return func() { stop() }
}

func pushTar(ctx context.Context, op Opener, item scannedSyncDir, opts SyncOptions, policy string) (err error) {
	root, dir, info := item.source, item.dir, item.info
	excludes := item.excludes
	ro, reply := op.(ReplyOpener)
	bulk := reply && HasFeature(opts.Features, FeatureBulkMuxWindow)
	zstd := reply && HasFeature(opts.Features, FeatureTransferZstd)
	var ch *Channel
	if bulk || zstd {
		oo := OpenOptions{}
		if bulk {
			oo.SendWindow = clampBulkWindow(DefaultBulkWindow)
		}
		var opened *Opened
		opened, err = ro.OpenControlWithReply(ctx, Control{Kind: "tar_push", Path: syncOpenPath(dir, info)}, oo)
		if err == nil {
			ch = opened.Channel
			defer opened.Release()
		}
	} else {
		ch, err = op.Open(ctx, "tar_push", nil, syncOpenPath(dir, info))
	}
	if err != nil {
		return err
	}
	defer ch.abortSync(ctx)()
	defer func() {
		if err != nil {
			ch.Reset(err.Error())
		}
	}()
	rootEntry := syncHeader(dir, info)
	header := syncMessage{Excludes: opts.Excludes, Entry: &rootEntry, ContentCheck: opts.ContentCheck}
	// The worker grants credit immediately: this is safe only because the
	// reply opener raised our send cap before sending ControlOpen above.
	if bulk {
		header.BulkWindow = DefaultBulkWindow
	}
	if zstd {
		header.Codec = CodecZstd
	}
	if err = writeMessage(ch, header); err != nil {
		return err
	}
	stopProgress := ch.trackSync(ctx)
	defer stopProgress()
	local := make(map[string]entry, len(item.entries))
	bumped := make(map[string]bool)
	for _, e := range item.entries {
		if opts.LazyHash && HasFeature(opts.Features, FeatureTarLazyHash) && e.Type == "file" && e.Mtime >= item.scanStart.Unix()-2 {
			e.Mtime++
			bumped[e.Path] = true
		}
		// Delta entries echo the wire timestamp, so validation and tar headers
		// must use that same value rather than the original scanned entry.
		local[e.Path] = e
		if err = writeMessage(ch, syncMessage{Entry: &e, Racy: bumped[e.Path]}); err != nil {
			return err
		}
	}
	if err = writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	var needed []entry
	metadata := make(map[string]bool)
	seen := make(map[string]bool)
	for {
		m, e := readMessage(ch)
		if e != nil {
			return e
		}
		if m.Done {
			break
		}
		if m.Entry == nil {
			return fmt.Errorf("missing delta entry")
		}
		item := *m.Entry
		if excludedWireEntry(item, excludes) {
			continue
		}
		want, ok := local[item.Path]
		if !ok || want != item || seen[item.Path] {
			return fmt.Errorf("invalid requested delta %q", item.Path)
		}
		seen[item.Path] = true
		if item.Type == "file" && m.SHA256 != "" {
			if m.SHA256 == "metadata" {
				metadata[item.Path] = true
			} else {
				hash, e := fileHash(ctx, root, item.Path)
				if e != nil {
					return e
				}
				metadata[item.Path] = hash == m.SHA256
			}
		}
		needed = append(needed, item)
	}
	var stats TransferStats
	codec := CodecNone
	tuner := opts.Tuner
	if tuner == nil {
		tuner = TunerFor(CompressionAuto, nil)
	}
	var dst io.Writer = ch
	if zstd {
		tier := tuner.Tier(DirectionUpload)
		content, pre := classifyContent(needed, func(e entry) bool { return metadata[e.Path] })
		codec = chooseCodec(tier, content, pre)
		m := syncMessage{Codec: codec}
		if codec == CodecZstd {
			m.CodecLevel = tier.Level()
		}
		if err = writeMessage(ch, m); err != nil {
			return err
		}
		sender, e := newTransferSender(ch, codec, tier, opts.now)
		if e != nil {
			return e
		}
		defer sender.Abort()
		dst = sender
	}
	if err = writeTarBumped(ctx, dst, root, needed, metadata, bumped, policy); err != nil {
		return err
	}
	if sender, ok := dst.(*transferSender); ok {
		if stats, err = sender.Finish(); err != nil {
			return err
		}
	}
	stopProgress()
	if err = ch.CloseWrite(); err != nil {
		return err
	}
	ack, err := readMessage(ch)
	if err != nil {
		return err
	}
	if !ack.Done {
		return fmt.Errorf("missing sync acknowledgement")
	}
	_, err = io.Copy(io.Discard, ch)
	if err == nil && zstd {
		tuner.Observe(DirectionUpload, stats, codec == CodecZstd)
	}
	return err
}

func serveTarPush(ctx context.Context, ch *Channel, root string, workerExcludes []string, dir, policy string) error {
	header, err := readMessage(ch)
	if err != nil {
		return err
	}
	if w := clampBulkWindow(header.BulkWindow); w > 0 {
		if err := ch.grantRecvWindow(w); err != nil {
			return err
		}
	}
	base, err := syncFileBase(header.Entry, dir)
	if err != nil {
		return err
	}
	if err := validateExcludes(header.Excludes); err != nil {
		return err
	}
	excludes := combineExcludes(workerExcludes, header.Excludes)
	stopProgress := ch.trackSync(ctx)
	defer stopProgress()
	local := make(map[string]entry)
	racy := make(map[string]bool)
	for {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		if m.Done {
			break
		}
		if m.Entry == nil {
			return fmt.Errorf("missing manifest entry")
		}
		e := *m.Entry
		if err := validateSyncFileEntry(base, e); err != nil {
			return err
		}
		if _, err := ValidateRelPath(e.Path); err != nil {
			return err
		}
		if excludedArchiveEntry(root, e, excludes) {
			continue
		}
		if e.Type == "link" && policy == SymlinkSkip {
			continue
		}
		if e.Type == "link" && policy == SymlinkError {
			return fmt.Errorf("symlink %q forbidden by symlink_policy error", e.Path)
		}
		if err := validateEntry(e); err != nil {
			return err
		}
		if _, ok := local[e.Path]; ok || len(local) >= maxManifestEntries {
			return fmt.Errorf("duplicate or oversized manifest at %q", e.Path)
		}
		if excluded(e.Path, e.Type == "dir", excludes) {
			return fmt.Errorf("manifest contains excluded path %q", e.Path)
		}
		local[e.Path] = e
		if m.Racy {
			racy[e.Path] = true
		}
	}
	if base != "" && len(local) != 1 {
		return fmt.Errorf("single-file manifest must contain exactly %q", base)
	}
	remote, err := scanSyncTarget(ctx, root, base, excludes, policy)
	if err != nil {
		return err
	}
	existing := make(map[string]entry, len(remote))
	for _, e := range remote {
		existing[e.Path] = e
	}
	keys := make([]string, 0, len(local))
	for k := range local {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	needed := make(map[string]entry)
	for _, name := range keys {
		e := local[name]
		old, ok := existing[name]
		hash := ""
		if ok && e.Type == old.Type {
			switch e.Type {
			case "file":
				if e.Size == old.Size && e.Mtime == old.Mtime && !racy[name] && !header.ContentCheck {
					if e.Mode == old.Mode {
						continue
					}
					hash = "metadata"
				} else if e.Size == old.Size {
					hash, err = fileHash(ctx, root, name)
					if err != nil {
						return err
					}
				}
			case "link":
				if e.Link == old.Link {
					continue
				}
			}
		}
		needed[name] = e
		if err := writeMessage(ch, syncMessage{Entry: &e, SHA256: hash}); err != nil {
			return err
		}
	}
	if err := writeMessage(ch, syncMessage{Done: true}); err != nil {
		return err
	}
	if header.Codec == CodecZstd {
		m, err := readMessage(ch)
		if err != nil {
			return err
		}
		receiver, err := newTransferReceiver(ch, m.Codec)
		if err != nil {
			return err
		}
		defer receiver.Release()
		if err := applyTar(ctx, root, receiver, "", needed, excludes, policy); err != nil {
			return err
		}
		if err := receiver.Finish(); err != nil {
			return err
		}
	} else {
		if err := applyTar(ctx, root, ch, "", needed, excludes, policy); err != nil {
			return err
		}
	}
	stopProgress()
	if _, err := io.Copy(io.Discard, ch); err != nil {
		return err
	}
	if base == "" {
		// Deep paths first; protected descendants keep their parent directory alive.
		sort.Slice(remote, func(i, j int) bool { return len(remote[i].Path) > len(remote[j].Path) })
		for _, e := range remote {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, ok := local[e.Path]; !ok {
				// A newly received non-directory already replaced this subtree.
				// Do not try to traverse the old descendants through that file.
				replaced := false
				for parent := path.Dir(e.Path); parent != "."; parent = path.Dir(parent) {
					if item, ok := local[parent]; ok && item.Type != "dir" {
						replaced = true
						break
					}
				}
				if replaced {
					continue
				}
				if err := removeEntry(root, e.Path, excludes, policy); err != nil {
					return err
				}
			}
		}
		sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
		for _, name := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := local[name]
			if e.Type == "dir" {
				p, err := checkedPath(root, name, false)
				if err != nil {
					return err
				}
				if err := setMetadata(p, e.Mode, e.Mtime); err != nil {
					return err
				}
			}
		}
		if err := setMetadata(root, header.Entry.Mode, header.Entry.Mtime); err != nil {
			return err
		}
	}
	return writeMessage(ch, syncMessage{Done: true})
}
