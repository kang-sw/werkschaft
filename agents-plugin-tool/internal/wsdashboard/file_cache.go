package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// FileCache holds values parsed from small files that other processes
// replace whole (an atomic temp-and-rename write), keyed by path, so a read
// of an unchanged file validates at most once per fileCacheValidationInterval
// (5 s) instead of reading and parsing every time. Between validations the
// cached value is served; explicit store-change / nudge signals call
// InvalidateUnder to force immediate revalidation without waiting for the timer.
// at validation it is kept while the file stats as it did before the read
// that produced it: the same size and modification time, compared by
// equality (concurrent replaces can move the time backwards). An edit that
// keeps both within the filesystem's timestamp resolution would be missed,
// so a file modified within fileCacheRacyWindow of the read is read again at
// each validation until it is older than any timestamp granule.
//
// The stat comes before the read, so a write landing between the two is
// cached under the older stamp and read again at the next check. A failed
// read or parse is never cached, and a file that does not stat is passed to
// the loader uncached (its answer for a missing file stands). Failed stat
// results are shared for the validation interval too, without caching the
// loader's answer.
//
// A value is shared by every caller: callers treat it as read-only. The zero
// value is ready; a nil cache reads every time.
type FileCache[T any] struct {
	mu      sync.Mutex
	entries map[string]*fileCacheEntry[T]
	checks  map[string]fileCacheCheck // validation retained for uncached loads
	slots   map[string]*fileCacheSlot // per-path I/O singleflight
	seq     uint64                    // monotonic access counter for LRU order
	// hits and misses count the loads served from the cache and the ones
	// that read the file; a load of a file that does not stat is neither.
	hits, misses atomic.Int64
	// stat and now are instance-local test seams, set before the first Load.
	// Nil uses os.Stat and time.Now.
	stat func(string) (os.FileInfo, error)
	now  func() time.Time
}

type fileCacheSlot struct {
	mu         sync.Mutex
	generation uint64 // guarded by FileCache.mu, not the I/O lock
}

type fileCacheEntry[T any] struct {
	info       os.FileInfo // retained for identity-checked reads
	size, mod  int64
	val        T
	checkedAt  time.Time
	lastUsedAt time.Time
	seq        uint64
	racy       bool
}

type fileCacheCheck struct {
	info os.FileInfo // nil when stat failed; the loader still runs every time
	at   time.Time
	seq  uint64
}

// fileCacheRacyWindow is how recently a file may have been modified and
// still require a reload at the next validation. It is wider than any
// timestamp granule a supported filesystem has (FAT's 2 s is the coarsest),
// so a later edit within the same granule cannot hide behind an unchanged stamp.
const fileCacheRacyWindow = 2 * time.Second

// FileCacheRacyWindow exports fileCacheRacyWindow so other packages' metadata
// revalidating caches (mcp's sessionRecordCache) share one race guard instead
// of a drifting copy of the literal.
const FileCacheRacyWindow = fileCacheRacyWindow

const fileCacheValidationInterval = 5 * time.Second

// Load returns the value load reads from path, from the cache while path
// stats as it did before that read, with validation at most once per
// fileCacheValidationInterval (5 s) unless invalidated.
func (c *FileCache[T]) Load(path string, load func(path string) (T, error)) (T, error) {
	return c.load(path, load, false)
}

// LoadIdentity checks file identity metadata, mode, size and mtime, including
// recently written files. Equal metadata is not proof of unchanged content;
// on Windows creation time is an identity hint, not a unique file ID.
// Dashboard freshness and contact stamps use this rather than a time window.
func (c *FileCache[T]) LoadIdentity(path string, load func(path string) (T, error)) (T, error) {
	return c.load(path, load, true)
}

func (c *FileCache[T]) load(path string, load func(path string) (T, error), identity bool) (T, error) {
	if c == nil {
		return load(path)
	}
	// Only readers of this path wait for its I/O. Forget can detach a slot
	// while a reader waits, so retry slot selection before starting work.
	var slot *fileCacheSlot
	for {
		c.mu.Lock()
		slot = c.slots[path]
		if slot == nil {
			if c.slots == nil {
				c.slots = map[string]*fileCacheSlot{}
			}
			slot = &fileCacheSlot{}
			c.slots[path] = slot
		}
		c.mu.Unlock()
		slot.mu.Lock()
		c.mu.Lock()
		if c.slots[path] == slot {
			break
		}
		c.mu.Unlock()
		slot.mu.Unlock()
	}
	defer slot.mu.Unlock()
	generation := slot.generation
	e, ok := c.entries[path]
	var checkedAt time.Time
	if ok {
		checkedAt = e.checkedAt
	}
	check, checked := c.checks[path]
	clock := time.Now
	if c.now != nil {
		clock = c.now
	}
	stat := c.stat
	c.mu.Unlock()
	now := clock()
	if elapsed := now.Sub(checkedAt); ok && elapsed >= 0 && elapsed < fileCacheValidationInterval {
		c.mu.Lock()
		if c.slots[path] == slot && slot.generation == generation {
			if cur, still := c.entries[path]; still {
				c.seq++
				cur.lastUsedAt = now
				cur.seq = c.seq
				c.entries[path] = cur
			}
		}
		c.mu.Unlock()
		c.hits.Add(1)
		return e.val, nil
	}
	if stat == nil {
		stat = wsstate.Stat
	}
	if elapsed := now.Sub(check.at); !checked || elapsed < 0 || elapsed >= fileCacheValidationInterval {
		check.info, _ = stat(path)
		check.at = now
	}
	info := check.info
	if info == nil {
		// Counted neither way. Missing/unreadable paths still reach the
		// loader on every call, but share the failed stat for the validation interval.
		c.mu.Lock()
		if c.slots[path] == slot && slot.generation == generation {
			delete(c.entries, path)
			if c.checks == nil {
				c.checks = map[string]fileCacheCheck{}
			}
			c.seq++
			check.seq = c.seq
			c.checks[path] = check
		}
		c.mu.Unlock()
		return load(path)
	}
	size, mod := info.Size(), info.ModTime().UnixNano()
	if ok && (identity || !e.racy) && e.size == size && e.mod == mod && (!identity || wsstate.SameFileMetadata(e.info, info)) {
		c.mu.Lock()
		if c.slots[path] == slot && slot.generation == generation {
			c.seq++
			e.checkedAt = now
			e.lastUsedAt = now
			e.seq = c.seq
			c.entries[path] = e
		}
		c.mu.Unlock()
		c.hits.Add(1)
		return e.val, nil
	}
	c.misses.Add(1)
	v, err := load(path)
	racy := clock().Sub(info.ModTime()) < fileCacheRacyWindow
	c.mu.Lock()
	defer c.mu.Unlock()
	// A change signal or Forget during I/O must not be undone by this old
	// result. Its caller may finish, but the next read still validates anew.
	if c.slots[path] != slot || slot.generation != generation {
		return v, err
	}
	if err != nil {
		delete(c.entries, path)
		if c.checks == nil {
			c.checks = map[string]fileCacheCheck{}
		}
		c.seq++
		check.seq = c.seq
		c.checks[path] = check
		return v, err
	}
	delete(c.checks, path)
	if c.entries == nil {
		c.entries = map[string]*fileCacheEntry[T]{}
	}
	c.seq++
	c.entries[path] = &fileCacheEntry[T]{info: info, size: size, mod: mod, val: v, checkedAt: check.at, lastUsedAt: now, seq: c.seq, racy: racy}
	return v, nil
}

func (c *FileCache[T]) forget(path string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if slot := c.slots[path]; slot != nil {
		slot.generation++
	}
	delete(c.entries, path)
	delete(c.checks, path)
	delete(c.slots, path)
	c.mu.Unlock()
}

// InvalidateUnder expires validation for path and its descendants without
// discarding parsed values. The next load validates authoritatively; unchanged
// stable files still reuse their parsed values. Explicit store-change signals
// use this under the index lane, never once per presentation render.
func (c *FileCache[T]) InvalidateUnder(path string) {
	if c == nil {
		return
	}
	prefix := strings.TrimSuffix(path, string(filepath.Separator)) + string(filepath.Separator)
	c.mu.Lock()
	defer c.mu.Unlock()
	for p, slot := range c.slots {
		if p == path || strings.HasPrefix(p, prefix) {
			slot.generation++
		}
	}
	for p, e := range c.entries {
		if p == path || strings.HasPrefix(p, prefix) {
			e.checkedAt = time.Time{}
			c.entries[p] = e
		}
	}
	for p := range c.checks {
		if p == path || strings.HasPrefix(p, prefix) {
			delete(c.checks, p)
		}
	}
}

// ForgetUnder drops the cached file path and every file under it, when it
// is a directory.
func (c *FileCache[T]) ForgetUnder(path string) {
	if c == nil {
		return
	}
	prefix := strings.TrimSuffix(path, string(filepath.Separator)) + string(filepath.Separator)
	c.mu.Lock()
	defer c.mu.Unlock()
	for p := range c.slots {
		if p == path || strings.HasPrefix(p, prefix) {
			delete(c.slots, p)
		}
	}
	for p := range c.entries {
		if p == path || strings.HasPrefix(p, prefix) {
			delete(c.entries, p)
		}
	}
	for p := range c.checks {
		if p == path || strings.HasPrefix(p, prefix) {
			delete(c.checks, p)
		}
	}
}

// Counts reports the loads served from the cache and the ones that read
// the file.
func (c *FileCache[T]) Counts() (hits, misses int64) {
	if c == nil {
		return 0, 0
	}
	return c.hits.Load(), c.misses.Load()
}

// cachedPaths reports the paths the cache holds (a test seam).
func (c *FileCache[T]) cachedPaths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.entries))
	for p := range c.entries {
		out = append(out, p)
	}
	return out
}

type fileCacheEntrySnapshot[T any] struct {
	path       string
	val        T
	lastUsedAt time.Time
	seq        uint64
}

type fileCacheCheckSnapshot struct {
	path string
	at   time.Time
	seq  uint64
}

func (c *FileCache[T]) clock() time.Time {
	if c == nil {
		return time.Now()
	}
	c.mu.Lock()
	fn := c.now
	c.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (c *FileCache[T]) entryAndCheckCounts() (int, int) {
	if c == nil {
		return 0, 0
	}
	c.mu.Lock()
	entries, checks := len(c.entries), len(c.checks)
	c.mu.Unlock()
	return entries, checks
}

// snapshotForEviction copies entry and check metadata in memory for eviction
// classification outside FileCache.mu.
func (c *FileCache[T]) snapshotForEviction() ([]fileCacheEntrySnapshot[T], []fileCacheCheckSnapshot) {
	if c == nil {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entries := make([]fileCacheEntrySnapshot[T], 0, len(c.entries))
	for p, e := range c.entries {
		entries = append(entries, fileCacheEntrySnapshot[T]{
			path:       p,
			val:        e.val,
			lastUsedAt: e.lastUsedAt,
			seq:        e.seq,
		})
	}
	checks := make([]fileCacheCheckSnapshot, 0, len(c.checks))
	for p, chk := range c.checks {
		checks = append(checks, fileCacheCheckSnapshot{
			path: p,
			at:   chk.at,
			seq:  chk.seq,
		})
	}
	return entries, checks
}

// evictIfUnchanged deletes entrySeqs and checkSeqs whose sequence has not moved
// since snapshotForEviction and that protected does not retain. Callers must
// not perform blocking I/O inside protected.
func (c *FileCache[T]) evictIfUnchanged(entrySeqs map[string]uint64, checkSeqs map[string]uint64, protected func(string) bool) int {
	if c == nil || (len(entrySeqs) == 0 && len(checkSeqs) == 0) {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	evicted := 0
	for p, wantSeq := range entrySeqs {
		if protected != nil && protected(p) {
			continue
		}
		e, ok := c.entries[p]
		if !ok || e.seq != wantSeq {
			continue
		}
		if slot := c.slots[p]; slot != nil {
			slot.generation++
		}
		delete(c.entries, p)
		delete(c.checks, p)
		delete(c.slots, p)
		evicted++
	}
	for p, wantSeq := range checkSeqs {
		if _, hasEntry := c.entries[p]; hasEntry {
			continue
		}
		if protected != nil && protected(p) {
			continue
		}
		chk, ok := c.checks[p]
		if !ok || chk.seq != wantSeq {
			continue
		}
		if slot := c.slots[p]; slot != nil {
			slot.generation++
		}
		delete(c.checks, p)
		delete(c.slots, p)
	}
	return evicted
}
