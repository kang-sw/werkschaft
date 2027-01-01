package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type remotePruneOptions struct {
	Root, LockRoot    string
	GuardProcesses    []string
	GuardProcessGlobs []string
	GuardOverrideFile string
	Guard             remoteGuardDeps
	TTLHours          int
	MaxBytes          int64
	Now               func() time.Time
	SettleInterval    time.Duration
	Settle            func(time.Duration)
	// Deterministic boundary and failure injection, absent in production.
	BeforeAdmission func()
	AfterRename     func()
	Remove          func(string) error
	Snapshot        func() (map[string]bool, error)

	// Managed remote Go build cache pruning overrides.
	GocacheMaxBytes     int64
	GocacheProtectHours int
	RemoveFile          func(string) error

	// Filesystem free-space watermark (prune_min_free_bytes; 0 disables) and
	// idle-workspace build-cache subpath budget (prune_cache_subpaths with the
	// profile-wide aggregate prune_cache_max_bytes; 0 or empty disables).
	MinFreeBytes  int64
	CacheSubpaths []string
	CacheMaxBytes int64
	// Explicit managed roots only; their failures never suppress other passes.
	SharedCacheBudgets      []wslockremote.SharedCacheBudget
	sharedCachePayloadError error
	// FreeBytes reports filesystem bytes available to this user at a path;
	// nil uses remoteAvailableBytes. Deterministic injection for tests.
	FreeBytes  func(string) (int64, error)
	Accounting *remotePruneAccounting
}

type remotePruneCandidate struct {
	path, project, name string
	info                os.FileInfo
	id                  remotePruneFileID
	used                time.Time
	bytes               int64
	auxiliary           bool
	staging             bool
	cache               []remotePruneCacheEntry
}

func remotePruneLive(lockRoot string) (map[string]bool, error) {
	lanes, err := wslock.ListLanes(lockRoot)
	if err != nil {
		return nil, err
	}
	live := make(map[string]bool)
	for _, lane := range lanes {
		dir, err := wslock.LaneDir(lockRoot, lane)
		if err != nil {
			return nil, err
		}
		l, err := wslock.New(dir, wslock.Options{})
		if err != nil {
			return nil, err
		}
		snap, err := l.Snapshot(context.Background())
		_ = l.Close()
		if err != nil {
			return nil, err
		}
		for _, a := range snap.Attempts {
			w := a.Workspace
			// Include unknown/dead records too: uncertainty must never grant deletion.
			if w == nil || wslock.ValidateLane(w.Project) != nil || wslock.ValidateLane(w.WorktreeKey) != nil || wslock.ValidateLane(w.Lane) != nil {
				return nil, fmt.Errorf("prune skipped: lock record %s lacks workspace identity", a.ID)
			}
			live[remoteWorkspaceID(w.Project, w.WorktreeKey+"__"+w.Lane)] = true
		}
	}
	return live, nil
}

func remotePruneCandidates(o remotePruneOptions, notices *remotePruneNotices) ([]remotePruneCandidate, []string, int64, error) {
	projects := filepath.Join(o.Root, "Projects")
	info, err := os.Lstat(projects)
	if os.IsNotExist(err) {
		return nil, nil, 0, nil
	}
	if err != nil {
		return nil, nil, 0, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(projects, info) {
		return nil, nil, 0, fmt.Errorf("unsafe Projects directory")
	}
	entries, err := os.ReadDir(projects)
	if os.IsNotExist(err) {
		return nil, nil, 0, nil
	}
	if err != nil {
		return nil, nil, 0, err
	}
	var candidates []remotePruneCandidate
	var trash []string
	var trashBytes int64
	add := func(path, project, name string, aux bool) error {
		if err := remotePruneConfined(o.Root, path); err != nil {
			return err
		}
		info, id, err := remotePruneLstatIdentity(path)
		if err != nil {
			return err
		}
		c := remotePruneCandidate{path: path, project: project, name: name, info: info, id: id, used: info.ModTime(), auxiliary: aux, staging: filepath.Base(filepath.Dir(path)) == ".ws-staging"}
		if !aux {
			c.used, err = remoteWorkspaceLastUse(o.Root, project, name, c.used)
			if err != nil {
				return err
			}
		}
		if o.MinFreeBytes > 0 || o.MaxBytes > 0 && (!aux || c.staging) {
			c.bytes, err = remotePruneSize(path)
			notices.add(err)
		}
		if !aux && o.CacheMaxBytes > 0 && len(o.CacheSubpaths) > 0 {
			c.cache, err = remotePruneCacheEntries(o, path, notices)
			if err != nil {
				return err
			}
		}
		candidates = append(candidates, c)
		return nil
	}
	addStaging := func(work, project, name string) error {
		staging := filepath.Join(work, ".ws-staging")
		if err := remotePruneConfined(o.Root, staging); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
		dirs, err := os.ReadDir(staging)
		if err != nil {
			return err
		}
		for _, d := range dirs {
			if !d.IsDir() || d.Type()&os.ModeSymlink != 0 {
				continue
			}
			if err := add(filepath.Join(staging, d.Name()), project, name, true); err != nil {
				return err
			}
		}
		return nil
	}
	for _, p := range entries {
		if !p.IsDir() || wslock.ValidateLane(p.Name()) != nil {
			continue
		}
		project := filepath.Join(projects, p.Name())
		if err := remotePruneConfined(o.Root, filepath.Join(project, ".ws-prune-trash")); err == nil {
			dir := filepath.Join(project, ".ws-prune-trash")
			trash = append(trash, dir)
			if o.MinFreeBytes > 0 {
				n, err := remotePruneSize(dir)
				notices.add(err)
				trashBytes = remoteSaturatingBytes(trashBytes, n)
			}
		} else if !os.IsNotExist(err) {
			return nil, nil, 0, err
		}
		children, err := os.ReadDir(project)
		if err != nil {
			return nil, nil, 0, err
		}
		for _, child := range children {
			if !child.IsDir() || child.Type()&os.ModeSymlink != 0 {
				continue
			}
			path := filepath.Join(project, child.Name())
			if child.Name() == ".ws-ephemeral" {
				if err := remotePruneConfined(o.Root, path); err != nil {
					return nil, nil, 0, err
				}
				dirs, err := os.ReadDir(path)
				if err != nil {
					return nil, nil, 0, err
				}
				for _, d := range dirs {
					at := strings.LastIndex(d.Name(), "__")
					if !d.IsDir() || at < 0 || !remoteWorkspaceName(d.Name()[:at]) {
						continue
					}
					if err := add(filepath.Join(path, d.Name()), p.Name(), d.Name()[:at], true); err != nil {
						return nil, nil, 0, err
					}
					if err := addStaging(filepath.Join(path, d.Name()), p.Name(), d.Name()[:at]); err != nil {
						return nil, nil, 0, err
					}
				}
			} else if remoteWorkspaceName(child.Name()) {
				if err := add(path, p.Name(), child.Name(), false); err != nil {
					return nil, nil, 0, err
				}
				if err := addStaging(path, p.Name(), child.Name()); err != nil {
					return nil, nil, 0, err
				}
			}
		}
	}
	return candidates, trash, trashBytes, nil
}

// One detached process owns the hourly pass. The admission gate covers only
// live-set refresh and renames; recursive size walks and removal run outside it.
// A start with omitted fields (including Wave 2a controllers) prunes with 168h/0:
// the worker owns its disk, independently of controller feature negotiation.
func remotePrune(o remotePruneOptions) (result error) {
	if len(o.GuardProcesses) > 0 || len(o.GuardProcessGlobs) > 0 {
		matched, _, err := checkRemoteGuard(o.Root, o.GuardProcesses, o.GuardProcessGlobs, o.GuardOverrideFile, o.Guard)
		if err != nil {
			return err
		}
		if matched != "" {
			return nil
		}
	}
	if err := remotePruneSafeRoot(o.Root); err != nil {
		return err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SettleInterval == 0 {
		o.SettleInterval = 3 * time.Second
	}
	if o.Settle == nil {
		o.Settle = time.Sleep
	}
	if o.TTLHours == 0 {
		o.TTLHours = wslockremote.DefaultPruneTTLHours
	}
	if o.TTLHours < 0 || o.TTLHours > 87600 || o.MaxBytes < 0 || o.SettleInterval < 0 {
		return fmt.Errorf("invalid prune limits")
	}
	if o.GocacheMaxBytes == 0 {
		o.GocacheMaxBytes = wslockremote.DefaultPruneGocacheMaxBytes
	}
	if o.GocacheProtectHours == 0 {
		o.GocacheProtectHours = wslockremote.DefaultPruneGocacheProtectHours
	}
	if o.GocacheProtectHours < 0 || o.GocacheProtectHours > 87600 {
		return fmt.Errorf("invalid prune limits")
	}
	if err := wslockremote.ValidatePruneStorageLimits(o.MinFreeBytes, 0, o.CacheMaxBytes); err != nil {
		return fmt.Errorf("invalid prune limits: %w", err)
	}
	var err error
	if o.CacheSubpaths, err = wslockremote.ValidatePruneCacheSubpaths(o.CacheSubpaths); err != nil {
		return fmt.Errorf("invalid prune limits: %w", err)
	}
	if o.FreeBytes == nil {
		o.FreeBytes = remoteAvailableBytes
	}
	if o.RemoveFile == nil {
		o.RemoveFile = os.Remove
	}
	if o.Remove == nil {
		o.Remove = os.RemoveAll
	}
	if o.Snapshot == nil {
		o.Snapshot = func() (map[string]bool, error) { return remotePruneLive(o.LockRoot) }
	}
	lock := flock.New(filepath.Join(o.Root, ".ws-prune.lock"))
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return err
	}
	defer lock.Close()
	now := o.Now()
	stamp := filepath.Join(o.Root, ".ws-prune-last")
	if recent, err := remotePruneRecent(o.Root, now); err != nil {
		// Timestamp errors are visible but still do not advance the gate.
		_ = remotePublishPruneNotice(o.Root, remotePruneNotice{Timestamp: now, SweepID: uuid.NewString(), Failure: err.Error()})
		return err
	} else if recent {
		return nil
	}
	if o.Accounting == nil {
		o.Accounting = &remotePruneAccounting{}
	} else {
		*o.Accounting = remotePruneAccounting{}
	}
	sweepID := uuid.NewString()
	defer func() {
		if result != nil {
			result = errors.Join(result, remotePublishPruneNotice(o.Root, remotePruneNotice{
				Timestamp: now, SweepID: sweepID, ReclaimedBytes: o.Accounting.ReclaimedBytes, Failure: result.Error(),
			}))
		} else if !o.Accounting.Skipped {
			result = remoteClearPruneNotice(o.Root)
		}
	}()
	// The stamp is a type-5 cross-process gate, not a daemon projection. Failed
	// sweeps consume a 15m backoff; clean completed sweeps consume one hour.
	f, err := os.OpenFile(stamp, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Chtimes(stamp, now, now); err != nil {
		return err
	}
	goCacheErr := remotePruneGoCache(o, now)
	sharedCacheErr := remotePruneSharedCaches(o)
	wsErr := remotePruneWorkspaces(o, now)
	return errors.Join(goCacheErr, sharedCacheErr, wsErr)
}

func remotePruneWorkspaces(o remotePruneOptions, now time.Time) (result error) {
	var notices remotePruneNotices
	defer func() { result = errors.Join(result, notices.err()) }()
	candidates, trash, reclaimable, err := remotePruneCandidates(o, &notices)
	if err != nil {
		return err
	}
	if o.BeforeAdmission != nil {
		o.BeforeAdmission()
	}
	admission := flock.New(filepath.Join(o.Root, ".ws-prune-admission.lock"))
	ok, err := admission.TryLock()
	if err != nil || !ok {
		if o.Accounting != nil {
			o.Accounting.Skipped = true
		}
		return err
	}
	defer admission.Close()
	live, err := o.Snapshot()
	if err != nil {
		return err
	}
	var idle []remotePruneCandidate
	var total int64
	for _, c := range candidates {
		if live[remoteWorkspaceID(c.project, c.name)] {
			continue
		}
		if err := remotePruneConfined(o.Root, c.path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		info, err := os.Lstat(c.path)
		if err != nil {
			return err
		}
		// Compare eager scan-time identity (fail closed) rather than lazy path reopening.
		if !remotePruneSameIdentity(c.path, info, c.id) {
			continue
		}
		used := info.ModTime()
		if !c.auxiliary {
			used, err = remoteWorkspaceLastUse(o.Root, c.project, c.name, used)
			if err != nil {
				return err
			}
		}
		// Admission may have completed during the pre-scan. Ignore any changed
		// last-use marker; its precomputed size no longer describes this generation.
		if !used.Equal(c.used) {
			continue
		}
		idle = append(idle, c)
		if !c.auxiliary {
			total += c.bytes
		}
	}
	sort.Slice(idle, func(i, j int) bool { return idle[i].used.Before(idle[j].used) })
	var errs []error
	remaining := make(map[string]int64)
	budgetWorkspace := make(map[string]bool)
	moved := make(map[string]bool)
	type movedWorkspace struct {
		original, trash, id string
	}
	var quarantined []movedWorkspace
	for _, c := range idle {
		remaining[c.path] = c.bytes
		budgetWorkspace[c.path] = !c.auxiliary
	}
	// Shared accounting for staging and idle cache-subpath trims.
	// Paths distinguish persistent workspaces from ephemerals with the same id.
	charge := func(parentPath string, bytes int64, reclaimed bool) {
		freed := min(bytes, remaining[parentPath])
		remaining[parentPath] -= freed
		if budgetWorkspace[parentPath] {
			total -= freed
		}
		if reclaimed {
			reclaimable = remoteSaturatingBytes(reclaimable, bytes)
		}
	}
	quarantine := func(c remotePruneCandidate) {
		if moved[c.path] {
			return
		}
		// A workspace rename may already have moved this candidate's staging dir.
		if _, err := os.Lstat(c.path); os.IsNotExist(err) {
			return
		}
		dir := filepath.Join(o.Root, "Projects", c.project, ".ws-prune-trash")
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			errs = append(errs, err)
			return
		}
		if err := remotePruneConfined(o.Root, dir); err != nil {
			errs = append(errs, err)
			return
		}
		destination := filepath.Join(dir, uuid.NewString())
		if err := os.Rename(c.path, destination); err != nil {
			errs = append(errs, err)
			return
		}
		moved[c.path] = true
		trash = append(trash, dir)
		id := remoteWorkspaceID(c.project, c.name)
		quarantined = append(quarantined, movedWorkspace{c.path, destination, id})
		if c.staging {
			charge(filepath.Dir(filepath.Dir(c.path)), c.bytes, true)
		} else {
			charge(c.path, remaining[c.path], true)
		}
	}
	// TTL cleanup precedes budget eviction, including transfer debris that may
	// reduce an otherwise over-budget workspace to within the configured cap.
	for _, c := range idle {
		ttl := time.Duration(o.TTLHours) * time.Hour
		if c.auxiliary {
			ttl = 24 * time.Hour
		}
		if now.Sub(c.used) > ttl {
			quarantine(c)
		}
	}
	if o.CacheMaxBytes > 0 && len(o.CacheSubpaths) > 0 {
		type idleCache struct {
			workspace remotePruneCandidate
			entry     remotePruneCacheEntry
		}
		var entries []idleCache
		var cacheTotal int64
		deductCache := func(bytes int64) {
			cacheTotal -= bytes
			if cacheTotal < 0 {
				cacheTotal = 0
			}
		}
		for _, c := range idle {
			if c.auxiliary || moved[c.path] {
				continue
			}
			for _, e := range c.cache {
				entries = append(entries, idleCache{c, e})
				cacheTotal = remoteSaturatingBytes(cacheTotal, e.bytes)
			}
		}
		sort.Slice(entries, func(i, j int) bool {
			a, b := entries[i], entries[j]
			if !a.workspace.used.Equal(b.workspace.used) {
				return a.workspace.used.Before(b.workspace.used)
			}
			if a.entry.index != b.entry.index {
				return a.entry.index < b.entry.index
			}
			return a.entry.path < b.entry.path
		})
		for _, item := range entries {
			if cacheTotal <= o.CacheMaxBytes {
				break
			}
			c, e := item.workspace, item.entry
			if moved[c.path] {
				continue
			}
			if err := remotePruneConfined(o.Root, e.path); err != nil {
				if os.IsNotExist(err) {
					deductCache(e.bytes)
					charge(c.path, e.bytes, false)
				} else {
					errs = append(errs, err)
				}
				continue
			}
			info, err := os.Lstat(e.path)
			if os.IsNotExist(err) {
				deductCache(e.bytes)
				charge(c.path, e.bytes, false)
				continue
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if !remotePruneSameIdentity(e.path, info, e.id) {
				deductCache(e.bytes)
				charge(c.path, e.bytes, false)
				continue
			}
			dir := filepath.Join(o.Root, "Projects", c.project, ".ws-prune-trash")
			if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
				errs = append(errs, err)
				continue
			}
			if err := remotePruneConfined(o.Root, dir); err != nil {
				errs = append(errs, err)
				continue
			}
			destination := filepath.Join(dir, uuid.NewString())
			if err := os.Rename(e.path, destination); err != nil {
				errs = append(errs, err)
				continue
			}
			quarantined = append(quarantined, movedWorkspace{e.path, destination, remoteWorkspaceID(c.project, c.name)})
			trash = append(trash, dir)
			charge(c.path, e.bytes, true)
			deductCache(e.bytes)
			// Top-level renames bump directory mtime, the legacy TTL fallback.
			// Preserve it without creating or touching the last-use marker.
			at := c.info.ModTime()
			if err := os.Chtimes(c.path, at, at); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if o.MaxBytes > 0 {
		for _, c := range idle {
			if total <= o.MaxBytes {
				break
			}
			if !c.auxiliary {
				quarantine(c)
			}
		}
	}
	var avail int64
	watermarkRead := false
	if o.MinFreeBytes > 0 {
		var err error
		avail, err = o.FreeBytes(o.Root)
		if err != nil {
			errs = append(errs, fmt.Errorf("prune watermark skipped: free-space query failed: %w", err))
		} else {
			watermarkRead = true
			for _, c := range idle {
				if remoteSaturatingBytes(avail, reclaimable) >= o.MinFreeBytes {
					break
				}
				if !c.auxiliary {
					quarantine(c)
				}
			}
		}
	}
	watermarkNotice := func(available int64) {
		if available < o.MinFreeBytes {
			errs = append(errs, fmt.Errorf("prune watermark notice: %s available on the filesystem holding %s after pruning, below prune_min_free_bytes %s; active workspaces or data outside idle workspaces hold the remaining space", remoteHumanBytes(available), o.Root, remoteHumanBytes(o.MinFreeBytes)))
		}
	}
	// Never keep starting jobs waiting for recursive deletion.
	if err := admission.Close(); err != nil {
		return err
	}
	if o.AfterRename != nil {
		o.AfterRename()
	}
	if len(trash) == 0 {
		if watermarkRead {
			watermarkNotice(avail)
		}
		return errors.Join(errs...)
	}
	// Legacy workers do not take the admission gate. Give publications that
	// raced quarantine a settling window, then restore any newly live workspace.
	// Residual mixed-version window: an old worker can mkdir before rename but
	// publish after this second snapshot. Only an admission-aware worker closes it.
	o.Settle(o.SettleInterval)
	liveAfter, snapshotErr := o.Snapshot()
	// Any snapshot uncertainty (including an identity-less legacy record) restores
	// the whole pass and skips all deletion, retaining the first-snapshot fail-safe.
	keepTrash := make(map[string]bool)
	sort.Slice(quarantined, func(i, j int) bool { return len(quarantined[i].original) < len(quarantined[j].original) })
	for _, moved := range quarantined {
		if snapshotErr == nil && !liveAfter[moved.id] {
			continue
		}
		keepTrash[moved.trash] = true
		if err := remotePruneConfined(o.Root, moved.original); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("prune restore notice: %s: %w", moved.original, err))
			continue
		}
		if _, err := os.Lstat(moved.original); err == nil {
			errs = append(errs, fmt.Errorf("prune restore notice: %s exists; retained %s for next sweep", moved.original, moved.trash))
			continue
		} else if !os.IsNotExist(err) {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(moved.trash, moved.original); err != nil {
			errs = append(errs, fmt.Errorf("prune restore notice: %s: %w", moved.original, err))
		}
	}
	if snapshotErr != nil {
		return errors.Join(append(errs, snapshotErr)...)
	}
	seen := make(map[string]bool)
	for _, dir := range trash {
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if err := remotePruneConfined(o.Root, dir); err != nil {
			errs = append(errs, err)
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			if keepTrash[path] {
				continue
			}
			if err := remotePruneConfined(o.Root, path); err != nil {
				errs = append(errs, err)
				continue
			}
			// Quarantine is only planned reclamation. Count bytes only after
			// successful removal, never a rename, restore, or failed deletion.
			bytes, sizeErr := remotePruneSize(path)
			notices.add(sizeErr)
			if err := o.Remove(path); err != nil {
				errs = append(errs, err)
			} else if _, err := os.Lstat(path); os.IsNotExist(err) {
				o.Accounting.removed(bytes)
			} else {
				errs = append(errs, fmt.Errorf("prune removal unconfirmed: %s", path))
			}
		}
	}
	if watermarkRead {
		available, err := o.FreeBytes(o.Root)
		if err != nil {
			errs = append(errs, fmt.Errorf("prune watermark notice: post-pruning free-space query failed: %w", err))
		} else {
			watermarkNotice(available)
		}
	}
	return errors.Join(errs...)
}
