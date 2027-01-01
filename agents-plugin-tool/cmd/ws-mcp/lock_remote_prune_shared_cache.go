package main

import (
	"bytes"
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

const (
	remoteSharedCacheScanEntries = 100000
	remoteSharedCacheTrimBatch   = 1024
	remoteSharedCacheReadBatch   = 64
	remoteSharedCacheJSONLimit   = 256 << 10
)

// Decode this optional section separately so a bad direct payload cannot grant
// deletion permission or suppress unrelated workspace/Go-cache maintenance.
// Bound both JSON bytes and decoded roots before allocating the root slice.
func remoteDecodePruneSharedCaches(raw json.RawMessage) ([]wslockremote.SharedCacheBudget, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > remoteSharedCacheJSONLimit || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return nil, errors.New("shared_cache_budgets must be a bounded array")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	var budgets []wslockremote.SharedCacheBudget
	var notices remotePruneNotices
	for dec.More() {
		if len(budgets) == remoteSharedCacheMaxRoots {
			return nil, fmt.Errorf("shared_cache_budgets exceeds %d roots; shared trim skipped", remoteSharedCacheMaxRoots)
		}
		var entry json.RawMessage
		if err := dec.Decode(&entry); err != nil {
			return nil, err
		}
		var fields struct {
			Path     *string `json:"path"`
			MaxBytes *int64  `json:"max_bytes"`
		}
		err := json.Unmarshal(entry, &fields)
		var budget wslockremote.SharedCacheBudget
		if fields.Path != nil {
			budget.Path = *fields.Path
		}
		if fields.MaxBytes != nil {
			budget.MaxBytes = *fields.MaxBytes
		}
		if err != nil || fields.Path == nil || fields.MaxBytes == nil {
			// Retain a decoded path for overlap detection even if its cap was
			// mistyped. A zero cap withdraws permission for this entry.
			budget.MaxBytes = 0
			notices.add(fmt.Errorf("shared_cache_budgets[%d] requires a path string and integer max_bytes: %v", len(budgets), err))
		}
		budgets = append(budgets, budget)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return budgets, notices.err()
}

func remoteSharedCachePathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	fold := func(value string) string {
		return strings.ToLower(path.Clean(strings.ReplaceAll(value, `\`, "/")))
	}
	a, b = fold(a), fold(b)
	return a == b || strings.HasPrefix(a, strings.TrimRight(b, "/")+"/") ||
		strings.HasPrefix(b, strings.TrimRight(a, "/")+"/")
}

func remotePruneSharedCaches(o remotePruneOptions) error {
	var notices remotePruneNotices
	notices.add(o.sharedCachePayloadError)
	if len(o.SharedCacheBudgets) > remoteSharedCacheMaxRoots {
		notices.add(fmt.Errorf("shared_cache_budgets exceeds %d roots; shared trim skipped", remoteSharedCacheMaxRoots))
		return notices.err()
	}
	// Complete lexical validation, including BOTH sides of every overlap,
	// before acquiring any lease or touching a configured cache.
	invalid := make([]error, len(o.SharedCacheBudgets))
	for i, budget := range o.SharedCacheBudgets {
		invalid[i] = wslockremote.ValidateSharedCacheRoot(budget.Path, o.Root, o.LockRoot)
		if budget.MaxBytes <= 0 {
			invalid[i] = errors.Join(invalid[i], errors.New("max_bytes must be positive"))
		}
		for j := 0; j < i; j++ {
			if remoteSharedCachePathsOverlap(budget.Path, o.SharedCacheBudgets[j].Path) {
				err := fmt.Errorf("overlapping shared_cache_budgets[%d] and [%d]", j, i)
				invalid[i] = errors.Join(invalid[i], err)
				invalid[j] = errors.Join(invalid[j], err)
			}
		}
	}
	for i, budget := range o.SharedCacheBudgets {
		if invalid[i] != nil {
			notices.add(remoteSharedCacheError(budget.Path, invalid[i]))
			continue
		}
		notices.add(remotePruneSharedCache(o, budget))
	}
	return notices.err()
}

// A retained directory chain belongs to the scan generation. Reopening a real
// replacement directory is not sufficient authorization to unlink its files.
type remoteSharedCacheScanDir struct {
	remoteSharedCacheIdentity
	parent *remoteSharedCacheScanDir
}

func (d *remoteSharedCacheScanDir) recheck() error {
	for cur := d; cur != nil; cur = cur.parent {
		info, err := os.Lstat(cur.path)
		if err != nil {
			return err
		}
		if err := remoteSharedCacheDirectory(cur.path, info); err != nil {
			return err
		}
		if !remotePruneSameIdentity(cur.path, info, cur.id) {
			return fmt.Errorf("cache directory identity changed: %q", cur.path)
		}
		if err := remoteSharedCacheAncestorOwner(cur.path, info); err != nil {
			return err
		}
		if cur.parent != nil {
			if err := remoteSharedCacheNoNestedMarker(cur.path); err != nil {
				return err
			}
		}
	}
	return nil
}

type remoteSharedCacheFile struct {
	path   string
	id     remotePruneFileID
	parent *remoteSharedCacheScanDir
	bytes  int64
	used   time.Time
}

// A max heap retains only one oldest eviction batch while the full, bounded
// safety/size scan streams once. Never repeatedly rescan a root to reach a cap.
type remoteSharedCacheFiles []remoteSharedCacheFile

func (h remoteSharedCacheFiles) Len() int { return len(h) }
func (h remoteSharedCacheFiles) Less(i, j int) bool {
	if h[i].used.Equal(h[j].used) {
		return h[i].path > h[j].path
	}
	return h[i].used.After(h[j].used)
}
func (h remoteSharedCacheFiles) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *remoteSharedCacheFiles) Push(v any)   { *h = append(*h, v.(remoteSharedCacheFile)) }
func (h *remoteSharedCacheFiles) Pop() any {
	old := *h
	v := old[len(old)-1]
	*h = old[:len(old)-1]
	return v
}

type remoteSharedCacheScan struct {
	entries int
	bytes   int64
	files   remoteSharedCacheFiles
}

func (s *remoteSharedCacheScan) walk(d *remoteSharedCacheScanDir, depth int) (result error) {
	if depth >= remoteSharedCacheMaxDepth {
		return errors.New("cache safety scan depth limit exceeded")
	}
	if err := d.recheck(); err != nil {
		return err
	}
	dir, err := remoteSharedCacheOpenDir(d.path)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, dir.Close()) }()
	if err := remoteSharedCacheMatchPath(dir, d.path, true); err != nil {
		return err
	}
	if err := remoteSharedCacheOwned(dir, true); err != nil {
		return err
	}
	for {
		if err := d.recheck(); err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(remoteSharedCacheReadBatch)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		for _, entry := range entries {
			s.entries++
			if s.entries > remoteSharedCacheScanEntries {
				return errors.New("cache safety scan entry limit exceeded; root preserved")
			}
			// The single root sentinel is lease metadata, outside the data cap.
			if depth == 0 && entry.Name() == remoteSharedCacheMarker {
				continue
			}
			p := filepath.Join(d.path, entry.Name())
			if remoteSharedCacheProtectedName(entry.Name()) || entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("protected marker, control, lock or link in cache: %q", p)
			}
			info, id, err := remotePruneLstatIdentity(p)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(p, info) {
				return fmt.Errorf("unsafe cache link/reparse point: %q", p)
			}
			if err := remoteSharedCacheAncestorOwner(p, info); err != nil {
				return err
			}
			if info.IsDir() {
				child := &remoteSharedCacheScanDir{remoteSharedCacheIdentity{p, id}, d}
				if err := s.walk(child, depth+1); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() || info.Size() < 0 {
				return fmt.Errorf("non-regular cache entry: %q", p)
			}
			if info.Size() > math.MaxInt64-s.bytes {
				return errors.New("cache size exceeds accounting limit; root preserved")
			}
			s.bytes += info.Size()
			if info.Size() > 0 {
				file := remoteSharedCacheFile{p, id, d, info.Size(), info.ModTime()}
				if len(s.files) < remoteSharedCacheTrimBatch {
					heap.Push(&s.files, file)
				} else if file.used.Before(s.files[0].used) ||
					(file.used.Equal(s.files[0].used) && file.path < s.files[0].path) {
					s.files[0] = file
					heap.Fix(&s.files, 0)
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return d.recheck()
		}
	}
}

func remotePruneSharedCache(o remotePruneOptions, budget wslockremote.SharedCacheBudget) (result error) {
	lease, err := acquireRemoteSharedCacheTrim(wslockremote.Control{RemoteRoot: o.Root}, o.LockRoot, budget.Path)
	if err != nil {
		return err // Includes busy/unmanaged; neither is deletion permission.
	}
	defer func() { result = errors.Join(result, lease.Release()) }()
	fail := func(err error) error { return remoteSharedCacheError(budget.Path, err) }
	if err := lease.Recheck(); err != nil {
		return err
	}
	root := &remoteSharedCacheScanDir{remoteSharedCacheIdentity{lease.root, lease.ancestry[0].id}, nil}
	var scan remoteSharedCacheScan
	if err := scan.walk(root, 0); err != nil {
		return fail(err) // No mutation anywhere in a root with a failed scan.
	}
	if err := lease.Recheck(); err != nil {
		return err
	}
	if scan.bytes <= budget.MaxBytes {
		return nil
	}
	sort.Slice(scan.files, func(i, j int) bool {
		if scan.files[i].used.Equal(scan.files[j].used) {
			return scan.files[i].path < scan.files[j].path
		}
		return scan.files[i].used.Before(scan.files[j].used)
	})
	remove := o.RemoveFile
	if remove == nil {
		remove = os.Remove
	}
	for _, file := range scan.files {
		if scan.bytes <= budget.MaxBytes {
			break
		}
		if err := file.parent.recheck(); err != nil {
			return fail(err)
		}
		info, err := os.Lstat(file.path)
		if err != nil {
			return fail(err)
		}
		if info.Size() != file.bytes || !info.ModTime().Equal(file.used) {
			return fail(fmt.Errorf("cache file changed after sizing: %q", file.path))
		}
		if err := lease.CheckRemoval(file.path, file.id); err != nil {
			return err
		}
		if err := remove(file.path); err != nil {
			return fail(err)
		}
		if err := lease.Recheck(); err != nil {
			return err
		}
		if err := file.parent.recheck(); err != nil {
			return fail(err)
		}
		if _, err := os.Lstat(file.path); !os.IsNotExist(err) {
			return fail(fmt.Errorf("cache unlink unconfirmed: %q: %v", file.path, err))
		}
		scan.bytes -= file.bytes
		o.Accounting.removed(file.bytes)
	}
	if scan.bytes > budget.MaxBytes {
		return fail(fmt.Errorf("bounded cache trim batch exhausted: remaining_bytes=%d max_bytes=%d", scan.bytes, budget.MaxBytes))
	}
	return nil
}
