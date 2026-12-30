package mcp

import (
	"bytes"
	"container/list"
	"os"
	"path/filepath"
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// fsIgnoreCache memoizes parsed .gitignore / info/exclude rules across
// fs.* actions. A hit never skips reading the input: readIgnoreRules runs
// readIgnoreInputMeta first, so every action still pays the deadline,
// name-denial, fsCheckOpened and file/byte/entry budget charges. Only the
// parse (line splitting and per-rule pattern compilation, itself backed by
// the shared compiled-regexp cache) is skipped, and only when the opened
// file's metadata still matches the admitted entry (wsstate.SameFileMetadata
// on the FileInfo of the opened handle, never a path Stat) and the bytes
// just read through protection are byte-for-byte the admitted bytes.
// Metadata equality alone cannot prove unchanged content, so an in-place
// edit preserving size and mtime still misses on the byte comparison.
// Denied, failed, oversized or truncated reads return no bytes and never
// reach the cache, so stale rules are never replayed for them.
//
// The cache is process-wide, bounded in both entries and charged bytes,
// and evicts least-recently-used in O(1) (map plus list). An entry's charge
// counts everything it retains: the key and scope strings, the retained
// validation bytes, a conservative fixed weight for the stored opened-file
// validator, per-rule slice/struct overhead, each rule's scope string, and
// a conservative weight per compiled pattern plus its pattern text.
const (
	fsIgnoreCacheDefaultMaxEntries = 128
	fsIgnoreCacheDefaultMaxBytes   = 2 << 20
)

const (
	fsIgnoreEntryCharge     = 256 // map/list entry and cache bookkeeping
	fsIgnoreValidatorCharge = 256 // stored opened FileInfo (mode, size, mtime, identity)
	fsIgnoreRuleCharge      = 128 // rule struct and slice slot, beyond its strings
	fsIgnorePatternCharge   = 256 // compiled program retained by each rule's pattern
)

type fsIgnoreCacheKey struct {
	path  string // absolute, cleaned candidate path
	scope string
}

type fsIgnoreCacheEntry struct {
	key    fsIgnoreCacheKey
	info   os.FileInfo
	data   []byte
	rules  []fsIgnoreRule
	charge int64
}

// fsIgnoreCache is a bounded O(1) LRU of parsed ignore rules. The zero
// value is not usable; construct one with newFSIgnoreCache.
type fsIgnoreCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int64
	items      map[fsIgnoreCacheKey]*list.Element
	order      *list.List // front is most recently used
	totalBytes int64
	hits       int64
	misses     int64
	evictions  int64
}

// fsIgnoreRulesCache is the one process-wide cache behind readIgnoreRules
// when an action does not inject an isolated cache.
var fsIgnoreRulesCache = newFSIgnoreCache(0, 0)

// newFSIgnoreCache returns a cache holding at most maxEntries entries and
// maxBytes of total charge. A non-positive limit selects the corresponding
// default. Tests use it for isolated caches.
func newFSIgnoreCache(maxEntries int, maxBytes int64) *fsIgnoreCache {
	if maxEntries <= 0 {
		maxEntries = fsIgnoreCacheDefaultMaxEntries
	}
	if maxBytes <= 0 {
		maxBytes = fsIgnoreCacheDefaultMaxBytes
	}
	return &fsIgnoreCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		items:      make(map[fsIgnoreCacheKey]*list.Element),
		order:      list.New(),
	}
}

func (o *fsWalkOptions) ignoreRulesCache() *fsIgnoreCache {
	if o.ignoreCache != nil {
		return o.ignoreCache
	}
	return fsIgnoreRulesCache
}

// readIgnoreRules reads the ignore input at path under this action's
// protection and budgets, then returns its parsed rules for scope, reusing
// the cached parse only when the just-read bytes and opened metadata
// validate against an admitted entry. Unsuccessful reads (denied, failed,
// oversized, truncated, or stopped by a budget) return nil and neither
// serve nor admit entries. A read that consumed the last of a budget
// (o.stop set) still returns its freshly parsed rules, exactly as the
// uncached path did, but is not admitted. Returned slices are copies:
// callers append to them and must never mutate cached state.
func (o *fsWalkOptions) readIgnoreRules(path, scope string) []fsIgnoreRule {
	data, info, ok := o.readIgnoreInputMeta(path, 1<<20)
	if !ok {
		return nil
	}
	return o.ignoreRulesFromInput(path, scope, data, info)
}

func (o *fsWalkOptions) ignoreRulesFromInput(path, scope string, data []byte, info os.FileInfo) []fsIgnoreRule {
	key, keyOK := fsIgnoreCacheKeyFor(path, scope)
	cache := o.ignoreRulesCache()
	if keyOK {
		if rules, hit := cache.lookup(key, info, data); hit {
			return rules
		}
	}
	rules := fsIgnoreParse(scope, string(data))
	if keyOK && o.stop == "" {
		cache.store(key, info, data, rules)
	}
	return rules
}

func fsIgnoreCacheKeyFor(path, scope string) (fsIgnoreCacheKey, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fsIgnoreCacheKey{}, false
	}
	return fsIgnoreCacheKey{path: abs, scope: scope}, true
}

// lookup returns a copy of the admitted rules for key when the opened
// metadata and the exact bytes just read still match the entry. Any other
// outcome is a miss; a stale entry stays until store replaces or evicts it.
func (c *fsIgnoreCache) lookup(key fsIgnoreCacheKey, info os.FileInfo, data []byte) ([]fsIgnoreRule, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		entry := el.Value.(*fsIgnoreCacheEntry)
		if fsIgnoreEntryValid(entry, info, data) {
			c.order.MoveToFront(el)
			c.hits++
			return cloneFSIgnoreRules(entry.rules), true
		}
	}
	c.misses++
	return nil, false
}

// store admits rules for key after a fully successful protected read. It
// retains its own copies of the validation bytes and rule slice, adopts an
// equally valid entry a concurrent reader stored meanwhile, replaces a
// stale entry for the same key, and evicts least-recently-used entries
// until both caps hold. Entries charged above the byte cap are not admitted.
func (c *fsIgnoreCache) store(key fsIgnoreCacheKey, info os.FileInfo, data []byte, rules []fsIgnoreRule) {
	charge := fsIgnoreEntryChargeFor(key, data, rules)
	if charge > c.maxBytes {
		return
	}
	retained := append([]byte(nil), data...)
	cloned := cloneFSIgnoreRules(rules)
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		entry := el.Value.(*fsIgnoreCacheEntry)
		if fsIgnoreEntryValid(entry, info, data) {
			c.order.MoveToFront(el)
			return
		}
		c.totalBytes += charge - entry.charge
		entry.info, entry.data, entry.rules, entry.charge = info, retained, cloned, charge
		c.order.MoveToFront(el)
	} else {
		el := c.order.PushFront(&fsIgnoreCacheEntry{
			key: key, info: info, data: retained, rules: cloned, charge: charge,
		})
		c.items[key] = el
		c.totalBytes += charge
	}
	c.evictLocked()
}

func (c *fsIgnoreCache) evictLocked() {
	for len(c.items) > c.maxEntries || c.totalBytes > c.maxBytes {
		back := c.order.Back()
		if back == nil {
			return
		}
		entry := back.Value.(*fsIgnoreCacheEntry)
		c.order.Remove(back)
		delete(c.items, entry.key)
		c.totalBytes -= entry.charge
		c.evictions++
	}
}

func fsIgnoreEntryValid(entry *fsIgnoreCacheEntry, info os.FileInfo, data []byte) bool {
	return wsstate.SameFileMetadata(entry.info, info) && bytes.Equal(entry.data, data)
}

func fsIgnoreEntryChargeFor(key fsIgnoreCacheKey, data []byte, rules []fsIgnoreRule) int64 {
	charge := int64(fsIgnoreEntryCharge + fsIgnoreValidatorCharge + len(key.path) + len(key.scope) + len(data))
	for _, r := range rules {
		charge += int64(fsIgnoreRuleCharge + fsIgnorePatternCharge + len(r.scope))
		if r.pattern != nil {
			charge += int64(len(r.pattern.String()))
		}
	}
	return charge
}

func cloneFSIgnoreRules(rules []fsIgnoreRule) []fsIgnoreRule {
	if len(rules) == 0 {
		return nil
	}
	out := make([]fsIgnoreRule, len(rules))
	copy(out, rules)
	return out
}

// fsIgnoreCacheStats reports entry/byte occupancy and hit/miss/eviction
// counters for tests proving cache behavior.
func (c *fsIgnoreCache) fsIgnoreCacheStats() (entries int, totalBytes, hits, misses, evictions int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items), c.totalBytes, c.hits, c.misses, c.evictions
}
